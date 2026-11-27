package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/dag12y/mediafetch/internal/downloader"
)

type downloadEvent struct {
	progress *downloader.ProgressEvent
	result   *downloader.DownloadResult
	err      error
}

type desktopActionMsg struct {
	message string
	err     error
}

type downloadEventQueue struct {
	mu       sync.Mutex
	events   chan downloadEvent
	terminal bool
}

func newDownloadEventQueue() *downloadEventQueue {
	return &downloadEventQueue{events: make(chan downloadEvent, 1)}
}

func (q *downloadEventQueue) publish(event downloadEvent, terminal bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.terminal {
		return
	}
	if terminal {
		q.terminal = true
	}
	select {
	case q.events <- event:
	default:
		select {
		case <-q.events:
		default:
		}
		q.events <- event
	}
}

func (m Model) startDownload() (Model, tea.Cmd) {
	if m.plan == nil {
		m.downloadError = "The download plan is unavailable. Review your preferences and try again."
		m.screen = downloadErrorScreen
		m.selected = 0
		return m, nil
	}
	if m.executor == nil {
		m.downloadError = "Download execution is unavailable. Configure an executor and retry."
		m.screen = downloadErrorScreen
		m.selected = 0
		return m, nil
	}

	m.downloadOperationID++
	operationID := m.downloadOperationID
	events := newDownloadEventQueue()
	ctx, cancel := context.WithCancel(context.Background())
	m.downloadEvents = events
	m.cancelDownload = cancel
	m.downloadActive = true
	m.downloadPhase = downloader.PhasePreparing
	m.downloadProgress = downloader.ProgressEvent{Phase: downloader.PhasePreparing}
	m.downloadResult = nil
	m.downloadError = ""
	m.downloadCancelled = false
	m.quitAfterCleanup = false
	m.desktopMessage = ""
	m.reviewNotice = ""
	m.screen = downloadScreen
	m.selected = 0

	executor := m.executor
	plan := cloneExecutionPlan(*m.plan)
	return m, runDownload(ctx, executor, plan, operationID, events)
}

func cloneExecutionPlan(plan downloader.ExecutionPlan) downloader.ExecutionPlan {
	plan.Args = append([]string(nil), plan.Args...)
	plan.SelectedFormats = append([]downloader.Format(nil), plan.SelectedFormats...)
	plan.Warnings = append([]string(nil), plan.Warnings...)
	return plan
}

func runDownload(ctx context.Context, executor downloader.Executor, plan downloader.ExecutionPlan, operationID uint64, events *downloadEventQueue) tea.Cmd {
	return func() tea.Msg {
		go func() {
			report := func(progress downloader.ProgressEvent) {
				copy := cloneProgress(progress)
				events.publish(downloadEvent{progress: &copy}, false)
			}
			result, err := executor.Execute(ctx, plan, report)
			events.publish(downloadEvent{result: &result, err: err}, true)
		}()
		return downloadEventMsg{operationID: operationID, event: <-events.events}
	}
}

func cloneProgress(event downloader.ProgressEvent) downloader.ProgressEvent {
	copy := event
	if event.TotalBytes != nil {
		value := *event.TotalBytes
		copy.TotalBytes = &value
	}
	if event.Percent != nil {
		value := *event.Percent
		copy.Percent = &value
	}
	if event.SpeedBytesPerSecond != nil {
		value := *event.SpeedBytesPerSecond
		copy.SpeedBytesPerSecond = &value
	}
	if event.ETA != nil {
		value := *event.ETA
		copy.ETA = &value
	}
	return copy
}

func (m Model) updateDownloadEvent(msg downloadEventMsg) (tea.Model, tea.Cmd) {
	if !m.downloadActive || msg.operationID != m.downloadOperationID {
		return m, nil
	}
	if msg.event.progress != nil {
		m.downloadProgress = cloneProgress(*msg.event.progress)
		if m.downloadPhase == downloader.PhaseCancelling {
			m.downloadProgress.Phase = downloader.PhaseCancelling
		} else if m.downloadProgress.Phase != "" {
			m.downloadPhase = m.downloadProgress.Phase
		}
		return m, runDownloadEventWait(m.downloadEvents, msg.operationID)
	}

	m.downloadActive = false
	if m.cancelDownload != nil {
		m.cancelDownload()
		m.cancelDownload = nil
	}
	cancelled := m.downloadPhase == downloader.PhaseCancelling || m.downloadPhase == downloader.PhaseCancelled
	var notification tea.Cmd
	if msg.event.err != nil {
		if errors.Is(msg.event.err, context.Canceled) && cancelled {
			m.downloadCancelled = true
		} else {
			m.downloadError = sanitizeOutput(msg.event.err.Error())
			m.screen = downloadErrorScreen
			m.selected = 0
			notification = m.notificationAction("Download failed")
		}
	} else if msg.event.result != nil {
		result := *msg.event.result
		m.downloadResult = &result
		m.downloadPhase = downloader.PhaseCompleted
		m.downloadProgress.Phase = downloader.PhaseCompleted
		if m.recordDownload != nil && m.metadata != nil && m.plan != nil {
			if err := m.recordDownload(*m.metadata, *m.plan, result); err != nil {
				m.desktopMessage = "Download succeeded, but history could not be updated: " + sanitizeOutput(err.Error())
			}
		}
		notification = m.notificationAction("Download complete")
	}

	if m.quitAfterCleanup {
		if notification != nil {
			return m, tea.Batch(notification, tea.Quit)
		}
		return m, tea.Quit
	}
	if m.downloadCancelled {
		m.screen = reviewScreen
		m.selected = 0
		m.reviewNotice = "Download cancelled; cleanup is complete."
		return m, nil
	}
	if m.screen != downloadErrorScreen {
		m.screen = downloadCompleteScreen
		m.selected = 0
	}
	return m, notification
}

func runDownloadEventWait(events *downloadEventQueue, operationID uint64) tea.Cmd {
	return func() tea.Msg {
		return downloadEventMsg{operationID: operationID, event: <-events.events}
	}
}

func (m Model) requestDownloadCancellation() Model {
	if !m.downloadActive {
		return m
	}
	m.downloadPhase = downloader.PhaseCancelling
	m.downloadProgress.Phase = downloader.PhaseCancelling
	if m.cancelDownload != nil {
		m.cancelDownload()
		m.cancelDownload = nil
	}
	return m
}

func (m Model) updateCancelConfirmationKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.screen = downloadScreen
		m.selected = 0
	case "up", "down":
		m.selected = (m.selected + 1) % 2
	case "enter":
		if m.selected == 0 {
			m.screen = downloadScreen
			m = m.requestDownloadCancellation()
		} else {
			m.screen = downloadScreen
			m.selected = 0
		}
	}
	return m, nil
}

func (m Model) updateDownloadCompleteKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.screen = reviewScreen
		m.selected = 0
	case "up":
		m.selected = (m.selected + 5) % 6
	case "down":
		m.selected = (m.selected + 1) % 6
	case "enter":
		switch m.selected {
		case 0:
			m, _ = m.returnToWelcome()
			return m.beginURLInput(true)
		case 1:
			return m.openDownloadedFile()
		case 2:
			return m.openDownloadFolder()
		case 3:
			return m.openPreferences()
		case 4:
			m.screen = resultsScreen
			m.selected = 0
		case 5:
			return m.returnToWelcome()
		}
	}
	return m, nil
}

func (m Model) updateDownloadErrorKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.screen = reviewScreen
		m.selected = 0
	case "up":
		m.selected = (m.selected + 3) % 4
	case "down":
		m.selected = (m.selected + 1) % 4
	case "enter":
		switch m.selected {
		case 0:
			return m.startDownload()
		case 1:
			return m.openPreferences()
		case 2:
			m.screen = resultsScreen
			m.selected = 0
		case 3:
			return m.returnToWelcome()
		}
	}
	return m, nil
}

func (m Model) downloadView() string {
	phase := m.downloadPhase
	if phase == "" {
		phase = downloader.PhasePreparing
	}
	lines := []string{
		m.header(downloadPhaseTitle(phase)),
		sectionStyle.Render(sanitizeOutput(titleOrFallback(metadataTitle(m.metadata)))),
	}
	if m.plan != nil {
		lines = append(lines,
			"Quality: "+sanitizeOutput(m.plan.SelectedQuality),
			"Output format: "+sanitizeOutput(strings.ToUpper(m.plan.ExpectedOutputFormat)),
			"Destination: "+sanitizeOutput(m.plan.Destination),
		)
	}
	lines = append(lines, "", m.downloadProgressSummary(), m.downloadProgressIndicator())
	if message := sanitizeOutput(m.downloadProgress.Message); message != "" {
		lines = append(lines, "", normalStyle.Render(message))
	}
	if phase == downloader.PhaseCancelling {
		lines = append(lines, "", mutedStyle.Render("Waiting for the downloader and child processes to finish cleanup…"))
	} else if phase != downloader.PhasePostprocessing {
		lines = append(lines, "", mutedStyle.Render("Esc cancel  •  Ctrl+C cancel and quit after cleanup"))
	} else {
		lines = append(lines, "", mutedStyle.Render("Postprocessing may take a little while. Esc to cancel."))
	}
	return m.page(lines...)
}

func (m Model) downloadProgressSummary() string {
	event := m.downloadProgress
	parts := make([]string, 0, 5)
	switch event.Phase {
	case downloader.PhasePostprocessing:
		parts = append(parts, "Postprocessing…")
	case downloader.PhaseCancelling:
		parts = append(parts, "Cancelling…")
	case downloader.PhasePreparing:
		parts = append(parts, "Preparing download…")
	case downloader.PhaseDownloading:
		if event.Percent != nil && !math.IsNaN(*event.Percent) && !math.IsInf(*event.Percent, 0) {
			percent := math.Max(0, math.Min(100, *event.Percent))
			parts = append(parts, fmt.Sprintf("%.1f%%", percent))
		}
		if event.TotalBytes != nil && *event.TotalBytes >= 0 {
			total := formatBytes(*event.TotalBytes)
			if event.TotalIsEstimate {
				total = "~" + total + " (estimated)"
			}
			parts = append(parts, fmt.Sprintf("%s / %s", formatBytes(event.DownloadedBytes), total))
		} else if event.DownloadedBytes >= 0 {
			parts = append(parts, formatBytes(event.DownloadedBytes)+" downloaded")
		}
		if event.SpeedBytesPerSecond != nil && *event.SpeedBytesPerSecond >= 0 &&
			!math.IsNaN(*event.SpeedBytesPerSecond) && !math.IsInf(*event.SpeedBytesPerSecond, 0) &&
			*event.SpeedBytesPerSecond <= math.MaxInt64 {
			parts = append(parts, formatBytes(int64(*event.SpeedBytesPerSecond))+"/s")
		}
		if event.ETA != nil && *event.ETA >= 0 {
			parts = append(parts, "ETA "+event.ETA.Round(time.Second).String())
		}
	default:
		parts = append(parts, downloadPhaseTitle(event.Phase)+"…")
	}
	if event.Stream != "" && event.Stream != downloader.StreamUnknown {
		parts = append(parts, "Stream: "+sanitizeOutput(string(event.Stream)))
	}
	if event.FormatID != "" {
		parts = append(parts, "Format: "+sanitizeOutput(event.FormatID))
	}
	return selectedStyle.Render(strings.Join(parts, "  •  "))
}

func (m Model) downloadProgressIndicator() string {
	width := m.width - 14
	if width < 3 {
		width = 3
	}
	if width > 24 {
		width = 24
	}
	if percent, ok := m.downloadPercent(); ok {
		filled := int(math.Round(percent * float64(width) / 100))
		if filled > width {
			filled = width
		}
		return normalStyle.Render("Progress: [" + strings.Repeat("#", filled) + strings.Repeat("-", width-filled) + "]")
	}

	markerWidth := 3
	if markerWidth > width {
		markerWidth = width
	}
	travel := width - markerWidth + 1
	position := 0
	if travel > 1 && m.downloadProgress.DownloadedBytes > 0 {
		position = int((m.downloadProgress.DownloadedBytes / 1024) % int64(travel))
	}
	bar := strings.Repeat(".", position) + strings.Repeat("#", markerWidth) +
		strings.Repeat(".", width-position-markerWidth)
	return normalStyle.Render("Progress: [" + bar + "] Indeterminate")
}

func (m Model) downloadPercent() (float64, bool) {
	event := m.downloadProgress
	if event.Percent != nil && !math.IsNaN(*event.Percent) && !math.IsInf(*event.Percent, 0) {
		return math.Max(0, math.Min(100, *event.Percent)), true
	}
	if event.TotalBytes != nil && *event.TotalBytes > 0 && event.DownloadedBytes >= 0 {
		return math.Max(0, math.Min(100, float64(event.DownloadedBytes)*100/float64(*event.TotalBytes))), true
	}
	return 0, false
}

func (m Model) cancelConfirmationView() string {
	lines := []string{
		m.header("Cancel download?"),
		"",
		subtitleStyle.Render("The active download will stop after its child processes clean up."),
		"",
	}
	lines = append(lines, m.menu([]string{"Cancel download", "Keep downloading"})...)
	lines = append(lines, "", mutedStyle.Render("↑/↓ choose  •  Enter select  •  Esc keep downloading"))
	return m.page(lines...)
}

func (m Model) downloadCompleteView() string {
	lines := []string{m.header("Download complete")}
	if m.metadata != nil {
		lines = append(lines, "", sectionStyle.Render(sanitizeOutput(titleOrFallback(m.metadata.Title))))
	}
	if m.downloadResult != nil {
		result := m.downloadResult
		format := "Unknown"
		if m.plan != nil && m.plan.ExpectedOutputFormat != "" {
			format = strings.ToUpper(m.plan.ExpectedOutputFormat)
		}
		lines = append(lines,
			"Output: "+sanitizeOutput(result.OutputPath),
			"Format: "+sanitizeOutput(format),
			"Size: "+downloadSizeLabel(*result),
			"Completed: "+downloadFinishedAt(*result),
			"Elapsed: "+downloadElapsed(*result),
		)
	}
	if m.desktopMessage != "" {
		lines = append(lines, "", selectedStyle.Render(sanitizeOutput(m.desktopMessage)))
	}
	lines = append(lines, "", sectionStyle.Render("Actions"))
	lines = append(lines, m.menu([]string{"Download another", "Open downloaded file", "Open destination folder", "Edit preferences", "Return to metadata", "Return to welcome"})...)
	lines = append(lines, "", mutedStyle.Render("↑/↓ navigate  •  Enter select  •  Esc review"))
	return m.page(lines...)
}

func (m Model) openDownloadedFile() (tea.Model, tea.Cmd) {
	if m.downloadResult == nil || m.openFile == nil {
		m.desktopMessage = "Open-file action is unavailable on this system."
		return m, nil
	}
	path := m.downloadResult.OutputPath
	return m, runDesktopAction(func() error { return m.openFile(path) }, "Opened downloaded file.")
}

func (m Model) openDownloadFolder() (tea.Model, tea.Cmd) {
	if m.downloadResult == nil || m.openFolder == nil {
		m.desktopMessage = "Open-folder action is unavailable on this system."
		return m, nil
	}
	path := filepath.Dir(m.downloadResult.OutputPath)
	return m, runDesktopAction(func() error { return m.openFolder(path) }, "Opened destination folder.")
}

func runDesktopAction(action func() error, success string) tea.Cmd {
	return func() tea.Msg {
		return desktopActionMsg{message: success, err: action()}
	}
}

func (m Model) notificationAction(title string) tea.Cmd {
	if !m.notifications || m.notify == nil {
		return nil
	}
	message := "MediaFetch download finished."
	if m.metadata != nil {
		message = sanitizeOutput(titleOrFallback(m.metadata.Title))
	}
	return runDesktopAction(func() error { return m.notify(title, message) }, "Desktop notification sent.")
}

func (m Model) downloadErrorView() string {
	lines := []string{
		m.header("Download failed"),
		"",
		errorStyle.Render(sanitizeOutput(m.downloadError)),
	}
	if m.desktopMessage != "" {
		lines = append(lines, "", selectedStyle.Render(sanitizeOutput(m.desktopMessage)))
	}
	lines = append(lines, "", sectionStyle.Render("Actions"))
	lines = append(lines, m.menu([]string{"Retry download", "Edit preferences", "Return to metadata", "Return to welcome"})...)
	lines = append(lines, "", mutedStyle.Render("↑/↓ navigate  •  Enter select  •  Esc review"))
	return m.page(lines...)
}

func downloadPhaseTitle(phase downloader.DownloadPhase) string {
	switch phase {
	case downloader.PhasePreparing:
		return "Preparing download"
	case downloader.PhaseDownloading:
		return "Downloading"
	case downloader.PhasePostprocessing:
		return "Postprocessing"
	case downloader.PhaseCancelling:
		return "Cancelling download"
	case downloader.PhaseCancelled:
		return "Download cancelled"
	case downloader.PhaseCompleted:
		return "Download complete"
	case downloader.PhaseFailed:
		return "Download failed"
	default:
		return "Downloading"
	}
}

func formatBytes(value int64) string {
	if value < 0 {
		value = 0
	}
	units := [...]string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	amount := float64(value)
	unit := 0
	for amount >= 1024 && unit < len(units)-1 {
		amount /= 1024
		unit++
	}
	return fmt.Sprintf("%.1f %s", amount, units[unit])
}

func downloadSizeLabel(result downloader.DownloadResult) string {
	if !result.SizeKnown || result.SizeBytes < 0 {
		return "Unknown"
	}
	return (downloader.SizeEstimate{Bytes: result.SizeBytes, Accuracy: downloader.SizeExact, Known: true}).Label()
}

func downloadFinishedAt(result downloader.DownloadResult) string {
	if result.FinishedAt.IsZero() {
		return "Unknown"
	}
	return result.FinishedAt.Local().Format("2006-01-02 15:04:05 MST")
}

func downloadElapsed(result downloader.DownloadResult) string {
	if result.StartedAt.IsZero() || result.FinishedAt.IsZero() || result.FinishedAt.Before(result.StartedAt) {
		return "Unknown"
	}
	return result.FinishedAt.Sub(result.StartedAt).Round(time.Second).String()
}

func metadataTitle(metadata *downloader.Metadata) string {
	if metadata == nil {
		return ""
	}
	return metadata.Title
}

func sanitizedInputView(input textinput.Model) string {
	input.SetValue(sanitizeOutput(input.Value()))
	return input.View()
}

// sanitizeOutput removes terminal control sequences and invisible formatting from untrusted text.
func sanitizeOutput(value string) string {
	var out strings.Builder
	out.Grow(len(value))
	for i := 0; i < len(value); {
		r, size := utf8.DecodeRuneInString(value[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if r == '\x1b' {
			if i < len(value) {
				next, nextSize := utf8.DecodeRuneInString(value[i:])
				switch next {
				case '[':
					i = skipControlSequence(value, i+nextSize)
				case ']', 'P', '^', '_', 'X':
					i += nextSize
					i = skipControlString(value, i)
				default:
					i += nextSize
				}
			}
			out.WriteByte(' ')
			continue
		}
		if r == '\u009b' {
			i = skipControlSequence(value, i)
			continue
		}
		if r == '\u0090' || r == '\u0098' || r == '\u009d' || r == '\u009e' || r == '\u009f' {
			i = skipControlString(value, i)
			out.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			if unicode.IsSpace(r) {
				out.WriteByte(' ')
			}
			continue
		}
		out.WriteRune(r)
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func skipControlSequence(value string, index int) int {
	for index < len(value) {
		r, size := utf8.DecodeRuneInString(value[index:])
		index += size
		if r >= 0x40 && r <= 0x7e {
			break
		}
	}
	return index
}

func skipControlString(value string, index int) int {
	for index < len(value) {
		r, size := utf8.DecodeRuneInString(value[index:])
		index += size
		if r == '\a' || r == '\u009c' {
			break
		}
		if r == '\x1b' && index < len(value) && value[index] == '\\' {
			index++
			break
		}
	}
	return index
}
