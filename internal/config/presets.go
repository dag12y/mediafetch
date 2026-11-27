package config

import (
	"fmt"

	"github.com/dag12y/mediafetch/internal/downloader"
)

type Preset struct {
	Name        string
	Description string
	Mode        QualityMode
	Height      int
	AudioOnly   bool
}

var builtInPresets = []Preset{
	{Name: "best", Description: "Best / maximum compatible resolution available", Mode: QualityBest},
	{Name: "1080p", Description: "Exact 1080p resolution", Mode: QualityExact, Height: 1080},
	{Name: "720p", Description: "Exact 720p resolution", Mode: QualityExact, Height: 720},
	{Name: "audio", Description: "Audio only, MP3", AudioOnly: true},
}

func Presets() []Preset {
	return append([]Preset(nil), builtInPresets...)
}

// ApplyPreset applies a built-in preset to the supplied metadata, rejecting
// exact resolutions or media types that are unavailable in that metadata.
func ApplyPreset(name string, metadata downloader.Metadata) (downloader.Preferences, error) {
	var preset *Preset
	for i := range builtInPresets {
		if builtInPresets[i].Name == name {
			preset = &builtInPresets[i]
			break
		}
	}
	if preset == nil {
		return downloader.Preferences{}, fmt.Errorf("unknown preset %q", name)
	}
	preferences, err := downloader.DefaultPreferences(metadata)
	if err != nil {
		return downloader.Preferences{}, err
	}
	if preset.AudioOnly {
		for _, option := range downloader.AvailableDownloadTypes(metadata) {
			if option == downloader.DownloadAudioOnly {
				preferences.Type = downloader.DownloadAudioOnly
				preferences.AudioFormat = downloader.AudioMP3
				return preferences, nil
			}
		}
		return downloader.Preferences{}, fmt.Errorf("preset %q is unavailable: metadata has no audio", name)
	}
	if preset.Mode == QualityBest {
		for _, option := range downloader.QualityOptionsFor(metadata, preferences.VideoContainer) {
			if option.BestAvailable {
				preferences.Type = downloader.DownloadVideoWithAudio
				preferences.Quality = downloader.Quality{BestAvailable: true}
				return preferences, nil
			}
		}
		return downloader.Preferences{}, fmt.Errorf("preset %q is unavailable: metadata has no compatible video", name)
	}
	for _, option := range downloader.QualityOptionsFor(metadata, preferences.VideoContainer) {
		if !option.BestAvailable && option.Height == preset.Height {
			preferences.Type = downloader.DownloadVideoWithAudio
			preferences.Quality = option
			return preferences, nil
		}
	}
	return downloader.Preferences{}, fmt.Errorf("preset %q requires an exact %dp format unavailable in metadata", name, preset.Height)
}
