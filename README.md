# MediaFetch

MediaFetch is an early-development terminal application that inspects media links with yt-dlp and builds a reviewable download plan.

## Status

**M2 only.** MediaFetch accepts one HTTP or HTTPS URL supported by yt-dlp, displays inspected media information, and lets you choose download preferences and review the generated yt-dlp command. Confirming the plan does not execute it. M3 download execution and progress, M4 configuration and expanded CLI, and M5 release integrations are not available.

## Requirements

- Go 1.27.3 or newer to build from source
- yt-dlp
- FFmpeg (includes `ffprobe`)

MediaFetch detects these tools on `PATH`; it does not install system packages.

## Build and local installation

Build and install for the current machine:

```sh
make build
make install
```

`make install` copies the binary to `~/.local/bin/mediafetch` by default and does not require root privileges. Set `PREFIX` to change the install prefix; `DESTDIR` is also supported for staged installs. To remove the installed binary:

```sh
make uninstall
```

These are local build/install targets, not published release downloads. Versioned Linux amd64 and arm64 binaries and SHA-256 checksums can be built locally with `make release-linux VERSION=0.1.0`; output is written to ignored `dist/`. No published archive or checksum is available from this checkout.

## Development

```sh
make build   # create bin/mediafetch
make run     # launch from source
make test    # run tests
make check   # run tests and go vet
make fmt     # format Go files
make vet     # run go vet
make clean   # remove build output
```

## Usage

Run `mediafetch` (or `make run`) to open the terminal interface. Select **Start download**, enter a URL, and press Enter to inspect it. From the inspected media, choose available download preferences and review the generated command. Confirmation remains an M3 placeholder: no media is downloaded. Use the arrow keys, Enter, Escape, and Ctrl+C to navigate or quit. The only command-line options currently available are `-h`/`--help` and `--version`; there are no download subcommands or configuration-file support.

## Packaging status

This checkout has no configured Git remote and no version tags, so it does not establish a canonical source URL, published source archive, or source checksum. An Arch PKGBUILD is intentionally not provided until those facts can be verified; see [Arch packaging notes](packaging/arch/README.md).
