package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/dag12y/mediafetch/internal/config"
)

const (
	DefaultMaxEntries = 100
	maxAllowedEntries = 1000
	maxHistorySize    = 4 << 20
	maxTitleBytes     = 4096
	maxFieldBytes     = 4096
)

type Entry struct {
	DownloadedAt time.Time `json:"downloaded_at"`
	Title        string    `json:"title,omitempty"`
	MediaID      string    `json:"media_id,omitempty"`
	Extractor    string    `json:"extractor,omitempty"`
	URL          string    `json:"url,omitempty"`
	OutputPath   string    `json:"output_path,omitempty"`
	OutputFormat string    `json:"output_format,omitempty"`
	SizeBytes    int64     `json:"size_bytes,omitempty"`
	SizeKnown    bool      `json:"size_known,omitempty"`
}

type Store struct {
	Path       string
	MaxEntries int
}

func DefaultStore() (Store, error) {
	path, err := config.HistoryPath()
	if err != nil {
		return Store{}, err
	}
	return Store{Path: path, MaxEntries: DefaultMaxEntries}, nil
}

func NewStore(path string, maxEntries int) Store {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	} else if maxEntries > maxAllowedEntries {
		maxEntries = maxAllowedEntries
	}
	return Store{Path: path, MaxEntries: maxEntries}
}

func (s Store) Add(entry Entry) error {
	if s.Path == "" {
		return errors.New("history path cannot be empty")
	}
	if entry.DownloadedAt.IsZero() {
		entry.DownloadedAt = time.Now().UTC()
	}
	entry.URL = RedactURL(entry.URL)
	if err := validateEntry(entry); err != nil {
		return err
	}
	lock, err := s.lockForWrite()
	if err != nil {
		return err
	}
	defer lock.Close()

	entries, err := s.read()
	if err != nil {
		return err
	}
	entries = append(entries, entry)
	max := s.maxEntries()
	if len(entries) > max {
		entries = append([]Entry(nil), entries[len(entries)-max:]...)
	}
	return s.write(entries)
}

func validateEntry(entry Entry) error {
	fields := []struct {
		name  string
		value string
		limit int
	}{
		{name: "title", value: entry.Title, limit: maxTitleBytes},
		{name: "media ID", value: entry.MediaID, limit: maxFieldBytes},
		{name: "extractor", value: entry.Extractor, limit: maxFieldBytes},
		{name: "URL", value: entry.URL, limit: maxFieldBytes},
		{name: "output path", value: entry.OutputPath, limit: maxFieldBytes},
		{name: "output format", value: entry.OutputFormat, limit: 32},
	}
	if entry.SizeBytes < 0 {
		return errors.New("history file size cannot be negative")
	}
	for _, field := range fields {
		if len(field.value) > field.limit {
			return fmt.Errorf("history %s exceeds the %d-byte limit", field.name, field.limit)
		}
	}
	return nil
}

// List returns newest entries first. A zero limit returns all saved entries.
func (s Store) List(limit int) ([]Entry, error) {
	if s.Path == "" {
		return nil, errors.New("history path cannot be empty")
	}
	if limit < 0 {
		return nil, errors.New("history list limit cannot be negative")
	}
	entries, err := s.read()
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entries[i].URL = RedactURL(entries[i].URL)
	}
	for left, right := 0, len(entries)-1; left < right; left, right = left+1, right-1 {
		entries[left], entries[right] = entries[right], entries[left]
	}
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}

func (s Store) Clear() error {
	if s.Path == "" {
		return errors.New("history path cannot be empty")
	}
	if _, err := os.Lstat(s.Path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	lock, err := s.lockForWrite()
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear history %q: %w", s.Path, err)
	}
	return nil
}

func (s Store) lockForWrite() (*os.File, error) {
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create history directory %q: %w", dir, err)
	}
	// Lock a stable file because writes replace the history file by rename.
	// Closing releases the lock without removing the file that other writers open.
	lock, err := os.OpenFile(s.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open history lock: %w", err)
	}
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			lock.Close()
			return nil, fmt.Errorf("lock history: %w", err)
		}
		return lock, nil
	}
}

func (s Store) maxEntries() int {
	if s.MaxEntries <= 0 {
		return DefaultMaxEntries
	}
	return s.MaxEntries
}

func (s Store) read() ([]Entry, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read history %q: %w", s.Path, err)
	}
	if len(data) > maxHistorySize {
		return nil, fmt.Errorf("history %q exceeds the %d-byte limit", s.Path, maxHistorySize)
	}
	var entries []Entry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse history %q: %w", s.Path, err)
	}
	if entries == nil {
		entries = []Entry{}
	}
	if len(entries) > s.maxEntries() {
		entries = append([]Entry(nil), entries[len(entries)-s.maxEntries():]...)
	}
	return entries, nil
}

func (s Store) write(entries []Entry) error {
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("encode history: %w", err)
	}
	if len(data) > maxHistorySize {
		return fmt.Errorf("encoded history exceeds the %d-byte limit", maxHistorySize)
	}
	return atomicWrite(s.Path, data)
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary history file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("set history file permissions: %w", err)
	}
	if _, err := io.Copy(tmp, bytes.NewReader(data)); err != nil {
		tmp.Close()
		return fmt.Errorf("write history file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync history file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close history file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace history file %q: %w", path, err)
	}
	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}

// RedactURL removes URL credentials and replaces sensitive query values while
// leaving normal media identifiers such as v, id, and video_id untouched.
func RedactURL(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "[redacted invalid URL]"
	}
	if parsed.User != nil {
		parsed.User = nil
	}
	parsed.Fragment = ""
	parsed.RawFragment = ""
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		parsed.RawQuery = ""
	} else {
		for key, values := range query {
			if sensitiveQueryKey(key) {
				for i := range values {
					values[i] = "[REDACTED]"
				}
				query[key] = values
			}
		}
		parsed.RawQuery = query.Encode()
	}
	return parsed.String()
}

func sensitiveQueryKey(key string) bool {
	var normalized strings.Builder
	for _, r := range strings.ToLower(key) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			normalized.WriteRune(r)
		}
	}
	value := normalized.String()
	switch value {
	case "v", "id", "videoid", "mediaid", "itemid", "list":
		return false
	}
	for _, marker := range []string{
		"token", "secret", "signature", "credential", "password", "passwd", "sig",
		"auth", "apikey", "accesskey", "cookie", "session", "jwt", "policy",
		"oauth", "expires",
	} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return value == "key"
}
