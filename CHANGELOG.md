# Changelog

All notable changes to `wzyrm` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and `wzyrm` adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-13

First public preview release of `wzyrm` — a personal, self-hosted channel inbox and media locker.

### Highlights

- **Self-Contained Desktop App (macOS, Windows, Linux):** Native Tauri v2 desktop app with bundled `wzyrmd` hub for one-click **"Use This Computer"** setup, menu-bar/system tray, Global Quick-Capture (`Cmd/Ctrl+Shift+Space`) with fuzzy channel switching (`Cmd/Ctrl+J`), opt-in Double-`Cmd+C` silent stash, always-on-top Float reference windows, tactile drag previews, and native multi-file OS drag-out into Figma, Ableton Live, REAPER, and Finder/Explorer.
- **Channel Inbox & Instant Recall:** Chronological topic channels, categories, reply & standalone threads, auto-expiring `#_` scratchpad, per-channel Pinned Drawer (`Cmd/Ctrl+Shift+P`), Saved Query Views, `Space` Quick Look, `↑`/`↓` Audio Auto-Audition, and SQLite FTS5 Quick Find (`Cmd/Ctrl+K` / `Cmd/Ctrl+F`) with 1-keystroke Jump, Copy, and Save.
- **Tab Dump:** Capture an entire browser window into one collapsed Tab Dump card via the Browser Extension (`Tabs` mode) or macOS desktop **Dump Tabs** (closing tabs only after confirmed save while keeping pinned tabs open), then triage in a full-canvas workspace grouped by Site, Tag, or Type, run Auto-Extract rules, or reopen in a fresh browser window.
- **Uncompressed Media, Articles & Audio Studio Tools:** Resumable chunked uploads, HTTP Range streaming, SHA-256 deduplication, APFS/Linux zero-copy CoW clones, browsable `views/<channel>/` symlink mirror, optional S3/R2 storage, readable Markdown article archiving, 11-platform media archiving with 1-click SHA-256-verified managed `yt-dlp` install, audio waveform region slice drag-out, video hover-scrub sprites, local zero-model auto-tagging, auto-routing rules, watched local folders (`[[watch]]`), and expiring 24h read-only `/s/<token>` share links.
- **Themes & Ricing:** Five WCAG-AA built-in themes (`Light`, `Paper`, `Mono`, `Dark`, `Charcoal`) plus OS `System` follow and shareable hot-reloaded custom `.css` themes (`~/.wzyrm/themes/*.css`).
- **Mobile & Optional Companions:** Tailscale Serve (`wzyrm setup --enable-serve`) and `wzyrm doctor`, installable Android/iOS PWA with offline capture queue, sideloadable native Kotlin Android app (`mobile/android/`) with 4 MiB background chunked Share Sheet uploads, optional zero-build MV3 Browser Extension, macOS Apple Vision OCR plugin, Raycast extension, scriptable `wzyrm` CLI, and stdio MCP server.

[Unreleased]: https://github.com/user1303836/wzyrm/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/user1303836/wzyrm/releases/tag/v0.1.0
