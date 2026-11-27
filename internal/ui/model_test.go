package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/dag12y/mediafetch/internal/downloader"
)

func TestWelcomeViewShowsOptionsAndDependencies(t *testing.T) {
	model := NewModel("0.1.0-dev", []downloader.Dependency{
		{Name: "yt-dlp", Version: "2026.10.26"},
		{Name: "FFmpeg", Message: "not found on PATH; install FFmpeg"},
	})
	view := model.View().Content
	for _, want := range []string{"MediaFetch", "Dependencies", "yt-dlp", "2026.10.26", "FFmpeg", "Start download", "Exit", "Ctrl+C"} {
		if !strings.Contains(view, want) {
			t.Errorf("welcome view missing %q:\n%s", want, view)
		}
	}
}

func TestMenuNavigationAndPlaceholder(t *testing.T) {
	model := NewModel("0.1.0-dev", nil)
	model, _ = updateModel(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	if model.selected != 1 {
		t.Fatalf("selection after down = %d, want 1", model.selected)
	}

	model, _ = updateModel(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}))
	if model.selected != 0 {
		t.Fatalf("selection after up = %d, want 0", model.selected)
	}
	model, _ = updateModel(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if !strings.Contains(model.View().Content, "not available") {
		t.Fatal("selecting Start download did not show the M0 placeholder")
	}
	model, _ = updateModel(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if !strings.Contains(model.View().Content, "Dependencies") {
		t.Fatal("Escape did not return to the welcome screen")
	}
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
