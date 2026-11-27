package platform

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeRunner struct {
	outputs map[string][]byte
	errors  map[string]error
	calls   []call
}

type call struct {
	path string
	args []string
}

func (r *fakeRunner) Run(ctx context.Context, path string, args ...string) ([]byte, error) {
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > commandTimeout {
		return nil, errors.New("command did not have a bounded deadline")
	}
	r.calls = append(r.calls, call{path: path, args: append([]string(nil), args...)})
	return r.outputs[path], r.errors[path]
}

func helperForTest(runner Runner, available map[string]string, env map[string]string) *Helpers {
	return NewWith(runner, func(name string) (string, error) {
		path, ok := available[name]
		if !ok {
			return "", errors.New("not found")
		}
		return path, nil
	}, func(name string) string { return env[name] })
}

func TestClipboardURLPrefersWaylandReader(t *testing.T) {
	runner := &fakeRunner{outputs: map[string][]byte{
		"/bin/wl-paste": []byte("  https://media.example/watch?id=7 \n"),
		"/bin/xclip":    []byte("https://wrong.example/"),
	}}
	helpers := helperForTest(runner, map[string]string{
		"wl-paste": "/bin/wl-paste",
		"xclip":    "/bin/xclip",
		"xsel":     "/bin/xsel",
	}, nil)

	got, err := helpers.ClipboardURL()
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://media.example/watch?id=7" {
		t.Fatalf("ClipboardURL() = %q", got)
	}
	want := []call{{path: "/bin/wl-paste", args: []string{"--no-newline"}}}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Fatalf("calls = %#v, want %#v", runner.calls, want)
	}
}

func TestClipboardURLFallsBackAfterCommandFailure(t *testing.T) {
	runner := &fakeRunner{
		errors:  map[string]error{"/bin/wl-paste": errors.New("unavailable")},
		outputs: map[string][]byte{"/bin/xclip": []byte("https://media.example/")},
	}
	helpers := helperForTest(runner, map[string]string{
		"wl-paste": "/bin/wl-paste",
		"xclip":    "/bin/xclip",
		"xsel":     "/bin/xsel",
	}, nil)

	got, err := helpers.ClipboardURL()
	if err != nil || got != "https://media.example/" {
		t.Fatalf("ClipboardURL() = %q, %v", got, err)
	}
	want := []call{
		{path: "/bin/wl-paste", args: []string{"--no-newline"}},
		{path: "/bin/xclip", args: []string{"-selection", "clipboard", "-o"}},
	}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Fatalf("calls = %#v, want %#v", runner.calls, want)
	}
}

func TestClipboardURLUsesXselAsLastFallback(t *testing.T) {
	runner := &fakeRunner{
		errors: map[string]error{
			"/bin/wl-paste": errors.New("unavailable"),
			"/bin/xclip":    errors.New("unavailable"),
		},
		outputs: map[string][]byte{"/bin/xsel": []byte("https://media.example/")},
	}
	helpers := helperForTest(runner, map[string]string{
		"wl-paste": "/bin/wl-paste",
		"xclip":    "/bin/xclip",
		"xsel":     "/bin/xsel",
	}, nil)
	if got, err := helpers.ClipboardURL(); err != nil || got != "https://media.example/" {
		t.Fatalf("ClipboardURL() = %q, %v", got, err)
	}
	want := []call{
		{path: "/bin/wl-paste", args: []string{"--no-newline"}},
		{path: "/bin/xclip", args: []string{"-selection", "clipboard", "-o"}},
		{path: "/bin/xsel", args: []string{"--clipboard", "--output"}},
	}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Fatalf("calls = %#v, want %#v", runner.calls, want)
	}
}

func TestClipboardURLRejectsInvalidOrMultilineText(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   string
	}{
		{name: "non-http scheme", output: "file:///etc/passwd", want: "http:// or https://"},
		{name: "multiline", output: "https://media.example/\nhttps://other.example/", want: "single URL"},
		{name: "empty", output: " \n", want: "clipboard is empty"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runner := &fakeRunner{outputs: map[string][]byte{"/bin/wl-paste": []byte(test.output)}}
			helpers := helperForTest(runner, map[string]string{"wl-paste": "/bin/wl-paste"}, nil)
			if _, err := helpers.ClipboardURL(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ClipboardURL() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestClipboardURLReportsMissingReaderAndOversizedContent(t *testing.T) {
	if _, err := helperForTest(&fakeRunner{}, nil, nil).ClipboardURL(); err == nil {
		t.Fatal("ClipboardURL() succeeded without a reader")
	}
	runner := &fakeRunner{outputs: map[string][]byte{"/bin/wl-paste": []byte("https://x.example/" + strings.Repeat("a", maxClipboard))}}
	helpers := helperForTest(runner, map[string]string{"wl-paste": "/bin/wl-paste"}, nil)
	if _, err := helpers.ClipboardURL(); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("ClipboardURL() error = %v, want oversized clipboard error", err)
	}
}

func TestDetectReportsToolsAndDesktop(t *testing.T) {
	helpers := helperForTest(&fakeRunner{}, map[string]string{
		"wl-paste": "/bin/wl-paste",
		"ghostty":  "/bin/ghostty",
	}, map[string]string{
		"XDG_CURRENT_DESKTOP": "Hyprland",
		"OMARCHY_PATH":        "/home/user/.local/share/omarchy",
	})
	got := helpers.Detect()
	if !got.Desktop.Hyprland || !got.Desktop.Omarchy {
		t.Fatalf("desktop detection = %+v", got.Desktop)
	}
	if !got.Tools[0].Available || got.Tools[0].Path != "/bin/wl-paste" {
		t.Errorf("wl-paste detection = %+v", got.Tools[0])
	}
	if !got.Tools[5].Available || got.Tools[5].Path != "/bin/ghostty" {
		t.Errorf("Ghostty detection = %+v", got.Tools[5])
	}
}

func TestNotifyAndOpenUseSeparateArguments(t *testing.T) {
	runner := &fakeRunner{}
	helpers := helperForTest(runner, map[string]string{
		"notify-send": "/bin/notify-send",
		"xdg-open":    "/bin/xdg-open",
	}, nil)
	if err := helpers.Notify("Finished; harmless", "Saved to /tmp/clip"); err != nil {
		t.Fatal(err)
	}
	if err := helpers.OpenFile("/home/user/Media/clip;$(touch nope).mp4"); err != nil {
		t.Fatal(err)
	}
	if err := helpers.OpenFolder("/home/user/Media"); err != nil {
		t.Fatal(err)
	}
	want := []call{
		{path: "/bin/notify-send", args: []string{"--app-name=MediaFetch", "--", "Finished; harmless", "Saved to /tmp/clip"}},
		{path: "/bin/xdg-open", args: []string{"/home/user/Media/clip;$(touch nope).mp4"}},
		{path: "/bin/xdg-open", args: []string{"/home/user/Media"}},
	}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Fatalf("calls = %#v, want %#v", runner.calls, want)
	}
}

func TestMediaFetchCommandPrefersGhosttyAndKeepsURLAsOneArgument(t *testing.T) {
	helpers := helperForTest(&fakeRunner{}, map[string]string{
		"ghostty": "/bin/ghostty",
		"foot":    "/bin/foot",
	}, nil)
	target := "https://media.example/watch?id=1;$(touch%20nope)"
	got, err := helpers.MediaFetchCommand("/opt/Media Fetch/bin/mediafetch", target)
	if err != nil {
		t.Fatal(err)
	}
	want := Command{
		Path: "/bin/ghostty",
		Args: []string{"-e", "/opt/Media Fetch/bin/mediafetch", "--url", target},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MediaFetchCommand() = %#v, want %#v", got, want)
	}
}

func TestMediaFetchCommandRejectsInvalidURLAndMissingTerminal(t *testing.T) {
	helpers := helperForTest(&fakeRunner{}, nil, nil)
	if _, err := helpers.MediaFetchCommand("/opt/mediafetch", "javascript:alert(1)"); err == nil {
		t.Fatal("MediaFetchCommand() accepted a non-HTTP URL")
	}
	if _, err := helpers.MediaFetchCommand("/opt/mediafetch", "https://media.example/"); err == nil {
		t.Fatal("MediaFetchCommand() succeeded without a terminal")
	}
}

func TestOpenAndNotifyReportMissingTools(t *testing.T) {
	helpers := helperForTest(&fakeRunner{}, nil, nil)
	if err := helpers.Notify("title", "body"); err == nil {
		t.Fatal("Notify() succeeded without notify-send")
	}
	if err := helpers.OpenFile("/tmp/file"); err == nil {
		t.Fatal("OpenFile() succeeded without xdg-open")
	}
	for _, target := range []string{"", "relative/path", "/tmp/../etc/passwd", "/tmp/\nfile"} {
		if err := helpers.OpenFolder(target); err == nil {
			t.Errorf("OpenFolder() accepted invalid path %q", target)
		}
	}
	runner := &fakeRunner{}
	helpers = helperForTest(runner, map[string]string{"notify-send": "/bin/notify-send"}, nil)
	if err := helpers.Notify("--urgency=critical", "body"); err == nil {
		t.Fatal("Notify() accepted an option-like title")
	}
	if err := helpers.Notify("title", "body\n"); err == nil {
		t.Fatal("Notify() accepted control characters")
	}
	if len(runner.calls) != 0 {
		t.Fatalf("invalid notification invoked notify-send: %#v", runner.calls)
	}
}
