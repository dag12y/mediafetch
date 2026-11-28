package downloader

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestValidateURL(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr string
	}{
		{name: "https", input: "  https://media.example/watch?v=1  ", want: "https://media.example/watch?v=1"},
		{name: "http", input: "http://provider.example/item", want: "http://provider.example/item"},
		{name: "empty", input: " \t ", wantErr: "enter a media URL"},
		{name: "unsupported scheme", input: "ftp://media.example/item", wantErr: "http:// or https://"},
		{name: "missing host", input: "https:/media.example/item", wantErr: "valid host name"},
		{name: "malformed", input: "https://[::1", wantErr: "valid HTTP or HTTPS URL"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ValidateURL(test.input)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("ValidateURL error = %v, want text %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateURL returned error: %v", err)
			}
			if got != test.want {
				t.Errorf("ValidateURL = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseMetadataFixture(t *testing.T) {
	data := readFixture(t, "metadata.json")
	metadata, err := ParseMetadata(data)
	if err != nil {
		t.Fatalf("ParseMetadata returned error: %v", err)
	}
	if metadata.ID != "sample-42" || metadata.Title != "A sample media title [31m" {
		t.Errorf("unexpected media identity: ID=%q Title=%q", metadata.ID, metadata.Title)
	}
	if metadata.DisplayUploader() != "Sample Channel" {
		t.Errorf("DisplayUploader = %q", metadata.DisplayUploader())
	}
	if metadata.Extractor != "Example" {
		t.Errorf("Extractor = %q, want fallback extractor key", metadata.Extractor)
	}
	if metadata.OriginalURL != "https://media.example/watch?id=sample-42" {
		t.Errorf("OriginalURL = %q", metadata.OriginalURL)
	}
	if metadata.Duration == nil || *metadata.Duration != 3661.4 {
		t.Errorf("Duration = %v", metadata.Duration)
	}
	if metadata.IsLive == nil || *metadata.IsLive {
		t.Errorf("IsLive = %v, want false", metadata.IsLive)
	}
	if len(metadata.Formats) != 5 || metadata.Formats[0].FileSize == nil || *metadata.Formats[0].FileSize != 123456 {
		t.Errorf("format details were not parsed: %#v", metadata.Formats)
	}
	format := metadata.Formats[0]
	if format.ID != "combined-720" || format.Extension != "mp4" || format.Width != 1280 ||
		format.Height != 720 || format.FPS != 30 || format.VideoCodec != "avc1.64001f" ||
		format.AudioCodec != "mp4a.40.2" || format.Bitrate != 1500 || format.Description != "720p combined" {
		t.Errorf("format metadata was not retained: %#v", format)
	}
	if metadata.Formats[1].FileSizeApprox == nil || *metadata.Formats[1].FileSizeApprox != 234567 {
		t.Errorf("approximate file size was not parsed: %#v", metadata.Formats[1])
	}
	if metadata.Formats[3].AudioBitrate != 128 || metadata.Formats[1].FormatNote != "high frame rate" {
		t.Errorf("audio bitrate or format note was not retained")
	}
	if len(metadata.Subtitles["en"]) != 1 || len(metadata.AutomaticCaptions["es"]) != 1 {
		t.Errorf("subtitle tracks were not parsed: %v / %v", metadata.Subtitles, metadata.AutomaticCaptions)
	}
}

func TestParseMetadataMissingAndNullFields(t *testing.T) {
	metadata, err := ParseMetadata([]byte(`{"duration":null,"is_live":null,"formats":null,"subtitles":null,"automatic_captions":null}`))
	if err != nil {
		t.Fatalf("ParseMetadata returned error: %v", err)
	}
	if metadata.Duration != nil || metadata.IsLive != nil || metadata.Formats != nil {
		t.Errorf("null fields should remain unset: %#v", metadata)
	}
	if metadata.DisplayUploader() != "Unknown" {
		t.Errorf("missing uploader fallback = %q", metadata.DisplayUploader())
	}
	if got := FormatDuration(metadata.Duration); got != "Unknown" {
		t.Errorf("missing duration = %q, want Unknown", got)
	}
}

func TestParseMetadataRejectsMalformedAndPlaylistOutput(t *testing.T) {
	if _, err := ParseMetadata([]byte("{")); err == nil || !strings.Contains(err.Error(), "could not parse") {
		t.Errorf("malformed metadata error = %v", err)
	}
	_, err := ParseMetadata([]byte(`{"_type":"playlist","entries":[]}`))
	if !errors.Is(err, ErrPlaylistUnsupported) {
		t.Errorf("playlist error = %v, want ErrPlaylistUnsupported", err)
	}
}

func TestFormatClassification(t *testing.T) {
	tests := []struct {
		name string
		item Format
		want FormatKind
	}{
		{name: "video only", item: Format{VideoCodec: "avc1", AudioCodec: "none"}, want: FormatVideoOnly},
		{name: "audio only", item: Format{VideoCodec: "none", AudioCodec: "aac"}, want: FormatAudioOnly},
		{name: "combined", item: Format{VideoCodec: "vp9", AudioCodec: "opus"}, want: FormatCombined},
		{name: "unknown audio codec", item: Format{VideoCodec: "vp9"}, want: FormatUnknown},
		{name: "unknown video codec", item: Format{AudioCodec: "aac"}, want: FormatUnknown},
		{name: "unknown", item: Format{}, want: FormatUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.item.Kind(); got != test.want {
				t.Errorf("Kind() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestVideoResolutionsSortAndDeduplicate(t *testing.T) {
	metadata, err := ParseMetadata(readFixture(t, "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := metadata.VideoResolutions(), []int{1080, 720}; !reflect.DeepEqual(got, want) {
		t.Errorf("VideoResolutions() = %v, want %v", got, want)
	}
	if metadata.MaxResolution() != 1080 {
		t.Errorf("MaxResolution() = %d, want 1080", metadata.MaxResolution())
	}
	if video, audio := metadata.FormatCounts(); video != 3 || audio != 2 {
		t.Errorf("FormatCounts() = (%d, %d), want (3, 2)", video, audio)
	}
}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		name string
		in   *float64
		want string
	}{
		{name: "minutes", in: floatPointer(61.2), want: "1:01"},
		{name: "hours", in: floatPointer(3661), want: "1:01:01"},
		{name: "rounding", in: floatPointer(59.6), want: "1:00"},
		{name: "zero", in: floatPointer(0), want: "0:00"},
		{name: "negative", in: floatPointer(-1), want: "Unknown"},
		{name: "nil", in: nil, want: "Unknown"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := FormatDuration(test.in); got != test.want {
				t.Errorf("FormatDuration() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestInspectorBuildsSafeArgumentsAndParsesOutput(t *testing.T) {
	target := "https://media.example/watch?id=1&next=two"
	var gotExecutable string
	var gotArgs []string
	inspector := NewInspector(time.Second)
	inspector.run = func(_ context.Context, executable string, args ...string) ([]byte, []byte, error) {
		gotExecutable = executable
		gotArgs = append([]string(nil), args...)
		return []byte(`{"id":"one","title":"Test","formats":[]}`), nil, nil
	}

	metadata, err := inspector.Inspect(context.Background(), " "+target+" ")
	if err != nil {
		t.Fatalf("Inspect returned error: %v", err)
	}
	if gotExecutable != "yt-dlp" {
		t.Errorf("executable = %q, want yt-dlp", gotExecutable)
	}
	wantArgs := []string{"--ignore-config", "--dump-single-json", "--skip-download", "--no-playlist", "--", target}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Errorf("args = %#v, want %#v", gotArgs, wantArgs)
	}
	if metadata.ID != "one" {
		t.Errorf("metadata ID = %q, want one", metadata.ID)
	}
}

func TestInspectorReportsProcessFailuresAndMissingExecutable(t *testing.T) {
	tests := []struct {
		name    string
		stderr  []byte
		err     error
		wantErr string
	}{
		{name: "unsupported URL", stderr: []byte("ERROR: Unsupported URL"), err: errors.New("exit status 1"), wantErr: "not supported by yt-dlp"},
		{name: "unavailable media", stderr: []byte("ERROR: Video unavailable"), err: errors.New("exit status 1"), wantErr: "unavailable or access-restricted"},
		{name: "network failure", stderr: []byte("Unable to download webpage: connection timed out"), err: errors.New("exit status 1"), wantErr: "network error"},
		{name: "missing executable", err: exec.ErrNotFound, wantErr: "yt-dlp was not found on PATH"},
		{name: "playlist-only", stderr: []byte("playlist-only URL is unsupported"), err: errors.New("exit status 1"), wantErr: ErrPlaylistUnsupported.Error()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inspector := NewInspector(time.Second)
			inspector.run = func(context.Context, string, ...string) ([]byte, []byte, error) {
				return nil, test.stderr, test.err
			}
			_, err := inspector.Inspect(context.Background(), "https://media.example/item")
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("Inspect error = %v, want text %q", err, test.wantErr)
			}
		})
	}
}

func TestInspectorHonorsCancellationAndTimeout(t *testing.T) {
	runUntilCancelled := func(ctx context.Context, _ string, _ ...string) ([]byte, []byte, error) {
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}

	t.Run("caller cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		inspector := NewInspector(time.Minute)
		started := make(chan struct{})
		inspector.run = func(ctx context.Context, executable string, args ...string) ([]byte, []byte, error) {
			close(started)
			return runUntilCancelled(ctx, executable, args...)
		}
		result := make(chan error, 1)
		go func() {
			_, err := inspector.Inspect(ctx, "https://media.example/item")
			result <- err
		}()
		<-started
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Errorf("Inspect error = %v, want context.Canceled", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		inspector := NewInspector(10 * time.Millisecond)
		inspector.run = runUntilCancelled
		_, err := inspector.Inspect(context.Background(), "https://media.example/item")
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Errorf("Inspect error = %v, want timeout message", err)
		}
	})
}

func TestInspectorCancellationStopsChildrenWithOpenPipes(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	t.Setenv("MEDIAFETCH_TEST_CHILD_PID", pidFile)
	inspector := NewInspector(time.Minute)
	inspector.executable = filepath.Join(dir, "yt-dlp")
	script := `#!/bin/sh
sleep 15 &
printf '%s\n' "$!" > "$MEDIAFETCH_TEST_CHILD_PID.tmp"
mv "$MEDIAFETCH_TEST_CHILD_PID.tmp" "$MEDIAFETCH_TEST_CHILD_PID"
wait
`
	if err := os.WriteFile(inspector.executable, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := inspector.Inspect(ctx, "https://media.example/item")
		done <- err
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	var childPID int
	for childPID == 0 {
		select {
		case <-ticker.C:
			if contents, err := os.ReadFile(pidFile); err == nil {
				childPID, err = strconv.Atoi(strings.TrimSpace(string(contents)))
				if err != nil || childPID <= 0 {
					t.Fatalf("invalid child PID %q", contents)
				}
			}
		case err := <-done:
			t.Fatalf("inspection exited before cancellation: %v", err)
		case <-timeout.C:
			t.Fatal("inspection subprocess did not start")
		}
	}
	t.Cleanup(func() {
		if processIsRunning(childPID) {
			if child, err := os.FindProcess(childPID); err == nil {
				_ = child.Kill()
			}
		}
	})
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Inspect error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("inspection did not finish after cancellation")
	}
	if !waitForProcessExit(childPID, time.Second) {
		t.Fatalf("inspection child %d is still running", childPID)
	}
}

func TestInspectorProbesDirectAudioWithoutCountingCoverArt(t *testing.T) {
	inspector := NewInspector(time.Second)
	inspector.run = func(_ context.Context, executable string, args ...string) ([]byte, []byte, error) {
		if executable == "yt-dlp" {
			return []byte(`{"direct":true,"url":"https://media.example/track.mp3","formats":[{"format_id":"mp3","ext":"mp3","vcodec":"none"}]}`), nil, nil
		}
		if executable != "ffprobe" || args[len(args)-1] != "https://media.example/track.mp3" {
			t.Fatalf("unexpected probe command: %s %v", executable, args)
		}
		return []byte(`{"streams":[{"codec_type":"video","codec_name":"mjpeg","width":300,"height":300,"disposition":{"attached_pic":1}},{"codec_type":"audio","codec_name":"mp3"}]}`), nil, nil
	}
	metadata, err := inspector.Inspect(context.Background(), "https://media.example/redirect")
	if err != nil {
		t.Fatal(err)
	}
	format := metadata.Formats[0]
	if format.Kind() != FormatAudioOnly || format.ID != "mp3" || format.Height != 0 {
		t.Fatalf("unexpected probed format: %#v", format)
	}
}

func TestInspectorRejectsInvalidURLBeforeRunning(t *testing.T) {
	called := false
	inspector := NewInspector(time.Second)
	inspector.run = func(context.Context, string, ...string) ([]byte, []byte, error) {
		called = true
		return nil, nil, nil
	}
	if _, err := inspector.Inspect(context.Background(), "file:///tmp/media"); err == nil {
		t.Fatal("Inspect accepted a non-HTTP URL")
	}
	if called {
		t.Fatal("runner called for invalid URL")
	}
}

func TestInspectorRejectsOversizedMetadata(t *testing.T) {
	inspector := NewInspector(time.Second)
	inspector.run = func(context.Context, string, ...string) ([]byte, []byte, error) {
		return make([]byte, maxMetadataOutputBytes+1), nil, nil
	}
	_, err := inspector.Inspect(context.Background(), "https://media.example/item")
	if err == nil || !strings.Contains(err.Error(), "metadata output exceeds") {
		t.Fatalf("Inspect error = %v, want oversized metadata error", err)
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func floatPointer(value float64) *float64 {
	return &value
}
