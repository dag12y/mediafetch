# v0.1.0 Completion Plan

## Audit and integration

- [x] Verify the clean M2 branch and run baseline tests, vet, and build.
- [x] Keep `safety/m2-before-completion`, fast-forward M2 to `main`, and create `integration/v0.1.0-completion`.
- [ ] Keep all implementation local; no remote publication.

## Shared contracts

- The downloader owns an execution service that consumes an existing `ExecutionPlan`; it must execute `Executable` and `Args` directly, never `Preview`.
- The downloader emits typed lifecycle/progress events and returns a typed result with the actual output path and final size.
- The UI consumes that service asynchronously, tags each operation to reject stale events, and owns no process or yt-dlp parsing logic.
- Configuration and CLI layers produce the same validated preferences and execution plan used by the TUI.
- Clipboard, desktop integration, packaging, and release documentation remain optional layers around the core.

## Implementation sequence

1. M3: implement process execution, machine-readable progress, cancellation/cleanup, output detection, and deterministic process tests.
2. M3: connect the TUI to the execution service; add progress, cancellation, completion, and recoverable failure states.
3. M4: add validated XDG configuration, shared CLI commands, presets, explicit clipboard access, and bounded local history/playlist behavior where release-safe.
4. M5: add Linux diagnostics, optional notifications/launcher/Omarchy integration, safe install/uninstall targets, and packaging/CI.
5. Independently review integrated code for security and regressions; run local-media integration and terminal checks.
6. Update release docs and report; merge the verified integration branch to `main`. Tag `v0.1.0` only if all mandatory acceptance criteria pass.

## Work ownership

- Download engine: `internal/downloader` execution files and tests.
- Terminal workflow: `internal/ui` and UI tests; consume the shared downloader event contract.
- Configuration/CLI: new config package and `internal/app`; do not duplicate plan execution.
- Linux integration: new platform helpers/scripts and related docs; never edit user desktop configuration automatically.
- Packaging/docs: Makefile, CI, package metadata, and README/release documents.
- Lead integration: shared contracts, cross-cutting changes, review, branch integration, security decisions, and final verification.

## Current risks

- Provider-specific yt-dlp progress/postprocessing behavior needs validation against the installed version.
- Cancellation must terminate yt-dlp and FFmpeg children without deleting resumable partial files.
- Real external-provider tests may be blocked by network/provider restrictions; local HTTP media tests remain mandatory.
- Release readiness depends on actual process cleanup, final-file detection, and noninteractive CLI tests, not only mocked progress.
