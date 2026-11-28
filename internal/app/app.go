package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/dag12y/mediafetch/internal/config"
	"github.com/dag12y/mediafetch/internal/downloader"
	"github.com/dag12y/mediafetch/internal/history"
	"github.com/dag12y/mediafetch/internal/ui"
	"github.com/dag12y/mediafetch/platform"
)

// Version is overridden by the build with -ldflags.
var Version = "0.1.1-dev"

type metadataInspector interface {
	Inspect(context.Context, string) (downloader.Metadata, error)
}

type services struct {
	inspector metadataInspector
	executor  downloader.Executor
	clipboard func() (string, error)
	detect    func() []downloader.Dependency
	helpers   *platform.Helpers
	runUI     func(string, services) error
	warnings  io.Writer
}

func productionServices() services {
	helpers := platform.New()
	return services{
		inspector: downloader.NewInspector(0),
		executor:  downloader.NewYTDLPExecutor(),
		clipboard: helpers.ClipboardURL,
		detect:    downloader.Detect,
		helpers:   helpers,
		runUI:     launchUI,
	}
}

// Execute handles command-line options and launches the terminal interface.
func Execute(args []string, stdout, stderr io.Writer) error {
	return execute(args, stdout, stderr, productionServices())
}

func execute(args []string, stdout, stderr io.Writer, deps services) error {
	deps.warnings = stderr
	if len(args) > 0 {
		switch args[0] {
		case "help":
			writeUsage(stdout)
			return nil
		case "download":
			return executeDownload(args[1:], stdout, stderr, deps)
		case "inspect":
			return executeInspect(args[1:], stdout, deps)
		case "doctor":
			return executeDoctor(stdout, deps)
		case "config":
			return executeConfig(args[1:], stdout)
		case "history":
			return executeHistory(args[1:], stdout)
		}
	}
	return executeInteractive(args, stdout, stderr, deps)
}

func executeInteractive(args []string, stdout, stderr io.Writer, deps services) error {
	flags := flag.NewFlagSet("mediafetch", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var help bool
	var showVersion bool
	var initialURL string
	var clipboard bool
	flags.BoolVar(&help, "help", false, "show usage information")
	flags.BoolVar(&help, "h", false, "show usage information")
	flags.BoolVar(&showVersion, "version", false, "show version")
	flags.StringVar(&initialURL, "url", "", "open the URL field with a media URL")
	flags.BoolVar(&clipboard, "clipboard", false, "open the URL field with the clipboard URL")
	flags.Usage = func() { writeUsage(stdout) }
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if help {
		writeUsage(stdout)
		return nil
	}
	if showVersion {
		_, err := fmt.Fprintf(stdout, "mediafetch %s\n", Version)
		return err
	}
	if flags.NArg() > 1 {
		return fmt.Errorf("expected at most one URL; use --help for usage")
	}
	if flags.NArg() == 1 {
		if initialURL != "" || clipboard {
			return errors.New("provide a URL either positionally, with --url, or with --clipboard")
		}
		initialURL = flags.Arg(0)
	}
	if clipboard && initialURL != "" {
		return errors.New("--clipboard and --url cannot be used together")
	}
	if clipboard {
		if deps.clipboard == nil {
			return errors.New("clipboard integration is unavailable")
		}
		var err error
		initialURL, err = deps.clipboard()
		if err != nil {
			return fmt.Errorf("read clipboard: %w", err)
		}
	}
	if initialURL != "" {
		var err error
		initialURL, err = downloader.ValidateURL(initialURL)
		if err != nil {
			return err
		}
	}
	if deps.runUI != nil {
		return deps.runUI(initialURL, deps)
	}
	return launchUI(initialURL, deps)
}

func launchUI(initialURL string, deps services) error {
	if deps.detect == nil {
		deps.detect = downloader.Detect
	}
	dependencies := deps.detect()
	model := ui.NewModelWithExecutor(Version, dependencies, deps.executor)
	if initialURL != "" {
		model = ui.NewModelWithURL(Version, dependencies, initialURL)
		model.SetExecutor(deps.executor)
	}
	cfg, err := config.Load()
	if err != nil {
		if deps.warnings != nil {
			_, _ = fmt.Fprintf(deps.warnings, "Warning: configuration could not be loaded; using defaults without replacing the file: %q\n", err.Error())
		}
		cfg, err = config.Defaults()
		if err != nil {
			return err
		}
	}
	preferences, err := cfg.DownloaderPreferences()
	if err != nil {
		return err
	}
	model.SetDefaultPreferences(preferences)
	model.SetDownloadRecorder(recordDownloadHistory)
	model.SetClipboardFetcher(deps.clipboard)
	if deps.helpers != nil {
		model.SetDesktopActions(deps.helpers.OpenFile, deps.helpers.OpenFolder, deps.helpers.Notify, cfg.Notifications)
	}
	_, err = tea.NewProgram(model).Run()
	return err
}

func executeDownload(args []string, stdout, stderr io.Writer, deps services) error {
	url, flagArgs, err := splitLeadingURL(args)
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("mediafetch download", flag.ContinueOnError)
	flags.SetOutput(stderr)
	qualityFlag := flags.String("quality", "", "best or an exact available height such as 720")
	formatFlag := flags.String("format", "", "video container or audio format")
	outputFlag := flags.String("output", "", "destination directory")
	audioFlag := flags.Bool("audio", false, "download audio only")
	presetFlag := flags.String("preset", "", "built-in quality or audio preset")
	subtitlesFlag := flags.Bool("subtitles", false, "download manual subtitles")
	autoCaptionsFlag := flags.Bool("auto-captions", false, "download automatic captions")
	languageFlag := flags.String("subtitle-language", "", "available subtitle language code")
	thumbnailFlag := flags.Bool("thumbnail", false, "save the thumbnail")
	noMetadataFlag := flags.Bool("no-metadata", false, "do not embed metadata")
	speedLimitFlag := flags.String("speed-limit", "", "limit download speed (for example 2M)")
	if err := flags.Parse(flagArgs); err != nil {
		return err
	}
	if url == "" {
		if flags.NArg() != 1 {
			return errors.New("download requires exactly one URL")
		}
		url = flags.Arg(0)
	} else if flags.NArg() != 0 {
		return errors.New("download accepts exactly one URL")
	}
	target, err := downloader.ValidateURL(url)
	if err != nil {
		return err
	}
	if deps.inspector == nil || deps.executor == nil {
		return errors.New("download services are unavailable")
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	preferences, err := cfg.DownloaderPreferences()
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	metadata, err := deps.inspector.Inspect(ctx, target)
	if err != nil {
		return err
	}
	if *presetFlag != "" {
		presetPreferences, presetErr := config.ApplyPreset(*presetFlag, metadata)
		if presetErr != nil {
			return presetErr
		}
		presetPreferences.Destination = preferences.Destination
		presetPreferences.VideoContainer = preferences.VideoContainer
		presetPreferences.WriteSubtitles = preferences.WriteSubtitles
		presetPreferences.WriteAutomaticCaptions = preferences.WriteAutomaticCaptions
		presetPreferences.SubtitleLanguage = preferences.SubtitleLanguage
		presetPreferences.SaveThumbnail = preferences.SaveThumbnail
		presetPreferences.EmbedMetadata = preferences.EmbedMetadata
		presetPreferences.RateLimit = preferences.RateLimit
		preferences = presetPreferences
	}
	if *audioFlag {
		preferences.Type = downloader.DownloadAudioOnly
	}
	if *qualityFlag != "" {
		if preferences.Type == downloader.DownloadAudioOnly {
			return errors.New("--quality does not apply to audio-only downloads")
		}
		if strings.EqualFold(*qualityFlag, "best") {
			preferences.Quality = downloader.Quality{BestAvailable: true}
		} else {
			height, parseErr := strconv.Atoi(*qualityFlag)
			if parseErr != nil || height <= 0 {
				return fmt.Errorf("quality must be \"best\" or a positive exact height: %q", *qualityFlag)
			}
			preferences.Quality = downloader.Quality{Height: height}
		}
	}
	if *formatFlag != "" {
		if preferences.Type == downloader.DownloadAudioOnly {
			preferences.AudioFormat = downloader.AudioFormat(strings.ToLower(*formatFlag))
		} else {
			preferences.VideoContainer = downloader.VideoContainer(strings.ToLower(*formatFlag))
		}
	}
	if *outputFlag != "" {
		preferences.Destination, err = downloader.ResolveDestination(*outputFlag)
		if err != nil {
			return err
		}
	}
	if *subtitlesFlag || *autoCaptionsFlag {
		preferences.WriteSubtitles = *subtitlesFlag
		preferences.WriteAutomaticCaptions = *autoCaptionsFlag
	}
	if *languageFlag != "" {
		preferences.SubtitleLanguage = *languageFlag
	}
	if *thumbnailFlag {
		preferences.SaveThumbnail = true
	}
	if *noMetadataFlag {
		preferences.EmbedMetadata = false
	}
	if *speedLimitFlag != "" {
		preferences.RateLimit = *speedLimitFlag
	}
	plan, err := downloader.BuildPlan(metadata, preferences)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "Downloading %q (%s, %s) to %q\n",
		titleForDisplay(metadata.Title), plan.SelectedQuality, plan.ExpectedOutputFormat, plan.Destination); err != nil {
		return err
	}
	progress := newCLIProgress(stderr)
	result, err := deps.executor.Execute(ctx, plan, progress.Report)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "Download complete: %q\n", result.OutputPath); err != nil {
		return err
	}
	historyErr := recordDownloadHistory(metadata, plan, result)
	if historyErr != nil {
		_, _ = fmt.Fprintf(stderr, "Warning: download succeeded but history could not be updated: %q\n", historyErr.Error())
	}
	if cfg.Notifications && deps.helpers != nil {
		if notifyErr := deps.helpers.Notify("Download complete", titleForDisplay(metadata.Title)); notifyErr != nil {
			_, _ = fmt.Fprintf(stderr, "Warning: desktop notification unavailable: %q\n", notifyErr.Error())
		}
	}
	return nil
}

func recordDownloadHistory(metadata downloader.Metadata, plan downloader.ExecutionPlan, result downloader.DownloadResult) error {
	store, err := history.DefaultStore()
	if err != nil {
		return err
	}
	return store.Add(history.Entry{
		Title:        metadata.Title,
		MediaID:      metadata.ID,
		Extractor:    metadata.Extractor,
		URL:          plan.MediaURL,
		OutputPath:   result.OutputPath,
		OutputFormat: plan.ExpectedOutputFormat,
		SizeBytes:    result.SizeBytes,
		SizeKnown:    result.SizeKnown,
	})
}

func splitLeadingURL(args []string) (string, []string, error) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:], nil
	}
	return "", args, nil
}

type cliProgress struct {
	mu       sync.Mutex
	writer   io.Writer
	last     downloader.DownloadPhase
	nextMark float64
}

func newCLIProgress(writer io.Writer) *cliProgress {
	return &cliProgress{writer: writer, nextMark: 10}
}

func (p *cliProgress) Report(event downloader.ProgressEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.writer == nil {
		return
	}
	if event.Phase != p.last {
		_, _ = fmt.Fprintf(p.writer, "%s\n", event.Phase)
		p.last = event.Phase
	}
	if event.Phase != downloader.PhaseDownloading || event.Percent == nil {
		return
	}
	percent := *event.Percent
	if percent < p.nextMark {
		return
	}
	_, _ = fmt.Fprintf(p.writer, "Download progress: %.1f%% (%s)\n",
		percent, formatProgressBytes(event.DownloadedBytes, event.TotalBytes, event.TotalIsEstimate))
	for p.nextMark <= percent {
		p.nextMark += 10
	}
}

func formatProgressBytes(downloaded int64, total *int64, estimate bool) string {
	if downloaded < 0 {
		downloaded = 0
	}
	if total == nil || *total < 0 {
		return fmt.Sprintf("%d bytes downloaded", downloaded)
	}
	prefix := ""
	if estimate {
		prefix = "~"
	}
	return fmt.Sprintf("%d / %s%d bytes", downloaded, prefix, *total)
}

func executeInspect(args []string, stdout io.Writer, deps services) error {
	if len(args) != 1 {
		return errors.New("inspect requires exactly one URL")
	}
	target, err := downloader.ValidateURL(args[0])
	if err != nil {
		return err
	}
	if deps.inspector == nil {
		return errors.New("metadata inspection is unavailable")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	metadata, err := deps.inspector.Inspect(ctx, target)
	if err != nil {
		return err
	}
	videoCount, audioCount := metadata.FormatCounts()
	if _, err := fmt.Fprintf(stdout,
		"Title: %q\nUploader: %q\nPlatform: %q\nDuration: %s\nMaximum resolution: %s\nFormats: %d video, %d audio\nVideo resolutions: %s\nSubtitles: %d languages; automatic captions: %d languages\n",
		titleForDisplay(metadata.Title), metadata.DisplayUploader(), metadata.Extractor,
		downloader.FormatDuration(metadata.Duration), maxResolution(metadata),
		videoCount, audioCount, strings.Join(resolutionLabels(metadata), ", "),
		len(metadata.Subtitles), len(metadata.AutomaticCaptions)); err != nil {
		return err
	}
	const maxFormats = 20
	for index, format := range metadata.Formats {
		if index == maxFormats {
			_, err := fmt.Fprintf(stdout, "... %d more formats omitted\n", len(metadata.Formats)-maxFormats)
			return err
		}
		quality := "audio"
		if format.Height > 0 {
			quality = fmt.Sprintf("%dp", format.Height)
		}
		if _, err := fmt.Fprintf(stdout, "  %q  %s  %s  %q/%q\n",
			format.ID, quality, format.Extension, format.VideoCodec, format.AudioCodec); err != nil {
			return err
		}
	}
	return nil
}

func executeDoctor(stdout io.Writer, deps services) error {
	if deps.detect == nil {
		deps.detect = downloader.Detect
	}
	required := map[string]string{
		"yt-dlp":  "sudo pacman -S yt-dlp",
		"FFmpeg":  "sudo pacman -S ffmpeg",
		"ffprobe": "sudo pacman -S ffmpeg",
	}
	failed := false
	for _, dependency := range deps.detect() {
		status := "available"
		if dependency.Message != "" {
			status = "missing or unusable"
			failed = true
		}
		if _, err := fmt.Fprintf(stdout, "%-10s %-20s %s\n", dependency.Name, status, dependency.Version); err != nil {
			return err
		}
		if suggestion := required[dependency.Name]; dependency.Message != "" {
			if _, err := fmt.Fprintf(stdout, "  Required; install suggestion (Arch): %s\n", suggestion); err != nil {
				return err
			}
		}
	}
	if deps.helpers != nil {
		diagnostics := deps.helpers.Detect()
		installHints := map[string]string{
			"wl-paste":            "sudo pacman -S wl-clipboard",
			"notify-send":         "sudo pacman -S libnotify",
			"xdg-open":            "sudo pacman -S xdg-utils",
			"ghostty":             "install Ghostty or another supported terminal",
			"foot":                "install foot or another supported terminal",
			"kitty":               "install kitty or another supported terminal",
			"alacritty":           "install alacritty or another supported terminal",
			"wezterm":             "install WezTerm or another supported terminal",
			"gnome-terminal":      "install GNOME Terminal or another supported terminal",
			"x-terminal-emulator": "install a supported terminal emulator",
		}
		for _, tool := range diagnostics.Tools {
			status := "unavailable"
			if tool.Available {
				status = "available"
			}
			if _, err := fmt.Fprintf(stdout, "%-20s %-12s optional\n", tool.Name, status); err != nil {
				return err
			}
			if !tool.Available && installHints[tool.Name] != "" {
				if _, err := fmt.Fprintf(stdout, "  Install suggestion: %s\n", installHints[tool.Name]); err != nil {
					return err
				}
			}
		}
	}
	if failed {
		return errors.New("one or more required dependencies are unavailable")
	}
	return nil
}

func executeConfig(args []string, stdout io.Writer) error {
	action := "show"
	if len(args) > 0 {
		action = args[0]
		args = args[1:]
	}
	switch action {
	case "show":
		if len(args) != 0 {
			return errors.New("config show takes no arguments")
		}
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		path, err := config.ConfigPath()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "Configuration: %q\nDownload type: %s\nQuality: %s\nVideo container: %s\nAudio format: %s\nDestination: %q\nManual subtitles: %t\nAutomatic captions: %t\nSubtitle language: %q\nThumbnail: %t\nEmbed metadata: %t\nNotifications: %t\nSpeed limit: %s\n",
			path, cfg.DownloadType, configQualityLabel(cfg), cfg.VideoContainer, cfg.AudioFormat,
			cfg.Destination, cfg.WriteSubtitles, cfg.WriteAutomaticCaptions, cfg.SubtitleLanguage,
			cfg.SaveThumbnail, cfg.EmbedMetadata, cfg.Notifications, emptyLabel(cfg.SpeedLimit, "unlimited"))
		return err
	case "path":
		if len(args) != 0 {
			return errors.New("config path takes no arguments")
		}
		path, err := config.ConfigPath()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, path)
		return err
	case "reset":
		flags := flag.NewFlagSet("mediafetch config reset", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		yes := flags.Bool("yes", false, "confirm resetting settings")
		if err := flags.Parse(args); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("config reset accepts only --yes")
		}
		if !*yes {
			return errors.New("reset requires explicit confirmation: mediafetch config reset --yes")
		}
		cfg, err := config.Reset()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "Configuration reset to defaults. Destination: %q\n", cfg.Destination)
		return err
	case "set":
		if len(args) != 2 {
			return errors.New("usage: mediafetch config set KEY VALUE")
		}
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if err := setConfigValue(&cfg, args[0], args[1]); err != nil {
			return err
		}
		if err := config.Save(cfg); err != nil {
			return err
		}
		path, err := config.ConfigPath()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "Updated %s in %q\n", args[0], path)
		return err
	default:
		return fmt.Errorf("unknown config action %q; use show, path, set, or reset --yes", action)
	}
}

func setConfigValue(cfg *config.Config, key, value string) error {
	parseBool := func() (bool, error) {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return false, fmt.Errorf("%s must be true or false", key)
		}
		return parsed, nil
	}
	switch key {
	case "download-type":
		switch value {
		case "video", string(downloader.DownloadVideoWithAudio):
			cfg.DownloadType = downloader.DownloadVideoWithAudio
		case "audio", string(downloader.DownloadAudioOnly):
			cfg.DownloadType = downloader.DownloadAudioOnly
		default:
			return errors.New("download-type must be video or audio")
		}
	case "quality":
		value = strings.TrimSuffix(strings.ToLower(value), "p")
		switch {
		case value == "best":
			cfg.QualityMode, cfg.QualityHeight = config.QualityBest, 0
		case strings.HasPrefix(value, "at-most:"):
			height, err := strconv.Atoi(strings.TrimPrefix(value, "at-most:"))
			if err != nil {
				return errors.New("quality at-most value must be an integer height")
			}
			cfg.QualityMode, cfg.QualityHeight = config.QualityAtMost, height
		default:
			height, err := strconv.Atoi(value)
			if err != nil {
				return errors.New("quality must be best, at-most:HEIGHT, or an exact height")
			}
			cfg.QualityMode, cfg.QualityHeight = config.QualityExact, height
		}
	case "video-container":
		cfg.VideoContainer = downloader.VideoContainer(strings.ToLower(value))
	case "audio-format":
		cfg.AudioFormat = downloader.AudioFormat(strings.ToLower(value))
	case "destination":
		destination, err := downloader.ResolveDestination(value)
		if err != nil {
			return err
		}
		cfg.Destination = destination
	case "subtitles":
		enabled, err := parseBool()
		if err != nil {
			return err
		}
		cfg.WriteSubtitles = enabled
	case "automatic-captions":
		enabled, err := parseBool()
		if err != nil {
			return err
		}
		cfg.WriteAutomaticCaptions = enabled
	case "subtitle-language":
		cfg.SubtitleLanguage = value
	case "thumbnail":
		enabled, err := parseBool()
		if err != nil {
			return err
		}
		cfg.SaveThumbnail = enabled
	case "metadata":
		enabled, err := parseBool()
		if err != nil {
			return err
		}
		cfg.EmbedMetadata = enabled
	case "notifications":
		enabled, err := parseBool()
		if err != nil {
			return err
		}
		cfg.Notifications = enabled
	case "speed-limit":
		cfg.SpeedLimit = value
	default:
		return fmt.Errorf("unknown configuration key %q", key)
	}
	return cfg.Validate()
}

func executeHistory(args []string, stdout io.Writer) error {
	store, err := history.DefaultStore()
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "clear" {
		return errors.New("clearing history requires explicit confirmation: mediafetch history clear --yes")
	}
	if len(args) == 2 && args[0] == "clear" && args[1] == "--yes" {
		if err := store.Clear(); err != nil {
			return err
		}
		_, err := fmt.Fprintln(stdout, "Download history cleared.")
		return err
	}
	if len(args) != 0 {
		return errors.New("usage: mediafetch history [clear --yes]")
	}
	entries, err := store.List(20)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if _, err := fmt.Fprintf(stdout, "%s  %q  %q  %q\n",
			entry.DownloadedAt.Local().Format("2006-01-02 15:04"),
			entry.Title, entry.OutputPath, entry.URL); err != nil {
			return err
		}
	}
	if len(entries) == 0 {
		_, err = fmt.Fprintln(stdout, "No downloads in history.")
	}
	return err
}

func writeUsage(writer io.Writer) {
	_, _ = fmt.Fprintln(writer, `Usage: mediafetch [URL] [--url URL] [--clipboard]
  mediafetch download URL [--quality best|HEIGHT] [--format FORMAT] [--audio] [--output DIR]
  mediafetch inspect URL
  mediafetch doctor
  mediafetch config [show|path|set KEY VALUE|reset --yes]
  mediafetch history [clear --yes]
  mediafetch --help
  mediafetch --version`)
}

func titleForDisplay(value string) string {
	if strings.TrimSpace(value) == "" {
		return "Untitled media"
	}
	return value
}

func maxResolution(metadata downloader.Metadata) string {
	if height := metadata.MaxResolution(); height > 0 {
		return fmt.Sprintf("%dp", height)
	}
	return "Unknown"
}

func resolutionLabels(metadata downloader.Metadata) []string {
	heights := metadata.VideoResolutions()
	if len(heights) == 0 {
		return []string{"None"}
	}
	labels := make([]string, len(heights))
	for i, height := range heights {
		labels[i] = fmt.Sprintf("%dp", height)
	}
	return labels
}

func configQualityLabel(cfg config.Config) string {
	if cfg.QualityMode == config.QualityBest {
		return "Best available"
	}
	if cfg.QualityMode == config.QualityAtMost {
		return fmt.Sprintf("Best available up to %dp", cfg.QualityHeight)
	}
	return fmt.Sprintf("Exact %dp", cfg.QualityHeight)
}

func emptyLabel(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
