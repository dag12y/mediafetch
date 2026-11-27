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
	if !strings.Contains(model.View().Content, "available in M2") {
		t.Error("Continue did not show its M2 placeholder")
	}
	model.selected = 1
	model, _ = pressKey(t, model, tea.KeyEnter)
	if model.screen != urlInputScreen || model.input.Value() != "" {
		t.Errorf("Inspect another state = screen %v input %q", model.screen, model.input.Value())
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
