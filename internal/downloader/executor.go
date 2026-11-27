package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	downloadProgressPrefix = "MEDIAFETCH_PROGRESS|"
	postprocessPrefix      = "MEDIAFETCH_POSTPROCESS|"
	outputPathPrefix       = "MEDIAFETCH_OUTPUT|"
	maxDiagnosticBytes     = 32 * 1024
	maxOutputLineBytes     = 64 * 1024
	cleanupGracePeriod     = 5 * time.Second
)

// ExecutionError describes a failed, cancelled, or invalid download execution.
// Diagnostics contains only the bounded tail of yt-dlp's output.
type ExecutionError struct {
	Phase       DownloadPhase
	ExitCode    int
	Diagnostics string
	Err         error
}

func (e *ExecutionError) Error() string {
	if e.Diagnostics == "" {
		return fmt.Sprintf("download %s: %v", e.Phase, e.Err)
	}
	return fmt.Sprintf("download %s: %v: %s", e.Phase, e.Err, e.Diagnostics)
}

func (e *ExecutionError) Unwrap() error { return e.Err }

// YTDLPExecutor executes BuildPlan plans with yt-dlp. Progress templates are
// parsed as best-effort data: unavailable totals and unrecognized format IDs
// remain unknown, and output paths are reported only after yt-dlp's after_move
// hook (so postprocessing has completed). yt-dlp documents these template
// namespaces and `--newline`, but does not define a stable machine-event
// schema or promise every field for every extractor or stage. Accordingly,
// phase/stream labels and numeric values are best-effort; unavailable totals
// stay unknown and a missing after_move path is an execution failure.
type YTDLPExecutor struct {
	lookupExecutable func(string) (string, error)
	gracePeriod      time.Duration
}

// NewYTDLPExecutor creates an executor for the yt-dlp binary found on PATH.
func NewYTDLPExecutor() Executor {
	return &YTDLPExecutor{lookupExecutable: exec.LookPath}
}

func (e *YTDLPExecutor) Execute(ctx context.Context, plan ExecutionPlan, report ProgressReporter) (DownloadResult, error) {
	started := time.Now()
	emit := func(phase DownloadPhase, message string) {
		if report != nil {
			report(ProgressEvent{Phase: phase, Stream: StreamUnknown, Message: message})
		}
	}
	emit(PhasePreparing, "Preparing download")

	args := append([]string(nil), plan.Args...)
	plan.Args = args
	plan.SelectedFormats = append([]Format(nil), plan.SelectedFormats...)
	if err := validateExecutionPlan(plan, args); err != nil {
		emit(PhaseFailed, err.Error())
		return DownloadResult{}, &ExecutionError{Phase: PhaseFailed, Err: err}
	}
	if ctx == nil {
		err := errors.New("execution context cannot be nil")
		emit(PhaseFailed, err.Error())
		return DownloadResult{}, &ExecutionError{Phase: PhaseFailed, Err: err}
	}
	if err := ctx.Err(); err != nil {
		emit(PhaseCancelled, err.Error())
		return DownloadResult{}, &ExecutionError{Phase: PhaseCancelled, Err: err}
	}
	executable := e.lookupExecutable
	if executable == nil {
		executable = exec.LookPath
	}
	binary, err := executable(plan.Executable)
	if err != nil {
		emit(PhaseFailed, err.Error())
		return DownloadResult{}, &ExecutionError{Phase: PhaseFailed, Err: fmt.Errorf("find yt-dlp: %w", err)}
	}
	if plan.RequiresRemux || plan.RequiresExtraction || plan.RequiresTranscoding {
		if _, err := executable("ffmpeg"); err != nil {
			emit(PhaseFailed, err.Error())
			return DownloadResult{}, &ExecutionError{Phase: PhaseFailed, Err: errors.New("FFmpeg is required for the selected muxing or audio conversion; install FFmpeg and try again")}
		}
	}
	if err := os.MkdirAll(plan.Destination, 0o755); err != nil {
		emit(PhaseFailed, err.Error())
		return DownloadResult{}, &ExecutionError{Phase: PhaseFailed, Err: fmt.Errorf("create destination: %w", err)}
	}
	executionArgs := append([]string(nil), args...)
	separator := len(executionArgs) - 2
	progressArgs := []string{
		"--progress",
		"--newline",
		"--progress-template", "download:" + downloadProgressPrefix + "%(progress.status)s|%(info.format_id)s|%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress.speed)s|%(progress.eta)s",
		"--progress-template", "postprocess:" + postprocessPrefix + "%(progress.status)s|%(info.id)s",
		"--print", "after_move:" + outputPathPrefix + "%(filepath)j",
	}
	executionArgs = append(executionArgs[:separator], append(progressArgs, executionArgs[separator:]...)...)

	cmd := exec.Command(binary, executionArgs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdoutDiagnostic, stderrDiagnostic boundedBuffer
	var outputPath string
	var outputMu sync.Mutex
	stdoutReader, stdoutWriter, err := os.Pipe()
	if err != nil {
		emit(PhaseFailed, err.Error())
		return DownloadResult{}, &ExecutionError{Phase: PhaseFailed, Err: fmt.Errorf("create yt-dlp stdout pipe: %w", err)}
	}
	stderrReader, stderrWriter, err := os.Pipe()
	if err != nil {
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		emit(PhaseFailed, err.Error())
		return DownloadResult{}, &ExecutionError{Phase: PhaseFailed, Err: fmt.Errorf("create yt-dlp stderr pipe: %w", err)}
	}
	stdoutHandler := &processOutput{diagnostics: &stdoutDiagnostic}
	stdoutHandler.handleLine = func(line string) {
		if strings.HasPrefix(line, outputPathPrefix) {
			var path string
			if json.Unmarshal([]byte(strings.TrimPrefix(line, outputPathPrefix)), &path) == nil {
				outputMu.Lock()
				outputPath = path
				outputMu.Unlock()
			}
			return
		}
		if strings.HasPrefix(line, downloadProgressPrefix) {
			if event, ok := parseDownloadProgress(strings.TrimPrefix(line, downloadProgressPrefix), plan); ok && report != nil {
				report(event)
			}
			return
		}
		if strings.HasPrefix(line, postprocessPrefix) && report != nil {
			report(ProgressEvent{Phase: PhasePostprocessing, Stream: inferPostprocessStream(plan), Message: "Postprocessing"})
		}
	}
	cmd.Stdout = stdoutWriter
	cmd.Stderr = stderrWriter
	if err := cmd.Start(); err != nil {
		_ = stdoutReader.Close()
		_ = stdoutWriter.Close()
		_ = stderrReader.Close()
		_ = stderrWriter.Close()
		emit(PhaseFailed, err.Error())
		return DownloadResult{}, &ExecutionError{Phase: PhaseFailed, Err: fmt.Errorf("start yt-dlp: %w", err)}
	}
	_ = stdoutWriter.Close()
	_ = stderrWriter.Close()

	readerDone := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(stdoutHandler, stdoutReader)
		stdoutHandler.flush()
		_ = stdoutReader.Close()
		readerDone <- struct{}{}
	}()
	stderrHandler := &processOutput{diagnostics: &stderrDiagnostic}
	go func() {
		_, _ = io.Copy(stderrHandler, stderrReader)
		stderrHandler.flush()
		_ = stderrReader.Close()
		readerDone <- struct{}{}
	}()
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	contextDone := ctx.Done()
	var cleanupTimer *time.Timer
	var cleanupTimeout <-chan time.Time
	var waitErr error
	processFinished := false
	readers := 0
	cancelledByContext := false
	for !processFinished || readers < 2 {
		select {
		case waitErr = <-waitDone:
			processFinished = true
			waitDone = nil
			if cleanupTimer == nil && readers < 2 {
				cleanupTimer = time.NewTimer(cleanupGracePeriod)
				cleanupTimeout = cleanupTimer.C
			}
		case <-readerDone:
			readers++
			if readers == 2 && cleanupTimer != nil && !cancelledByContext {
				if cleanupTimer.Stop() {
					cleanupTimeout = nil
				}
			}
		case <-contextDone:
			cancelledByContext = true
			contextDone = nil
			emit(PhaseCancelling, "Stopping download")
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			grace := e.gracePeriod
			if grace <= 0 {
				grace = cleanupGracePeriod
			}
			if cleanupTimer != nil {
				cleanupTimer.Stop()
			}
			cleanupTimer = time.NewTimer(grace)
			cleanupTimeout = cleanupTimer.C
		case <-cleanupTimeout:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			cleanupTimeout = nil
		}
	}
	if cleanupTimer != nil {
		cleanupTimer.Stop()
	}
	if err := ctx.Err(); err != nil {
		emit(PhaseCancelled, err.Error())
		return DownloadResult{}, executionFailure(PhaseCancelled, err, stdoutDiagnostic.String(), stderrDiagnostic.String())
	}
	if waitErr != nil {
		emit(PhaseFailed, waitErr.Error())
		return DownloadResult{}, executionFailure(PhaseFailed, waitErr, stdoutDiagnostic.String(), stderrDiagnostic.String())
	}
	outputMu.Lock()
	finalOutputPath := outputPath
	outputMu.Unlock()
	finalOutputPath, err = normalizeOutputPath(plan.Destination, finalOutputPath)
	if err != nil {
		emit(PhaseFailed, err.Error())
		return DownloadResult{}, executionFailure(PhaseFailed, err, stdoutDiagnostic.String(), stderrDiagnostic.String())
	}
	result := DownloadResult{
		OutputPath: finalOutputPath,
		StartedAt:  started,
		FinishedAt: time.Now(),
	}
	if info, statErr := os.Stat(finalOutputPath); statErr == nil && info.Mode().IsRegular() {
		result.SizeBytes = info.Size()
		result.SizeKnown = true
	}
	emit(PhaseCompleted, "Download complete")
	return result, nil
}

func validateExecutionPlan(plan ExecutionPlan, args []string) error {
	if plan.Executable != "yt-dlp" {
		return errors.New("plan executable must be yt-dlp")
	}
	if hasControlCharacters(plan.Executable) {
		return errors.New("plan executable contains control characters")
	}
	if plan.Destination == "" || !filepath.IsAbs(plan.Destination) ||
		filepath.Clean(plan.Destination) != plan.Destination || hasControlCharacters(plan.Destination) {
		return errors.New("plan destination must be a clean absolute path")
	}
	if hasControlCharacters(plan.MediaURL) {
		return errors.New("plan URL contains control characters")
	}
	validatedURL, err := ValidateURL(plan.MediaURL)
	if err != nil || validatedURL != plan.MediaURL {
		return errors.New("plan URL must be a trimmed HTTP or HTTPS media URL")
	}
	if len(args) < 8 || args[len(args)-2] != "--" || args[len(args)-1] != plan.MediaURL {
		return errors.New("plan arguments must end with -- and the validated media URL")
	}
	for _, arg := range args {
		if hasControlCharacters(arg) {
			return errors.New("plan argument contains control characters")
		}
	}
	if args[0] != "--ignore-config" || args[1] != "--no-playlist" || args[2] != "--no-overwrites" ||
		args[3] != "--paths="+plan.Destination || args[4] != "--output" ||
		args[5] != "%(title)s [%(id)s].%(ext)s" {
		return errors.New("plan arguments do not match the supported yt-dlp command contract")
	}

	seen := map[string]bool{}
	for i := 6; i < len(args)-2; {
		arg := args[i]
		switch arg {
		case "--format", "--remux-video", "--audio-format", "--limit-rate":
			if seen[arg] || i+1 >= len(args)-2 {
				return fmt.Errorf("invalid or duplicate plan option %q", arg)
			}
			seen[arg] = true
			value := args[i+1]
			switch arg {
			case "--format":
				if !safeFormatSelector(value) {
					return errors.New("plan format selector is invalid")
				}
			case "--remux-video":
				if value != string(ContainerMP4) && value != string(ContainerMKV) && value != string(ContainerWebM) {
					return errors.New("plan remux container is unsupported")
				}
			case "--audio-format":
				if !validAudioFormat(AudioFormat(value)) || AudioFormat(value) == AudioBest {
					return errors.New("plan audio format is unsupported")
				}
			case "--limit-rate":
				if err := ValidateRateLimit(value); err != nil {
					return fmt.Errorf("plan speed limit is invalid: %w", err)
				}
			}
			i += 2
		case "--extract-audio", "--write-subs", "--write-auto-subs", "--write-thumbnail", "--embed-metadata":
			if seen[arg] {
				return fmt.Errorf("duplicate plan option %q", arg)
			}
			seen[arg] = true
			i++
		default:
			if strings.HasPrefix(arg, "--sub-langs=") {
				if seen["--sub-langs"] || !safeLanguageCode(strings.TrimPrefix(arg, "--sub-langs=")) {
					return errors.New("plan subtitle language is invalid")
				}
				seen["--sub-langs"] = true
				i++
				continue
			}
			return fmt.Errorf("unsupported plan argument %q", arg)
		}
	}
	if !seen["--format"] {
		return errors.New("plan does not select a media format")
	}
	for _, format := range plan.SelectedFormats {
		if !safeFormatID(format.ID) {
			return errors.New("plan contains an invalid selected format ID")
		}
	}
	return nil
}

func safeFormatSelector(value string) bool {
	if value == "" {
		return false
	}
	for _, part := range strings.Split(value, "+") {
		if !safeFormatID(part) {
			return false
		}
	}
	return true
}

func parseDownloadProgress(raw string, plan ExecutionPlan) (ProgressEvent, bool) {
	fields := strings.Split(raw, "|")
	if len(fields) != 7 {
		return ProgressEvent{}, false
	}
	event := ProgressEvent{
		Phase:    PhaseDownloading,
		Stream:   inferStream(plan, fields[1]),
		FormatID: fields[1],
		Message:  "Downloading",
	}
	if fields[0] == "finished" {
		event.Message = "Download stream complete"
	}
	if value, ok := parseNonNegativeInt(fields[2]); ok {
		event.DownloadedBytes = value
	}
	if total, ok := parseNonNegativeInt(fields[3]); ok {
		event.TotalBytes = &total
	} else if total, ok := parseNonNegativeInt(fields[4]); ok {
		event.TotalBytes = &total
		event.TotalIsEstimate = true
	}
	if event.TotalBytes != nil && *event.TotalBytes > 0 {
		percent := 100 * float64(event.DownloadedBytes) / float64(*event.TotalBytes)
		if !math.IsNaN(percent) && !math.IsInf(percent, 0) {
			event.Percent = &percent
		}
	}
	if speed, ok := parseNonNegativeFloat(fields[5]); ok {
		event.SpeedBytesPerSecond = &speed
	}
	if seconds, ok := parseNonNegativeInt(fields[6]); ok && seconds <= math.MaxInt64/int64(time.Second) {
		eta := time.Duration(seconds) * time.Second
		event.ETA = &eta
	}
	return event, true
}

func inferStream(plan ExecutionPlan, formatID string) StreamKind {
	if strings.Contains(formatID, "+") {
		return StreamCombined
	}
	if formatID != "" {
		for _, format := range plan.SelectedFormats {
			if format.ID == formatID {
				switch format.Kind() {
				case FormatVideoOnly:
					return StreamVideo
				case FormatAudioOnly:
					return StreamAudio
				case FormatCombined:
					return StreamCombined
				}
			}
		}
	}
	if len(plan.SelectedFormats) == 1 {
		switch plan.SelectedFormats[0].Kind() {
		case FormatVideoOnly:
			return StreamVideo
		case FormatAudioOnly:
			return StreamAudio
		case FormatCombined:
			return StreamCombined
		}
	}
	return StreamUnknown
}

func inferPostprocessStream(plan ExecutionPlan) StreamKind {
	if plan.RequiresExtraction {
		return StreamAudio
	}
	if plan.ExpectedOutputFormat == string(ContainerMP4) ||
		plan.ExpectedOutputFormat == string(ContainerMKV) ||
		plan.ExpectedOutputFormat == string(ContainerWebM) {
		return StreamCombined
	}
	return inferStream(plan, "")
}

func parseNonNegativeInt(value string) (int64, bool) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	return parsed, err == nil && parsed >= 0
}

func parseNonNegativeFloat(value string) (float64, bool) {
	parsed, err := strconv.ParseFloat(value, 64)
	return parsed, err == nil && parsed >= 0 && !math.IsNaN(parsed) && !math.IsInf(parsed, 0)
}

func normalizeOutputPath(destination, printedPath string) (string, error) {
	if printedPath == "" || hasControlCharacters(printedPath) {
		return "", errors.New("yt-dlp did not report a valid final output path")
	}
	path := printedPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(destination, path)
	}
	path = filepath.Clean(path)
	relative, err := filepath.Rel(destination, path)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("yt-dlp reported an output path outside the destination")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("final output file is unavailable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("yt-dlp final output is not a regular file")
	}
	return path, nil
}

func executionFailure(phase DownloadPhase, err error, stdout, stderr string) *ExecutionError {
	exitCode := -1
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		exitCode = exitError.ExitCode()
	}
	diagnostics := strings.TrimSpace(strings.Join([]string{stdout, stderr}, "\n"))
	return &ExecutionError{Phase: phase, ExitCode: exitCode, Diagnostics: diagnostics, Err: err}
}

type boundedBuffer struct {
	data []byte
}

func (b *boundedBuffer) Write(value []byte) (int, error) {
	b.data = append(b.data, value...)
	if len(b.data) > maxDiagnosticBytes {
		b.data = append([]byte(nil), b.data[len(b.data)-maxDiagnosticBytes:]...)
	}
	return len(value), nil
}

func (b *boundedBuffer) String() string { return string(b.data) }

type processOutput struct {
	diagnostics *boundedBuffer
	handleLine  func(string)
	line        []byte
	discard     bool
}

func (p *processOutput) Write(value []byte) (int, error) {
	_, _ = p.diagnostics.Write(value)
	remaining := value
	for len(remaining) > 0 {
		newline := bytes.IndexByte(remaining, '\n')
		part := remaining
		if newline >= 0 {
			part = remaining[:newline]
		}
		if !p.discard {
			if len(p.line)+len(part) <= maxOutputLineBytes {
				p.line = append(p.line, part...)
			} else {
				p.discard = true
				p.line = nil
			}
		}
		if newline < 0 {
			break
		}
		p.finishLine()
		remaining = remaining[newline+1:]
	}
	return len(value), nil
}

func (p *processOutput) finishLine() {
	if !p.discard && p.handleLine != nil {
		p.handleLine(strings.TrimSuffix(string(p.line), "\r"))
	}
	p.line = p.line[:0]
	p.discard = false
}

func (p *processOutput) flush() {
	if len(p.line) > 0 && !p.discard && p.handleLine != nil {
		p.handleLine(strings.TrimSuffix(string(p.line), "\r"))
	}
	p.line = nil
}
