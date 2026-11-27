# MediaFetch

MediaFetch is a lightweight terminal application for downloading video and audio with yt-dlp. It aims to make common download preferences accessible without memorizing command-line options.

## Status

**Early development — M2.** MediaFetch accepts a single HTTP or HTTPS media URL, inspects it with yt-dlp, and lets you choose download preferences and review a generated command plan. M2 does not execute downloads.

## Requirements

- Go 1.27.3 or newer to build from source
- yt-dlp
- FFmpeg (includes `ffprobe`)

MediaFetch detects these tools on `PATH`; it does not install system packages.

## Installation

Build and install locally:

```sh
make build
make install
```

`make install` uses Go's local install location (`GOBIN` or `$(go env GOPATH)/bin`) and does not require root privileges.

## Development

```sh
make build   # create bin/mediafetch
make run     # launch from source
make test    # run tests
make fmt     # format Go files
make vet     # run go vet
make clean   # remove build output
```

## Usage

Run `mediafetch` (or `make run`) to open the terminal interface. Select **Start download**, paste or type a media URL, and press Enter to inspect it. Continue to choose the download type, available quality, output format, destination, subtitles, and other options; review the generated yt-dlp command before confirming. The confirmation remains an M3 placeholder, so no media is downloaded. Use the arrow keys to navigate, Enter to select, Escape to go back or cancel, and Ctrl+C to quit. `mediafetch --help` shows command-line help; `mediafetch --version` prints the current version.
