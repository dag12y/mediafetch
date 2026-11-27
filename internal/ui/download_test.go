package ui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dag12y/mediafetch/internal/downloader"
)

type fakeExecutionStep struct {
	progress *downloader.ProgressEvent
	result   downloader.DownloadResult
	err      error
	finish   bool
}

type scriptedExecutor struct {
	started     chan downloader.ExecutionPlan
	steps       chan fakeExecutionStep
	cancelSeen  chan struct{}
	cleanupGate chan struct{}
}

func newScriptedExecutor() *scriptedExecutor {
	return &scriptedExecutor{
		started:    make(chan downloader.ExecutionPlan, 4),
		steps:      make(chan fakeExecutionStep, 8),
		cancelSeen: make(chan struct{}, 4),
	}
}

func (f *scriptedExecutor) Execute(ctx context.Context, plan downloader.ExecutionPlan, report downloader.ProgressReporter) (downloader.DownloadResult, error) {
	f.started <- plan
	for {
		select {
		case step := <-f.steps:
			if step.progress != nil {
				report(*step.progress)
			}
			if step.finish {
				return step.result, step.err
			}
		case <-ctx.Done():
			f.cancelSeen <- struct{}{}
			if f.cleanupGate != nil {
				<-f.cleanupGate
			}
			return downloader.DownloadResult{}, ctx.Err()
		}
	}
}

func TestDownloadStartsOnlyAfterConfirmationAndShowsProgress(t *testing.T) {
	executor := newScriptedExecutor()
	model := newDownloadModel(executor)
	if _, ok := tryReceivePlan(executor.started); ok {
		t.Fatal("executor ran before confirmation")
	}

	// Enter preferences and return to the review without confirming.
	model, _ = pressKey(t, model, tea.KeyDown)
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != preferencesScreen {
		t.Fatalf("screen after editing preferences = %v", model.screen)
	}
	if _, ok := tryReceivePlan(executor.started); ok {
		t.Fatal("executor ran while navigating preferences")
	}
	model.selected = preferenceReview
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != reviewScreen {
		t.Fatalf("screen after reopening review = %v", model.screen)
	}
	if _, ok := tryReceivePlan(executor.started); ok {
		t.Fatal("executor ran while reopening the review")
	}

	model, cmd := pressKey(t, model, tea.KeyEnter)
	if model.screen != downloadScreen || !model.downloadActive {
		t.Fatalf("confirm state = screen %v active %t", model.screen, model.downloadActive)
	}
	if _, ok := tryReceivePlan(executor.started); ok {
		t.Fatal("executor ran before Bubble Tea executed the confirmation command")
	}

	next := runTestCommand(t, cmd)
	startedPlan := receivePlan(t, executor.started)
	if !reflect.DeepEqual(startedPlan, *model.plan) {
		t.Fatal("executor did not receive the reviewed plan")
	}
	progress := downloader.ProgressEvent{
		Phase:               downloader.PhaseDownloading,
		Stream:              downloader.StreamVideo,
		FormatID:            "137",
		DownloadedBytes:     512,
		TotalBytes:          int64Pointer(1024),
		TotalIsEstimate:     true,
		Percent:             floatPointer(50),
		SpeedBytesPerSecond: floatPointer(256),
		ETA:                 durationPointer(2 * time.Second),
	}
	executor.steps <- fakeExecutionStep{progress: &progress}
	model, cmd = updateModel(t, model, receiveMessage(t, next))
	if !strings.Contains(model.View().Content, "50.0%") || !strings.Contains(model.View().Content, "Downloading") {
		t.Fatalf("download view omitted progress:\n%s", model.View().Content)
	}
	for _, want := range []string{"Stream: video", "Format: 137", "~1.0 KiB (estimated)", "Quality:", "Output format:", "Destination:", "Progress: [#####"} {
		if !strings.Contains(model.View().Content, want) {
			t.Errorf("download view missing %q:\n%s", want, model.View().Content)
		}
	}

	next = runTestCommand(t, cmd)
	postprocessing := downloader.ProgressEvent{Phase: downloader.PhasePostprocessing, Message: "Converting audio"}
	executor.steps <- fakeExecutionStep{progress: &postprocessing}
	model, cmd = updateModel(t, model, receiveMessage(t, next))
	if !strings.Contains(model.View().Content, "Postprocessing") || !strings.Contains(model.View().Content, "Converting audio") {
		t.Fatalf("postprocessing view missing state or message:\n%s", model.View().Content)
	}

	next = runTestCommand(t, cmd)
	result := downloader.DownloadResult{
		OutputPath: "/media/example.mp4",
		SizeBytes:  2048,
		SizeKnown:  true,
		StartedAt:  time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		FinishedAt: time.Date(2026, 1, 2, 3, 4, 8, 0, time.UTC),
	}
	executor.steps <- fakeExecutionStep{result: result, finish: true}
	model, _ = updateModel(t, model, receiveMessage(t, next))
	view := model.View().Content
	for _, want := range []string{"Download complete", "/media/example.mp4", "2.0 KiB", "Elapsed: 3s"} {
		if !strings.Contains(view, want) {
			t.Errorf("completion view missing %q:\n%s", want, view)
		}
	}
}

func TestStaleDownloadEventsAreIgnored(t *testing.T) {
	model := newDownloadModel(nil)
	model.screen = downloadScreen
	model.downloadActive = true
	model.downloadOperationID = 22
	model.downloadPhase = downloader.PhaseDownloading
	model, _ = updateModel(t, model, downloadEventMsg{
		operationID: 21,
		event: downloadEvent{progress: &downloader.ProgressEvent{
			Phase: downloader.PhasePostprocessing,
		}},
	})
	if model.downloadPhase != downloader.PhaseDownloading || model.screen != downloadScreen {
		t.Fatal("stale update changed the active operation")
	}
	model.downloadActive = false
	model, _ = updateModel(t, model, downloadEventMsg{
		operationID: 22,
		event: downloadEvent{progress: &downloader.ProgressEvent{
			Phase: downloader.PhasePostprocessing,
		}},
	})
	if model.downloadPhase != downloader.PhaseDownloading {
		t.Fatal("event arriving after completion changed download state")
	}
}

func TestDownloadEventQueuePreservesConcurrentTerminalResult(t *testing.T) {
	queue := newDownloadEventQueue()
	const reporters = 24
	start := make(chan struct{})
	var wait sync.WaitGroup
	wait.Add(reporters + 1)
	for i := 0; i < reporters; i++ {
		go func(i int) {
			defer wait.Done()
			<-start
			progress := downloader.ProgressEvent{Phase: downloader.PhaseDownloading, DownloadedBytes: int64(i)}
			queue.publish(downloadEvent{progress: &progress}, false)
		}(i)
	}
	go func() {
		defer wait.Done()
		<-start
		result := downloader.DownloadResult{OutputPath: "/final/output"}
		queue.publish(downloadEvent{result: &result}, true)
	}()
	close(start)
	wait.Wait()

	select {
	case event := <-queue.events:
		if event.result == nil || event.result.OutputPath != "/final/output" {
			t.Fatalf("terminal result was replaced by progress: %#v", event)
		}
	default:
		t.Fatal("terminal result was not queued")
	}
	late := downloader.ProgressEvent{Phase: downloader.PhasePostprocessing}
	queue.publish(downloadEvent{progress: &late}, false)
	if len(queue.events) != 0 {
		t.Fatal("late progress was queued after the terminal event")
	}
}

func TestProgressCannotUndoCancellationRequest(t *testing.T) {
	model := newDownloadModel(nil)
	model.screen = downloadScreen
	model.downloadActive = true
	model.downloadOperationID = 5
	model.downloadPhase = downloader.PhaseCancelling
	model.downloadProgress.Phase = downloader.PhaseCancelling
	model, _ = updateModel(t, model, downloadEventMsg{
		operationID: 5,
		event: downloadEvent{progress: &downloader.ProgressEvent{
			Phase: downloader.PhaseDownloading,
		}},
	})
	if model.downloadPhase != downloader.PhaseCancelling {
		t.Fatal("late progress update cleared the cancellation state")
	}
}

func TestCancellationWaitsForExecutorCleanup(t *testing.T) {
	executor := newScriptedExecutor()
	executor.cleanupGate = make(chan struct{})
	model := newDownloadModel(executor)
	model, cmd := pressKey(t, model, tea.KeyEnter)
	next := runTestCommand(t, cmd)
	receivePlan(t, executor.started)
	model, _ = pressKey(t, model, tea.KeyEscape)
	if model.screen != cancelConfirmationScreen {
		t.Fatal("Escape did not ask for cancellation confirmation")
	}
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != downloadScreen || model.downloadPhase != downloader.PhaseCancelling {
		t.Fatal("confirming cancellation did not enter the cancelling state")
	}
	receiveSignal(t, executor.cancelSeen)
	select {
	case msg := <-next:
		t.Fatalf("download completed before cleanup was released: %#v", msg)
	case <-time.After(30 * time.Millisecond):
	}
	if !strings.Contains(model.View().Content, "Waiting") {
		t.Fatalf("cancelling view does not explain cleanup wait:\n%s", model.View().Content)
	}
	close(executor.cleanupGate)
	model, _ = updateModel(t, model, receiveMessage(t, next))
	if model.screen != reviewScreen || !strings.Contains(model.reviewNotice, "cleanup is complete") {
		t.Fatalf("post-cleanup state = screen %v notice %q", model.screen, model.reviewNotice)
	}
}

func TestCtrlCCancelsAndQuitsOnlyAfterCleanup(t *testing.T) {
	executor := newScriptedExecutor()
	executor.cleanupGate = make(chan struct{})
	model := newDownloadModel(executor)
	model, cmd := pressKey(t, model, tea.KeyEnter)
	next := runTestCommand(t, cmd)
	receivePlan(t, executor.started)

	model, quitCmd := updateModel(t, model, tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if model.downloadPhase != downloader.PhaseCancelling || quitCmd != nil {
		t.Fatal("Ctrl+C abandoned cleanup or quit immediately")
	}
	receiveSignal(t, executor.cancelSeen)
	select {
	case msg := <-next:
		t.Fatalf("Ctrl+C quit before cleanup completed: %#v", msg)
	case <-time.After(30 * time.Millisecond):
	}
	close(executor.cleanupGate)
	model, quitCmd = updateModel(t, model, receiveMessage(t, next))
	if quitCmd == nil {
		t.Fatal("Ctrl+C did not quit after cleanup completed")
	}
}

func TestDownloadFailureCanRetrySamePlanAndSanitizesError(t *testing.T) {
	executor := newScriptedExecutor()
	model := newDownloadModel(executor)
	plan := *model.plan
	model, cmd := pressKey(t, model, tea.KeyEnter)
	next := runTestCommand(t, cmd)
	firstPlan := receivePlan(t, executor.started)
	if !reflect.DeepEqual(firstPlan, plan) {
		t.Fatal("first execution plan differs from review")
	}
	executor.steps <- fakeExecutionStep{
		err:    errors.New("process failed \x1b]0;owned\a\nretry"),
		finish: true,
	}
	model, _ = updateModel(t, model, receiveMessage(t, next))
	if model.screen != downloadErrorScreen || strings.Contains(model.View().Content, "\x1b]0;") || strings.Contains(model.View().Content, "owned") {
		t.Fatalf("failure was not safely rendered:\n%s", model.View().Content)
	}

	model, cmd = pressKey(t, model, tea.KeyEnter)
	if model.screen != downloadScreen {
		t.Fatalf("retry screen = %v", model.screen)
	}
	next = runTestCommand(t, cmd)
	secondPlan := receivePlan(t, executor.started)
	if !reflect.DeepEqual(secondPlan, firstPlan) {
		t.Fatal("retry did not reuse the original plan")
	}
	result := downloader.DownloadResult{OutputPath: "/safe/final.mkv", SizeKnown: true, SizeBytes: 4096}
	executor.steps <- fakeExecutionStep{result: result, finish: true}
	model, _ = updateModel(t, model, receiveMessage(t, next))
	if model.screen != downloadCompleteScreen || !strings.Contains(model.View().Content, "/safe/final.mkv") {
		t.Fatalf("retry completion state = screen %v:\n%s", model.screen, model.View().Content)
	}
}

func TestDownloadLayoutAndUntrustedOutputAreSanitized(t *testing.T) {
	model := newDownloadModel(nil)
	model.screen = downloadScreen
	model.downloadPhase = downloader.PhasePostprocessing
	model.downloadProgress.Phase = downloader.PhasePostprocessing
	model.downloadActive = true
	model.width = 22
	model.height = 7
	model.metadata.Title = "A very long \x1b[31mmedia title that wraps across a narrow terminal"
	model.downloadProgress.Message = "Working \x1b]0;owned\a now\nnext"
	view := model.View().Content
	if strings.Contains(view, "\x1b]0;") || strings.Contains(view, "owned") {
		t.Fatalf("terminal control data was rendered:\n%q", view)
	}
	if !strings.Contains(view, "A very long media") || !strings.Contains(view, "title that wraps") || !strings.Contains(view, "Postprocessing") {
		t.Fatalf("narrow view omitted title or postprocessing state:\n%s", view)
	}
	if !strings.Contains(view, "Progress: [") || !strings.Contains(view, "Indeterminate") {
		t.Fatalf("narrow view omitted the indeterminate progress indicator:\n%s", view)
	}

	model.screen = downloadCompleteScreen
	model.downloadActive = false
	model.downloadResult = &downloader.DownloadResult{OutputPath: "/media/\x1b[2Jowned.mp4"}
	view = model.View().Content
	if strings.Contains(view, "\x1b[2J") {
		t.Fatalf("unsafe output path was rendered:\n%q", view)
	}
}

func TestRenderedScreensSanitizeUntrustedMetadataPathsAndErrors(t *testing.T) {
	const unsafe = "\x1b]0;unsafe-sentinel\a visible"
	model := newDownloadModel(nil)
	model.version = unsafe
	model.dependencies = []downloader.Dependency{{Name: unsafe, Version: unsafe, Message: unsafe}}
	model.screen = urlInputScreen
	model, _ = updateModel(t, model, tea.PasteMsg{Content: unsafe})
	model.input.SetValue("")
	model.screen = destinationEditScreen
	model, _ = updateModel(t, model, tea.PasteMsg{Content: unsafe})
	model.urlError = unsafe
	model.fetchError = unsafe
	model.notice = unsafe
	model.destinationError = unsafe
	model.planError = unsafe
	model.reviewNotice = unsafe
	model.downloadError = unsafe
	model.preferences.SubtitleLanguage = unsafe
	model.preferences.WriteSubtitles = true
	model.metadata.Title = unsafe
	model.metadata.Uploader = unsafe
	model.metadata.Extractor = unsafe
	model.metadata.ID = unsafe
	model.plan.SelectedQuality = unsafe
	model.plan.ExpectedOutputFormat = unsafe
	model.plan.Destination = unsafe
	model.plan.Warnings = []string{unsafe}
	model.plan.Preview = unsafe
	model.downloadProgress = downloader.ProgressEvent{
		Phase:    downloader.PhaseDownloading,
		Stream:   downloader.StreamKind(unsafe),
		FormatID: unsafe,
		Message:  unsafe,
	}
	model.downloadResult = &downloader.DownloadResult{OutputPath: unsafe}

	screens := []struct {
		name      string
		screen    screen
		planError bool
	}{
		{name: "welcome", screen: welcomeScreen},
		{name: "settings", screen: settingsScreen},
		{name: "url input", screen: urlInputScreen},
		{name: "inspecting", screen: fetchingScreen},
		{name: "metadata", screen: resultsScreen},
		{name: "inspection error", screen: errorScreen},
		{name: "preferences", screen: preferencesScreen},
		{name: "destination editor", screen: destinationEditScreen},
		{name: "review", screen: reviewScreen},
		{name: "review plan", screen: reviewScreen, planError: true},
		{name: "download", screen: downloadScreen},
		{name: "cancel confirmation", screen: cancelConfirmationScreen},
		{name: "completion", screen: downloadCompleteScreen},
		{name: "download error", screen: downloadErrorScreen},
	}
	for _, test := range screens {
		t.Run(test.name, func(t *testing.T) {
			model.screen = test.screen
			model.planError = ""
			if test.planError {
				model.planError = unsafe
			}
			view := model.View().Content
			if strings.Contains(view, "unsafe-sentinel") || strings.Contains(view, "\x1b]0;") {
				t.Fatalf("untrusted text reached terminal view:\n%q", view)
			}
		})
	}
}

func TestCompletionActionsOpenFileAndDestinationOnlyOnSelection(t *testing.T) {
	model := newDownloadModel(nil)
	model.screen = downloadCompleteScreen
	model.downloadResult = &downloader.DownloadResult{OutputPath: "/media/Downloaded Clip.mp4"}
	var openedFile, openedFolder string
	model.SetDesktopActions(func(path string) error {
		openedFile = path
		return nil
	}, func(path string) error {
		openedFolder = path
		return nil
	}, nil, false)
	view := model.View().Content
	for _, action := range []string{"Open downloaded file", "Open destination folder"} {
		if !strings.Contains(view, action) {
			t.Errorf("completion view missing %q:\n%s", action, view)
		}
	}

	model.selected = 1
	model, cmd := pressKey(t, model, tea.KeyEnter)
	if openedFile != "" || cmd == nil {
		t.Fatal("opening file was not deferred to an explicit asynchronous action")
	}
	message := runTestCommand(t, cmd)
	model, _ = updateModel(t, model, receiveMessage(t, message))
	if openedFile != "/media/Downloaded Clip.mp4" || !strings.Contains(model.desktopMessage, "Opened") {
		t.Fatalf("file action path/message = %q/%q", openedFile, model.desktopMessage)
	}

	model.selected = 2
	model, cmd = pressKey(t, model, tea.KeyEnter)
	message = runTestCommand(t, cmd)
	model, _ = updateModel(t, model, receiveMessage(t, message))
	if openedFolder != "/media" || !strings.Contains(model.desktopMessage, "Opened") {
		t.Fatalf("folder action path/message = %q/%q", openedFolder, model.desktopMessage)
	}
}

func TestNotificationsRunOnlyWhenEnabled(t *testing.T) {
	model := newDownloadModel(nil)
	called := false
	model.SetDesktopActions(nil, nil, func(title, message string) error {
		called = title == "Download complete" && message == "Example media"
		return nil
	}, true)
	cmd := model.notificationAction("Download complete")
	if cmd == nil {
		t.Fatal("enabled notification did not create an action")
	}
	result := runTestCommand(t, cmd)
	model, _ = updateModel(t, model, receiveMessage(t, result))
	if !called || model.desktopMessage != "Desktop notification sent." {
		t.Fatalf("notification state = called %t message %q", called, model.desktopMessage)
	}

	model.notifications = false
	if cmd := model.notificationAction("Download complete"); cmd != nil {
		t.Fatal("disabled notifications created an action")
	}
}

func newDownloadModel(executor downloader.Executor) Model {
	model := NewModelWithExecutor("test", nil, executor)
	metadata, err := downloader.ParseMetadata([]byte(`{
		"id":"test-id",
		"title":"Example media",
		"original_url":"https://media.example/watch",
		"formats":[{"format_id":"combined","ext":"mp4","height":720,"vcodec":"avc1","acodec":"aac"}]
	}`))
	if err != nil {
		panic(err)
	}
	preferences, err := downloader.DefaultPreferences(metadata)
	if err != nil {
		panic(err)
	}
	plan, err := downloader.BuildPlan(metadata, preferences)
	if err != nil {
		panic(err)
	}
	model.metadata = &metadata
	model.preferences = preferences
	model.preferencesReady = true
	model.plan = &plan
	model.screen = reviewScreen
	return model
}

func runTestCommand(t *testing.T, cmd tea.Cmd) chan tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected command, got nil")
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- cmd() }()
	return result
}

func receiveMessage(t *testing.T, channel <-chan tea.Msg) tea.Msg {
	t.Helper()
	select {
	case msg := <-channel:
		return msg
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for command message")
		return nil
	}
}

func receivePlan(t *testing.T, channel <-chan downloader.ExecutionPlan) downloader.ExecutionPlan {
	t.Helper()
	select {
	case plan := <-channel:
		return plan
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for executor")
		return downloader.ExecutionPlan{}
	}
}

func receiveSignal(t *testing.T, channel <-chan struct{}) {
	t.Helper()
	select {
	case <-channel:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for signal")
	}
}

func tryReceivePlan(channel <-chan downloader.ExecutionPlan) (downloader.ExecutionPlan, bool) {
	select {
	case plan := <-channel:
		return plan, true
	default:
		return downloader.ExecutionPlan{}, false
	}
}

func int64Pointer(value int64) *int64 { return &value }

func durationPointer(value time.Duration) *time.Duration { return &value }
