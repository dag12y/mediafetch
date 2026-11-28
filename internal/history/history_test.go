package history

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryRedactsSensitiveURLParts(t *testing.T) {
	raw := "https://user:pass@example.test/watch?v=media-123&id=other&token=secret&sig=abc&X-Amz-Signature=xyz&api_key=key#access_token=fragment-secret"
	got := RedactURL(raw)
	for _, want := range []string{"v=media-123", "id=other", "token=%5BREDACTED%5D", "X-Amz-Signature=%5BREDACTED%5D", "api_key=%5BREDACTED%5D"} {
		if !strings.Contains(got, want) {
			t.Errorf("redacted URL %q missing %q", got, want)
		}
	}
	if strings.Contains(got, "pass") || strings.Contains(got, "secret") || strings.Contains(got, "abc") ||
		strings.Contains(got, "xyz") || strings.Contains(got, "api_key=key") || strings.Contains(got, "#") {
		t.Fatalf("sensitive URL content remains in %q", got)
	}
	if got := RedactURL("http://[bad-url"); got != "[redacted invalid URL]" {
		t.Fatalf("malformed URL was not safely handled: %q", got)
	}
}

func TestHistoryBoundedPrivateAndNewestFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "history.json")
	store := NewStore(path, 2)
	for i := 1; i <= 3; i++ {
		if err := store.Add(Entry{
			DownloadedAt: time.Date(2026, 1, i, 0, 0, 0, 0, time.UTC),
			Title:        string(rune('a' + i - 1)),
			MediaID:      "id",
			URL:          "https://example.test/watch?v=media-id&access_token=secret",
			OutputFormat: "mp4",
			SizeBytes:    1024,
			SizeKnown:    true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := store.List(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Title != "c" || entries[1].Title != "b" {
		t.Fatalf("bounded newest-first entries = %#v", entries)
	}
	if !strings.Contains(entries[0].URL, "v=media-id") || strings.Contains(entries[0].URL, "secret") {
		t.Fatalf("history URL not safely redacted: %q", entries[0].URL)
	}
	if entries[0].OutputFormat != "mp4" || entries[0].SizeBytes != 1024 || !entries[0].SizeKnown {
		t.Fatalf("history output details not retained: %#v", entries[0])
	}
	limited, err := store.List(1)
	if err != nil || len(limited) != 1 || limited[0].Title != "c" {
		t.Fatalf("limited history = %#v, %v", limited, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("history permissions = %04o; want 0600", got)
	}
	if err := store.Clear(); err != nil {
		t.Fatal(err)
	}
	if entries, err := store.List(0); err != nil || len(entries) != 0 {
		t.Fatalf("history after clear = %#v, %v", entries, err)
	}
	if err := store.Clear(); err != nil {
		t.Fatalf("clearing absent history should succeed: %v", err)
	}
}

func TestHistoryErrorsDoNotOverwriteCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	corrupt := []byte("{malformed")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path, 10)
	if _, err := store.List(0); err == nil {
		t.Fatal("expected malformed JSON error")
	}
	if err := store.Add(Entry{Title: "new"}); err == nil {
		t.Fatal("expected append to reject malformed history")
	}
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(current) != string(corrupt) {
		t.Fatalf("corrupt history was overwritten: %q", current)
	}
	if _, err := store.List(-1); err == nil {
		t.Fatal("expected negative limit error")
	}
	if err := NewStore("", 1).Clear(); err == nil {
		t.Fatal("expected empty path error")
	}
	if err := NewStore(filepath.Join(t.TempDir(), "not-a-dir", "history"), 1).Clear(); err != nil {
		t.Fatalf("clear missing history: %v", err)
	}
}

func TestHistoryConcurrentProcesses(t *testing.T) {
	const workers = 12
	const entriesPerWorker = 4
	const pathKey = "MEDIAFETCH_TEST_HISTORY_PATH"
	const workerKey = "MEDIAFETCH_TEST_HISTORY_WORKER"
	if path := os.Getenv(pathKey); path != "" {
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
		store := NewStore(path, DefaultMaxEntries)
		for i := range entriesPerWorker {
			if err := store.Add(Entry{MediaID: fmt.Sprintf("%s-%d", os.Getenv(workerKey), i)}); err != nil {
				t.Fatal(err)
			}
		}
		return
	}

	store := NewStore(filepath.Join(t.TempDir(), "history.json"), DefaultMaxEntries)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	gateReader, gateWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer gateReader.Close()
	defer gateWriter.Close()
	var commands []*exec.Cmd
	var output [workers]bytes.Buffer
	for i := range workers {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHistoryConcurrentProcesses$")
		cmd.Stdin = gateReader
		cmd.Stdout, cmd.Stderr = &output[i], &output[i]
		cmd.Env = append(os.Environ(), pathKey+"="+store.Path, fmt.Sprintf("%s=%d", workerKey, i))
		if err := cmd.Start(); err != nil {
			t.Error(err)
			break
		}
		commands = append(commands, cmd)
	}
	if err := gateWriter.Close(); err != nil {
		t.Error(err)
	}
	for i, cmd := range commands {
		if err := cmd.Wait(); err != nil {
			t.Errorf("worker %d: %v\n%s", i, err, &output[i])
		}
	}
	entries, err := store.List(0)
	if err != nil {
		t.Fatal(err)
	}
	unique := make(map[string]bool)
	for _, entry := range entries {
		unique[entry.MediaID] = true
	}
	if want := workers * entriesPerWorker; len(entries) != want || len(unique) != want {
		t.Fatalf("got %d entries (%d unique), want %d", len(entries), len(unique), want)
	}
}

func TestHistoryRejectsOversizedWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	store := NewStore(path, 1)
	err := store.Add(Entry{Title: strings.Repeat("x", maxHistorySize)})
	if err == nil {
		t.Fatal("expected oversized entry to fail")
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("oversized history was written (stat error: %v)", statErr)
	}
}

func TestHistoryRejectsOversizedFieldsBeforeEncoding(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "history.json"), 5)
	for _, entry := range []Entry{
		{Title: strings.Repeat("x", maxTitleBytes+1)},
		{OutputPath: strings.Repeat("x", maxFieldBytes+1)},
	} {
		if err := store.Add(entry); err == nil {
			t.Errorf("oversized history field was accepted: %#v", entry)
		}
	}
	if _, err := os.Stat(store.Path); !os.IsNotExist(err) {
		t.Errorf("oversized field created history file (stat error %v)", err)
	}
}

func TestHistoryMalformedURLsAndExistingSensitiveEntriesAreRedacted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	old := []Entry{{Title: "old", URL: "https://example.test/watch?v=123&signature=old-secret"}}
	content, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := NewStore(path, 5).List(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.Contains(entries[0].URL, "v=123") || strings.Contains(entries[0].URL, "old-secret") {
		t.Fatalf("existing URL not redacted on list: %#v", entries)
	}
}
