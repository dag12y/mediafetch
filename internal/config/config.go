package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/pelletier/go-toml/v2"

	"github.com/dag12y/mediafetch/internal/downloader"
)

const (
	configVersion = 1
	maxConfigSize = 1 << 20
)

type QualityMode string

const (
	QualityBest   QualityMode = "best"
	QualityAtMost QualityMode = "at-most"
	QualityExact  QualityMode = "exact"
)

// Config contains persistent preferences. QualityExact means the selected
// height is exact, or a ceiling when QualityAtMost is selected.
type Config struct {
	Version                int                       `toml:"version" json:"version"`
	DownloadType           downloader.DownloadType   `toml:"download_type" json:"download_type"`
	QualityMode            QualityMode               `toml:"quality_mode" json:"quality_mode"`
	QualityHeight          int                       `toml:"quality_height" json:"quality_height"`
	VideoContainer         downloader.VideoContainer `toml:"video_container" json:"video_container"`
	AudioFormat            downloader.AudioFormat    `toml:"audio_format" json:"audio_format"`
	Destination            string                    `toml:"destination" json:"destination"`
	WriteSubtitles         bool                      `toml:"write_subtitles" json:"write_subtitles"`
	WriteAutomaticCaptions bool                      `toml:"write_automatic_captions" json:"write_automatic_captions"`
	SubtitleLanguage       string                    `toml:"subtitle_language" json:"subtitle_language"`
	SaveThumbnail          bool                      `toml:"save_thumbnail" json:"save_thumbnail"`
	EmbedMetadata          bool                      `toml:"embed_metadata" json:"embed_metadata"`
	Notifications          bool                      `toml:"notifications" json:"notifications"`
	SpeedLimit             string                    `toml:"speed_limit" json:"speed_limit"`
}

func Defaults() (Config, error) {
	destination, err := DefaultDownloadDir()
	if err != nil {
		return Config{}, err
	}
	return Config{
		Version:        configVersion,
		DownloadType:   downloader.DownloadVideoWithAudio,
		QualityMode:    QualityAtMost,
		QualityHeight:  1080,
		VideoContainer: downloader.ContainerMP4,
		AudioFormat:    downloader.AudioMP3,
		Destination:    destination,
		EmbedMetadata:  true,
	}, nil
}

func (c Config) Validate() error {
	if c.Version != configVersion {
		return fmt.Errorf("unsupported config version %d", c.Version)
	}
	if c.DownloadType != downloader.DownloadVideoWithAudio && c.DownloadType != downloader.DownloadAudioOnly {
		return fmt.Errorf("unsupported download type %q", c.DownloadType)
	}
	switch c.QualityMode {
	case QualityBest:
		if c.QualityHeight != 0 {
			return errors.New("best quality must not specify a quality height")
		}
	case QualityAtMost:
		if c.QualityHeight <= 0 || c.QualityHeight > 16384 {
			return errors.New("maximum quality height must be between 1 and 16384")
		}
	case QualityExact:
		if c.QualityHeight <= 0 || c.QualityHeight > 16384 {
			return errors.New("exact quality height must be between 1 and 16384")
		}
	default:
		return fmt.Errorf("unsupported quality mode %q", c.QualityMode)
	}
	switch c.VideoContainer {
	case downloader.ContainerMP4, downloader.ContainerMKV, downloader.ContainerWebM:
	default:
		return fmt.Errorf("unsupported video container %q", c.VideoContainer)
	}
	switch c.AudioFormat {
	case downloader.AudioMP3, downloader.AudioOpus, downloader.AudioM4A, downloader.AudioWAV, downloader.AudioBest:
	default:
		return fmt.Errorf("unsupported audio format %q", c.AudioFormat)
	}
	destination := strings.TrimSpace(c.Destination)
	if destination == "" {
		return errors.New("destination directory cannot be empty")
	}
	for _, r := range destination {
		if unicode.IsControl(r) {
			return errors.New("destination directory cannot contain control characters")
		}
	}
	if c.SubtitleLanguage != "" && !validSubtitleLanguage(c.SubtitleLanguage) {
		return errors.New("subtitle language contains unsupported characters")
	}
	if err := downloader.ValidateRateLimit(c.SpeedLimit); err != nil {
		return fmt.Errorf("invalid speed limit: %w", err)
	}
	if (c.WriteSubtitles || c.WriteAutomaticCaptions) && c.SubtitleLanguage == "" {
		return errors.New("subtitle language is required when subtitles or captions are enabled")
	}
	if c.SubtitleLanguage != "" && !c.WriteSubtitles && !c.WriteAutomaticCaptions {
		return errors.New("subtitle language requires subtitles or automatic captions to be enabled")
	}
	return nil
}

func (c Config) DownloaderPreferences() (downloader.Preferences, error) {
	if err := c.Validate(); err != nil {
		return downloader.Preferences{}, err
	}
	destination, err := downloader.ResolveDestination(c.Destination)
	if err != nil {
		return downloader.Preferences{}, err
	}
	quality := downloader.Quality{BestAvailable: c.QualityMode == QualityBest}
	if c.QualityMode == QualityAtMost {
		quality = downloader.Quality{BestAvailable: true, MaxHeight: c.QualityHeight}
	} else if c.QualityMode == QualityExact {
		quality.Height = c.QualityHeight
	}
	return downloader.Preferences{
		Type:                   c.DownloadType,
		Quality:                quality,
		VideoContainer:         c.VideoContainer,
		AudioFormat:            c.AudioFormat,
		Destination:            destination,
		WriteSubtitles:         c.WriteSubtitles,
		WriteAutomaticCaptions: c.WriteAutomaticCaptions,
		SubtitleLanguage:       c.SubtitleLanguage,
		SaveThumbnail:          c.SaveThumbnail,
		EmbedMetadata:          c.EmbedMetadata,
		RateLimit:              c.SpeedLimit,
	}, nil
}

func validSubtitleLanguage(language string) bool {
	if language == "" || strings.EqualFold(language, "all") || language[0] == '-' {
		return false
	}
	for _, character := range language {
		if !((character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '_' || character == '-') {
			return false
		}
	}
	return true
}

func FromDownloaderPreferences(p downloader.Preferences) (Config, error) {
	c := Config{
		Version:                configVersion,
		DownloadType:           p.Type,
		VideoContainer:         p.VideoContainer,
		AudioFormat:            p.AudioFormat,
		Destination:            p.Destination,
		WriteSubtitles:         p.WriteSubtitles,
		WriteAutomaticCaptions: p.WriteAutomaticCaptions,
		SubtitleLanguage:       p.SubtitleLanguage,
		SaveThumbnail:          p.SaveThumbnail,
		EmbedMetadata:          p.EmbedMetadata,
		SpeedLimit:             p.RateLimit,
	}
	if p.Quality.BestAvailable && p.Quality.MaxHeight > 0 {
		c.QualityMode = QualityAtMost
		c.QualityHeight = p.Quality.MaxHeight
	} else if p.Quality.BestAvailable {
		c.QualityMode = QualityBest
	} else {
		c.QualityMode = QualityExact
		c.QualityHeight = p.Quality.Height
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Load returns defaults when the file is absent. A malformed file is returned
// as an error and is never replaced automatically.
func Load() (Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return Config{}, err
	}
	return LoadFrom(path)
}

func LoadFrom(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Defaults()
	}
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	if len(data) > maxConfigSize {
		return Config{}, fmt.Errorf("config %q exceeds the %d-byte limit", path, maxConfigSize)
	}
	defaults, err := Defaults()
	if err != nil {
		return Config{}, err
	}
	cfg := defaults
	decoder := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate config %q: %w", path, err)
	}
	return cfg, nil
}

func Save(cfg Config) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	return SaveTo(path, cfg)
}

func SaveTo(path string, cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	data, err := toml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	return atomicWrite(path, data)
}

// Reset writes defaults. Callers must obtain any required user confirmation
// before invoking this function.
func Reset() (Config, error) {
	cfg, err := Defaults()
	if err != nil {
		return Config{}, err
	}
	if err := Save(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func ResetAt(path string) (Config, error) {
	cfg, err := Defaults()
	if err != nil {
		return Config{}, err
	}
	if err := SaveTo(path, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create directory %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("set temporary file permissions: %w", err)
	}
	if _, err := io.Copy(tmp, bytes.NewReader(data)); err != nil {
		tmp.Close()
		return fmt.Errorf("write temporary file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace file %q: %w", path, err)
	}
	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}
