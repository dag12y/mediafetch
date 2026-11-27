package downloader

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestYTDLPExecutorReportsProgressAndFinalOutput(t *testing.T) {
	destination := t.TempDir()
	output := filepath.Join(destination, "processed media.mp4")
	capture := filepath.Join(destination, "args.json")
	executor := newFakeYTDLPExecutor(t, `
import json, os, sys
with open(os.environ["CAPTURE_ARGS"], "w", encoding="utf-8") as file:
    json.dump(sys.argv[1:], file)
print("MEDIAFETCH_PROGRESS|downloading|video-720|50|100|NA|12.5|4", flush=True)
print("MEDIAFETCH_PROGRESS|downloading|audio-128|25|NA|200|3|2", flush=True)
print("MEDIAFETCH_POSTPROCESS|started|video-id", flush=True)
with open(os.environ["OUTPUT_PATH"], "wb") as file:
    file.write(b"final")
print("MEDIAFETCH_OUTPUT|" + json.dumps(os.environ["OUTPUT_PATH"]), flush=True)
`)
	t.Setenv("CAPTURE_ARGS", capture)
	t.Setenv("OUTPUT_PATH", output)

	plan := executableTestPlan(t, destination)
	plan.Preview = "this display-only value must never be executed"
	originalArgs := append([]string(nil), plan.Args...)
	var events []ProgressEvent
	var eventsMu sync.Mutex
	result, err := executor.Execute(context.Background(), plan, func(event ProgressEvent) {
		eventsMu.Lock()
		events = append(events, event)
		eventsMu.Unlock()
	})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if result.OutputPath != output || !result.SizeKnown || result.SizeBytes != 5 {
		t.Fatalf("result = %#v, want final path %q and 5 bytes", result, output)
	}
	if result.StartedAt.IsZero() || result.FinishedAt.Before(result.StartedAt) {
		t.Fatalf("invalid result timestamps: %#v", result)
	}
	if !equalStrings(plan.Args, originalArgs) {
		t.Fatalf("executor modified the caller's plan arguments: %#v", plan.Args)
	}

	var receivedArgs []string
	contents, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(contents, &receivedArgs); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"--progress", "--newline", "--progress-template", "--print",
		"download:MEDIAFETCH_PROGRESS|%(progress.status)s|%(info.format_id)s|%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress.speed)s|%(progress.eta)s",
		"postprocess:MEDIAFETCH_POSTPROCESS|%(progress.status)s|%(info.id)s",
		"after_move:MEDIAFETCH_OUTPUT|%(filepath)j",
	} {
		if !containsString(receivedArgs, expected) {
			t.Errorf("yt-dlp arguments missing %q: %#v", expected, receivedArgs)
		}
	}
	if !containsString(receivedArgs, plan.MediaURL) || containsString(receivedArgs, plan.Preview) {
		t.Errorf("executor did not use only executable arguments: %#v", receivedArgs)
	}
	separator := indexString(receivedArgs, "--")
	if separator < 0 || receivedArgs[len(receivedArgs)-1] != plan.MediaURL {
		t.Errorf("control terminator/URL were not preserved: %#v", receivedArgs)
	} else {
		for _, option := range []string{"--progress", "--newline", "--progress-template", "--print"} {
			if indexString(receivedArgs[:separator], option) < 0 {
				t.Errorf("progress option %q was placed after --", option)
			}
		}
	}

	eventsMu.Lock()
	defer eventsMu.Unlock()
	var video, audio *ProgressEvent
	var postprocessing, completed bool
	postprocessStream := StreamUnknown
	for i := range events {
		switch events[i].Phase {
		case PhaseDownloading:
			if events[i].Stream == StreamVideo {
				video = &events[i]
			}
			if events[i].Stream == StreamAudio {
				audio = &events[i]
			}
		case PhasePostprocessing:
			postprocessing = true
			postprocessStream = events[i].Stream
		case PhaseCompleted:
			completed = true
		}
	}
	if video == nil || video.TotalBytes == nil || *video.TotalBytes != 100 ||
		video.Percent == nil || *video.Percent != 50 || video.SpeedBytesPerSecond == nil ||
		*video.SpeedBytesPerSecond != 12.5 || video.ETA == nil || *video.ETA != 4*time.Second {
		t.Errorf("video progress not parsed: %#v", video)
	}
	if audio == nil || audio.TotalBytes == nil || *audio.TotalBytes != 200 ||
		!audio.TotalIsEstimate || audio.Percent == nil || *audio.Percent != 12.5 {
		t.Errorf("audio progress/estimated total not parsed: %#v", audio)
	}
	if !postprocessing || !completed {
		t.Errorf("lifecycle events missing: %#v", events)
	}
	if postprocessStream != StreamCombined {
		t.Errorf("postprocessing stream = %q, want combined", postprocessStream)
	}
}

func TestYTDLPExecutorRejectsMutatedPlans(t *testing.T) {
	destination := t.TempDir()
	plan := executableTestPlan(t, destination)
	tests := []struct {
		name   string
		change func(*ExecutionPlan)
	}{
		{name: "shell executable", change: func(p *ExecutionPlan) { p.Executable = "/bin/sh" }},
		{name: "unexpected option", change: func(p *ExecutionPlan) {
			p.Args = append(p.Args[:len(p.Args)-2], append([]string{"--exec", "touch nope"}, p.Args[len(p.Args)-2:]...)...)
		}},
		{name: "control in argument", change: func(p *ExecutionPlan) { p.Args[1] += "\n" }},
		{name: "mismatched URL", change: func(p *ExecutionPlan) { p.MediaURL = "https://other.example/media" }},
		{name: "unsafe URL scheme", change: func(p *ExecutionPlan) { p.MediaURL = "file:///etc/passwd"; p.Args[len(p.Args)-1] = p.MediaURL }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called := false
			executor := &YTDLPExecutor{lookupExecutable: func(string) (string, error) {
				called = true
				return "", errors.New("must not start")
			}}
			mutated := plan
			mutated.Args = append([]string(nil), plan.Args...)
			test.change(&mutated)
			_, err := executor.Execute(context.Background(), mutated, nil)
			var executionErr *ExecutionError
			if !errors.As(err, &executionErr) || executionErr.Phase != PhaseFailed {
				t.Fatalf("error = %v, want typed validation failure", err)
			}
			if called {
				t.Fatal("invalid plan started an executable")
			}
		})
	}
}

func TestYTDLPExecutorRequiresFFmpegForPostprocessing(t *testing.T) {
	metadata := Metadata{
		OriginalURL: "https://media.example/audio",
		Formats: []Format{{
			ID: "audio", Extension: "m4a", VideoCodec: "none", AudioCodec: "aac",
		}},
	}
	preferences := Preferences{
		Type: DownloadAudioOnly, AudioFormat: AudioMP3, Destination: t.TempDir(),
	}
	plan, err := BuildPlan(metadata, preferences)
	if err != nil {
		t.Fatal(err)
	}
	executor := &YTDLPExecutor{lookupExecutable: func(name string) (string, error) {
		if name == "yt-dlp" {
			return "/unused/yt-dlp", nil
		}
		return "", errors.New("not found")
	}}
	_, err = executor.Execute(context.Background(), plan, nil)
	var executionErr *ExecutionError
	if !errors.As(err, &executionErr) || !strings.Contains(err.Error(), "FFmpeg is required") {
		t.Fatalf("Execute error = %v, want actionable FFmpeg requirement", err)
	}
}

func TestYTDLPExecutorBoundsFailureDiagnostics(t *testing.T) {
	executor := newFakeYTDLPExecutor(t, `
import sys
sys.stderr.write("x" * 100000)
sys.exit(7)
`)
	plan := executableTestPlan(t, t.TempDir())
	_, err := executor.Execute(context.Background(), plan, nil)
	var executionErr *ExecutionError
	if !errors.As(err, &executionErr) {
		t.Fatalf("error = %v, want *ExecutionError", err)
	}
	if executionErr.Phase != PhaseFailed || executionErr.ExitCode != 7 {
		t.Errorf("failure = %#v, want failed phase and exit code 7", executionErr)
	}
	if len(executionErr.Diagnostics) > 2*maxDiagnosticBytes+1 {
		t.Errorf("diagnostics exceeded bounded output: %d bytes", len(executionErr.Diagnostics))
	}
}

func TestYTDLPExecutorCancellationKillsProcessGroup(t *testing.T) {
	destination := t.TempDir()
	childPIDFile := filepath.Join(destination, "child.pid")
	executor := newFakeYTDLPExecutor(t, `
import os, signal, subprocess, sys, time
child = subprocess.Popen([sys.executable, "-c", "import signal,time; signal.signal(signal.SIGTERM, signal.SIG_IGN); time.sleep(60)"])
with open(os.environ["CHILD_PID"], "w", encoding="ascii") as file:
    file.write(str(child.pid))
os.replace(os.environ["CHILD_PID"], os.environ["CHILD_PID"] + ".ready")
signal.signal(signal.SIGTERM, signal.SIG_IGN)
time.sleep(60)
`)
	executor.gracePeriod = 100 * time.Millisecond
	t.Setenv("CHILD_PID", childPIDFile)
	plan := executableTestPlan(t, destination)
	ctx, cancel := context.WithCancel(context.Background())
	var events []ProgressEvent
	var eventsMu sync.Mutex
	done := make(chan error, 1)
	go func() {
		_, err := executor.Execute(ctx, plan, func(event ProgressEvent) {
			eventsMu.Lock()
			events = append(events, event)
			eventsMu.Unlock()
		})
		done <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(childPIDFile + ".ready"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("fake process did not start its child")
		}
		time.Sleep(10 * time.Millisecond)
	}
	pidContents, err := os.ReadFile(childPIDFile + ".ready")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidContents)))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		var executionErr *ExecutionError
		if !errors.As(err, &executionErr) || executionErr.Phase != PhaseCancelled {
			t.Fatalf("Execute error = %v, want typed cancellation", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation did not finish within bounded cleanup time")
	}
	if !waitForProcessExit(childPID, 2*time.Second) {
		t.Errorf("child process %d remains running after cancellation", childPID)
	}
	eventsMu.Lock()
	defer eventsMu.Unlock()
	if !containsPhase(events, PhaseCancelling) || !containsPhase(events, PhaseCancelled) {
		t.Errorf("cancellation lifecycle events missing: %#v", events)
	}
}

func TestProgressParsingPreservesUnknownAndCombinedData(t *testing.T) {
	plan := ExecutionPlan{SelectedFormats: []Format{{
		ID: "combined", VideoCodec: "avc1", AudioCodec: "aac",
	}}}
	event, ok := parseDownloadProgress("downloading|combined|NaN|NA|NA|Inf|NA", plan)
	if !ok {
		t.Fatal("valid progress record was rejected")
	}
	if event.Stream != StreamCombined || event.TotalBytes != nil || event.Percent != nil ||
		event.SpeedBytesPerSecond != nil || event.ETA != nil {
		t.Errorf("unknown/combined progress = %#v", event)
	}
}

func newFakeYTDLPExecutor(t *testing.T, body string) *YTDLPExecutor {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is required for deterministic fake-process tests")
	}
	scriptPath := filepath.Join(t.TempDir(), "fake-yt-dlp")
	script := "#!" + python + "\n" + body
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return &YTDLPExecutor{lookupExecutable: func(name string) (string, error) {
		switch name {
		case "yt-dlp":
			return scriptPath, nil
		case "ffmpeg":
			return "/fake/ffmpeg", nil
		default:
			return "", errors.New("unexpected executable")
		}
	}}
}

func executableTestPlan(t *testing.T, destination string) ExecutionPlan {
	t.Helper()
	metadata := Metadata{
		OriginalURL: "https://media.example/video",
		Formats: []Format{
			{ID: "video-720", Extension: "mp4", Height: 720, VideoCodec: "avc1", AudioCodec: "none"},
			{ID: "audio-128", Extension: "m4a", VideoCodec: "none", AudioCodec: "aac", AudioBitrate: 128},
		},
	}
	plan, err := BuildPlan(metadata, Preferences{
		Type: DownloadVideoWithAudio, Quality: Quality{Height: 720},
		VideoContainer: ContainerMP4, Destination: destination,
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func processIsRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	contents, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		process, findErr := os.FindProcess(pid)
		if findErr != nil || process.Signal(syscall.Signal(0)) != nil {
			return false
		}
		return true
	}
	fields := strings.Fields(string(contents))
	return len(fields) > 2 && fields[2] != "Z"
}

func waitForProcessExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if !processIsRunning(pid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func containsPhase(events []ProgressEvent, phase DownloadPhase) bool {
	for _, event := range events {
		if event.Phase == phase {
			return true
		}
	}
	return false
}

func containsString(values []string, value string) bool { return indexString(values, value) >= 0 }

func indexString(values []string, value string) int {
	for i, candidate := range values {
		if candidate == value {
			return i
		}
	}
	return -1
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
