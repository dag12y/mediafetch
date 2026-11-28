package downloader

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"unicode"
)

var ErrPlaylistUnsupported = errors.New("playlist URLs are not supported yet; enter a single media URL")

type FormatKind string

const (
	FormatUnknown   FormatKind = "unknown"
	FormatVideoOnly FormatKind = "video-only"
	FormatAudioOnly FormatKind = "audio-only"
	FormatCombined  FormatKind = "combined"
)

// Format contains the media stream details yt-dlp exposes for one format.
type Format struct {
	ID             string  `json:"format_id"`
	Extension      string  `json:"ext"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	FPS            float64 `json:"fps"`
	VideoCodec     string  `json:"vcodec"`
	AudioCodec     string  `json:"acodec"`
	Bitrate        float64 `json:"tbr"`
	AudioBitrate   float64 `json:"abr"`
	FileSize       *int64  `json:"filesize"`
	FileSizeApprox *int64  `json:"filesize_approx"`
	Description    string  `json:"format"`
	FormatNote     string  `json:"format_note"`
}

func (f Format) HasVideo() bool {
	if strings.EqualFold(strings.TrimSpace(f.VideoCodec), "none") {
		return false
	}
	return strings.TrimSpace(f.VideoCodec) != "" || f.Width > 0 || f.Height > 0
}

func (f Format) HasAudio() bool {
	codec := strings.TrimSpace(f.AudioCodec)
	return codec != "" && !strings.EqualFold(codec, "none")
}

func (f Format) Kind() FormatKind {
	videoCodec := strings.TrimSpace(f.VideoCodec)
	audioCodec := strings.TrimSpace(f.AudioCodec)
	videoKnown := videoCodec != "" || f.Width > 0 || f.Height > 0
	audioKnown := audioCodec != ""
	switch {
	case f.HasVideo() && f.HasAudio():
		return FormatCombined
	case f.HasVideo() && audioKnown:
		return FormatVideoOnly
	case f.HasAudio() && videoKnown:
		return FormatAudioOnly
	default:
		return FormatUnknown
	}
}

// Subtitle describes one subtitle or caption track.
type Subtitle struct {
	URL  string `json:"url"`
	Ext  string `json:"ext"`
	Name string `json:"name"`
}

// Metadata is a normalized, provider-independent yt-dlp media result.
type Metadata struct {
	ID                string
	Title             string
	Uploader          string
	Channel           string
	Duration          *float64
	OriginalURL       string
	Extractor         string
	Thumbnail         string
	IsLive            *bool
	Formats           []Format
	Subtitles         map[string][]Subtitle
	AutomaticCaptions map[string][]Subtitle
}

type rawMetadata struct {
	ID                string                `json:"id"`
	Title             string                `json:"title"`
	Uploader          string                `json:"uploader"`
	Channel           string                `json:"channel"`
	Duration          *float64              `json:"duration"`
	OriginalURL       string                `json:"original_url"`
	WebpageURL        string                `json:"webpage_url"`
	URL               string                `json:"url"`
	Direct            bool                  `json:"direct"`
	Extractor         string                `json:"extractor"`
	ExtractorKey      string                `json:"extractor_key"`
	Thumbnail         string                `json:"thumbnail"`
	IsLive            *bool                 `json:"is_live"`
	Formats           []Format              `json:"formats"`
	Subtitles         map[string][]Subtitle `json:"subtitles"`
	AutomaticCaptions map[string][]Subtitle `json:"automatic_captions"`
	Type              string                `json:"_type"`
	Entries           json.RawMessage       `json:"entries"`
}

// ParseMetadata parses yt-dlp's single-json output into a stable metadata model.
func ParseMetadata(data []byte) (Metadata, error) {
	metadata, _, err := parseMetadata(data)
	return metadata, err
}

func parseMetadata(data []byte) (Metadata, string, error) {
	var raw rawMetadata
	if err := json.Unmarshal(data, &raw); err != nil {
		return Metadata{}, "", fmt.Errorf("could not parse yt-dlp metadata: %w", err)
	}
	if strings.EqualFold(raw.Type, "playlist") || hasEntries(raw.Entries) {
		return Metadata{}, "", ErrPlaylistUnsupported
	}

	extractor := raw.Extractor
	if extractor == "" {
		extractor = raw.ExtractorKey
	}
	originalURL := raw.OriginalURL
	if originalURL == "" {
		originalURL = raw.WebpageURL
	}
	for i := range raw.Formats {
		raw.Formats[i].VideoCodec = cleanText(raw.Formats[i].VideoCodec)
		raw.Formats[i].AudioCodec = cleanText(raw.Formats[i].AudioCodec)
		raw.Formats[i].Extension = cleanText(raw.Formats[i].Extension)
		raw.Formats[i].Description = cleanText(raw.Formats[i].Description)
		raw.Formats[i].FormatNote = cleanText(raw.Formats[i].FormatNote)
	}

	// For direct files, yt-dlp may return a format ID and container without
	// identifying the actual streams.
	var directProbeURL string
	if raw.Direct && len(raw.Formats) == 1 {
		format := raw.Formats[0]
		if format.VideoCodec == "" || format.AudioCodec == "" || (format.HasVideo() && format.Height == 0) {
			directProbeURL = raw.URL
			if directProbeURL == "" {
				directProbeURL = originalURL
			}
		}
	}

	return Metadata{
		ID:                cleanText(raw.ID),
		Title:             cleanText(raw.Title),
		Uploader:          cleanText(raw.Uploader),
		Channel:           cleanText(raw.Channel),
		Duration:          raw.Duration,
		OriginalURL:       cleanText(originalURL),
		Extractor:         cleanText(extractor),
		Thumbnail:         strings.TrimSpace(raw.Thumbnail),
		IsLive:            raw.IsLive,
		Formats:           raw.Formats,
		Subtitles:         raw.Subtitles,
		AutomaticCaptions: raw.AutomaticCaptions,
	}, directProbeURL, nil
}

func hasEntries(entries json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(entries))
	return trimmed != "" && trimmed != "null" && trimmed != "[]"
}

func cleanText(value string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(value, "\uFFFD") {
		if !unicode.IsControl(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func (m Metadata) DisplayUploader() string {
	if m.Uploader != "" {
		return m.Uploader
	}
	if m.Channel != "" {
		return m.Channel
	}
	return "Unknown"
}

func (m Metadata) VideoResolutions() []int {
	set := make(map[int]struct{})
	for _, format := range m.Formats {
		if format.HasVideo() && format.Height > 0 {
			set[format.Height] = struct{}{}
		}
	}
	resolutions := make([]int, 0, len(set))
	for height := range set {
		resolutions = append(resolutions, height)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(resolutions)))
	return resolutions
}

func (m Metadata) FormatCounts() (video, audio int) {
	for _, format := range m.Formats {
		if format.HasVideo() {
			video++
		}
		if format.HasAudio() {
			audio++
		}
	}
	return video, audio
}

func (m Metadata) MaxResolution() int {
	resolutions := m.VideoResolutions()
	if len(resolutions) == 0 {
		return 0
	}
	return resolutions[0]
}

// FormatDuration returns a compact duration string or "Unknown" if unavailable.
func FormatDuration(seconds *float64) string {
	if seconds == nil || math.IsNaN(*seconds) || math.IsInf(*seconds, 0) || *seconds < 0 || *seconds >= float64(math.MaxInt64) {
		return "Unknown"
	}
	total := int64(math.Round(*seconds))
	hours := total / 3600
	minutes := (total % 3600) / 60
	remainder := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, remainder)
	}
	return fmt.Sprintf("%d:%02d", minutes, remainder)
}

// ValidateURL trims and validates a single HTTP or HTTPS media URL.
func ValidateURL(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", errors.New("enter a media URL")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("enter a valid HTTP or HTTPS URL: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return "", errors.New("URL must start with http:// or https://")
	}
	if parsed.Hostname() == "" || parsed.Opaque != "" {
		return "", errors.New("URL must include a valid host name")
	}
	return trimmed, nil
}
