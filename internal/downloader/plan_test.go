package downloader

import (
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBuildVideoPlanUsesCompatibleExactQuality(t *testing.T) {
	metadata, err := ParseMetadata(readFixture(t, "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	preferences, err := DefaultPreferences(metadata)
	if err != nil {
		t.Fatal(err)
	}
	preferences.Destination = t.TempDir()
	plan, err := BuildPlan(metadata, preferences)
	if err != nil {
		t.Fatalf("BuildPlan returned error: %v", err)
	}
	if plan.SelectedQuality != "720p" || plan.ExpectedOutputFormat != "mp4" {
		t.Errorf("selected output = %s/%s, want 720p/mp4", plan.SelectedQuality, plan.ExpectedOutputFormat)
	}
	if len(plan.SelectedFormats) != 1 || plan.SelectedFormats[0].ID != "combined-720" {
		t.Errorf("selected formats = %#v", plan.SelectedFormats)
	}
	if got, want := plan.EstimatedDownloadSize, (SizeEstimate{Bytes: 123456, Accuracy: SizeExact, Known: true}); got != want {
		t.Errorf("size estimate = %#v, want %#v", got, want)
	}
	wantArgs := []string{
		"--ignore-config", "--no-playlist", "--no-overwrites",
		"--paths=" + filepath.Clean(preferences.Destination),
		"--output", "%(title)s [%(id)s].%(ext)s",
		"--format", "combined-720", "--remux-video", "mp4",
		"--embed-metadata", "--", metadata.OriginalURL,
	}
	if !reflect.DeepEqual(plan.Args, wantArgs) {
		t.Errorf("arguments = %#v, want %#v", plan.Args, wantArgs)
	}
	if plan.Preview != CommandPreview(plan.Executable, plan.Args) {
		t.Errorf("preview = %q, want escaped command", plan.Preview)
	}
	if strings.Contains(plan.Preview, "&&") {
		t.Errorf("preview should not contain a command separator: %q", plan.Preview)
	}
}

func TestBuildVideoPlanSelectsSeparateStreamsAndAddsTheirSizes(t *testing.T) {
	metadata := Metadata{
		OriginalURL: "https://media.example/video",
		Formats: []Format{
			{ID: "video-720", Extension: "mp4", Height: 720, VideoCodec: "avc1", AudioCodec: "none", FileSize: int64Pointer(200)},
			{ID: "audio", Extension: "m4a", VideoCodec: "none", AudioCodec: "aac", FileSize: int64Pointer(50)},
		},
	}
	preferences := Preferences{
		Type: DownloadVideoWithAudio, Quality: Quality{Height: 720},
		VideoContainer: ContainerMP4, AudioFormat: AudioMP3, Destination: t.TempDir(),
	}
	plan, err := BuildPlan(metadata, preferences)
	if err != nil {
		t.Fatalf("BuildPlan returned error: %v", err)
	}
	if got, want := plan.Args[6:10], []string{"--format", "video-720+audio", "--remux-video", "mp4"}; !reflect.DeepEqual(got, want) {
		t.Errorf("separate-stream arguments = %#v, want format and remux flags", got)
	}
	if plan.EstimatedDownloadSize.Bytes != 250 || !plan.EstimatedDownloadSize.Known {
		t.Errorf("estimated source size = %#v, want 250 exact bytes", plan.EstimatedDownloadSize)
	}
	if !plan.RequiresRemux || len(plan.SelectedFormats) != 2 {
		t.Errorf("plan did not retain both streams/remux requirement: %#v", plan)
	}
}

func TestBuildPlanRejectsMissingCompatibleQualityAndUnsafeFormatID(t *testing.T) {
	metadata, err := ParseMetadata(readFixture(t, "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	preferences, err := DefaultPreferences(metadata)
	if err != nil {
		t.Fatal(err)
	}
	preferences.Destination = t.TempDir()
	preferences.Quality = Quality{Height: 1080}
	if _, err := BuildPlan(metadata, preferences); err == nil || !strings.Contains(err.Error(), "no mp4-compatible") {
		t.Errorf("incompatible exact quality error = %v", err)
	}

	metadata.Formats[0].ID = "--exec"
	preferences.Quality = Quality{Height: 720}
	if plan, err := BuildPlan(metadata, preferences); err == nil || len(plan.Args) != 0 {
		t.Errorf("unsafe format ID produced a plan: %#v, error %v", plan, err)
	}
}

func TestBuildPlanValidatesAndAppliesRateLimit(t *testing.T) {
	metadata, err := ParseMetadata(readFixture(t, "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	preferences, err := DefaultPreferences(metadata)
	if err != nil {
		t.Fatal(err)
	}
	preferences.Destination = t.TempDir()
	preferences.RateLimit = "2M"
	plan, err := BuildPlan(metadata, preferences)
	if err != nil {
		t.Fatal(err)
	}
	if !containsString(plan.Args, "--limit-rate") ||
		plan.Args[indexString(plan.Args, "--limit-rate")+1] != "2M" {
		t.Fatalf("plan omitted validated speed limit: %#v", plan.Args)
	}

	for _, invalid := range []string{"0", "-1M", "2M --exec", "1.5M", "01K"} {
		preferences.RateLimit = invalid
		if _, err := BuildPlan(metadata, preferences); err == nil {
			t.Errorf("BuildPlan accepted invalid speed limit %q", invalid)
		}
	}
}

func TestBuildPlanHandlesAudioFormatsAndTranscoding(t *testing.T) {
	tests := []struct {
		name        string
		format      AudioFormat
		wantOutput  string
		wantConvert bool
		wantExtract bool
	}{
		{name: "mp3 extraction", format: AudioMP3, wantOutput: "mp3", wantConvert: true, wantExtract: true},
		{name: "best original", format: AudioBest, wantOutput: "best/original", wantExtract: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			metadata := Metadata{
				OriginalURL: "https://media.example/audio",
				Formats: []Format{{
					ID: "audio", Extension: "m4a", VideoCodec: "none", AudioCodec: "aac",
					AudioBitrate: 128, FileSize: int64Pointer(500),
				}},
			}
			preferences := Preferences{
				Type: DownloadAudioOnly, AudioFormat: test.format, Destination: t.TempDir(),
			}
			plan, err := BuildPlan(metadata, preferences)
			if err != nil {
				t.Fatalf("BuildPlan returned error: %v", err)
			}
			if plan.ExpectedOutputFormat != test.wantOutput || plan.RequiresTranscoding != test.wantConvert || plan.RequiresExtraction != test.wantExtract {
				t.Errorf("audio output/transcoding/extraction = %q/%t/%t", plan.ExpectedOutputFormat, plan.RequiresTranscoding, plan.RequiresExtraction)
			}
			hasExtract := hasArgument(plan.Args, "--extract-audio")
			hasFormat := hasArgumentValue(plan.Args, "--audio-format", string(test.format))
			if hasExtract != test.wantExtract || hasFormat != test.wantExtract {
				t.Errorf("audio flags: extract=%t format=%t args=%#v", hasExtract, hasFormat, plan.Args)
			}
			if test.wantConvert && !strings.Contains(strings.Join(plan.Warnings, " "), "final output size is not predictable") {
				t.Errorf("transcode warning missing: %v", plan.Warnings)
			}
		})
	}
}

func TestBuildPlanAvoidsUnnecessaryAudioConversion(t *testing.T) {
	tests := []struct {
		name        string
		format      AudioFormat
		source      Format
		wantExtract bool
		wantRemux   bool
	}{
		{
			name:   "matching mp3 source",
			format: AudioMP3,
			source: Format{ID: "mp3", Extension: "mp3", VideoCodec: "none", AudioCodec: "mp3"},
		},
		{
			name:        "opus remux",
			format:      AudioOpus,
			source:      Format{ID: "opus", Extension: "webm", VideoCodec: "none", AudioCodec: "opus"},
			wantExtract: true,
			wantRemux:   true,
		},
		{
			name:        "best from combined source",
			format:      AudioBest,
			source:      Format{ID: "combined", Extension: "mp4", Height: 720, VideoCodec: "avc1", AudioCodec: "aac"},
			wantExtract: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			metadata := Metadata{
				OriginalURL: "https://media.example/audio",
				Formats:     []Format{test.source},
			}
			plan, err := BuildPlan(metadata, Preferences{
				Type: DownloadAudioOnly, AudioFormat: test.format, Destination: t.TempDir(),
			})
			if err != nil {
				t.Fatalf("BuildPlan returned error: %v", err)
			}
			if plan.RequiresExtraction != test.wantExtract || plan.RequiresRemux != test.wantRemux || plan.RequiresTranscoding {
				t.Errorf("postprocessing flags = extract:%t remux:%t transcode:%t", plan.RequiresExtraction, plan.RequiresRemux, plan.RequiresTranscoding)
			}
			if hasArgument(plan.Args, "--extract-audio") != test.wantExtract {
				t.Errorf("extract arguments = %#v", plan.Args)
			}
			if test.format == AudioBest && hasArgument(plan.Args, "--audio-format") {
				t.Errorf("Best/original should not force an audio format: %#v", plan.Args)
			}
		})
	}
}

func TestBuildAudioPlanFromCombinedFormatAndSubtitleOptions(t *testing.T) {
	metadata := Metadata{
		OriginalURL: "https://media.example/video",
		Formats: []Format{{
			ID: "combined", Extension: "mp4", Height: 720, VideoCodec: "avc1", AudioCodec: "aac",
		}},
		Subtitles:         map[string][]Subtitle{"en": {{}}},
		AutomaticCaptions: map[string][]Subtitle{"es": {{}}},
	}
	preferences := Preferences{
		Type: DownloadAudioOnly, AudioFormat: AudioMP3, Destination: t.TempDir(),
		WriteSubtitles: true, WriteAutomaticCaptions: true, SubtitleLanguage: "en",
		SaveThumbnail: true, EmbedMetadata: true,
	}
	plan, err := BuildPlan(metadata, preferences)
	if err != nil {
		t.Fatalf("BuildPlan returned error: %v", err)
	}
	for _, want := range []string{"--extract-audio", "--write-subs", "--sub-langs=en", "--write-thumbnail", "--embed-metadata"} {
		if !hasArgument(plan.Args, want) {
			t.Errorf("arguments missing %q: %#v", want, plan.Args)
		}
	}
	if hasArgument(plan.Args, "--write-auto-subs") {
		t.Errorf("unavailable automatic captions were requested: %#v", plan.Args)
	}
	if !strings.Contains(strings.Join(plan.Warnings, " "), "Only available subtitle sources") ||
		!strings.Contains(strings.Join(plan.Warnings, " "), "combined source") {
		t.Errorf("missing source-specific warnings: %v", plan.Warnings)
	}

	preferences.SubtitleLanguage = "en/--exec"
	if _, err := BuildPlan(metadata, preferences); err == nil {
		t.Fatal("unsupported or argument-like subtitle language was accepted")
	}
}

func TestBuildPlanEscapesPathsAndArgumentLikeURLs(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "Media's $archive")
	metadata := Metadata{
		OriginalURL: "https://media.example/--help?next=--output",
		Formats: []Format{{
			ID: "combined", Extension: "mp4", Height: 720, VideoCodec: "avc1", AudioCodec: "aac",
		}},
	}
	preferences := Preferences{
		Type: DownloadVideoWithAudio, Quality: Quality{Height: 720},
		VideoContainer: ContainerMP4, Destination: destination,
	}
	plan, err := BuildPlan(metadata, preferences)
	if err != nil {
		t.Fatalf("BuildPlan returned error: %v", err)
	}
	if plan.Args[len(plan.Args)-2] != "--" || plan.Args[len(plan.Args)-1] != metadata.OriginalURL {
		t.Errorf("URL not passed after --: %#v", plan.Args)
	}
	if !hasArgument(plan.Args, "--paths="+destination) {
		t.Errorf("destination was not retained as a single argument: %#v", plan.Args)
	}
	if !strings.Contains(plan.Preview, "'--paths=") || !strings.Contains(plan.Preview, "'\"'\"'") || !strings.Contains(plan.Preview, "$archive'") {
		t.Errorf("preview did not quote path metacharacters: %q", plan.Preview)
	}
	if got, want := CommandPreview("yt-dlp", []string{"--output", "a b", "x'$(touch nope)", "simple/path"}),
		"yt-dlp --output 'a b' 'x'\"'\"'$(touch nope)' simple/path"; got != want {
		t.Errorf("CommandPreview = %q, want %q", got, want)
	}
}

func TestFormatCompatibilityAndSizeEstimation(t *testing.T) {
	tests := []struct {
		name      string
		video     string
		audio     string
		container VideoContainer
		want      bool
	}{
		{name: "h264 mp4", video: "avc1.64001f", audio: "mp4a.40.2", container: ContainerMP4, want: true},
		{name: "vp9 webm", video: "vp9", audio: "opus", container: ContainerWebM, want: true},
		{name: "vp9 incompatible mp4", video: "vp9", audio: "opus", container: ContainerMP4, want: false},
		{name: "aac incompatible webm", video: "vp9", audio: "aac", container: ContainerWebM, want: false},
		{name: "broad mkv support", video: "prores", audio: "flac", container: ContainerMKV, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := videoCompatible(test.video, test.container) && audioCompatible(test.audio, test.container)
			if got != test.want {
				t.Errorf("compatibility = %t, want %t", got, test.want)
			}
		})
	}

	exact := Format{FileSize: int64Pointer(100)}
	approximate := Format{FileSizeApprox: int64Pointer(50)}
	if got, want := EstimateDownloadSize(exact, approximate), (SizeEstimate{Bytes: 150, Accuracy: SizeApproximate, Known: true}); got != want {
		t.Errorf("combined estimate = %#v, want %#v", got, want)
	}
	if got := EstimateDownloadSize(exact, Format{}); got.Known {
		t.Errorf("unknown stream size should make combined estimate unknown: %#v", got)
	}
	if got := EstimateDownloadSize(Format{FileSize: int64Pointer(math.MaxInt64)}, exact); got.Known {
		t.Errorf("overflowing size should be unknown: %#v", got)
	}
	if got := (SizeEstimate{}).Label(); got != "Unknown" {
		t.Errorf("unknown size label = %q", got)
	}
}

func TestValidatePreferencesRejectsInvalidCombinations(t *testing.T) {
	metadata, err := ParseMetadata(readFixture(t, "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	base, err := DefaultPreferences(metadata)
	if err != nil {
		t.Fatal(err)
	}
	base.Destination = t.TempDir()
	tests := []struct {
		name        string
		modify      func(*Preferences)
		wantMessage string
	}{
		{name: "missing quality selection", modify: func(p *Preferences) { p.Quality = Quality{} }, wantMessage: "select Best available"},
		{name: "unsupported resolution", modify: func(p *Preferences) { p.Quality = Quality{Height: 999} }, wantMessage: "not available"},
		{name: "unsupported container", modify: func(p *Preferences) { p.VideoContainer = "avi" }, wantMessage: "unsupported video container"},
		{name: "empty destination", modify: func(p *Preferences) { p.Destination = "" }, wantMessage: "destination directory"},
		{name: "unavailable subtitle language", modify: func(p *Preferences) { p.WriteSubtitles = true; p.SubtitleLanguage = "de" }, wantMessage: "unavailable"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			preferences := base
			test.modify(&preferences)
			if err := ValidatePreferences(metadata, preferences); err == nil || !strings.Contains(err.Error(), test.wantMessage) {
				t.Errorf("ValidatePreferences error = %v, want %q", err, test.wantMessage)
			}
		})
	}

	audioOnly := Metadata{Formats: []Format{{AudioCodec: "aac", VideoCodec: "none"}}}
	if err := ValidatePreferences(audioOnly, base); err == nil || !strings.Contains(err.Error(), "no video stream") {
		t.Errorf("video request without video error = %v", err)
	}
}

func int64Pointer(value int64) *int64 {
	return &value
}

func hasArgument(arguments []string, target string) bool {
	for _, argument := range arguments {
		if argument == target {
			return true
		}
	}
	return false
}

func hasArgumentValue(arguments []string, option, value string) bool {
	for i := 0; i+1 < len(arguments); i++ {
		if arguments[i] == option && arguments[i+1] == value {
			return true
		}
		if strings.HasPrefix(option, "--") && arguments[i] == option+"="+value {
			return true
		}
	}
	return false
}
