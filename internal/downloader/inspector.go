package downloader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

const defaultInspectionTimeout = 90 * time.Second
const maxMetadataOutputBytes = 32 << 20
const maxInspectionDiagnosticBytes = 32 << 10

type processRunner func(context.Context, string, ...string) ([]byte, []byte, error)

// Inspector retrieves metadata without downloading media files.
type Inspector struct {
	executable string
	timeout    time.Duration
	run        processRunner
}

func NewInspector(timeout time.Duration) *Inspector {
	if timeout <= 0 {
		timeout = defaultInspectionTimeout
	}
	return &Inspector{
		executable: "yt-dlp",
		timeout:    timeout,
		run:        runProcess,
	}
}

// Inspect retrieves one media item's metadata using yt-dlp.
func (i *Inspector) Inspect(parent context.Context, rawURL string) (Metadata, error) {
	target, err := ValidateURL(rawURL)
	if err != nil {
		return Metadata{}, err
	}

	ctx, cancel := context.WithTimeout(parent, i.timeout)
	defer cancel()

	args := []string{
		"--ignore-config",
		"--dump-single-json",
		"--skip-download",
		"--no-playlist",
		"--",
		target,
	}
	stdout, stderr, err := i.run(ctx, i.executable, args...)
	if len(stdout) > maxMetadataOutputBytes {
		return Metadata{}, fmt.Errorf("yt-dlp metadata output exceeds the %d-byte limit", maxMetadataOutputBytes)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Metadata{}, fmt.Errorf("metadata inspection timed out after %s; check your connection and try again", i.timeout)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return Metadata{}, context.Canceled
		}
		if errors.Is(err, exec.ErrNotFound) {
			return Metadata{}, errors.New("yt-dlp was not found on PATH; install yt-dlp and try again")
		}

		details := cleanText(string(stderr))
		if looksLikePlaylistError(details) {
			return Metadata{}, ErrPlaylistUnsupported
		}
		if details == "" {
			details = cleanText(err.Error())
		}
		return Metadata{}, describeInspectionFailure(details)
	}

	return ParseMetadata(stdout)
}

func runProcess(ctx context.Context, executable string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	stdout := &limitedBuffer{limit: maxMetadataOutputBytes + 1}
	stderr := &limitedBuffer{limit: maxInspectionDiagnosticBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type limitedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *limitedBuffer) Write(value []byte) (int, error) {
	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if len(value) > remaining {
			_, _ = b.buffer.Write(value[:remaining])
		} else {
			_, _ = b.buffer.Write(value)
		}
	}
	return len(value), nil
}

func (b *limitedBuffer) Bytes() []byte { return b.buffer.Bytes() }

func looksLikePlaylistError(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "playlist-only") ||
		strings.Contains(lower, "playlist url") ||
		strings.Contains(lower, "playlist urls are not supported") ||
		(strings.Contains(lower, "playlist") &&
			(strings.Contains(lower, "unsupported") ||
				strings.Contains(lower, "requested") ||
				strings.Contains(lower, "single")))
}

func describeInspectionFailure(details string) error {
	message := limitText(details, 400)
	lower := strings.ToLower(details)
	switch {
	case strings.Contains(lower, "unsupported url"):
		return fmt.Errorf("this URL is not supported by yt-dlp: %s", message)
	case strings.Contains(lower, "video unavailable"),
		strings.Contains(lower, "media unavailable"),
		strings.Contains(lower, "private video"),
		strings.Contains(lower, "has been removed"),
		strings.Contains(lower, "http error 404"):
		return fmt.Errorf("this media is unavailable or access-restricted: %s", message)
	case strings.Contains(lower, "unable to download webpage"),
		strings.Contains(lower, "network"),
		strings.Contains(lower, "connection"),
		strings.Contains(lower, "timed out"),
		strings.Contains(lower, "name resolution"):
		return fmt.Errorf("network error while contacting the provider: %s", message)
	default:
		return fmt.Errorf("yt-dlp could not inspect this URL: %s", message)
	}
}

func limitText(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "…"
}
