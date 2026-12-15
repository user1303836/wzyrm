# Changelog

All notable changes to `wzyrm` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and `wzyrm` adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Paste an image or web address in Quick Find to locate saved copies and notes. Recently used brings back the exact files dragged, copied, saved or shared across devices.
- Are.na block archiving and searchable channel collections with Grid and List views, original media, multi-select drag-out, Shelf, and resumable downloads.
- Tag selected files within a post and find them in Stream, Grid and Quick Find. Inspector separates file tags from inherited post tags.

### Fixed

- Video previews keep their proportions when scrubbing in Grid. The scrub bar stays under the pointer when Inspector opens or closes.

## [0.2.0] - 2026-12-14

Major multi-device, NAS storage, and studio craft release — zero-CLI device pairing, verifiable storage migration & automatic backups, 24/7 Docker NAS handoff, native OS file icons & metadata inspector, and 33 end-to-end performance optimizations.

### Highlights

- **Device Pairing, Local Wi-Fi & In-App Tailscale:** One-click **Add a device** QR pairing with local zero-dependency SVG QR codes, 6-digit verification codes, revocable per-device Cookie/Bearer sessions (**Settings -> Devices**), pure-Go local Wi-Fi mDNS discovery (`_wzyrm._tcp`) with native Android `NsdManager` 1-tap pairing, dual-listener embedded `tsnet` + in-app Tailscale Serve controls (zero CLI commands required), and desktop **Keep running in background** + cross-platform **Launch at login**.
- **NAS Storage, Resumable Migration, Backups & Server Handoff:** `.wzyrm-volume-id` unmounted-drive safety guard preventing phantom writes with transparent local spooling and SHA-256-verified auto-flush, Storage Picker with native OS folder chooser (`pick_folder`), 7-step SHA-256-verified resumable background migration with explicit post-verification local cleanup, automatic incremental `VACUUM INTO` backups + 1-click live Restore, per-attachment/item/channel **Keep available offline** pins with graceful NAS-unavailable cards, official multi-arch NAS Docker distribution (`ghcr.io/user1303836/wzyrm`, `docker-compose.yml`), and 2-server **Move wzyrm to another computer or NAS** handoff with in-place blob reuse and `409 library_relocated` single-writer protection.
- **Library Trust & Capture Defaults:** Permanent ULID `library_id` across `/health`, `/status`, `/bootstrap`, desktop, and Android; library-scoped IndexedDB caches and lossless Outbox (preserving `4xx`/auth failures with explicit **Retry** / **Discard** controls instead of silently dropping captures); permanent `#general` default landing and share target (`#_` clearly marked `14d` Scratchpad); and a calm empty-hub Welcome flow with **Bring local items along** and **Restore from backup**.
- **Studio UX, Media & Performance:** Multi-window Tab Dump scanning + Grid mode + `Dumps` filter; deduplicated X/YouTube embeds with inline full post text (`fxtwitter` + `yt-dlp` info-json); hardened YouTube `yt-dlp` `--js-runtimes` + separate non-blocking subtitle pass; aspect-preserving v2 video hover-scrub sprites; studio right-click `ContextMenu` (`Reveal in Finder` / `Keep available offline`); persisted desktop `Cmd/Ctrl` + `+`/`-`/`0` zoom; `InspectorDrawer` metadata panel with dominant color swatches, `ext:` search, and native OS file-type icons; chronological Grid day groups with floating scroll-date pill and `DateFilterPopover`; native Retina single-image & tilted multi-item clump drag previews, pointer-event `⋮⋮` move grip, and outbound self-drop guard; plus a 33-commit performance optimization pass across Go hub, SQLite queries, desktop, and Svelte rendering.

## [0.1.0] - 2026-12-13

First public preview release of `wzyrm` — a personal, self-hosted channel inbox and media locker.

### Highlights

- **Self-Contained Desktop App (macOS, Windows, Linux):** Native Tauri v2 desktop app with bundled `wzyrmd` hub for one-click **"Use This Computer"** setup, menu-bar/system tray, Global Quick-Capture (`Cmd/Ctrl+Shift+Space`) with fuzzy channel switching (`Cmd/Ctrl+J`), opt-in Double-`Cmd+C` silent stash, always-on-top Float reference windows, tactile drag previews, and native multi-file OS drag-out into Figma, Ableton Live, REAPER, and Finder/Explorer.
- **Channel Inbox & Instant Recall:** Chronological topic channels, categories, reply & standalone threads, auto-expiring `#_` scratchpad, per-channel Pinned Drawer (`Cmd/Ctrl+Shift+P`), Saved Query Views, `Space` Quick Look, `↑`/`↓` Audio Auto-Audition, and SQLite FTS5 Quick Find (`Cmd/Ctrl+K` / `Cmd/Ctrl+F`) with 1-keystroke Jump, Copy, and Save.
- **Tab Dump:** Capture an entire browser window into one collapsed Tab Dump card via the Browser Extension (`Tabs` mode) or macOS desktop **Dump Tabs** (closing tabs only after confirmed save while keeping pinned tabs open), then triage in a full-canvas workspace grouped by Site, Tag, or Type, run Auto-Extract rules, or reopen in a fresh browser window.
- **Uncompressed Media, Articles & Audio Studio Tools:** Resumable chunked uploads, HTTP Range streaming, SHA-256 deduplication, APFS/Linux zero-copy CoW clones, browsable `views/<channel>/` symlink mirror, optional S3/R2 storage, readable Markdown article archiving, 11-platform media archiving with 1-click SHA-256-verified managed `yt-dlp` install, audio waveform region slice drag-out, video hover-scrub sprites, local zero-model auto-tagging, auto-routing rules, watched local folders (`[[watch]]`), and expiring 24h read-only `/s/<token>` share links.
- **Themes & Ricing:** Five WCAG-AA built-in themes (`Light`, `Paper`, `Mono`, `Dark`, `Charcoal`) plus OS `System` follow and shareable hot-reloaded custom `.css` themes (`~/.wzyrm/themes/*.css`).
- **Mobile & Optional Companions:** Tailscale Serve (`wzyrm setup --enable-serve`) and `wzyrm doctor`, installable Android/iOS PWA with offline capture queue, sideloadable native Kotlin Android app (`mobile/android/`) with 4 MiB background chunked Share Sheet uploads, optional zero-build MV3 Browser Extension, macOS Apple Vision OCR plugin, Raycast extension, scriptable `wzyrm` CLI, and stdio MCP server.

[Unreleased]: https://github.com/user1303836/wzyrm/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/user1303836/wzyrm/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/user1303836/wzyrm/releases/tag/v0.1.0
