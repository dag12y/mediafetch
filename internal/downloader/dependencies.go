package downloader

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Dependency describes the availability and detected version of a system tool.
type Dependency struct {
	Name    string
	Path    string
	Version string
	Message string
}

type lookupFunc func(string) (string, error)
type versionFunc func(context.Context, string, ...string) ([]byte, error)

type executable struct {
	name       string
	command    string
	commands   []string
	missingMsg string
}

var requiredExecutables = []executable{
	{
		name:       "yt-dlp",
		command:    "yt-dlp",
		commands:   []string{"--version"},
		missingMsg: "not found on PATH; install yt-dlp and ensure it is available on PATH",
	},
	{
		name:       "FFmpeg",
		command:    "ffmpeg",
		commands:   []string{"-version"},
		missingMsg: "not found on PATH; install FFmpeg and ensure it is available on PATH",
	},
	{
		name:       "ffprobe",
		command:    "ffprobe",
		commands:   []string{"-version"},
		missingMsg: "not found on PATH; install FFmpeg (which includes ffprobe) and ensure it is available on PATH",
	},
}

// Detect checks whether yt-dlp, FFmpeg, and ffprobe can be located and run.
func Detect() []Dependency {
	return detect(exec.LookPath, runVersion)
}

func detect(lookPath lookupFunc, getVersion versionFunc) []Dependency {
	results := make([]Dependency, 0, len(requiredExecutables))
	for _, required := range requiredExecutables {
		dep := Dependency{Name: required.name}
		path, err := lookPath(required.command)
		if err != nil {
			dep.Message = required.missingMsg
			results = append(results, dep)
			continue
		}

		dep.Path = path
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		output, err := getVersion(ctx, path, required.commands...)
		cancel()
		if err != nil {
			dep.Message = fmt.Sprintf("could not read version; verify the executable can run (%v)", err)
			results = append(results, dep)
			continue
		}

		dep.Version = parseVersion(required.name, string(output))
		if dep.Version == "" {
			dep.Message = "returned no version information; verify the executable"
			results = append(results, dep)
			continue
		}
		results = append(results, dep)
	}
	return results
}

func runVersion(ctx context.Context, path string, args ...string) ([]byte, error) {
	output, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	if err != nil {
		return nil, err
	}
	return output, nil
}

func parseVersion(name, output string) string {
	line := strings.TrimSpace(strings.SplitN(output, "\n", 2)[0])
	if line == "" {
		return ""
	}
	if name == "FFmpeg" || name == "ffprobe" {
		fields := strings.Fields(line)
		if len(fields) >= 3 {
			return fields[2]
		}
	}
	return line
}
