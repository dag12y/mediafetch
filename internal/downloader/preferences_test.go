package downloader

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultPreferencesAndDynamicOptions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	metadata, err := ParseMetadata(readFixture(t, "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := DefaultPreferences(metadata)
	if err != nil {
		t.Fatalf("DefaultPreferences returned error: %v", err)
	}
	if got.Type != DownloadVideoWithAudio || got.Quality != (Quality{Height: 720}) ||
		got.VideoContainer != ContainerMP4 || got.AudioFormat != AudioMP3 ||
		got.Destination != filepath.Join(home, "Downloads") ||
		got.WriteSubtitles || got.WriteAutomaticCaptions || got.SaveThumbnail || !got.EmbedMetadata {
		t.Errorf("unexpected default preferences: %#v", got)
	}
	if _, err := os.Stat(got.Destination); !os.IsNotExist(err) {
		t.Errorf("DefaultPreferences should not create Downloads; stat error = %v", err)
	}
	if options, want := QualityOptions(metadata), []Quality{{BestAvailable: true}, {Height: 1080}, {Height: 720}}; !reflect.DeepEqual(options, want) {
		t.Errorf("QualityOptions = %#v, want %#v", options, want)
	}
	if options, want := QualityOptionsFor(metadata, ContainerMP4), []Quality{{BestAvailable: true}, {BestAvailable: true, MaxHeight: 1080}, {Height: 720}}; !reflect.DeepEqual(options, want) {
		t.Errorf("MP4-compatible QualityOptions = %#v, want %#v", options, want)
	}
	if options, want := AvailableDownloadTypes(metadata), []DownloadType{DownloadVideoWithAudio, DownloadAudioOnly}; !reflect.DeepEqual(options, want) {
		t.Errorf("AvailableDownloadTypes = %#v, want %#v", options, want)
	}
}

func TestAudioOnlyDefaultsAndResolutions(t *testing.T) {
	metadata, err := ParseMetadata([]byte(`{
		"original_url":"https://media.example/audio",
		"formats":[{"format_id":"opus","ext":"webm","vcodec":"none","acodec":"opus"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	preferences, err := DefaultPreferences(metadata)
	if err != nil {
		t.Fatal(err)
	}
	if preferences.Type != DownloadAudioOnly {
		t.Errorf("default type = %q, want audio-only", preferences.Type)
	}
	if got := QualityOptions(metadata); len(got) != 0 {
		t.Errorf("audio-only quality options = %#v, want none", got)
	}
	if got := AvailableDownloadTypes(metadata); !reflect.DeepEqual(got, []DownloadType{DownloadAudioOnly}) {
		t.Errorf("audio-only download types = %#v", got)
	}
}

func TestSubtitleLanguagesAreSortedAndCombined(t *testing.T) {
	metadata := Metadata{
		Subtitles: map[string][]Subtitle{
			"en":     {{Name: "English"}},
			"fr":     {{Name: "French"}},
			"--exec": {{Name: "Invalid"}},
			"en.*":   {{Name: "Pattern"}},
		},
		AutomaticCaptions: map[string][]Subtitle{
			"en": {{Name: "English auto"}},
			"es": {{Name: "Spanish"}},
		},
	}
	got := AvailableSubtitleLanguages(metadata)
	want := []SubtitleLanguage{
		{Code: "en", Manual: true, Automatic: true},
		{Code: "es", Automatic: true},
		{Code: "fr", Manual: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AvailableSubtitleLanguages = %#v, want %#v", got, want)
	}
}

func TestResolveDestination(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr string
	}{
		{name: "home path with spaces", input: "~/Media Files/$archive", want: filepath.Join(home, "Media Files", "$archive")},
		{name: "current home", input: "~", want: home},
		{name: "relative path", input: "relative/Media", want: filepath.Join(mustGetwd(t), "relative", "Media")},
		{name: "named home rejected", input: "~someone/Media", wantErr: "only the current user's home shortcut"},
		{name: "control character rejected", input: "bad\npath", wantErr: "control characters"},
		{name: "empty path rejected", input: "  ", wantErr: "cannot be empty"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ResolveDestination(test.input)
			if test.wantErr != "" {
				if err == nil || !containsText(err.Error(), test.wantErr) {
					t.Fatalf("ResolveDestination error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveDestination returned error: %v", err)
			}
			if got != filepath.Clean(test.want) {
				t.Errorf("ResolveDestination = %q, want %q", got, test.want)
			}
		})
	}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return workingDirectory
}

func containsText(value, text string) bool {
	return strings.Contains(value, text)
}
