package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dag12y/mediafetch/internal/downloader"
)

func setupPaths(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "xdg-state"))
	t.Setenv("XDG_DATA_HOME", "")
	if err := os.MkdirAll(filepath.Join(root, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestXDGPathsAndFallback(t *testing.T) {
	root := setupPaths(t)
	wantConfig := filepath.Join(root, "xdg-config")
	wantState := filepath.Join(root, "xdg-state")
	wantData := filepath.Join(root, "home", ".local", "share")
	if got, err := ConfigDir(); err != nil || got != wantConfig {
		t.Fatalf("ConfigDir() = %q, %v; want %q", got, err, wantConfig)
	}
	if got, err := StateDir(); err != nil || got != wantState {
		t.Fatalf("StateDir() = %q, %v; want %q", got, err, wantState)
	}
	if got, err := HistoryPath(); err != nil || got != filepath.Join(wantState, "mediafetch", "history.json") {
		t.Fatalf("HistoryPath() = %q, %v", got, err)
	}
	if got, err := DataDir(); err != nil || got != wantData {
		t.Fatalf("DataDir() = %q, %v; want %q", got, err, wantData)
	}
	t.Setenv("XDG_CONFIG_HOME", "relative")
	if got, err := ConfigDir(); err != nil || got != filepath.Join(root, "home", ".config") {
		t.Fatalf("fallback ConfigDir() = %q, %v", got, err)
	}
	if got, err := ConfigPath(); err != nil || got != filepath.Join(root, "home", ".config", "mediafetch", "config.toml") {
		t.Fatalf("ConfigPath() = %q, %v", got, err)
	}
}

func TestDownloadDirectoryUsesXDGWithoutShellEvaluation(t *testing.T) {
	root := setupPaths(t)
	userDirs := filepath.Join(root, "xdg-config", "user-dirs.dirs")
	if err := os.MkdirAll(filepath.Dir(userDirs), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userDirs, []byte(`XDG_DOWNLOAD_DIR="${HOME}/Media Downloads"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "home", "Media Downloads")
	if got, err := DefaultDownloadDir(); err != nil || got != want {
		t.Fatalf("DefaultDownloadDir() = %q, %v; want %q", got, err, want)
	}

	marker := filepath.Join(root, "should-not-exist")
	payload := `XDG_DOWNLOAD_DIR="$(touch ` + marker + `)"`
	if err := os.WriteFile(userDirs, []byte(payload+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := DefaultDownloadDir(); err == nil {
		t.Fatal("expected unsupported shell syntax to be rejected")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("shell expression was executed (stat error: %v)", err)
	}
	if err := os.Remove(userDirs); err != nil {
		t.Fatal(err)
	}
	if got, err := DefaultDownloadDir(); err != nil || got != filepath.Join(root, "home", "Downloads") {
		t.Fatalf("fallback DefaultDownloadDir() = %q, %v", got, err)
	}
}

func TestDefaultsAndDownloaderConversion(t *testing.T) {
	setupPaths(t)
	cfg, err := Defaults()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	if cfg.QualityMode != QualityAtMost || cfg.QualityHeight != 1080 {
		t.Fatalf("default quality should be capped at 1080p, got %#v", cfg)
	}
	prefs, err := cfg.DownloaderPreferences()
	if err != nil {
		t.Fatal(err)
	}
	if !prefs.Quality.BestAvailable || prefs.Quality.MaxHeight != 1080 {
		t.Fatalf("best mode did not convert to best-available preference: %#v", prefs.Quality)
	}
	cfg.QualityMode, cfg.QualityHeight = QualityExact, 1080
	prefs, err = cfg.DownloaderPreferences()
	if err != nil {
		t.Fatal(err)
	}
	if prefs.Quality.BestAvailable || prefs.Quality.Height != 1080 {
		t.Fatalf("exact mode was not preserved: %#v", prefs.Quality)
	}
	roundTrip, err := FromDownloaderPreferences(prefs)
	if err != nil || roundTrip.QualityMode != QualityExact || roundTrip.QualityHeight != 1080 {
		t.Fatalf("preference round trip = %#v, %v", roundTrip, err)
	}
}

func TestConfigMalformedDoesNotOverwriteAndSaveIsPrivate(t *testing.T) {
	root := setupPaths(t)
	path := filepath.Join(root, "settings", "config.toml")
	original := []byte("[broken\nnot = valid")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFrom(path); err == nil {
		t.Fatal("expected malformed TOML error")
	}
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(current) != string(original) {
		t.Fatalf("malformed config was changed: %q", current)
	}

	cfg, err := Defaults()
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveTo(path, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("config permissions = %04o; want 0600", got)
	}
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded != cfg {
		t.Fatalf("loaded config = %#v; want %#v", loaded, cfg)
	}
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".config.toml-*.tmp"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("temporary files remain: %v (err %v)", matches, err)
	}
}

func TestConfigValidationAndReset(t *testing.T) {
	setupPaths(t)
	cfg, err := Defaults()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		edit func(*Config)
	}{
		{"unknown quality mode", func(c *Config) { c.QualityMode = "maximum" }},
		{"best with height", func(c *Config) { c.QualityMode = QualityBest; c.QualityHeight = 720 }},
		{"exact without height", func(c *Config) { c.QualityMode = QualityExact; c.QualityHeight = 0 }},
		{"at-most without height", func(c *Config) { c.QualityMode = QualityAtMost; c.QualityHeight = 0 }},
		{"unsupported container", func(c *Config) { c.VideoContainer = "avi" }},
		{"empty destination", func(c *Config) { c.Destination = " \t" }},
		{"invalid subtitle language", func(c *Config) { c.SubtitleLanguage = "../secret" }},
		{"reserved subtitle language", func(c *Config) { c.WriteSubtitles = true; c.SubtitleLanguage = "all" }},
		{"non-ascii subtitle language", func(c *Config) { c.WriteSubtitles = true; c.SubtitleLanguage = "日本語" }},
		{"enabled subtitles without language", func(c *Config) { c.WriteAutomaticCaptions = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			invalid := cfg
			tt.edit(&invalid)
			if err := invalid.Validate(); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveTo(path, cfg); err != nil {
		t.Fatal(err)
	}
	cfg.QualityMode = QualityExact
	cfg.QualityHeight = 720
	if err := SaveTo(path, cfg); err != nil {
		t.Fatal(err)
	}
	reset, err := ResetAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if reset.QualityMode != QualityAtMost || reset.QualityHeight != 1080 {
		t.Fatalf("reset quality mode = %q", reset.QualityMode)
	}
	loaded, err := LoadFrom(path)
	if err != nil || loaded.QualityMode != QualityAtMost || loaded.QualityHeight != 1080 {
		t.Fatalf("loaded after reset = %#v, %v", loaded, err)
	}
	if err := SaveTo(path, Config{}); err == nil {
		t.Fatal("expected invalid config to fail saving")
	}
}

func TestPresetSemanticsAndMetadataAvailability(t *testing.T) {
	setupPaths(t)
	metadata := downloader.Metadata{Formats: []downloader.Format{
		{ID: "18", Extension: "mp4", Height: 720, VideoCodec: "avc1", AudioCodec: "mp4a"},
		{ID: "137", Extension: "mp4", Height: 1080, VideoCodec: "avc1", AudioCodec: "none"},
		{ID: "140", Extension: "m4a", VideoCodec: "none", AudioCodec: "mp4a"},
	}}
	best, err := ApplyPreset("best", metadata)
	if err != nil {
		t.Fatal(err)
	}
	if !best.Quality.BestAvailable || best.Quality.Height != 0 {
		t.Fatalf("best preset should request maximum compatible quality: %#v", best.Quality)
	}
	exact, err := ApplyPreset("hd", metadata)
	if err != nil {
		t.Fatal(err)
	}
	if exact.Quality.BestAvailable || exact.Quality.Height != 720 {
		t.Fatalf("720p preset should request exact quality: %#v", exact.Quality)
	}
	if _, err := ApplyPreset("full-hd", downloader.Metadata{Formats: metadata.Formats[:1]}); err == nil ||
		!strings.Contains(err.Error(), "exact 1080p") {
		t.Fatalf("unavailable exact preset error = %v", err)
	}
	for _, test := range []struct {
		name   string
		format downloader.AudioFormat
	}{
		{name: "mp3", format: downloader.AudioMP3},
		{name: "opus", format: downloader.AudioOpus},
		{name: "original-audio", format: downloader.AudioBest},
	} {
		audio, err := ApplyPreset(test.name, metadata)
		if err != nil || audio.Type != downloader.DownloadAudioOnly || audio.AudioFormat != test.format {
			t.Errorf("%s preset = %#v, %v", test.name, audio, err)
		}
	}
	if _, err := ApplyPreset("missing", metadata); err == nil {
		t.Fatal("expected unknown preset error")
	}
	if _, err := ApplyPreset("mp3", downloader.Metadata{}); err == nil {
		t.Fatal("expected audio preset to reject metadata without audio")
	}
	if _, err := ApplyPreset("data-saver", metadata); err == nil ||
		!strings.Contains(err.Error(), "exact 480p") {
		t.Fatalf("unavailable data-saver preset error = %v", err)
	}
	presets := Presets()
	if len(presets) < 7 || !strings.Contains(presets[0].Description, "maximum") ||
		!strings.Contains(presets[1].Description, "Exact") {
		t.Fatalf("preset descriptions don't clarify quality semantics: %#v", presets)
	}
}

func TestDownloaderPreferencesExpandsDestination(t *testing.T) {
	root := setupPaths(t)
	cfg, err := Defaults()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Destination = "~/Media Files"
	preferences, err := cfg.DownloaderPreferences()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "home", "Media Files"); preferences.Destination != want {
		t.Errorf("resolved destination = %q, want %q", preferences.Destination, want)
	}
}
