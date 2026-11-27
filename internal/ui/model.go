package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/dag12y/mediafetch/internal/downloader"
)

type screen int

const (
	welcomeScreen screen = iota
	urlInputScreen
	fetchingScreen
	downloadScreen
	cancelConfirmationScreen
	downloadCompleteScreen
	downloadErrorScreen
	resultsScreen
	errorScreen
	preferencesScreen
	destinationEditScreen
	reviewScreen
	settingsScreen
)

type metadataInspector interface {
	Inspect(context.Context, string) (downloader.Metadata, error)
}

type metadataResultMsg struct {
	requestID uint64
	metadata  downloader.Metadata
	err       error
}

type clipboardURLMsg struct {
	url string
	err error
}

type downloadEventMsg struct {
	operationID uint64
	event       downloadEvent
}

var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#8be9fd"))
	subtitleStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#aab2bf"))
	sectionStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#f1fa8c"))
	selectedStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#50fa7b"))
	normalStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#e6e6e6"))
	mutedStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#87909f"))
	errorStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#ff6b6b"))
)

// Model is the state for the MediaFetch terminal workflow.
type Model struct {
	version          string
	dependencies     []downloader.Dependency
	inspector        metadataInspector
	executor         downloader.Executor
	input            textinput.Model
	spinner          spinner.Model
	destinationInput textinput.Model

	screen              screen
	selected            int
	width               int
	height              int
	urlError            string
	fetchError          string
	notice              string
	targetURL           string
	metadata            *downloader.Metadata
	preferences         downloader.Preferences
	preferencesReady    bool
	defaultPreferences  *downloader.Preferences
	fetchClipboard      func() (string, error)
	qualityOptions      []downloader.Quality
	subtitleOptions     []downloader.SubtitleLanguage
	plan                *downloader.ExecutionPlan
	planError           string
	reviewNotice        string
	destinationError    string
	requestID           uint64
	cancelFetch         context.CancelFunc
	downloadOperationID uint64
	downloadEvents      *downloadEventQueue
	cancelDownload      context.CancelFunc
	downloadActive      bool
	downloadPhase       downloader.DownloadPhase
	downloadProgress    downloader.ProgressEvent
	downloadResult      *downloader.DownloadResult
	downloadError       string
	downloadCancelled   bool
	quitAfterCleanup    bool
	openFile            func(string) error
	openFolder          func(string) error
	notify              func(string, string) error
	notifications       bool
	recordDownload      func(downloader.Metadata, downloader.ExecutionPlan, downloader.DownloadResult) error
	desktopMessage      string
}

func NewModel(version string, dependencies []downloader.Dependency) Model {
	return NewModelWithExecutor(version, dependencies, nil)
}

func NewModelWithExecutor(version string, dependencies []downloader.Dependency, executor downloader.Executor) Model {
	input := textinput.New()
	input.Prompt = "URL  "
	input.Placeholder = "https://example.com/media"
	input.CharLimit = 4096
	input.SetWidth(68)
	styles := textinput.DefaultStyles(true)
	styles.Focused.Prompt = sectionStyle
	styles.Focused.Text = normalStyle
	styles.Focused.Placeholder = mutedStyle
	styles.Blurred.Prompt = sectionStyle
	styles.Blurred.Text = normalStyle
	styles.Blurred.Placeholder = mutedStyle
	input.SetStyles(styles)

	destinationInput := textinput.New()
	destinationInput.Prompt = "Path  "
	destinationInput.Placeholder = "~/Downloads"
	destinationInput.CharLimit = 4096
	destinationInput.SetWidth(68)
	destinationInput.SetStyles(styles)

	loading := spinner.New(spinner.WithSpinner(spinner.Line))
	loading.Style = selectedStyle

	return Model{
		version:          version,
		dependencies:     dependencies,
		inspector:        downloader.NewInspector(0),
		executor:         executor,
		input:            input,
		destinationInput: destinationInput,
		spinner:          loading,
		width:            80,
		height:           24,
	}
}

func (m *Model) SetExecutor(executor downloader.Executor) {
	m.executor = executor
}

func (m *Model) SetDefaultPreferences(preferences downloader.Preferences) {
	copy := preferences
	m.defaultPreferences = &copy
}

func (m *Model) SetClipboardFetcher(fetch func() (string, error)) {
	m.fetchClipboard = fetch
}

func (m *Model) SetDesktopActions(openFile, openFolder func(string) error, notify func(string, string) error, notifications bool) {
	m.openFile = openFile
	m.openFolder = openFolder
	m.notify = notify
	m.notifications = notifications
}

func (m *Model) SetDownloadRecorder(recorder func(downloader.Metadata, downloader.ExecutionPlan, downloader.DownloadResult) error) {
	m.recordDownload = recorder
}

// NewModelWithURL opens directly to the URL field with an initial value.
func NewModelWithURL(version string, dependencies []downloader.Dependency, initialURL string) Model {
	model := NewModel(version, dependencies)
	model.screen = urlInputScreen
	model.input.SetValue(initialURL)
	model.input.CursorEnd()
	model.input.Focus()
	return model
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeInput()
		return m, nil
	case metadataResultMsg:
		return m.updateMetadataResult(msg)
	case clipboardURLMsg:
		return m.updateClipboardURL(msg)
	case downloadEventMsg:
		return m.updateDownloadEvent(msg)
	case desktopActionMsg:
		if msg.err != nil {
			m.desktopMessage = sanitizeOutput(msg.err.Error())
		} else {
			m.desktopMessage = msg.message
		}
		return m, nil
	case spinner.TickMsg:
		if m.screen == fetchingScreen {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.updateKey(msg)
	default:
		if m.screen == urlInputScreen {
			return m.updateInputMessage(msg)
		}
		if m.screen == destinationEditScreen {
			return m.updateDestinationMessage(msg)
		}
		return m, nil
	}
}

func (m Model) updateKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		if m.downloadActive {
			m.quitAfterCleanup = true
			m = m.requestDownloadCancellation()
			return m, nil
		}
		m.cancelInspection()
		return m, tea.Quit
	}

	switch m.screen {
	case welcomeScreen:
		return m.updateWelcomeKey(key)
	case urlInputScreen:
		return m.updateInputKey(msg, key)
	case fetchingScreen:
		if key == "esc" {
			m.cancelInspection()
			m.screen = urlInputScreen
			m.urlError = ""
			return m, m.input.Focus()
		}
	case downloadScreen:
		if key == "esc" && m.downloadActive && m.downloadPhase != downloader.PhaseCancelling {
			m.screen = cancelConfirmationScreen
			m.selected = 0
		}
	case cancelConfirmationScreen:
		return m.updateCancelConfirmationKey(key)
	case downloadCompleteScreen:
		return m.updateDownloadCompleteKey(key)
	case downloadErrorScreen:
		return m.updateDownloadErrorKey(key)
	case resultsScreen:
		return m.updateResultsKey(key)
	case errorScreen:
		return m.updateErrorKey(key)
	case preferencesScreen:
		return m.updatePreferencesKey(key)
	case destinationEditScreen:
		return m.updateDestinationKey(msg, key)
	case reviewScreen:
		return m.updateReviewKey(key)
	case settingsScreen:
		if key == "esc" || key == "enter" {
			m.screen = welcomeScreen
			m.selected = 0
		}
	}
	return m, nil
}

func (m Model) updateWelcomeKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		return m, tea.Quit
	case "up", "down":
		m.selected = (m.selected + 1) % 4
	case "enter":
		if m.selected == 0 {
			return m.beginURLInput(true)
		}
		if m.selected == 1 {
			if m.fetchClipboard == nil {
				m.notice = "Clipboard integration is unavailable; use `mediafetch --clipboard`."
				return m, nil
			}
			fetch := m.fetchClipboard
			return m, func() tea.Msg {
				value, err := fetch()
				return clipboardURLMsg{url: value, err: err}
			}
		}
		if m.selected == 2 {
			m.screen = settingsScreen
			m.selected = 0
			return m, nil
		}
		return m, tea.Quit
	}

	return m, nil
}

func (m Model) updateClipboardURL(msg clipboardURLMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.notice = sanitizeOutput(msg.err.Error())
		return m, nil
	}
	m, cmd := m.beginURLInput(true)
	m.input.SetValue(msg.url)
	m.input.CursorEnd()
	return m, cmd
}

func (m Model) updateInputKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.screen = welcomeScreen
		m.urlError = ""
		m.selected = 0
		m.input.Blur()
		return m, nil
	case "enter":
		return m.beginInspection(m.input.Value())
	}

	return m.updateInputMessage(msg)
}

func (m Model) updateInputMessage(msg tea.Msg) (Model, tea.Cmd) {
	if paste, ok := msg.(tea.PasteMsg); ok {
		paste.Content = sanitizeOutput(paste.Content)
		msg = paste
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if m.urlError != "" {
		m.urlError = ""
	}
	return m, cmd
}

func (m Model) updateResultsKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		return m.returnToWelcome()
	case "up":
		m.selected = (m.selected + 3) % 4
	case "down":
		m.selected = (m.selected + 1) % 4
	case "enter":
		switch m.selected {
		case 0:
			return m.openPreferences()
		case 1:
			m.metadata = nil
			m.notice = ""
			m.fetchError = ""
			m.preferencesReady = false
			m.plan = nil
			m.input.Reset()
			return m.beginURLInput(false)
		case 2:
			return m.returnToWelcome()
		case 3:
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m Model) updateErrorKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.screen = urlInputScreen
		m.fetchError = ""
		return m, m.input.Focus()
	case "up":
		m.selected = (m.selected + 3) % 4
	case "down":
		m.selected = (m.selected + 1) % 4
	case "enter":
		switch m.selected {
		case 0:
			m.fetchError = ""
			return m.beginInspection(m.targetURL)
		case 1:
			m.fetchError = ""
			return m.beginURLInput(false)
		case 2:
			return m.returnToWelcome()
		case 3:
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m Model) beginURLInput(clear bool) (Model, tea.Cmd) {
	m.screen = urlInputScreen
	m.urlError = ""
	m.selected = 0
	if clear {
		m.input.Reset()
		m.targetURL = ""
	}
	m.resizeInput()
	return m, m.input.Focus()
}

func (m Model) beginInspection(value string) (Model, tea.Cmd) {
	target, err := downloader.ValidateURL(value)
	if err != nil {
		m.urlError = err.Error()
		m.screen = urlInputScreen
		return m, nil
	}

	m.targetURL = target
	m.input.SetValue(target)
	m.input.CursorEnd()
	m.urlError = ""
	m.fetchError = ""
	m.notice = ""
	m.metadata = nil
	m.preferencesReady = false
	m.plan = nil
	m.screen = fetchingScreen
	m.selected = 0
	m.cancelInspection()

	ctx, cancel := context.WithCancel(context.Background())
	m.cancelFetch = cancel
	requestID := m.requestID
	inspect := m.inspector
	return m, tea.Batch(
		spinnerTick(m.spinner),
		func() tea.Msg {
			metadata, err := inspect.Inspect(ctx, target)
			return metadataResultMsg{requestID: requestID, metadata: metadata, err: err}
		},
	)
}

func (m Model) updateMetadataResult(msg metadataResultMsg) (tea.Model, tea.Cmd) {
	if m.screen != fetchingScreen || msg.requestID != m.requestID {
		return m, nil
	}
	m.cancelFetch = nil
	if msg.err != nil {
		m.fetchError = sanitizeOutput(msg.err.Error())
		m.screen = errorScreen
		m.selected = 0
		return m, nil
	}
	m.metadata = &msg.metadata
	preferences := downloader.Preferences{}
	if m.defaultPreferences != nil {
		preferences = *m.defaultPreferences
	} else {
		var err error
		preferences, err = downloader.DefaultPreferences(msg.metadata)
		if err != nil {
			m.fetchError = sanitizeOutput(fmt.Sprintf("Could not initialize download preferences: %v", err))
			m.screen = errorScreen
			m.selected = 0
			return m, nil
		}
	}
	availableTypes := downloader.AvailableDownloadTypes(msg.metadata)
	typeAvailable := false
	for _, downloadType := range availableTypes {
		if preferences.Type == downloadType {
			typeAvailable = true
			break
		}
	}
	if !typeAvailable && len(availableTypes) > 0 {
		preferences.Type = availableTypes[0]
	}
	if len(availableTypes) == 0 {
		m.fetchError = "This media has no compatible video or audio formats."
		m.screen = errorScreen
		m.selected = 0
		return m, nil
	}
	m.preferences = preferences
	m.preferencesReady = true
	m.qualityOptions = downloader.QualityOptionsFor(msg.metadata, preferences.VideoContainer)
	m.subtitleOptions = downloader.AvailableSubtitleLanguages(msg.metadata)
	m.screen = resultsScreen
	m.selected = 0
	return m, nil
}

func (m Model) returnToWelcome() (Model, tea.Cmd) {
	m.cancelInspection()
	m.screen = welcomeScreen
	m.selected = 0
	m.metadata = nil
	m.preferencesReady = false
	m.preferences = downloader.Preferences{}
	m.qualityOptions = nil
	m.subtitleOptions = nil
	m.plan = nil
	m.planError = ""
	m.reviewNotice = ""
	m.fetchError = ""
	m.urlError = ""
	m.notice = ""
	m.input.Blur()
	m.destinationInput.Blur()
	return m, nil
}

func (m *Model) cancelInspection() {
	if m.cancelFetch != nil {
		m.cancelFetch()
		m.cancelFetch = nil
	}
	m.requestID++
}

func (m *Model) resizeInput() {
	width := m.width - 12
	if width < 1 {
		width = 1
	}
	m.input.SetWidth(width)
	m.destinationInput.SetWidth(width)
}

func spinnerTick(model spinner.Model) tea.Cmd {
	return tea.Tick(model.Spinner.FPS, func(time.Time) tea.Msg {
		return model.Tick()
	})
}

func (m Model) View() tea.View {
	var content string
	switch m.screen {
	case welcomeScreen:
		content = m.welcomeView()
	case urlInputScreen:
		content = m.urlInputView()
	case fetchingScreen:
		content = m.fetchingView()
	case downloadScreen:
		content = m.downloadView()
	case cancelConfirmationScreen:
		content = m.cancelConfirmationView()
	case downloadCompleteScreen:
		content = m.downloadCompleteView()
	case downloadErrorScreen:
		content = m.downloadErrorView()
	case resultsScreen:
		content = m.resultsView()
	case errorScreen:
		content = m.errorView()
	case preferencesScreen:
		content = m.preferencesView()
	case destinationEditScreen:
		content = m.destinationView()
	case reviewScreen:
		content = m.reviewView()
	case settingsScreen:
		content = m.settingsView()
	}
	return tea.NewView(content)
}

func (m Model) welcomeView() string {
	lines := []string{
		m.header("Welcome"),
		subtitleStyle.Render("A simpler way to download video and audio."),
		"",
		sectionStyle.Render("Dependencies"),
	}
	for _, dependency := range m.dependencies {
		name := sanitizeOutput(dependency.Name)
		if dependency.Message == "" && dependency.Version != "" {
			lines = append(lines, selectedStyle.Render("● ")+fmt.Sprintf("%-8s %s", name, sanitizeOutput(dependency.Version)))
		} else {
			lines = append(lines, errorStyle.Render("○ ")+fmt.Sprintf("%-8s %s", name, sanitizeOutput(dependency.Message)))
		}
	}
	lines = append(lines, "", sectionStyle.Render("Menu"))
	lines = append(lines, m.menu([]string{"Start download", "Paste from clipboard", "Settings", "Exit"})...)
	if m.notice != "" {
		lines = append(lines, errorStyle.Render(sanitizeOutput(m.notice)))
	}
	lines = append(lines, "", mutedStyle.Render("↑/↓ navigate  •  Enter select  •  Esc / Ctrl+C quit"))
	return m.page(lines...)
}

func (m Model) settingsView() string {
	lines := []string{
		m.header("Settings"),
		subtitleStyle.Render("These defaults apply to new media inspections."),
		"",
		sectionStyle.Render("Download defaults"),
	}
	if m.defaultPreferences != nil {
		preferences := m.defaultPreferences
		speedLimit := preferences.RateLimit
		if speedLimit == "" {
			speedLimit = "Unlimited"
		}
		lines = append(lines,
			"Download type: "+sanitizeOutput(string(preferences.Type)),
			"Quality: "+sanitizeOutput(preferences.Quality.Label()),
			"Video container: "+sanitizeOutput(strings.ToUpper(string(preferences.VideoContainer))),
			"Audio format: "+sanitizeOutput(string(preferences.AudioFormat)),
			"Destination: "+sanitizeOutput(preferences.Destination),
			"Speed limit: "+sanitizeOutput(speedLimit),
			"Manual subtitles: "+enabledLabel(preferences.WriteSubtitles),
			"Automatic captions: "+enabledLabel(preferences.WriteAutomaticCaptions),
			"Thumbnail: "+enabledLabel(preferences.SaveThumbnail),
			"Embed metadata: "+enabledLabel(preferences.EmbedMetadata),
		)
	} else {
		lines = append(lines, "Defaults are unavailable.")
	}
	lines = append(lines,
		"",
		subtitleStyle.Render("Edit defaults: mediafetch config set KEY VALUE"),
		subtitleStyle.Render("Show config: mediafetch config"),
		subtitleStyle.Render("Reset defaults: mediafetch config reset --yes"),
		"",
		mutedStyle.Render("Enter / Esc return to welcome"),
	)
	return m.page(lines...)
}

func (m Model) urlInputView() string {
	lines := []string{
		m.header("Add a media URL"),
		subtitleStyle.Render("Paste or type a link supported by yt-dlp."),
		"",
		sanitizedInputView(m.input),
	}
	if m.urlError != "" {
		lines = append(lines, errorStyle.Render(sanitizeOutput(m.urlError)))
	}
	lines = append(lines, "", mutedStyle.Render("Enter inspect  •  Esc back  •  Ctrl+C quit"))
	return m.page(lines...)
}

func (m Model) fetchingView() string {
	lines := []string{
		m.header("Inspecting media"),
		"",
		selectedStyle.Render(m.spinner.View()) + "  Fetching media information with yt-dlp...",
		"",
		mutedStyle.Render("Press Esc to cancel and return to the URL field."),
	}
	return m.page(lines...)
}

func (m Model) resultsView() string {
	if m.metadata == nil {
		return m.page(m.header("Media details"), errorStyle.Render("Metadata is unavailable."))
	}
	metadata := m.metadata
	resolution := "Unknown"
	if height := metadata.MaxResolution(); height > 0 {
		resolution = fmt.Sprintf("%dp", height)
	}
	videoCount, audioCount := metadata.FormatCounts()
	resolutions := metadata.VideoResolutions()
	resolutionNames := make([]string, len(resolutions))
	for i, height := range resolutions {
		resolutionNames[i] = fmt.Sprintf("%dp", height)
	}
	resolutionList := "None reported"
	if len(resolutionNames) > 0 {
		resolutionList = strings.Join(resolutionNames, ", ")
	}
	liveStatus := "Unknown"
	if metadata.IsLive != nil {
		if *metadata.IsLive {
			liveStatus = "Live"
		} else {
			liveStatus = "No"
		}
	}

	if m.compact() {
		lines := []string{
			m.header("Media details"),
			sectionStyle.Render("Title"),
			normalStyle.Render(sanitizeOutput(titleOrFallback(metadata.Title))),
			fmt.Sprintf("%s  •  %s", sanitizeOutput(metadata.DisplayUploader()), valueOrUnknown(metadata.Extractor)),
			fmt.Sprintf("%s  •  Max %s  •  %d video / %d audio formats", downloader.FormatDuration(metadata.Duration), resolution, videoCount, audioCount),
			fmt.Sprintf("Video resolutions: %s", resolutionList),
			fmt.Sprintf("Subtitles: %s  •  Auto: %s", trackSummary(metadata.Subtitles), trackSummary(metadata.AutomaticCaptions)),
		}
		if m.notice != "" {
			lines = append(lines, selectedStyle.Render(sanitizeOutput(m.notice)))
		}
		lines = append(lines, sectionStyle.Render("Actions"))
		lines = append(lines, m.menu([]string{"Continue", "Inspect another URL", "Return to welcome", "Exit"})...)
		lines = append(lines, mutedStyle.Render("↑/↓ change action  •  Enter select  •  Esc welcome"))
		return m.page(lines...)
	}

	lines := []string{
		m.header("Media details"),
		sectionStyle.Render("Title"),
		normalStyle.Render(sanitizeOutput(titleOrFallback(metadata.Title))),
		fmt.Sprintf("Uploader: %s", sanitizeOutput(metadata.DisplayUploader())),
		fmt.Sprintf("Platform: %s", valueOrUnknown(metadata.Extractor)),
		fmt.Sprintf("Duration: %s  •  Live: %s", downloader.FormatDuration(metadata.Duration), liveStatus),
		fmt.Sprintf("Maximum resolution: %s", resolution),
		fmt.Sprintf("Formats: %d video  •  %d audio", videoCount, audioCount),
		fmt.Sprintf("Video resolutions: %s", resolutionList),
		fmt.Sprintf("Subtitles: %s  •  Automatic captions: %s", trackSummary(metadata.Subtitles), trackSummary(metadata.AutomaticCaptions)),
	}
	if metadata.ID != "" {
		lines = append(lines, mutedStyle.Render("Media ID: "+sanitizeOutput(metadata.ID)))
	}
	if m.notice != "" {
		lines = append(lines, "", selectedStyle.Render(sanitizeOutput(m.notice)))
	}
	lines = append(lines, "", sectionStyle.Render("Actions"))
	lines = append(lines, m.menu([]string{"Continue", "Inspect another URL", "Return to welcome", "Exit"})...)
	lines = append(lines, "", mutedStyle.Render("↑/↓ navigate  •  Enter select  •  Esc welcome"))
	return m.page(lines...)
}

func (m Model) errorView() string {
	lines := []string{
		m.header("Could not inspect URL"),
		"",
		errorStyle.Render(sanitizeOutput(m.fetchError)),
		"",
		sectionStyle.Render("Actions"),
	}
	lines = append(lines, m.menu([]string{"Try again", "Edit URL", "Return to welcome", "Exit"})...)
	lines = append(lines, "", mutedStyle.Render("↑/↓ navigate  •  Enter select  •  Esc edit URL"))
	return m.page(lines...)
}

func (m Model) header(section string) string {
	if m.compact() {
		return sectionStyle.Render(section)
	}
	return titleStyle.Render("MediaFetch") + "  " + mutedStyle.Render(sanitizeOutput(m.version)) + "\n" + sectionStyle.Render(sanitizeOutput(section))
}

func (m Model) menu(options []string) []string {
	if m.compact() {
		if m.selected < 0 || m.selected >= len(options) {
			m.selected = 0
		}
		return []string{
			selectedStyle.Render(fmt.Sprintf("> %s  (%d/%d)", options[m.selected], m.selected+1, len(options))),
		}
	}
	lines := make([]string, len(options))
	for i, option := range options {
		if i == m.selected {
			lines[i] = selectedStyle.Render("> " + option)
		} else {
			lines[i] = normalStyle.Render("  " + option)
		}
	}
	return lines
}

func (m Model) page(lines ...string) string {
	width := m.width
	if width <= 0 {
		width = 80
	}
	padding := 2
	if width < 44 {
		padding = 0
	}
	contentWidth := width - padding*2
	if contentWidth < 1 {
		contentWidth = 1
	}
	wrap := lipgloss.NewStyle().Width(contentWidth)
	for i := range lines {
		lines[i] = wrap.Render(lines[i])
	}
	verticalPadding := 1
	if m.compact() {
		verticalPadding = 0
	}
	return lipgloss.NewStyle().Padding(verticalPadding, padding).Render(strings.Join(lines, "\n"))
}

func (m Model) compact() bool {
	return m.height > 0 && m.height < 13
}

func valueOrUnknown(value string) string {
	value = sanitizeOutput(value)
	if strings.TrimSpace(value) == "" {
		return "Unknown"
	}
	return value
}

func trackSummary(tracks map[string][]downloader.Subtitle) string {
	count := 0
	for _, variants := range tracks {
		if len(variants) > 0 {
			count++
		}
	}
	if count == 0 {
		return "None reported"
	}
	if count == 1 {
		return "1 language"
	}
	return fmt.Sprintf("%d languages", count)
}

func titleOrFallback(title string) string {
	title = sanitizeOutput(title)
	if strings.TrimSpace(title) == "" {
		return "Untitled media"
	}
	return title
}
