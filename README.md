# MediaFetch

MediaFetch is a lightweight terminal application for inspecting media URLs and downloading video or audio through yt-dlp. It provides an interactive workflow so users do not need to memorize yt-dlp arguments.

## Status

MediaFetch v0.1.0 implements the M0–M5 core workflow and provides Linux amd64 and arm64 release archives. The default source build identifies as `0.1.0-dev`; release builds embed their requested version.

## Requirements

- Go 1.27.3 or newer to build from source
- yt-dlp
- FFmpeg, including `ffprobe`

MediaFetch detects required tools on `PATH` and reports installation guidance; it does not install system packages. Linux is the supported target for this initial version.

## Install a release

Choose `amd64` or `arm64` for `ARCH`, then download, verify, extract, and install the v0.1.0 binaries:

```sh
ARCH=amd64 # or arm64
BASE_URL=https://github.com/dag12y/mediafetch/releases/download/v0.1.0
curl -fLO "$BASE_URL/mediafetch-0.1.0-linux-$ARCH.tar.gz"
curl -fLO "$BASE_URL/mediafetch-0.1.0-SHA256SUMS"
grep "mediafetch-0.1.0-linux-$ARCH.tar.gz$" mediafetch-0.1.0-SHA256SUMS | sha256sum --check -
tar -xzf "mediafetch-0.1.0-linux-$ARCH.tar.gz"
install -Dm755 "mediafetch-0.1.0-linux-$ARCH" "$HOME/.local/bin/mediafetch"
install -Dm755 "mediafetch-omarchy-0.1.0-linux-$ARCH" "$HOME/.local/bin/mediafetch-omarchy"
```

Ensure `~/.local/bin` is on `PATH`. The `mediafetch-omarchy` launcher is optional.

## Build and install from source

Build and install locally without root privileges (requires Go):

```sh
make build
make install
```

By default, binaries are installed under `~/.local/bin` and the desktop entry under `~/.local/share/applications`. Set `PREFIX` to change the prefix; `DESTDIR` is available for staged installs. Remove them with `make uninstall`.

The optional clipboard terminal launcher is installed as `mediafetch-omarchy`. See [Omarchy and Linux desktop integration](integrations/omarchy/README.md) before adding any optional desktop shortcut.

## Usage

```sh
mediafetch                                      # Open the interactive interface
mediafetch 'https://example.com/media'          # Open with the URL prefilled
mediafetch --clipboard                          # Prefill from the desktop clipboard
mediafetch inspect 'https://example.com/media'   # Print media information
mediafetch download 'https://example.com/media' --quality 720 --format mp4
mediafetch download 'https://example.com/media' --audio --format mp3
mediafetch doctor                               # Check required and optional tools
mediafetch config show
mediafetch history
```

The interactive flow supports URL inspection, dynamic quality and subtitle choices, preference review, download progress, cancellation, and completion actions. Downloads avoid overwriting existing files. CLI downloads use the same validated plan and execution service. Use `mediafetch --help` for all command options.

## Screenshots

These are captures of the actual terminal UI populated with synthetic demo metadata:

![MediaFetch welcome screen](docs/images/welcome.png)

![MediaFetch media details screen](docs/images/metadata-results.png)

Configuration is stored locally using the XDG configuration directory. For example, `mediafetch config set quality at-most:1080` sets the default quality ceiling; `mediafetch config set destination '~/Videos'` changes the destination. `mediafetch config reset --yes` resets preferences. Download history is local and can be cleared with `mediafetch history clear --yes`.

Clipboard access is explicit and optional. The application tries `wl-paste`, `xclip`, then `xsel` only when a clipboard action is requested. Optional notifications and file/folder opening use desktop utilities when available.

## Development

```sh
make build                         # Build bin/mediafetch and bin/mediafetch-omarchy
make run                           # Launch the interface from source
make test                          # Run unit tests
make fmt
make vet
make check                         # Format check, vet, tests, race tests, and build
make release-linux VERSION=0.1.0   # Build local Linux archives and SHA-256 checksums
make clean
```

The local HTTP/FFmpeg integration test is opt-in and uses a generated synthetic fixture:

```sh
MEDIAFETCH_LOCAL_INTEGRATION=1 go test ./internal/downloader -run '^TestLocalHTTPDownloadAndAudioPostprocessing$'
```

No test requires external media URLs. The release target only creates local artifacts in `dist/`; it does not publish them.

## Limitations

- Playlist browsing and batch downloads are unsupported; only one media item is handled at a time.
- Browser cookies and authentication are not supported.
- Media availability and formats depend on yt-dlp and the selected provider.
- No Arch package is provided.
- Omarchy/Hyprland configuration is never edited automatically.

See [the roadmap](docs/roadmap.md), [the changelog](CHANGELOG.md), and the [v0.1.0 completion report](docs/reports/v0.1.0-completion.md).
