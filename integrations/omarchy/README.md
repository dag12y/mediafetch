# Omarchy / Hyprland integration

MediaFetch's desktop helpers are optional and do not make the core application
depend on Omarchy, Hyprland, or a particular terminal.

## Install and launch from the clipboard

Build/install the app and launcher into the same Go bin directory:

```sh
go install ./cmd/mediafetch ./cmd/mediafetch-omarchy
```

Invoke `mediafetch-omarchy` explicitly to read the clipboard and open
MediaFetch's URL field with that value. It tries `wl-paste` first, then `xclip`
and `xsel`; it accepts only a single validated HTTP(S) URL. The launcher
prefers Ghostty and can use foot, kitty, Alacritty, WezTerm, GNOME Terminal, or
`x-terminal-emulator`. It looks for `mediafetch` beside itself and then on
`PATH`; set `MEDIAFETCH_BIN` if it is installed elsewhere.

The terminal command receives the URL as the single argument following
`--url`. The launcher uses direct argument vectors, not a shell. The regular
`mediafetch --url URL` option also opens a prefilled URL field; press Enter in
the app to inspect it.

## Optional Hyprland shortcut

Review your existing bindings before adding a shortcut. In particular, check
that `$mainMod` + `V` is not already assigned; change the key if it conflicts.
Add this line manually to the Hyprland configuration file of your choice:

```ini
bind = $mainMod, V, exec, mediafetch-omarchy
```

This project does not create, edit, reload, or otherwise manage user
configuration. Copying the snippet is optional.

## Other helpers

The Go `platform` package exposes explicit clipboard retrieval, executable and
desktop-session detection, optional `notify-send` notifications, and
`xdg-open` file/folder actions. Detection only checks PATH and desktop
environment variables; it does not read the clipboard. Clipboard reads are
bounded and time-limited, as are utility invocations. Missing desktop programs
are reported as optional-helper errors rather than making MediaFetch startup
depend on them.
