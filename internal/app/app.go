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
	flags.BoolVar(&help, "help", false, "show usage information")
	flags.BoolVar(&help, "h", false, "show usage information")
	flags.BoolVar(&showVersion, "version", false, "show version")
	flags.Usage = func() {
		fmt.Fprintln(stdout, "Usage: mediafetch [--help] [--version]")
		fmt.Fprintln(stdout, "\nLaunch the MediaFetch interactive terminal interface.")
		fmt.Fprintln(stdout, "\nOptions:")
		fmt.Fprintln(stdout, "  -h, --help       Show this help")
		fmt.Fprintln(stdout, "      --version    Show version")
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

	dependencies := downloader.Detect()
	_, err := tea.NewProgram(ui.NewModel(Version, dependencies)).Run()
	return err
}
