package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const defaultInspectionTimeout = 90 * time.Second
const maxMetadataOutputBytes = 32 << 20
const maxInspectionDiagnosticBytes = 32 << 10
const directProbeTimeout = 10 * time.Second

type processRunner func(context.Context, string, ...string) ([]byte, []byte, error)

// Inspector retrieves metadata without saving media files.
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
	if err := i.contextError(ctx); err != nil {
		return Metadata{}, err
	}
	if err != nil {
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

	metadata, directProbeURL, err := parseMetadata(stdout)
	if err != nil {
		return Metadata{}, err
	}
	if probeURL, err := ValidateURL(directProbeURL); err == nil {
		probeErr := i.probeDirectFormat(ctx, probeURL, &metadata.Formats[0])
		if err := i.contextError(ctx); err != nil {
			return Metadata{}, err
		}
		if probeErr != nil {
			return Metadata{}, probeErr
		}
	}
	return metadata, nil
}

func (i *Inspector) contextError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("metadata inspection timed out after %s; check your connection and try again", i.timeout)
	}
	return ctx.Err()
}

func (i *Inspector) probeDirectFormat(parent context.Context, target string, format *Format) error {
	ctx, cancel := context.WithTimeout(parent, directProbeTimeout)
	defer cancel()

	stdout, _, err := i.run(ctx, "ffprobe",
		"-v", "error",
		"-protocol_whitelist", "http,https,httpproxy,tcp,tls",
		"-tls_verify", "1",
		"-show_entries", "stream=codec_type,codec_name,width,height:stream_disposition=attached_pic",
		"-of", "json", "-i", target,
	)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("direct media inspection timed out after %s; check your connection and try again", directProbeTimeout)
	}
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("ffprobe is required to inspect this direct media URL; install FFmpeg and try again")
	}
	if err != nil {
		return errors.New("ffprobe could not inspect the direct media file")
	}
	var probe struct {
		Streams []struct {
			Type        string `json:"codec_type"`
			Codec       string `json:"codec_name"`
			Width       int    `json:"width"`
			Height      int    `json:"height"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			} `json:"disposition"`
		} `json:"streams"`
	}
	if len(stdout) > maxMetadataOutputBytes || json.Unmarshal(stdout, &probe) != nil {
		return errors.New("ffprobe returned invalid direct media metadata")
	}

	format.VideoCodec, format.AudioCodec = "none", "none"
	format.Width, format.Height = 0, 0
	for _, stream := range probe.Streams {
		if stream.Codec == "" {
			continue
		}
		switch stream.Type {
		case "video":
			if stream.Disposition.AttachedPic == 0 && format.VideoCodec == "none" {
				format.VideoCodec = stream.Codec
				format.Width, format.Height = stream.Width, stream.Height
			}
		case "audio":
			if format.AudioCodec == "none" {
				format.AudioCodec = stream.Codec
			}
		}
	}
	if !format.HasVideo() && !format.HasAudio() {
		return errors.New("ffprobe found no audio or video streams in the direct media file")
	}
	return nil
}

func runProcess(ctx context.Context, executable string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	// Bound pipe draining even when a descendant leaves the process group.
	cmd.WaitDelay = 500 * time.Millisecond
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
