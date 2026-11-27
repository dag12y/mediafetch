package ui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/dag12y/mediafetch/internal/downloader"
)

type fakeInspector struct {
	metadata downloader.Metadata
	err      error
}

func (f fakeInspector) Inspect(context.Context, string) (downloader.Metadata, error) {
	return f.metadata, f.err
}

func TestWelcomeAndURLInputNavigation(t *testing.T) {
	model := newTestModel()
	view := model.View().Content
	for _, want := range []string{"MediaFetch", "Dependencies", "yt-dlp", "Start download", "Exit"} {
		if !strings.Contains(view, want) {
			t.Errorf("welcome view missing %q:\n%s", want, view)
		}
	}

	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != urlInputScreen {
		t.Fatalf("screen after Start download = %v, want URL input", model.screen)
	}
	if !strings.Contains(model.View().Content, "example.com/media") {
		t.Error("URL input view does not show the URL placeholder")
	}

	model.input.SetValue("not a URL")
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != urlInputScreen || model.urlError == "" {
		t.Fatal("invalid URL did not produce an inline error")
	}

	model, _ = pressKey(t, model, tea.KeyEscape)
	if model.screen != welcomeScreen {
		t.Fatalf("screen after Escape = %v, want welcome", model.screen)
	}
}

func TestNewModelWithURLOpensPrefilledURLInput(t *testing.T) {
	model := NewModelWithURL("test", nil, "https://media.example/watch")
	if model.screen != urlInputScreen {
		t.Fatalf("screen = %v, want URL input", model.screen)
	}
	if got := model.input.Value(); got != "https://media.example/watch" {
		t.Fatalf("initial URL = %q", got)
	}
}

func TestSettingsScreenShowsDefaultsAndReturnsHome(t *testing.T) {
	model := newTestModel()
	model.SetDefaultPreferences(downloader.Preferences{
		Type: downloader.DownloadVideoWithAudio, Quality: downloader.Quality{BestAvailable: true, MaxHeight: 1080},
		VideoContainer: downloader.ContainerMP4, AudioFormat: downloader.AudioMP3,
		Destination: "/home/test/Media", EmbedMetadata: true,
	})
	model.selected = 2
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != settingsScreen {
		t.Fatalf("screen = %v, want settings", model.screen)
	}
	view := model.View().Content
	for _, want := range []string{"Settings", "Best available up to 1080p", "/home/test/Media", "mediafetch config set"} {
		if !strings.Contains(view, want) {
			t.Errorf("settings view missing %q:\n%s", want, view)
		}
	}
	model, _ = pressKey(t, model, tea.KeyEscape)
	if model.screen != welcomeScreen {
		t.Fatalf("screen after Escape = %v, want welcome", model.screen)
	}
}

func TestWelcomeClipboardActionPrefillsURLWithoutAutoSubmitting(t *testing.T) {
	model := newTestModel()
	model.SetClipboardFetcher(func() (string, error) {
		return "https://media.example/clipboard", nil
	})
	model.selected = 1
	model, cmd := pressKey(t, model, tea.KeyEnter)
	if model.screen != welcomeScreen || cmd == nil {
		t.Fatal("clipboard action blocked or navigated before completing")
	}
	message := runTestCommand(t, cmd)
	model, _ = updateModel(t, model, receiveMessage(t, message))
	if model.screen != urlInputScreen || model.input.Value() != "https://media.example/clipboard" {
		t.Fatalf("clipboard result state = screen %v URL %q", model.screen, model.input.Value())
	}
}

func TestInspectionUsesConfiguredAtMostQualityDefault(t *testing.T) {
	model := newTestModel()
	model.screen = fetchingScreen
	model.requestID = 9
	model.SetDefaultPreferences(downloader.Preferences{
		Type:           downloader.DownloadVideoWithAudio,
		Quality:        downloader.Quality{BestAvailable: true, MaxHeight: 1080},
		VideoContainer: downloader.ContainerMP4,
		Destination:    "/tmp/media",
	})
	metadata := downloader.Metadata{
		Title:       "Example",
		OriginalURL: "https://media.example/watch",
		Formats: []downloader.Format{
			{ID: "video-720", Extension: "mp4", Height: 720, VideoCodec: "avc1", AudioCodec: "none"},
			{ID: "video-1440", Extension: "mp4", Height: 1440, VideoCodec: "avc1", AudioCodec: "none"},
			{ID: "audio", Extension: "m4a", VideoCodec: "none", AudioCodec: "aac"},
		},
	}
	model, _ = updateModel(t, model, metadataResultMsg{requestID: 9, metadata: metadata})
	if !model.preferences.Quality.BestAvailable || model.preferences.Quality.MaxHeight != 1080 {
		t.Fatalf("configured quality default = %#v", model.preferences.Quality)
	}
	if !containsQuality(model.qualityOptions, model.preferences.Quality) {
		t.Fatalf("configured quality default is absent from options: %#v", model.qualityOptions)
	}
}

func TestInspectionFlowAndResultsActions(t *testing.T) {
	model := newTestModel()
	model.inspector = fakeInspector{}
	model, _ = pressKey(t, model, tea.KeyEnter)
	model.input.SetValue("  https://media.example/watch?id=42  ")
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != fetchingScreen || model.targetURL != "https://media.example/watch?id=42" {
		t.Fatalf("valid submit state = screen %v URL %q", model.screen, model.targetURL)
	}

	result := downloader.Metadata{
		ID:        "42",
		Title:     "A very long media title for layout tests",
		Uploader:  "Example Channel",
		Extractor: "Example",
		Duration:  floatPointer(125),
		Formats: []downloader.Format{
			{Height: 1080, VideoCodec: "avc1", AudioCodec: "none"},
			{VideoCodec: "none", AudioCodec: "aac"},
		},
		Subtitles:         map[string][]downloader.Subtitle{"en": {{}}},
		AutomaticCaptions: map[string][]downloader.Subtitle{"fr": {{}}},
	}
	model, _ = updateModel(t, model, metadataResultMsg{requestID: model.requestID, metadata: result})
	if model.screen != resultsScreen {
		t.Fatalf("result screen = %v, want results", model.screen)
	}
	view := model.View().Content
	for _, want := range []string{
		"A very long media title",
		"Example Channel",
		"Example",
		"2:05",
		"1080p",
		"Subtitles",
		"Continue",
		"Inspect another URL",
		"Return to welcome",
		"Exit",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("results view missing %q:\n%s", want, view)
		}
	}

	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != preferencesScreen || !strings.Contains(model.View().Content, "Download preferences") {
		t.Fatal("Continue did not open download preferences")
	}
	model, _ = pressKey(t, model, tea.KeyEscape)
	model.selected = 1
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != urlInputScreen || model.input.Value() != "" {
		t.Errorf("Inspect another state = screen %v input %q", model.screen, model.input.Value())
	}
}

func TestPreferencesReviewNavigationAndPreservation(t *testing.T) {
	model := newTestModel()
	metadata, err := downloader.ParseMetadata([]byte(`{
		"id":"42",
		"title":"Example media",
		"original_url":"https://media.example/watch?id=42",
		"formats":[
			{"format_id":"combined-720","ext":"mp4","height":720,"vcodec":"avc1","acodec":"aac"},
			{"format_id":"video-1080","ext":"webm","height":1080,"vcodec":"vp9","acodec":"none"},
			{"format_id":"audio","ext":"m4a","vcodec":"none","acodec":"aac"}
		],
		"subtitles":{"en":[{"ext":"vtt"}]},
		"automatic_captions":{"es":[{"ext":"vtt"}]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	preferences, err := downloader.DefaultPreferences(metadata)
	if err != nil {
		t.Fatal(err)
	}
	model.metadata = &metadata
	model.preferences = preferences
	model.preferencesReady = true
	model.qualityOptions = downloader.QualityOptionsFor(metadata, preferences.VideoContainer)
	model.subtitleOptions = downloader.AvailableSubtitleLanguages(metadata)
	model.screen = resultsScreen

	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != preferencesScreen || model.preferences.Quality != (downloader.Quality{Height: 720}) {
		t.Fatalf("initial preference state = screen %v, quality %#v", model.screen, model.preferences.Quality)
	}
	model.selected = preferenceQuality
	model, _ = pressKey(t, model, tea.KeyRight)
	if !model.preferences.Quality.BestAvailable {
		t.Fatalf("quality selection = %#v, want Best available", model.preferences.Quality)
	}

	model.selected = preferenceReview
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != reviewScreen || model.plan == nil || !strings.Contains(model.View().Content, "720p") {
		t.Fatalf("review state = screen %v plan %#v", model.screen, model.plan)
	}
	model.selected = 1
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != preferencesScreen || !model.preferences.Quality.BestAvailable {
		t.Fatal("editing preferences did not preserve the quality selection")
	}

	model.selected = preferenceDestination
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != destinationEditScreen {
		t.Fatal("destination action did not open the path editor")
	}
	model, _ = updateModel(t, model, tea.PasteMsg{Content: "~/Media Fetch"})
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != preferencesScreen || !strings.HasSuffix(model.preferences.Destination, "Media Fetch") {
		t.Fatalf("destination edit state = screen %v destination %q", model.screen, model.preferences.Destination)
	}

	model.selected = preferenceReview
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.plan == nil || model.plan.Destination != model.preferences.Destination || !model.preferences.Quality.BestAvailable {
		t.Fatalf("review did not preserve updated preferences: plan %#v prefs %#v", model.plan, model.preferences)
	}
	model.selected = 0
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != downloadErrorScreen || !strings.Contains(model.downloadError, "executor") {
		t.Errorf("confirm without an executor state = screen %v error %q", model.screen, model.downloadError)
	}
	model.selected = 2
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != resultsScreen {
		t.Errorf("Return to metadata screen = %v", model.screen)
	}
}

func TestPreferencesHandleUnavailableOptionsAndWelcomeExit(t *testing.T) {
	model := newTestModel()
	metadata := downloader.Metadata{
		Title:       "Audio only",
		OriginalURL: "https://media.example/audio",
		Formats:     []downloader.Format{{ID: "audio", VideoCodec: "none", AudioCodec: "opus"}},
	}
	preferences, err := downloader.DefaultPreferences(metadata)
	if err != nil {
		t.Fatal(err)
	}
	model.metadata = &metadata
	model.preferences = preferences
	model.preferencesReady = true
	model.subtitleOptions = nil
	model.screen = preferencesScreen
	model.selected = preferenceSubtitles
	model, _ = pressKey(t, model, tea.KeyRight)
	if model.preferences.WriteSubtitles || model.notice == "" {
		t.Error("unavailable subtitle option was enabled without a message")
	}
	model.selected = preferenceCancel
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != welcomeScreen || model.metadata != nil {
		t.Errorf("cancel action state = screen %v metadata %v", model.screen, model.metadata)
	}
}

func TestPastedURLIsInsertedAndSubmitted(t *testing.T) {
	model := newTestModel()
	model.inspector = fakeInspector{}
	model, _ = pressKey(t, model, tea.KeyEnter)
	model, _ = updateModel(t, model, tea.PasteMsg{Content: "  https://media.example/watch?id=pasted  \n"})
	if strings.TrimSpace(model.input.Value()) != "https://media.example/watch?id=pasted" {
		t.Fatalf("pasted input = %q", model.input.Value())
	}

	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != fetchingScreen || model.targetURL != "https://media.example/watch?id=pasted" {
		t.Fatalf("pasted URL submit state = screen %v URL %q", model.screen, model.targetURL)
	}
}

func TestRecoverableErrorCanEditOrRetry(t *testing.T) {
	model := newTestModel()
	model.targetURL = "https://media.example/watch"
	model.input.SetValue(model.targetURL)
	model.screen = fetchingScreen
	model.requestID = 7
	model, _ = updateModel(t, model, metadataResultMsg{
		requestID: 7,
		err:       errors.New("media is unavailable"),
	})
	if model.screen != errorScreen || !strings.Contains(model.View().Content, "media is unavailable") {
		t.Fatal("inspection failure did not show a recoverable error")
	}
	model.selected = 1
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != urlInputScreen || model.input.Value() != model.targetURL {
		t.Fatal("Edit URL did not return to the existing URL")
	}
}

func TestCancelledInspectionIgnoresStaleResult(t *testing.T) {
	model := newTestModel()
	model.screen = fetchingScreen
	model.requestID = 3
	cancelled := false
	model.cancelFetch = func() { cancelled = true }

	model, _ = pressKey(t, model, tea.KeyEscape)
	if model.screen != urlInputScreen || !cancelled {
		t.Fatal("Escape did not cancel and return to URL input")
	}
	model, _ = updateModel(t, model, metadataResultMsg{
		requestID: 3,
		metadata:  downloader.Metadata{Title: "stale result"},
	})
	if model.screen != urlInputScreen || model.metadata != nil {
		t.Fatal("stale metadata changed the current screen")
	}
}

func TestSmallTerminalAndLongTitle(t *testing.T) {
	model := newTestModel()
	model.width = 24
	model.height = 8
	model.screen = resultsScreen
	model.metadata = &downloader.Metadata{
		Title: "A media title that is much longer than a narrow terminal window",
	}
	view := model.View().Content
	if !strings.Contains(view, "much longer") || !strings.Contains(view, "Media details") {
		t.Errorf("narrow results view omitted content:\n%s", view)
	}
}

func newTestModel() Model {
	return NewModel("0.1.0-dev", []downloader.Dependency{
		{Name: "yt-dlp", Version: "2026.10.26"},
	})
}

func pressKey(t *testing.T, model Model, key rune) (Model, tea.Cmd) {
	t.Helper()
	return updateModel(t, model, tea.KeyPressMsg(tea.Key{Code: key}))
}

func updateModel(t *testing.T, model Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	updated, cmd := model.Update(msg)
	result, ok := updated.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want Model", updated)
	}
	return result, cmd
}

func floatPointer(value float64) *float64 {
	return &value
}
