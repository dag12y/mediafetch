package downloader

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestDetectReportsVersions(t *testing.T) {
	wantNames := []string{"yt-dlp", "FFmpeg", "ffprobe"}
	results := detect(
		func(name string) (string, error) {
			return "/tools/" + name, nil
		},
		func(_ context.Context, path string, args ...string) ([]byte, error) {
			switch path {
			case "/tools/yt-dlp":
				return []byte("2026.10.26\n"), nil
			case "/tools/ffmpeg":
				return []byte("ffmpeg version n9.0.2 Copyright\n"), nil
			case "/tools/ffprobe":
				return []byte("ffprobe version n9.0.2 Copyright\n"), nil
			default:
				t.Fatalf("unexpected executable path: %s (%v)", path, args)
				return nil, nil
			}
		},
	)

	if len(results) != len(wantNames) {
		t.Fatalf("got %d dependencies, want %d", len(results), len(wantNames))
	}
	for i, result := range results {
		if result.Name != wantNames[i] {
			t.Errorf("dependency %d name = %q", i, result.Name)
		}
		if result.Version != []string{"2026.10.26", "n9.0.2", "n9.0.2"}[i] {
			t.Errorf("%s version = %q", result.Name, result.Version)
		}
		if result.Message != "" {
			t.Errorf("%s unexpected message: %s", result.Name, result.Message)
		}
	}
}

func TestDetectReportsMissingExecutable(t *testing.T) {
	results := detect(
		func(name string) (string, error) {
			if name == "yt-dlp" {
				return "", errors.New("not found")
			}
			return "/tools/" + name, nil
		},
		func(context.Context, string, ...string) ([]byte, error) {
			return []byte("v1"), nil
		},
	)

	if results[0].Version != "" {
		t.Errorf("missing dependency version = %q, want empty", results[0].Version)
	}
	if results[0].Message == "" || !strings.Contains(results[0].Message, "install yt-dlp") {
		t.Errorf("missing dependency message is not actionable: %q", results[0].Message)
	}
	if results[1].Version == "" || results[2].Version == "" {
		t.Fatal("one missing tool incorrectly affected other dependency checks")
	}
}

func TestDetectReportsVersionCommandFailure(t *testing.T) {
	results := detect(
		func(name string) (string, error) {
			return "/tools/" + name, nil
		},
		func(context.Context, string, ...string) ([]byte, error) {
			return nil, errors.New("execution failed")
		},
	)

	for _, result := range results {
		if result.Version != "" {
			t.Errorf("%s unexpectedly has version %q", result.Name, result.Version)
		}
		if !strings.Contains(result.Message, "could not read version") {
			t.Errorf("%s failure is not explained: %q", result.Name, result.Message)
		}
	}
}

func TestDetectUsesExpectedVersionArguments(t *testing.T) {
	var calls [][]string
	detect(
		func(name string) (string, error) {
			return "/tools/" + name, nil
		},
		func(_ context.Context, path string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{path}, args...))
			return []byte("version\n"), nil
		},
	)

	want := [][]string{
		{"/tools/yt-dlp", "--version"},
		{"/tools/ffmpeg", "-version"},
		{"/tools/ffprobe", "-version"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("version calls = %#v, want %#v", calls, want)
	}
}
