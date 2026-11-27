# MediaFetch

MediaFetch is a lightweight terminal application for downloading video and audio with yt-dlp. It aims to make common download preferences accessible without memorizing command-line options.

## Status

**Early development — M1.** MediaFetch checks required tools, accepts a single HTTP or HTTPS media URL, and uses yt-dlp to inspect its metadata. Downloading and download preferences are not implemented yet.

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

Run `mediafetch` (or `make run`) to open the terminal interface. Select **Start download**, paste or type a media URL, and press Enter to inspect it. Use the arrow keys to navigate, Escape to go back or cancel, and Ctrl+C to quit. The Continue action is a placeholder for M2; no media is downloaded. `mediafetch --help` shows command-line help; `mediafetch --version` prints the current version.
