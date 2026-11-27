package downloader

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type DownloadType string

const (
	DownloadVideoWithAudio DownloadType = "video-with-audio"
	DownloadAudioOnly      DownloadType = "audio-only"
)

type VideoContainer string

const (
	ContainerMP4  VideoContainer = "mp4"
	ContainerMKV  VideoContainer = "mkv"
	ContainerWebM VideoContainer = "webm"
)

type AudioFormat string

const (
	AudioMP3  AudioFormat = "mp3"
	AudioOpus AudioFormat = "opus"
	AudioM4A  AudioFormat = "m4a"
	AudioWAV  AudioFormat = "wav"
	AudioBest AudioFormat = "best"
)

type Quality struct {
	BestAvailable bool
	Height        int
	MaxHeight     int
}

func (q Quality) Label() string {
	if q.BestAvailable {
		if q.MaxHeight > 0 {
			return fmt.Sprintf("Best available up to %dp", q.MaxHeight)
		}
		return "Best available"
	}
	if q.Height > 0 {
		return fmt.Sprintf("%dp", q.Height)
	}
	return "Unavailable"
}

type Preferences struct {
	Type                   DownloadType
	Quality                Quality
	VideoContainer         VideoContainer
	AudioFormat            AudioFormat
	Destination            string
	WriteSubtitles         bool
	WriteAutomaticCaptions bool
	SubtitleLanguage       string
	SaveThumbnail          bool
	EmbedMetadata          bool
	RateLimit              string
}

type SubtitleLanguage struct {
	Code      string
	Manual    bool
	Automatic bool
}

func DefaultPreferences(metadata Metadata) (Preferences, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Preferences{}, fmt.Errorf("resolve the home directory: %w", err)
	}
	videoCount, audioCount := metadata.FormatCounts()
	downloadType := DownloadVideoWithAudio
	if videoCount == 0 && audioCount > 0 {
		downloadType = DownloadAudioOnly
	}
	return Preferences{
		Type:           downloadType,
		Quality:        DefaultQualityFor(metadata, ContainerMP4),
		VideoContainer: ContainerMP4,
		AudioFormat:    AudioMP3,
		Destination:    filepath.Join(home, "Downloads"),
		EmbedMetadata:  true,
	}, nil
}

func AvailableDownloadTypes(metadata Metadata) []DownloadType {
	video, audio := metadata.FormatCounts()
	var options []DownloadType
	if video > 0 && audio > 0 {
		options = append(options, DownloadVideoWithAudio)
	}
	if audio > 0 {
		options = append(options, DownloadAudioOnly)
	}
	return options
}

func QualityOptions(metadata Metadata) []Quality {
	if video, _ := metadata.FormatCounts(); video == 0 {
		return nil
	}
	options := []Quality{{BestAvailable: true}}
	for _, height := range metadata.VideoResolutions() {
		options = append(options, Quality{Height: height})
	}
	return options
}

func QualityOptionsFor(metadata Metadata, container VideoContainer) []Quality {
	var options []Quality
	if _, err := selectVideoSource(metadata, Quality{BestAvailable: true}, container); err == nil {
		options = append(options, Quality{BestAvailable: true})
	}
	if _, err := selectVideoSource(metadata, Quality{BestAvailable: true, MaxHeight: 1080}, container); err == nil {
		options = append(options, Quality{BestAvailable: true, MaxHeight: 1080})
	}
	for _, height := range metadata.VideoResolutions() {
		quality := Quality{Height: height}
		if _, err := selectVideoSource(metadata, quality, container); err == nil {
			options = append(options, quality)
		}
	}
	return options
}

func DefaultQuality(metadata Metadata) Quality {
	for _, height := range metadata.VideoResolutions() {
		if height <= 1080 {
			return Quality{Height: height}
		}
	}
	return Quality{BestAvailable: true}
}

func DefaultQualityFor(metadata Metadata, container VideoContainer) Quality {
	for _, height := range metadata.VideoResolutions() {
		if height <= 1080 {
			quality := Quality{Height: height}
			if _, err := selectVideoSource(metadata, quality, container); err == nil {
				return quality
			}
		}
	}
	return Quality{BestAvailable: true}
}

func AvailableSubtitleLanguages(metadata Metadata) []SubtitleLanguage {
	languages := make(map[string]SubtitleLanguage, len(metadata.Subtitles)+len(metadata.AutomaticCaptions))
	for language, tracks := range metadata.Subtitles {
		if len(tracks) == 0 || !safeLanguageCode(language) {
			continue
		}
		item := languages[language]
		item.Code = language
		item.Manual = true
		languages[language] = item
	}
	for language, tracks := range metadata.AutomaticCaptions {
		if len(tracks) == 0 || !safeLanguageCode(language) {
			continue
		}
		item := languages[language]
		item.Code = language
		item.Automatic = true
		languages[language] = item
	}
	options := make([]SubtitleLanguage, 0, len(languages))
	for _, language := range languages {
		options = append(options, language)
	}
	sort.Slice(options, func(i, j int) bool {
		return options[i].Code < options[j].Code
	})
	return options
}

// ResolveDestination expands only a leading "~" using the Go home-directory API.
func ResolveDestination(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("destination directory cannot be empty")
	}

	for _, r := range value {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("destination directory cannot contain control characters")
		}
	}

	if value == "~" || strings.HasPrefix(value, "~/") || strings.HasPrefix(value, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve the home directory: %w", err)
		}
		remainder := strings.TrimLeft(strings.TrimPrefix(value, "~"), "/\\")
		value = filepath.Join(home, filepath.FromSlash(remainder))
	} else if strings.HasPrefix(value, "~") {
		return "", fmt.Errorf("only the current user's home shortcut (~) is supported")
	}

	absolute, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("resolve destination directory: %w", err)
	}
	return filepath.Clean(absolute), nil
}

// ValidateRateLimit accepts yt-dlp's integer rate values with optional SI
// suffixes, for example "512K" or "2M".
func ValidateRateLimit(value string) error {
	if value == "" {
		return nil
	}
	unit := value[len(value)-1]
	digits := value
	switch unit {
	case 'K', 'k', 'M', 'm', 'G', 'g', 'T', 't':
		digits = value[:len(value)-1]
	}
	if digits == "" || digits[0] == '0' {
		return fmt.Errorf("speed limit must be a positive integer with an optional K, M, G, or T suffix")
	}
	for _, character := range digits {
		if character < '0' || character > '9' {
			return fmt.Errorf("speed limit must be a positive integer with an optional K, M, G, or T suffix")
		}
	}
	if _, err := strconv.ParseUint(digits, 10, 64); err != nil {
		return fmt.Errorf("speed limit is too large")
	}
	return nil
}
