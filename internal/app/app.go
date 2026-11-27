package app

import (
	"errors"
	"flag"
	"fmt"
	"io"

	tea "charm.land/bubbletea/v2"
	"github.com/dag12y/mediafetch/internal/downloader"
	"github.com/dag12y/mediafetch/internal/ui"
)

// Version is overridden by the build with -ldflags.
var Version = "0.1.0-dev"

// Execute handles command-line options and launches the terminal interface.
func Execute(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("mediafetch", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var help bool
	var showVersion bool
	var initialURL string
	flags.BoolVar(&help, "help", false, "show usage information")
	flags.BoolVar(&help, "h", false, "show usage information")
	flags.BoolVar(&showVersion, "version", false, "show version")
	flags.StringVar(&initialURL, "url", "", "open the URL field with this media URL")
	flags.Usage = func() {
		fmt.Fprintln(stdout, "Usage: mediafetch [--help] [--version] [--url URL]")
		fmt.Fprintln(stdout, "\nLaunch the MediaFetch interactive terminal interface.")
		fmt.Fprintln(stdout, "\nOptions:")
		fmt.Fprintln(stdout, "  -h, --help       Show this help")
		fmt.Fprintln(stdout, "      --version    Show version")
		fmt.Fprintln(stdout, "      --url URL    Open the URL field with a media URL")
	}

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q; use --help for usage", flags.Arg(0))
	}
	if help {
		flags.Usage()
		return nil
	}
	if showVersion {
		_, err := fmt.Fprintf(stdout, "mediafetch %s\n", Version)
		return err
	}

	var targetURL string
	if initialURL != "" {
		var err error
		targetURL, err = downloader.ValidateURL(initialURL)
		if err != nil {
			return err
		}
	}

	dependencies := downloader.Detect()
	var model ui.Model
	if targetURL != "" {
		model = ui.NewModelWithURL(Version, dependencies, targetURL)
	} else {
		model = ui.NewModel(Version, dependencies)
	}
	_, err := tea.NewProgram(model).Run()
	return err
}
