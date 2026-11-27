package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dag12y/mediafetch/internal/config"
	"github.com/dag12y/mediafetch/internal/downloader"
	"github.com/dag12y/mediafetch/internal/history"
)

func TestExecuteHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := Execute([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if !strings.Contains(stdout.String(), "Usage: mediafetch") {
		t.Errorf("help output missing usage: %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("help unexpectedly wrote to stderr: %q", stderr.String())
	}
}

func TestExecuteVersion(t *testing.T) {
	oldVersion := Version
	Version = "test-version"
	t.Cleanup(func() { Version = oldVersion })

	var stdout, stderr bytes.Buffer
	if err := Execute([]string{"--version"}, &stdout, &stderr); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if got, want := stdout.String(), "mediafetch test-version\n"; got != want {
		t.Errorf("version output = %q, want %q", got, want)
	}
}

func TestExecuteRejectsUnexpectedArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := Execute([]string{"unexpected", "another"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "at most one URL") {
		t.Errorf("Execute error = %v, want unexpected argument error", err)
	}
}

func TestExecuteValidatesInitialURLBeforeStartingUI(t *testing.T) {
	err := Execute([]string{"--url", "javascript:alert(1)"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "http:// or https://") {
		t.Errorf("Execute error = %v, want URL validation error", err)
	}
}

type testInspector struct {
	metadata downloader.Metadata
	err      error
}

func (i testInspector) Inspect(context.Context, string) (downloader.Metadata, error) {
	return i.metadata, i.err
}

type testExecutor struct {
	plan   downloader.ExecutionPlan
	called bool
	err    error
}

func (e *testExecutor) Execute(_ context.Context, plan downloader.ExecutionPlan, _ downloader.ProgressReporter) (downloader.DownloadResult, error) {
	e.called = true
	e.plan = plan
	if e.err != nil {
		return downloader.DownloadResult{}, e.err
	}
	return downloader.DownloadResult{
		OutputPath: filepath.Join(plan.Destination, "saved media.mkv"),
		SizeKnown:  true,
		SizeBytes:  1234,
	}, nil
}

func cliTestServices(executor *testExecutor) services {
	return services{
		inspector: testInspector{metadata: downloader.Metadata{
			ID: "item-1", Title: "Example media", Uploader: "Example",
			Extractor: "Example", OriginalURL: "https://media.example/watch",
			Formats: []downloader.Format{{
				ID: "combined-720", Extension: "mp4", Height: 720,
				VideoCodec: "avc1", AudioCodec: "aac",
			}},
		}},
		executor: executor,
		detect:   func() []downloader.Dependency { return nil },
	}
}

func setupAppXDG(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	if err := os.MkdirAll(filepath.Join(root, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadCommandBuildsExactPlanAndRecordsHistory(t *testing.T) {
	setupAppXDG(t)
	executor := &testExecutor{}
	deps := cliTestServices(executor)
	var stdout, stderr bytes.Buffer
	destination := filepath.Join(t.TempDir(), "Media Fetch")
	err := execute([]string{
		"download", "https://media.example/watch",
		"--quality", "720", "--format", "mkv", "--output", destination,
	}, &stdout, &stderr, deps)
	if err != nil {
		t.Fatalf("download command error: %v (stderr %s)", err, stderr.String())
	}
	if !executor.called {
		t.Fatal("download executor was not called")
	}
	if executor.plan.SelectedQuality != "720p" || executor.plan.ExpectedOutputFormat != "mkv" {
		t.Fatalf("execution plan output = %s/%s", executor.plan.SelectedQuality, executor.plan.ExpectedOutputFormat)
	}
	if !containsArgPair(executor.plan.Args, "--remux-video", "mkv") ||
		executor.plan.Args[len(executor.plan.Args)-1] != "https://media.example/watch" {
		t.Fatalf("execution arguments = %#v", executor.plan.Args)
	}
	if !strings.Contains(stdout.String(), "Download complete") {
		t.Fatalf("stdout omitted completion: %q", stdout.String())
	}
	store, err := history.DefaultStore()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := store.List(0)
	if err != nil || len(entries) != 1 || entries[0].OutputFormat != "mkv" || entries[0].SizeBytes != 1234 {
		t.Fatalf("download history = %#v, %v", entries, err)
	}
}

func TestDownloadCommandRejectsUnavailableExactQuality(t *testing.T) {
	setupAppXDG(t)
	executor := &testExecutor{}
	var stdout, stderr bytes.Buffer
	err := execute([]string{"download", "https://media.example/watch", "--quality", "1080"},
		&stdout, &stderr, cliTestServices(executor))
	if err == nil || !strings.Contains(err.Error(), "1080p") {
		t.Fatalf("download error = %v, want unavailable exact quality", err)
	}
	if executor.called {
		t.Fatal("executor ran after exact quality validation failed")
	}
}

func TestInteractiveURLClipboardHandoff(t *testing.T) {
	var got string
	deps := services{
		clipboard: func() (string, error) { return "https://media.example/from-clipboard", nil },
		detect:    func() []downloader.Dependency { return nil },
		runUI: func(url string, _ services) error {
			got = url
			return nil
		},
	}
	if err := executeInteractive([]string{"--clipboard"}, io.Discard, io.Discard, deps); err != nil {
		t.Fatal(err)
	}
	if got != "https://media.example/from-clipboard" {
		t.Fatalf("clipboard URL passed to UI = %q", got)
	}
	if err := executeInteractive([]string{"https://media.example/positional"}, io.Discard, io.Discard, deps); err != nil {
		t.Fatal(err)
	}
	if got != "https://media.example/positional" {
		t.Fatalf("positional URL passed to UI = %q", got)
	}
}

func TestConfigSetAndMalformedConfigPreservation(t *testing.T) {
	setupAppXDG(t)
	var stdout bytes.Buffer
	if err := executeConfig([]string{"set", "quality", "at-most:720"}, &stdout); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil || cfg.QualityMode != config.QualityAtMost || cfg.QualityHeight != 720 {
		t.Fatalf("saved config = %#v, %v", cfg, err)
	}

	path, err := config.ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	original := []byte("[broken\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := executeConfig([]string{"set", "notifications", "true"}, &stdout); err == nil {
		t.Fatal("config set unexpectedly replaced malformed config")
	}
	current, err := os.ReadFile(path)
	if err != nil || string(current) != string(original) {
		t.Fatalf("malformed config changed: %q, %v", current, err)
	}
}

func TestDownloadCommandReturnsInspectionAndExecutionFailures(t *testing.T) {
	setupAppXDG(t)
	var stdout, stderr bytes.Buffer
	deps := cliTestServices(&testExecutor{})
	deps.inspector = testInspector{err: errors.New("provider unavailable")}
	if err := execute([]string{"download", "https://media.example/watch"}, &stdout, &stderr, deps); err == nil {
		t.Fatal("download hid metadata failure")
	}
	deps = cliTestServices(&testExecutor{err: errors.New("process failed")})
	if err := execute([]string{"download", "https://media.example/watch"}, &stdout, &stderr, deps); err == nil {
		t.Fatal("download hid execution failure")
	}
}

func containsArgPair(args []string, name, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == name && args[i+1] == value {
			return true
		}
	}
	return false
}
