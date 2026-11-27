package downloader

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inspected, err := NewInspector(15*time.Second).Inspect(ctx, target)
	if err != nil {
		t.Fatalf("inspect local HTTP fixture: %v", err)
	}
	if inspected.Title == "" {
		t.Fatal("yt-dlp returned no title for the local fixture")
	}

	metadata := Metadata{
		ID:          inspected.ID,
		Title:       "mediafetch-local-integration",
		OriginalURL: target,
		Formats: []Format{{
			ID: "mp4", Extension: "mp4", Height: 90,
			VideoCodec: "avc1", AudioCodec: "aac",
		}},
	}
	for _, test := range []struct {
		name        string
		destination string
		preferences Preferences
		wantFormat  string
	}{
		{
			name:        "video output path",
			destination: filepath.Join(root, "video-output"),
			preferences: Preferences{
				Type: DownloadVideoWithAudio, Quality: Quality{Height: 90},
				VideoContainer: ContainerMP4, Destination: filepath.Join(root, "video-output"),
			},
			wantFormat: "mov,mp4,m4a,3gp,3g2,mj2",
		},
		{
			name:        "audio extraction",
			destination: filepath.Join(root, "audio-output"),
			preferences: Preferences{
				Type: DownloadAudioOnly, AudioFormat: AudioMP3,
				Destination: filepath.Join(root, "audio-output"),
			},
			wantFormat: "mp3",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan, err := BuildPlan(metadata, test.preferences)
			if err != nil {
				t.Fatal(err)
			}
			result, err := NewYTDLPExecutor().Execute(ctx, plan, nil)
			if err != nil {
				t.Fatalf("execute local plan: %v", err)
			}
			if result.OutputPath == "" || !result.SizeKnown || result.SizeBytes <= 0 {
				t.Fatalf("download result lacks final file information: %#v", result)
			}
			if !strings.HasPrefix(result.OutputPath, test.destination+string(filepath.Separator)) {
				t.Fatalf("output path escaped destination: %q", result.OutputPath)
			}
			probe := exec.Command(ffprobe,
				"-v", "error", "-show_entries", "format=format_name",
				"-of", "default=noprint_wrappers=1:nokey=1", result.OutputPath,
			)
			output, err := probe.CombinedOutput()
			if err != nil {
				t.Fatalf("ffprobe final output: %v: %s", err, output)
			}
			if !strings.Contains(string(output), test.wantFormat) {
				t.Fatalf("ffprobe format = %q, want %q", output, test.wantFormat)
			}
		})
	}
}
