# Roadmap

- **M0: Project foundation** — complete: project structure, dependency detection, CLI, and welcome screen.
- **M1: URL input and media metadata** — complete: validated single-URL input, cancellable yt-dlp inspection, and metadata results.
- **M2: Download preferences and command builder** — complete: metadata-driven quality/subtitle choices, output preferences, size estimates, and validated execution plans.
- **M3: Download execution, progress, and cancellation** — complete: asynchronous TUI and CLI execution, progress, cancellation, postprocessing, and output detection.
- **M4: Configuration, clipboard, and usability improvements** — complete: XDG configuration, presets, CLI commands, local history, explicit clipboard actions, and completion actions.
- **M5: Release and Omarchy integration** — complete: Linux diagnostics, optional terminal/desktop helpers, local install/uninstall, and [public v0.1.0 release archives](https://github.com/dag12y/mediafetch/releases/tag/v0.1.0).

[v0.1.1](https://github.com/dag12y/mediafetch/releases/tag/v0.1.1) improves support for direct media URLs, concurrent history writes, and inspection cancellation. CI exercises video and audio downloads against a local HTTP fixture.

Playlist browsing and batch downloads remain deferred. See the [v0.1.0 completion report](reports/v0.1.0-completion.md) for release verification and remaining limitations.
