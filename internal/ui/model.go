package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/dag12y/mediafetch/internal/downloader"
)

type screen int

const (
	welcomeScreen screen = iota
	placeholderScreen
)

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

// Model is the state for the M0 welcome interface.
type Model struct {
	version      string
	dependencies []downloader.Dependency
	selected     int
	screen       screen
}

func NewModel(version string, dependencies []downloader.Dependency) Model {
	return Model{
		version:      version,
		dependencies: dependencies,
	}
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}

	switch keyMsg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		if m.screen == placeholderScreen {
			m.screen = welcomeScreen
			return m, nil
		}
		return m, tea.Quit
	}

	if m.screen == placeholderScreen {
		return m, nil
	}

	switch keyMsg.String() {
	case "up":
		m.selected = (m.selected + 1) % 2
	case "down":
		m.selected = (m.selected + 1) % 2
	case "enter":
		if m.selected == 0 {
			m.screen = placeholderScreen
			return m, nil
		}
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) View() tea.View {
	var content string
	if m.screen == placeholderScreen {
		content = m.placeholderView()
	} else {
		content = m.welcomeView()
	}
	return tea.NewView(content)
}

func (m Model) welcomeView() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("MediaFetch"))
	b.WriteString("  ")
	b.WriteString(mutedStyle.Render(m.version))
	b.WriteString("\n")
	b.WriteString(subtitleStyle.Render("A simpler way to download video and audio."))
	b.WriteString("\n\n")

	b.WriteString(sectionStyle.Render("Dependencies"))
	b.WriteString("\n")
	for _, dep := range m.dependencies {
		if dep.Message == "" && dep.Version != "" {
			b.WriteString(selectedStyle.Render("● "))
			b.WriteString(fmt.Sprintf("%-8s %s\n", dep.Name, dep.Version))
			continue
		}
		b.WriteString(errorStyle.Render("○ "))
		b.WriteString(fmt.Sprintf("%-8s %s\n", dep.Name, dep.Message))
	}

	b.WriteString("\n")
	b.WriteString(sectionStyle.Render("Menu"))
	b.WriteString("\n")
	options := []string{"Start download", "Exit"}
	for i, option := range options {
		if i == m.selected {
			b.WriteString(selectedStyle.Render("> " + option))
		} else {
			b.WriteString(normalStyle.Render("  " + option))
		}
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(mutedStyle.Render("↑/↓ navigate  •  Enter select  •  Esc / Ctrl+C quit"))
	return b.String()
}

func (m Model) placeholderView() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Start download"))
	b.WriteString("\n\n")
	b.WriteString(subtitleStyle.Render("The download workflow is not available in this foundation release."))
	b.WriteString("\n\n")
	b.WriteString(mutedStyle.Render("Press Esc to return to the welcome screen."))
	return b.String()
}
