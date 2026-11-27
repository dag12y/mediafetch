package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/dag12y/mediafetch/platform"
)

func main() {
	if err := launch(); err != nil {
		fmt.Fprintf(os.Stderr, "mediafetch-omarchy: %s\n", strconv.QuoteToASCII(err.Error()))
		os.Exit(1)
	}
}

func launch() error {
	helpers := platform.New()
	url, err := helpers.ClipboardURL()
	if err != nil {
		return err
	}

	mediafetchPath, err := findMediaFetch()
	if err != nil {
		return err
	}
	command, err := helpers.MediaFetchCommand(mediafetchPath, url)
	if err != nil {
		return err
	}

	process := exec.Command(command.Path, command.Args...)
	if err := process.Start(); err != nil {
		return fmt.Errorf("start terminal %q: %w", command.Path, err)
	}
	if err := process.Process.Release(); err != nil {
		return fmt.Errorf("release terminal process: %w", err)
	}
	return nil
}

func findMediaFetch() (string, error) {
	if configured := os.Getenv("MEDIAFETCH_BIN"); configured != "" {
		path, err := exec.LookPath(configured)
		if err != nil {
			return "", fmt.Errorf("MEDIAFETCH_BIN %q is not executable: %w", configured, err)
		}
		return path, nil
	}

	executable, err := os.Executable()
	if err == nil {
		sibling := filepath.Join(filepath.Dir(executable), "mediafetch")
		if info, statErr := os.Stat(sibling); statErr == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
			return sibling, nil
		}
	}
	path, err := exec.LookPath("mediafetch")
	if err != nil {
		return "", fmt.Errorf("mediafetch was not found beside this helper or on PATH")
	}
	return path, nil
}
