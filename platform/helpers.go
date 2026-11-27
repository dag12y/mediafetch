package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/dag12y/mediafetch/internal/downloader"
)

const (
	commandTimeout = 3 * time.Second
	maxOutputSize  = 64 * 1024
	maxClipboard   = 4096
)

// Runner executes a program with separate arguments and returns bounded output.
type Runner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}

// LookupFunc locates an executable on PATH.
type LookupFunc func(string) (string, error)

// Helpers provides optional Linux desktop integrations. Nothing reads the
// clipboard or contacts desktop tools unless the corresponding method is called.
type Helpers struct {
	runner   Runner
	lookPath LookupFunc
	getenv   func(string) string
}

// New creates helpers backed by os/exec and the current process environment.
func New() *Helpers {
	return NewWith(execRunner{}, exec.LookPath, func(name string) string {
		return strings.TrimSpace(os.Getenv(name))
	})
}

// NewWith allows command execution and environment lookup to be substituted.
// It is primarily useful for deterministic tests.
func NewWith(runner Runner, lookPath LookupFunc, getenv func(string) string) *Helpers {
	if runner == nil {
		runner = execRunner{}
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return &Helpers{runner: runner, lookPath: lookPath, getenv: getenv}
}

// Tool describes the availability of an optional desktop utility.
type Tool struct {
	Name      string
	Path      string
	Available bool
}

// Desktop describes desktop-session information inferred from environment variables.
type Desktop struct {
	CurrentDesktop string
	Session        string
	Hyprland       bool
	Omarchy        bool
}

// Diagnostics reports optional tools and desktop-session information.
type Diagnostics struct {
	Tools   []Tool
	Desktop Desktop
}

// Detect reports the availability of optional helpers without executing them.
func (h *Helpers) Detect() Diagnostics {
	tools := []string{
		"wl-paste", "xclip", "xsel", "notify-send", "xdg-open",
		"ghostty", "foot", "kitty", "alacritty", "wezterm", "gnome-terminal", "x-terminal-emulator",
	}
	result := Diagnostics{
		Tools: make([]Tool, 0, len(tools)),
		Desktop: Desktop{
			CurrentDesktop: h.getenv("XDG_CURRENT_DESKTOP"),
			Session:        h.getenv("DESKTOP_SESSION"),
		},
	}
	signature := h.getenv("HYPRLAND_INSTANCE_SIGNATURE")
	result.Desktop.Hyprland = strings.Contains(strings.ToLower(result.Desktop.CurrentDesktop), "hyprland") ||
		strings.Contains(strings.ToLower(result.Desktop.Session), "hyprland") ||
		signature != ""
	result.Desktop.Omarchy = h.getenv("OMARCHY") != "" || h.getenv("OMARCHY_PATH") != "" ||
		strings.Contains(strings.ToLower(result.Desktop.CurrentDesktop), "omarchy") ||
		strings.Contains(strings.ToLower(result.Desktop.Session), "omarchy")
	for _, name := range tools {
		path, err := h.lookPath(name)
		result.Tools = append(result.Tools, Tool{Name: name, Path: path, Available: err == nil})
	}
	return result
}

type clipboardCommand struct {
	name string
	args []string
}

var clipboardCommands = []clipboardCommand{
	{name: "wl-paste", args: []string{"--no-newline"}},
	{name: "xclip", args: []string{"-selection", "clipboard", "-o"}},
	{name: "xsel", args: []string{"--clipboard", "--output"}},
}

// ClipboardURL explicitly reads the desktop clipboard, then validates it as a
// single HTTP(S) URL. Wayland's wl-paste is preferred over X11 tools.
func (h *Helpers) ClipboardURL() (string, error) {
	var failures []string
	for _, command := range clipboardCommands {
		path, err := h.lookPath(command.name)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		output, runErr := h.runner.Run(ctx, path, command.args...)
		cancel()
		if runErr != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", command.name, runErr))
			continue
		}

		value := strings.TrimSpace(string(output))
		if value == "" {
			return "", errors.New("clipboard is empty")
		}
		if len(value) > maxClipboard {
			return "", fmt.Errorf("clipboard URL exceeds %d bytes", maxClipboard)
		}
		if strings.ContainsAny(value, "\r\n") {
			return "", errors.New("clipboard must contain a single URL")
		}
		return downloader.ValidateURL(value)
	}
	if len(failures) != 0 {
		return "", fmt.Errorf("could not read clipboard (%s)", strings.Join(failures, "; "))
	}
	return "", errors.New("no clipboard reader found; install wl-clipboard, xclip, or xsel")
}

// Notify sends an optional desktop notification using notify-send.
func (h *Helpers) Notify(title, message string) error {
	if strings.TrimSpace(title) == "" || strings.HasPrefix(strings.TrimSpace(title), "-") ||
		hasControlCharacters(title) || hasControlCharacters(message) {
		return errors.New("notification title or message is invalid")
	}
	path, err := h.lookPath("notify-send")
	if err != nil {
		return errors.New("notify-send is not installed")
	}
	_, err = h.run(path, "--app-name=MediaFetch", "--", title, message)
	return err
}

// OpenFile asks xdg-open to open a file using the desktop's configured handler.
func (h *Helpers) OpenFile(path string) error {
	return h.open(path)
}

// OpenFolder asks xdg-open to open a folder using the desktop's configured handler.
func (h *Helpers) OpenFolder(path string) error {
	return h.open(path)
}

func (h *Helpers) open(target string) error {
	if target == "" || !filepath.IsAbs(target) || filepath.Clean(target) != target || hasControlCharacters(target) {
		return errors.New("path must be a clean absolute path without control characters")
	}

	path, err := h.lookPath("xdg-open")
	if err != nil {
		return errors.New("xdg-open is not installed")
	}
	_, err = h.run(path, target)
	return err
}

func hasControlCharacters(value string) bool {
	for _, character := range value {
		if unicode.IsControl(character) {
			return true
		}
	}
	return false
}

// Command is an executable and its argv, suitable for direct os/exec use.
type Command struct {
	Path string
	Args []string
}

type terminal struct {
	name string
	args []string
}

var terminals = []terminal{
	{name: "ghostty", args: []string{"-e"}},
	{name: "foot", args: []string{"-e"}},
	{name: "kitty"},
	{name: "alacritty", args: []string{"-e"}},
	{name: "wezterm", args: []string{"start", "--"}},
	{name: "gnome-terminal", args: []string{"--"}},
	{name: "x-terminal-emulator", args: []string{"-e"}},
}

// MediaFetchCommand selects a terminal and builds a direct argv invocation.
// The URL is validated and retained as exactly one argument after --url.
func (h *Helpers) MediaFetchCommand(mediafetchPath, rawURL string) (Command, error) {
	target, err := downloader.ValidateURL(rawURL)
	if err != nil {
		return Command{}, err
	}
	if strings.TrimSpace(mediafetchPath) == "" {
		return Command{}, errors.New("mediafetch executable path must not be empty")
	}
	for _, terminal := range terminals {
		path, err := h.lookPath(terminal.name)
		if err != nil {
			continue
		}
		args := append([]string(nil), terminal.args...)
		args = append(args, mediafetchPath, "--url", target)
		return Command{Path: path, Args: args}, nil
	}
	return Command{}, errors.New("no supported terminal found; install Ghostty or another supported terminal")
}

func (h *Helpers) run(path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	return h.runner.Run(ctx, path, args...)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	var stdout, stderr cappedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			return stdout.Bytes(), fmt.Errorf("command timed out: %w", ctx.Err())
		}
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, detail)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

type cappedBuffer struct {
	buffer bytes.Buffer
}

func (b *cappedBuffer) Write(value []byte) (int, error) {
	remaining := maxOutputSize - b.buffer.Len()
	if remaining > 0 {
		if len(value) > remaining {
			_, _ = b.buffer.Write(value[:remaining])
		} else {
			_, _ = b.buffer.Write(value)
		}
	}
	return len(value), nil
}

func (b *cappedBuffer) Bytes() []byte {
	return b.buffer.Bytes()
}

func (b *cappedBuffer) String() string {
	return b.buffer.String()
}
