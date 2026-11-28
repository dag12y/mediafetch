# Changelog

## 0.1.1

- Inspect direct HTTP and HTTPS media files with ffprobe when yt-dlp omits stream details.
- Preserve download history when multiple MediaFetch processes finish at the same time.
- Stop inspection subprocesses promptly on cancellation.
- Exercise direct HTTP video downloads and audio conversion in CI.

## 0.1.0

- Added interactive URL inspection, metadata-driven download preferences, and yt-dlp plan review.
- Added video/audio downloads with progress reporting, cancellation, FFmpeg postprocessing, and output-path detection.
- Added CLI commands for inspection, downloads, diagnostics, configuration, and local history.
- Added XDG configuration, presets, explicit clipboard access, optional notifications and desktop actions, and a Linux terminal launcher.
- Added local install/uninstall and Linux release-archive targets.
