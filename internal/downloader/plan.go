package downloader

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

type SizeAccuracy string

const (
	SizeExact       SizeAccuracy = "exact"
	SizeApproximate SizeAccuracy = "approximate"
)

type SizeEstimate struct {
	Bytes    int64
	Accuracy SizeAccuracy
	Known    bool
}

func EstimateDownloadSize(formats ...Format) SizeEstimate {
	if len(formats) == 0 {
		return SizeEstimate{}
	}
	var result SizeEstimate
	for _, format := range formats {
		size, accuracy, ok := formatSize(format)
		if !ok || size > math.MaxInt64-result.Bytes {
			return SizeEstimate{}
		}
		result.Bytes += size
		result.Known = true
		if accuracy == SizeApproximate {
			result.Accuracy = SizeApproximate
		} else if result.Accuracy == "" {
			result.Accuracy = SizeExact
		}
	}
	return result
}

func (s SizeEstimate) Label() string {
	if !s.Known {
		return "Unknown"
	}
	size := formatBytes(s.Bytes)
	if s.Accuracy == SizeApproximate {
		return "~" + size + " (approximate)"
	}
	return size + " (exact)"
}

type ExecutionPlan struct {
	Executable            string
	Args                  []string
	MediaURL              string
	Destination           string
	ExpectedOutputFormat  string
	SelectedQuality       string
	SelectedFormats       []Format
	EstimatedDownloadSize SizeEstimate
	RequiresRemux         bool
	RequiresExtraction    bool
	RequiresTranscoding   bool
	Warnings              []string
	Preview               string
}

type sourceSelection struct {
	formats  []Format
	selector string
	height   int
	bitrate  float64
}

// BuildPlan validates preferences and returns an execution-ready yt-dlp plan.
// The preview is for display only; execution must use Executable and Args.
func BuildPlan(metadata Metadata, preferences Preferences) (ExecutionPlan, error) {
	target, err := ValidateURL(metadata.OriginalURL)
	if err != nil {
		return ExecutionPlan{}, fmt.Errorf("media metadata has no valid original URL: %w", err)
	}
	if err := ValidatePreferences(metadata, preferences); err != nil {
		return ExecutionPlan{}, err
	}
	destination := filepath.Clean(preferences.Destination)
	if !filepath.IsAbs(destination) || hasControlCharacters(destination) {
		return ExecutionPlan{}, errors.New("destination must be a valid absolute directory path")
	}

	plan := ExecutionPlan{
		Executable:  "yt-dlp",
		MediaURL:    target,
		Destination: destination,
		Args:        []string{"--ignore-config", "--no-playlist", "--no-overwrites", "--paths=" + destination, "--output", "%(title)s [%(id)s].%(ext)s"},
		Warnings:    []string{"M2 does not create destination directories; M3 must ensure the directory exists before execution."},
	}
	if preferences.RateLimit != "" {
		plan.Args = append(plan.Args, "--limit-rate", preferences.RateLimit)
	}

	if preferences.Type == DownloadVideoWithAudio {
		selection, err := selectVideoSource(metadata, preferences.Quality, preferences.VideoContainer)
		if err != nil {
			return ExecutionPlan{}, err
		}
		plan.Args = append(plan.Args,
			"--format", selection.selector,
			"--remux-video", string(preferences.VideoContainer),
		)
		plan.SelectedFormats = selection.formats
		if preferences.Quality.BestAvailable {
			plan.SelectedQuality = fmt.Sprintf("Best available (%dp)", selection.height)
		} else {
			plan.SelectedQuality = preferences.Quality.Label()
		}
		plan.ExpectedOutputFormat = string(preferences.VideoContainer)
		plan.RequiresRemux = len(selection.formats) > 1
		for _, format := range selection.formats {
			if !strings.EqualFold(format.Extension, string(preferences.VideoContainer)) {
				plan.RequiresRemux = true
			}
		}
		if plan.RequiresRemux {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("FFmpeg will mux or remux the selected streams into %s without re-encoding.", preferences.VideoContainer))
		}
		if preferences.Quality.BestAvailable && selection.height > 1080 && !hasCompatibleQualityAtOrBelow(metadata, preferences.VideoContainer, 1080) {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("No compatible resolution is at or below 1080p; Best available selects %dp.", selection.height))
		}
	} else {
		format, err := selectAudioSource(metadata)
		if err != nil {
			return ExecutionPlan{}, err
		}
		plan.Args = append(plan.Args, "--format", format.ID)
		plan.SelectedFormats = []Format{format}
		plan.SelectedQuality = "Audio only"
		plan.ExpectedOutputFormat = string(preferences.AudioFormat)
		if preferences.AudioFormat == AudioBest && format.Kind() == FormatAudioOnly {
			plan.ExpectedOutputFormat = "best/original"
		} else if preferences.AudioFormat == AudioBest {
			plan.ExpectedOutputFormat = "best/original audio"
			plan.Args = append(plan.Args, "--extract-audio")
			plan.RequiresExtraction = true
		} else if format.Kind() == FormatCombined || !audioCodecMatches(format.AudioCodec, preferences.AudioFormat) ||
			!audioExtensionMatches(format.Extension, preferences.AudioFormat) {
			plan.Args = append(plan.Args, "--extract-audio", "--audio-format", string(preferences.AudioFormat))
			plan.RequiresExtraction = true
			if audioCodecMatches(format.AudioCodec, preferences.AudioFormat) {
				plan.RequiresRemux = !audioExtensionMatches(format.Extension, preferences.AudioFormat)
			} else {
				plan.RequiresTranscoding = true
			}
		}
		if plan.RequiresTranscoding {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("FFmpeg will transcode audio to %s; final output size is not predictable.", preferences.AudioFormat))
		} else if plan.RequiresRemux || plan.RequiresExtraction {
			plan.Warnings = append(plan.Warnings, "FFmpeg may be required to extract or remux the selected audio without re-encoding.")
		}
		if format.Kind() == FormatCombined {
			plan.Warnings = append(plan.Warnings, "No standalone audio format is available; the combined source will be downloaded before audio extraction.")
		}
	}

	if err := appendSubtitleArguments(&plan, metadata, preferences); err != nil {
		return ExecutionPlan{}, err
	}
	if preferences.SaveThumbnail {
		plan.Args = append(plan.Args, "--write-thumbnail")
	}
	if preferences.EmbedMetadata {
		plan.Args = append(plan.Args, "--embed-metadata")
	}
	plan.Args = append(plan.Args, "--", target)
	plan.EstimatedDownloadSize = EstimateDownloadSize(plan.SelectedFormats...)
	if !plan.EstimatedDownloadSize.Known {
		plan.Warnings = append(plan.Warnings, "The selected source format size is unknown.")
	}
	if plan.RequiresTranscoding {
		plan.Warnings = append(plan.Warnings, "Estimated size describes the source download, not the transcoded output.")
	}
	plan.Preview = CommandPreview(plan.Executable, plan.Args)
	return plan, nil
}

func ValidatePreferences(metadata Metadata, preferences Preferences) error {
	if err := ValidateRateLimit(preferences.RateLimit); err != nil {
		return err
	}
	videoCount, audioCount := metadata.FormatCounts()
	switch preferences.Type {
	case DownloadVideoWithAudio:
		if videoCount == 0 {
			return errors.New("no video stream is available for this media")
		}
		if audioCount == 0 {
			return errors.New("no audio stream is available; video-with-audio cannot be created")
		}
		if !validVideoContainer(preferences.VideoContainer) {
			return fmt.Errorf("unsupported video container %q", preferences.VideoContainer)
		}
		if preferences.Quality.BestAvailable == (preferences.Quality.Height > 0) ||
			preferences.Quality.MaxHeight < 0 || preferences.Quality.MaxHeight > 16384 ||
			(preferences.Quality.MaxHeight > 0 && !preferences.Quality.BestAvailable) {
			return errors.New("select Best available or one specific resolution")
		}
		if !preferences.Quality.BestAvailable {
			available := false
			for _, height := range metadata.VideoResolutions() {
				if height == preferences.Quality.Height {
					available = true
					break
				}
			}
			if !available {
				return fmt.Errorf("resolution %dp is not available for this media", preferences.Quality.Height)
			}
		}
	case DownloadAudioOnly:
		if audioCount == 0 {
			return errors.New("no audio stream is available for this media")
		}
		if !validAudioFormat(preferences.AudioFormat) {
			return fmt.Errorf("unsupported audio format %q", preferences.AudioFormat)
		}
	default:
		return fmt.Errorf("unsupported download type %q", preferences.Type)
	}
	if preferences.Destination == "" {
		return errors.New("destination directory cannot be empty")
	}
	if preferences.WriteSubtitles || preferences.WriteAutomaticCaptions {
		language := safeLanguageCode(preferences.SubtitleLanguage)
		if !language {
			return errors.New("select an available subtitle language")
		}
		manual := len(metadata.Subtitles[preferences.SubtitleLanguage]) > 0
		automatic := len(metadata.AutomaticCaptions[preferences.SubtitleLanguage]) > 0
		if preferences.WriteSubtitles && !manual && !(preferences.WriteAutomaticCaptions && automatic) {
			return fmt.Errorf("manual subtitles are unavailable for language %q", preferences.SubtitleLanguage)
		}
		if preferences.WriteAutomaticCaptions && !automatic && !(preferences.WriteSubtitles && manual) {
			return fmt.Errorf("automatic captions are unavailable for language %q", preferences.SubtitleLanguage)
		}
		if !manual && !automatic {
			return fmt.Errorf("subtitle language %q is unavailable", preferences.SubtitleLanguage)
		}
	}
	return nil
}

func selectVideoSource(metadata Metadata, quality Quality, container VideoContainer) (sourceSelection, error) {
	var compatibleVideo, compatibleAudio bool
	var combined, videoOnly, audioOnly []Format
	for _, format := range metadata.Formats {
		switch format.Kind() {
		case FormatCombined:
			if videoCompatible(format.VideoCodec, container) && audioCompatible(format.AudioCodec, container) {
				compatibleVideo, compatibleAudio = true, true
				if matchesQuality(format.Height, quality) && safeFormatID(format.ID) {
					combined = append(combined, format)
				}
			}
		case FormatVideoOnly:
			if videoCompatible(format.VideoCodec, container) {
				compatibleVideo = true
				if matchesQuality(format.Height, quality) && safeFormatID(format.ID) {
					videoOnly = append(videoOnly, format)
				}
			}
		case FormatAudioOnly:
			if audioCompatible(format.AudioCodec, container) {
				compatibleAudio = true
				if safeFormatID(format.ID) {
					audioOnly = append(audioOnly, format)
				}
			}
		}
	}
	if !compatibleVideo {
		return sourceSelection{}, fmt.Errorf("no video stream compatible with %s is available", container)
	}
	if !compatibleAudio {
		return sourceSelection{}, fmt.Errorf("no audio stream compatible with %s is available", container)
	}

	candidates := make([]sourceSelection, 0, len(combined)+len(videoOnly))
	for _, format := range combined {
		candidates = append(candidates, sourceSelection{
			formats:  []Format{format},
			selector: format.ID,
			height:   format.Height,
			bitrate:  format.Bitrate,
		})
	}
	if len(audioOnly) > 0 {
		sort.Slice(audioOnly, func(i, j int) bool {
			return betterAudio(audioOnly[i], audioOnly[j])
		})
		for _, video := range videoOnly {
			candidates = append(candidates, sourceSelection{
				formats:  []Format{video, audioOnly[0]},
				selector: video.ID + "+" + audioOnly[0].ID,
				height:   video.Height,
				bitrate:  video.Bitrate + audioRate(audioOnly[0]),
			})
		}
	}
	if len(candidates) == 0 {
		if !quality.BestAvailable {
			return sourceSelection{}, fmt.Errorf("no %s-compatible video and audio formats are available at %dp; choose another resolution or container", container, quality.Height)
		}
		if quality.MaxHeight > 0 {
			return sourceSelection{}, fmt.Errorf("no compatible video-and-audio format is available at or below %dp", quality.MaxHeight)
		}
		return sourceSelection{}, errors.New("no compatible video-and-audio format combination is available")
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].height != candidates[j].height {
			return candidates[i].height > candidates[j].height
		}
		if candidates[i].bitrate != candidates[j].bitrate {
			return candidates[i].bitrate > candidates[j].bitrate
		}
		return candidates[i].selector < candidates[j].selector
	})
	return candidates[0], nil
}

func selectAudioSource(metadata Metadata) (Format, error) {
	var available []Format
	for _, format := range metadata.Formats {
		if (format.Kind() == FormatAudioOnly || format.Kind() == FormatCombined) && safeFormatID(format.ID) {
			available = append(available, format)
		}
	}
	if len(available) == 0 {
		return Format{}, errors.New("no audio format is available for this media")
	}
	sort.SliceStable(available, func(i, j int) bool {
		iAudioOnly := available[i].Kind() == FormatAudioOnly
		jAudioOnly := available[j].Kind() == FormatAudioOnly
		if iAudioOnly != jAudioOnly {
			return iAudioOnly
		}
		return betterAudio(available[i], available[j])
	})
	return available[0], nil
}

func appendSubtitleArguments(plan *ExecutionPlan, metadata Metadata, preferences Preferences) error {
	if !preferences.WriteSubtitles && !preferences.WriteAutomaticCaptions {
		return nil
	}
	language := preferences.SubtitleLanguage
	manualAvailable := len(metadata.Subtitles[language]) > 0
	automaticAvailable := len(metadata.AutomaticCaptions[language]) > 0
	if !safeLanguageCode(language) || (!manualAvailable && !automaticAvailable) {
		return fmt.Errorf("subtitle language %q is unavailable", language)
	}
	if preferences.WriteSubtitles && manualAvailable {
		plan.Args = append(plan.Args, "--write-subs")
	}
	if preferences.WriteAutomaticCaptions && automaticAvailable {
		plan.Args = append(plan.Args, "--write-auto-subs")
	}
	if preferences.WriteSubtitles && !manualAvailable || preferences.WriteAutomaticCaptions && !automaticAvailable {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("Only available subtitle sources for %s will be written.", language))
	}
	plan.Args = append(plan.Args, "--sub-langs="+language)
	return nil
}

func matchesQuality(height int, quality Quality) bool {
	return quality.BestAvailable && (quality.MaxHeight <= 0 || height <= quality.MaxHeight) || height == quality.Height
}

func hasCompatibleQualityAtOrBelow(metadata Metadata, container VideoContainer, maxHeight int) bool {
	for _, height := range metadata.VideoResolutions() {
		if height <= maxHeight {
			if _, err := selectVideoSource(metadata, Quality{Height: height}, container); err == nil {
				return true
			}
		}
	}
	return false
}

func betterAudio(left, right Format) bool {
	leftRate, rightRate := audioRate(left), audioRate(right)
	if leftRate != rightRate {
		return leftRate > rightRate
	}
	return left.ID < right.ID
}

func audioRate(format Format) float64 {
	if format.AudioBitrate > 0 {
		return format.AudioBitrate
	}
	return format.Bitrate
}

func videoCompatible(codec string, container VideoContainer) bool {
	switch container {
	case ContainerMKV:
		return codec != "" && !strings.EqualFold(codec, "none")
	case ContainerMP4:
		return hasCodecPrefix(codec, "avc1", "avc3", "h264", "hev1", "hvc1", "hevc", "av01", "av1", "mp4v", "mpeg4")
	case ContainerWebM:
		return hasCodecPrefix(codec, "vp8", "vp08", "vp9", "vp09", "av1", "av01")
	default:
		return false
	}
}

func audioCompatible(codec string, container VideoContainer) bool {
	switch container {
	case ContainerMKV:
		return codec != "" && !strings.EqualFold(codec, "none")
	case ContainerMP4:
		return hasCodecPrefix(codec, "mp4a", "aac", "alac", "mp3", "ac-3", "ec-3")
	case ContainerWebM:
		return hasCodecPrefix(codec, "opus", "vorbis")
	default:
		return false
	}
}

func hasCodecPrefix(codec string, prefixes ...string) bool {
	codec = strings.ToLower(strings.TrimSpace(codec))
	for _, prefix := range prefixes {
		if strings.HasPrefix(codec, prefix) {
			return true
		}
	}
	return false
}

func audioCodecMatches(codec string, format AudioFormat) bool {
	switch format {
	case AudioMP3:
		return hasCodecPrefix(codec, "mp3")
	case AudioOpus:
		return hasCodecPrefix(codec, "opus")
	case AudioM4A:
		return hasCodecPrefix(codec, "mp4a", "aac", "alac")
	case AudioWAV:
		return hasCodecPrefix(codec, "pcm")
	default:
		return false
	}
}

func audioExtensionMatches(extension string, format AudioFormat) bool {
	extension = strings.ToLower(strings.TrimPrefix(extension, "."))
	switch format {
	case AudioMP3:
		return extension == "mp3"
	case AudioOpus:
		return extension == "opus"
	case AudioM4A:
		return extension == "m4a"
	case AudioWAV:
		return extension == "wav"
	default:
		return false
	}
}

func validVideoContainer(container VideoContainer) bool {
	return container == ContainerMP4 || container == ContainerMKV || container == ContainerWebM
}

func validAudioFormat(format AudioFormat) bool {
	return format == AudioMP3 || format == AudioOpus || format == AudioM4A || format == AudioWAV || format == AudioBest
}

func safeFormatID(id string) bool {
	if id == "" {
		return false
	}
	if id[0] == '-' {
		return false
	}
	for _, char := range id {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' || char == '-' || char == '.') {
			return false
		}
	}
	return true
}

func safeLanguageCode(language string) bool {
	if language == "" || strings.EqualFold(language, "all") {
		return false
	}
	if language[0] == '-' {
		return false
	}
	for _, char := range language {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' || char == '-') {
			return false
		}
	}
	return true
}

func hasControlCharacters(value string) bool {
	for _, character := range value {
		if unicode.IsControl(character) {
			return true
		}
	}
	return false
}

func formatSize(format Format) (int64, SizeAccuracy, bool) {
	if format.FileSize != nil && *format.FileSize >= 0 {
		return *format.FileSize, SizeExact, true
	}
	if format.FileSizeApprox != nil && *format.FileSizeApprox >= 0 {
		return *format.FileSizeApprox, SizeApproximate, true
	}
	return 0, "", false
}

func formatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	size := float64(bytes)
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	for _, suffix := range units {
		size /= unit
		if size < unit || suffix == units[len(units)-1] {
			return fmt.Sprintf("%.1f %s", size, suffix)
		}
	}
	return fmt.Sprintf("%d B", bytes)
}

// CommandPreview renders a POSIX-shell-escaped display string. It is not for execution.
func CommandPreview(executable string, arguments []string) string {
	parts := make([]string, 0, len(arguments)+1)
	parts = append(parts, shellQuote(executable))
	for _, argument := range arguments {
		parts = append(parts, shellQuote(argument))
	}
	return strings.Join(parts, " ")
}

func shellQuote(value string) string {
	if value != "" {
		safe := true
		for _, char := range value {
			if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
				(char >= '0' && char <= '9') || strings.ContainsRune("_./:=,+@%-", char)) {
				safe = false
				break
			}
		}
		if safe {
			return value
		}
	}
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
