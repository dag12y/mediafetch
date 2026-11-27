package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/dag12y/mediafetch/internal/downloader"
)

const (
	preferenceType = iota
	preferenceQuality
	preferenceOutput
	preferenceDestination
	preferenceSubtitles
	preferenceAutomaticCaptions
	preferenceSubtitleLanguage
	preferenceThumbnail
	preferenceMetadata
	preferenceRateLimit
	preferenceReview
	preferenceReturnToMetadata
	preferenceCancel
	preferenceCount
)

func (m Model) openPreferences() (Model, tea.Cmd) {
	if m.metadata == nil {
		return m.returnToWelcome()
	}
	if !m.preferencesReady {
		preferences, err := downloader.DefaultPreferences(*m.metadata)
		if err != nil {
			m.fetchError = sanitizeOutput(fmt.Sprintf("Could not initialize download preferences: %v", err))
			m.screen = errorScreen
			return m, nil
		}
		m.preferences = preferences
		m.preferencesReady = true
	}
	m.screen = preferencesScreen
	m.selected = 0
	m.qualityOptions = downloader.QualityOptionsFor(*m.metadata, m.preferences.VideoContainer)
	m.subtitleOptions = downloader.AvailableSubtitleLanguages(*m.metadata)
	m.notice = ""
	return m, nil
}

func (m Model) updatePreferencesKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.screen = resultsScreen
		m.selected = 0
		m.notice = ""
		return m, nil
	case "up":
		m.selected = (m.selected + preferenceCount - 1) % preferenceCount
	case "down":
		m.selected = (m.selected + 1) % preferenceCount
	case "left":
		return m.adjustPreference(-1)
	case "right", "enter":
		return m.adjustPreference(1)
	}
	return m, nil
}

func (m Model) adjustPreference(direction int) (Model, tea.Cmd) {
	if m.metadata == nil {
		return m, nil
	}
	m.notice = ""
	switch m.selected {
	case preferenceType:
		m.preferences.Type = cycleDownloadType(m.preferences.Type, downloader.AvailableDownloadTypes(*m.metadata), direction)
	case preferenceQuality:
		if m.preferences.Type == downloader.DownloadVideoWithAudio {
			m.qualityOptions = downloader.QualityOptionsFor(*m.metadata, m.preferences.VideoContainer)
			if len(m.qualityOptions) == 0 {
				m.notice = "No compatible video qualities are available for this container."
			} else {
				m.preferences.Quality = cycleQuality(m.preferences.Quality, m.qualityOptions, direction)
			}
		}
	case preferenceOutput:
		if m.preferences.Type == downloader.DownloadVideoWithAudio {
			m.preferences.VideoContainer = cycleVideoContainer(m.preferences.VideoContainer, direction)
			m.qualityOptions = downloader.QualityOptionsFor(*m.metadata, m.preferences.VideoContainer)
		} else {
			m.preferences.AudioFormat = cycleAudioFormat(m.preferences.AudioFormat, direction)
		}
	case preferenceDestination:
		m.destinationInput.SetValue(m.preferences.Destination)
		m.destinationInput.CursorEnd()
		m.destinationError = ""
		m.screen = destinationEditScreen
		return m, m.destinationInput.Focus()
	case preferenceSubtitles:
		m.toggleSubtitleSource(false)
	case preferenceAutomaticCaptions:
		m.toggleSubtitleSource(true)
	case preferenceSubtitleLanguage:
		m.cycleSubtitleLanguage(direction)
	case preferenceThumbnail:
		m.preferences.SaveThumbnail = !m.preferences.SaveThumbnail
	case preferenceMetadata:
		m.preferences.EmbedMetadata = !m.preferences.EmbedMetadata
	case preferenceRateLimit:
		m.notice = "Change the default speed limit with `mediafetch config`."
	case preferenceReview:
		return m.openReview()
	case preferenceReturnToMetadata:
		m.screen = resultsScreen
		m.selected = 0
	case preferenceCancel:
		return m.returnToWelcome()
	}
	return m, nil
}

func (m *Model) toggleSubtitleSource(automatic bool) {
	if automatic {
		if m.preferences.WriteAutomaticCaptions {
			m.preferences.WriteAutomaticCaptions = false
			if m.preferences.WriteSubtitles {
				m.selectSubtitleLanguage(false)
			}
			return
		}
		for _, option := range m.subtitleOptions {
			if option.Automatic {
				m.preferences.WriteAutomaticCaptions = true
				m.selectSubtitleLanguage(true)
				return
			}
		}
		m.notice = "No automatic captions are available for this media."
		return
	}

	if m.preferences.WriteSubtitles {
		m.preferences.WriteSubtitles = false
		if m.preferences.WriteAutomaticCaptions {
			m.selectSubtitleLanguage(true)
		}
		return
	}
	for _, option := range m.subtitleOptions {
		if option.Manual {
			m.preferences.WriteSubtitles = true
			m.selectSubtitleLanguage(false)
			return
		}
	}
	m.notice = "No manual subtitles are available for this media."
}

func (m *Model) selectSubtitleLanguage(automatic bool) {
	if m.languageAvailable(m.preferences.SubtitleLanguage, automatic) {
		return
	}
	for _, option := range m.subtitleOptions {
		if automatic && option.Automatic || !automatic && option.Manual {
			m.preferences.SubtitleLanguage = option.Code
			return
		}
	}
}

func (m *Model) cycleSubtitleLanguage(direction int) {
	options := make([]string, 0, len(m.subtitleOptions))
	for _, option := range m.subtitleOptions {
		if (m.preferences.WriteSubtitles && option.Manual) ||
			(m.preferences.WriteAutomaticCaptions && option.Automatic) ||
			(!m.preferences.WriteSubtitles && !m.preferences.WriteAutomaticCaptions) {
			options = append(options, option.Code)
		}
	}
	if len(options) == 0 {
		m.notice = "No subtitle languages are available for the selected options."
		return
	}
	m.preferences.SubtitleLanguage = cycleString(m.preferences.SubtitleLanguage, options, direction)
}

func (m Model) languageAvailable(language string, automatic bool) bool {
	for _, option := range m.subtitleOptions {
		if option.Code != language {
			continue
		}
		if automatic {
			return option.Automatic
		}
		return option.Manual
	}
	return false
}

func (m Model) updateDestinationKey(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.destinationError = ""
		m.destinationInput.Blur()
		m.screen = preferencesScreen
		return m, nil
	case "enter":
		destination, err := downloader.ResolveDestination(m.destinationInput.Value())
		if err != nil {
			m.destinationError = sanitizeOutput(err.Error())
			return m, nil
		}
		m.preferences.Destination = destination
		m.destinationError = ""
		m.destinationInput.Blur()
		m.screen = preferencesScreen
		return m, nil
	}
	return m.updateDestinationMessage(msg)
}

func (m Model) updateDestinationMessage(msg tea.Msg) (Model, tea.Cmd) {
	if paste, ok := msg.(tea.PasteMsg); ok {
		paste.Content = sanitizeOutput(paste.Content)
		msg = paste
	}
	var cmd tea.Cmd
	m.destinationInput, cmd = m.destinationInput.Update(msg)
	if m.destinationError != "" {
		m.destinationError = ""
	}
	return m, cmd
}

func (m Model) openReview() (Model, tea.Cmd) {
	m.plan = nil
	m.planError = ""
	m.reviewNotice = ""
	if m.metadata == nil {
		m.planError = "Media metadata is unavailable."
	} else {
		plan, err := downloader.BuildPlan(*m.metadata, m.preferences)
		if err != nil {
			m.planError = sanitizeOutput(err.Error())
		} else {
			m.plan = &plan
		}
	}
	m.screen = reviewScreen
	m.selected = 0
	return m, nil
}

func (m Model) updateReviewKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.screen = preferencesScreen
		m.selected = preferenceReview
		m.reviewNotice = ""
	case "up":
		m.selected = (m.selected + 3) % 4
	case "down":
		m.selected = (m.selected + 1) % 4
	case "enter":
		switch m.selected {
		case 0:
			if m.plan == nil {
				m.reviewNotice = "Resolve the plan issue before continuing."
			} else {
				return m.startDownload()
			}
		case 1:
			m.screen = preferencesScreen
			m.selected = preferenceReview
			m.reviewNotice = ""
		case 2:
			m.screen = resultsScreen
			m.selected = 0
			m.reviewNotice = ""
		case 3:
			return m.returnToWelcome()
		}
	}
	return m, nil
}

func (m Model) preferencesView() string {
	if m.metadata == nil {
		return m.page(m.header("Download preferences"), errorStyle.Render("Media metadata is unavailable."))
	}
	rows := m.preferenceRows()
	if m.compact() {
		row := rows[m.selected]
		return m.page(
			m.header("Download preferences"),
			sectionStyle.Render(titleOrFallback(m.metadata.Title)),
			fmt.Sprintf("Preference %d/%d", m.selected+1, len(rows)),
			selectedStyle.Render("> "+row),
			mutuallyExclusiveNotice(sanitizeOutput(m.notice)),
			mutedStyle.Render("↑/↓ choose  •  ←/→ change  •  Enter edit  •  Esc metadata"),
		)
	}

	lines := []string{
		m.header("Download preferences"),
		sectionStyle.Render(titleOrFallback(m.metadata.Title)),
		"",
		sectionStyle.Render("Download"),
	}
	for i := preferenceType; i <= preferenceDestination; i++ {
		lines = append(lines, m.preferenceRow(i, rows[i]))
	}
	lines = append(lines, "", sectionStyle.Render("Additional options"))
	for i := preferenceSubtitles; i <= preferenceRateLimit; i++ {
		if i == preferenceThumbnail {
			lines = append(lines, "")
		}
		lines = append(lines, m.preferenceRow(i, rows[i]))
	}
	lines = append(lines, "", sectionStyle.Render("Actions"))
	for i := preferenceReview; i < preferenceCount; i++ {
		lines = append(lines, m.preferenceRow(i, rows[i]))
	}
	if m.notice != "" {
		lines = append(lines, "", errorStyle.Render(sanitizeOutput(m.notice)))
	}
	lines = append(lines, "", mutedStyle.Render("↑/↓ choose  •  ←/→ change  •  Enter edit  •  Esc metadata"))
	return m.page(lines...)
}

func (m Model) preferenceRows() []string {
	downloadType := "Video with audio"
	if m.preferences.Type == downloader.DownloadAudioOnly {
		downloadType = "Audio only"
	}
	quality := m.preferences.Quality.Label()
	if m.preferences.Type == downloader.DownloadAudioOnly {
		quality = "Not applicable"
	} else if !containsQuality(m.qualityOptions, m.preferences.Quality) {
		quality += " (unavailable for this container)"
	}
	output := "Video: " + strings.ToUpper(string(m.preferences.VideoContainer))
	if m.preferences.Type == downloader.DownloadAudioOnly {
		output = "Audio: " + audioFormatLabel(m.preferences.AudioFormat)
	}
	language := "Not selected"
	if m.preferences.SubtitleLanguage != "" {
		language = m.preferences.SubtitleLanguage
	}
	speedLimit := m.preferences.RateLimit
	if speedLimit == "" {
		speedLimit = "Unlimited"
	}
	return []string{
		"Download type: " + downloadType,
		"Video quality: " + quality,
		"Output format: " + output,
		"Destination: " + m.preferences.Destination,
		"Manual subtitles: " + enabledLabel(m.preferences.WriteSubtitles),
		"Automatic captions: " + enabledLabel(m.preferences.WriteAutomaticCaptions),
		"Subtitle language: " + language,
		"Save thumbnail: " + enabledLabel(m.preferences.SaveThumbnail),
		"Embed metadata: " + enabledLabel(m.preferences.EmbedMetadata),
		"Speed limit: " + speedLimit,
		"Review download plan",
		"Return to metadata",
		"Cancel and return to welcome",
	}
}

func (m Model) preferenceRow(index int, text string) string {
	text = sanitizeOutput(text)
	if index == m.selected {
		return selectedStyle.Render("> " + text)
	}
	if index >= preferenceSubtitles && index <= preferenceRateLimit {
		return mutedStyle.Render("  " + text)
	}
	return normalStyle.Render("  " + text)
}

func (m Model) destinationView() string {
	lines := []string{
		m.header("Destination directory"),
		subtitleStyle.Render("Use an absolute path or a path beginning with ~."),
		"",
		sanitizedInputView(m.destinationInput),
	}
	if m.destinationError != "" {
		lines = append(lines, errorStyle.Render(sanitizeOutput(m.destinationError)))
	}
	lines = append(lines, "", mutedStyle.Render("Enter save  •  Esc cancel  •  Ctrl+C quit"))
	return m.page(lines...)
}

func (m Model) reviewView() string {
	lines := []string{m.header("Download review")}
	if m.metadata != nil {
		lines = append(lines, sectionStyle.Render("Title"), normalStyle.Render(titleOrFallback(m.metadata.Title)))
	}
	if m.planError != "" {
		lines = append(lines, "", errorStyle.Render(sanitizeOutput(m.planError)))
	} else if m.plan != nil {
		lines = append(lines,
			fmt.Sprintf("Quality: %s", sanitizeOutput(m.plan.SelectedQuality)),
			fmt.Sprintf("Output: %s", sanitizeOutput(strings.ToUpper(m.plan.ExpectedOutputFormat))),
			fmt.Sprintf("Source download size: %s", m.plan.EstimatedDownloadSize.Label()),
			fmt.Sprintf("Destination: %s", sanitizeOutput(m.plan.Destination)),
			"Additional options: "+sanitizeOutput(m.enabledOptions()),
		)
		if m.plan.RequiresTranscoding {
			lines = append(lines, errorStyle.Render("Audio conversion required; final output size is unknown."))
		} else if m.plan.RequiresRemux || m.plan.RequiresExtraction {
			lines = append(lines, subtitleStyle.Render("Muxing or extraction may require FFmpeg; no re-encoding is planned."))
		}
		if len(m.plan.Warnings) > 0 {
			lines = append(lines, "", sectionStyle.Render("Warnings"))
			for _, warning := range m.plan.Warnings {
				lines = append(lines, "• "+sanitizeOutput(warning))
			}
		}
		lines = append(lines, "", sectionStyle.Render("Command preview"), normalStyle.Render(sanitizeOutput(m.plan.Preview)))
	}
	if m.reviewNotice != "" {
		lines = append(lines, "", selectedStyle.Render(sanitizeOutput(m.reviewNotice)))
	}
	lines = append(lines, "", sectionStyle.Render("Actions"))
	lines = append(lines, m.menu([]string{"Confirm download", "Edit preferences", "Return to metadata", "Cancel and return to welcome"})...)
	lines = append(lines, "", mutedStyle.Render("↑/↓ navigate  •  Enter select  •  Esc edit preferences"))
	return m.page(lines...)
}

func (m Model) enabledOptions() string {
	var enabled []string
	if m.preferences.WriteSubtitles {
		enabled = append(enabled, "subtitles "+m.preferences.SubtitleLanguage)
	}
	if m.preferences.WriteAutomaticCaptions {
		enabled = append(enabled, "automatic captions "+m.preferences.SubtitleLanguage)
	}
	if m.preferences.SaveThumbnail {
		enabled = append(enabled, "thumbnail")
	}
	if m.preferences.EmbedMetadata {
		enabled = append(enabled, "metadata")
	}
	if m.preferences.RateLimit != "" {
		enabled = append(enabled, "speed limit "+m.preferences.RateLimit)
	}
	if len(enabled) == 0 {
		return "None"
	}
	return strings.Join(enabled, ", ")
}

func cycleDownloadType(current downloader.DownloadType, options []downloader.DownloadType, direction int) downloader.DownloadType {
	values := make([]string, len(options))
	for i, option := range options {
		values[i] = string(option)
	}
	return downloader.DownloadType(cycleString(string(current), values, direction))
}

func cycleVideoContainer(current downloader.VideoContainer, direction int) downloader.VideoContainer {
	options := []downloader.VideoContainer{downloader.ContainerMP4, downloader.ContainerMKV, downloader.ContainerWebM}
	index := indexOf(options, current)
	return options[cycleIndex(index, len(options), direction)]
}

func cycleAudioFormat(current downloader.AudioFormat, direction int) downloader.AudioFormat {
	options := []downloader.AudioFormat{downloader.AudioMP3, downloader.AudioOpus, downloader.AudioM4A, downloader.AudioWAV, downloader.AudioBest}
	index := indexOf(options, current)
	return options[cycleIndex(index, len(options), direction)]
}

func cycleQuality(current downloader.Quality, options []downloader.Quality, direction int) downloader.Quality {
	index := indexOf(options, current)
	return options[cycleIndex(index, len(options), direction)]
}

func cycleString(current string, options []string, direction int) string {
	if len(options) == 0 {
		return current
	}
	index := indexOf(options, current)
	return options[cycleIndex(index, len(options), direction)]
}

func cycleIndex(current, length, direction int) int {
	if length == 0 {
		return 0
	}
	if current < 0 {
		if direction < 0 {
			return length - 1
		}
		return 0
	}
	return (current + direction + length) % length
}

func indexOf[T comparable](values []T, target T) int {
	for i, value := range values {
		if value == target {
			return i
		}
	}
	return -1
}

func containsQuality(options []downloader.Quality, target downloader.Quality) bool {
	return indexOf(options, target) >= 0
}

func audioFormatLabel(format downloader.AudioFormat) string {
	if format == downloader.AudioBest {
		return "Best/original"
	}
	return strings.ToUpper(string(format))
}

func enabledLabel(enabled bool) string {
	if enabled {
		return "On"
	}
	return "Off"
}

func mutuallyExclusiveNotice(value string) string {
	if value == "" {
		return ""
	}
	return errorStyle.Render(value)
}
