package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalHTTPDownloadAndAudioPostprocessing(t *testing.T) {
	if os.Getenv("MEDIAFETCH_LOCAL_INTEGRATION") != "1" {
		t.Skip("set MEDIAFETCH_LOCAL_INTEGRATION=1 to run the local yt-dlp/FFmpeg integration test")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal("ffmpeg is required for the local integration test")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal("ffprobe is required for the local integration test")
	}
	if _, err := exec.LookPath("yt-dlp"); err != nil {
		t.Fatal("yt-dlp is required for the local integration test")
	}

	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	fixture := filepath.Join(root, "fixture.mp4")
	generate := exec.Command(ffmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=160x90:rate=10",
		"-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=44100",
		"-t", "2", "-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest", "-movflags", "+faststart", fixture,
	)
	if output, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate local fixture: %v: %s", err, output)
	}

	server := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer server.Close()
	target := server.URL + "/fixture.mp4"
	for _, test := range []struct {
		name        string
		flags       []string
		wantExt     string
		wantStreams string
	}{
		{
			name:        "video",
			wantExt:     ".mp4",
			wantStreams: "video\naudio",
		},
		{
			name:        "audio",
			flags:       []string{"--audio", "--format", "mp3"},
			wantExt:     ".mp3",
			wantStreams: "audio",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			destination := filepath.Join(root, test.name+"-output")
			args := append([]string{"download", target, "--output", destination}, test.flags...)
			var stdout, stderr bytes.Buffer
			if err := Execute(args, &stdout, &stderr); err != nil {
				t.Fatalf("download: %v\nstdout: %s\nstderr: %s", err, &stdout, &stderr)
			}
			outputPath := filepath.Join(destination, "fixture [fixture]"+test.wantExt)
			if !strings.Contains(stdout.String(), outputPath) {
				t.Fatalf("download did not report output path %q: %s", outputPath, &stdout)
			}
			probe := exec.Command(ffprobe,
				"-v", "error", "-show_entries", "stream=codec_type",
				"-of", "default=noprint_wrappers=1:nokey=1", outputPath,
			)
			output, err := probe.CombinedOutput()
			if err != nil {
				t.Fatalf("ffprobe final output: %v: %s", err, output)
			}
			if got := strings.TrimSpace(string(output)); got != test.wantStreams {
				t.Fatalf("ffprobe streams = %q, want %q", got, test.wantStreams)
			}
		})
	}
}
