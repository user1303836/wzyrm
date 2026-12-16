# Changelog

All notable changes to `wzyrm` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and `wzyrm` adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.4.1] - 2026-12-16

Focused dogfooding polish release — real saved MP4 video clips with previews, reliable macOS & remote Tailscale drag-out recovery, crisp sidebar focus rings, and compact Grid view cards for text notes and imageless links.

### Fixed

- **Real Saved Video Clips (`POST /api/v1/attachments/{id}/clips`):** Lightbox **Save Clip** now materializes a real, playable `.mp4` attachment with thumbnail, hover-scrub sprite, and duration metadata; **From** reopens the original source trim window, and legacy clip references continue supporting **Drag Clip**.
- **Reliable Desktop Drag-Out & Focus Ring Polish:** Fixes stuck main-view drag-out on macOS and remote Tailscale hubs via bounded staging/thumbnail timeouts, hub-scoped drag caches, stale-selection pruning, and lost native drag-end recovery; fixes the clipped top-left blue sidebar `:focus-visible` corner.
- **Compact Grid View Text & Link Cards:** Sizes pure text-note and imageless-link rows in Grid view tightly to their wrapped text height in both **Justified** and **Square** modes, and caps sparse single-item Justified rows consistently so lone notes, links, or photos never stretch across the full viewport height.

## [0.4.0] - 2026-12-15

Pre-launch trust, encrypted backup, and daily-clarity release — durable persist-before-upload captures, encrypted cloud & folder backups with guided disaster recovery, authenticated Local Wi-Fi phone pairing, full-library retrieval at 50k+ items, frozen snapshot shares, managed FFmpeg/FFprobe tools, sidebar channel reordering, rebuilt Smart Duplicate Stacks, shared cross-device file-type icons, and permanently signed Android APKs.

### Highlights

- **Lossless Capture Durability & Permanent Android Signing:** Persists files, screenshots, replies, and voice memos to IndexedDB with an idempotent `capture_id` before any upload begins; restores interrupted composers into an explicit **Editing in composer** state and recovers unsent voice memos across tab hides or channel switches; isolates Android per-share cancellations and timeout retries; and signs release APKs with a permanent release key (`SHA-256: 462bbf4775670acf4779781a5ce69a619ef1d922cb282bbbb71d86d3bfa00520`). *(Android v0.3.0–v0.3.2 preview users: finish pending uploads and uninstall the earlier debug-signed APK once before installing v0.4.0; future updates install in place.)*
- **Encrypted Backups & Guided Disaster Recovery:** Pure-Go XChaCha20-Poly1305 4 MiB chunked encryption with a 256-bit recovery key, authenticated incremental inventory (including linked-file coverage), 7-point retention/GC, and dedicated **Settings → Backups** supporting external/network/synced folders plus direct Google Drive, Dropbox, and OneDrive PKCE OAuth drivers—alongside welcome-screen **Restore from backup** and a dismissible 100-item reminder.
- **Zero-Friction Local Wi-Fi & Tailscale Device Pairing:** Hot-toggleable authenticated Local Wi-Fi LAN listener (`401` on all non-loopback requests), connection-method-aware reachability checks and QR codes (with fixed v7–10 alignment), honest `waiting → approved → connected` pairing lifecycle ending with a live first-photo arrival banner and drag-out, plus pasting `/pair/...` links directly into desktop Onboarding.
- **Full-Library Retrieval at Scale:** Transactional SQLite `file_index` (schema v7) powering paginated **Files**, **Audio**, and **Quick Find** (**Show more results** / `Cmd/Ctrl+Enter`) across tens of thousands of posts in single-digit milliseconds.
- **Daily Clarity, Sidebar Reordering & Trustworthy Sharing:** Hidden-save **Saved to `#channel` · Show** toast, **From devices** lens label, disjoint Files type filters, distinct tag styling, explicit `Keep on <Host>` / `Download to this device` / `Open copy` vs local linked original labels, drag-to-reorder sidebar channels (`Alt+↑/↓`, synced across devices), **Who can open this?** reachability previews replacing unusable `127.0.0.1` shares, and **frozen snapshot shares by default** (SQLite schema v8, wiped on revoke, opt-in `Live` toggle).
- **Calm First Run, Rebuilt Stack Similar, Managed FFmpeg & Shared File Icons:** Direct local-hub startup into `#general` with verified first-capture recall hints; rebuilt **Stack similar** excluding flat-color dHashes, using pairwise lead-image matching within the same day for near-duplicates, inline stack expansion (**Collapse / Select all / Compare**), and hidden-member-aware Lightbox navigation; 1-click SHA-256-verified **FFmpeg/FFprobe 9.1** installation with live reload and background waveform/video preview backfill; Windows DIB image Double-Copy and honest Linux unsupported state; and cross-device file-type icon protection preventing unregistered OS blank-document icons from overwriting registered app artwork.

## [0.3.2] - 2026-12-15

In-app signed desktop updates release — check for updates quietly in the background or on demand from Settings and the system tray, download and install Minisign-verified updates with live progress, and cleanly restart both the desktop app and bundled local `wzyrmd` hub.

### Highlights

- **1-Click Signed Desktop Updates (macOS, Windows, Linux AppImage):** Powered by Tauri v2's updater with Ed25519/Minisign signature and signed-version verification (`requireSignedVersion: true`). Checks GitHub Releases (`latest.json`) quietly at most every 12 hours (opt-outable in Settings), shows a dismissible status-strip reminder when a newer version is available, streams download/verify/install progress, and confirms before restarting (blocking restarts during active voice recordings, transfers, or memory-only drops).
- **Graceful Local Hub Handoff:** Stops the desktop app's managed local `wzyrmd` child cleanly (`SIGTERM` + SQLite WAL flush wait) right before applying the update and relaunching so the updated bundled hub comes up cleanly without disturbing external or remote hubs.
- **Browser, Remote Hub & NAS Update Awareness:** In-app update checks also work in browser/PWA/Linux `.deb`/dev sessions, displaying differing remote hub versions, release notes, a direct GitHub Release link, and a copyable `docker compose pull && docker compose up -d` command for NAS hubs.
- **Verified Signed Release Pipeline:** GitHub Actions publishes arch-distinct macOS updater bundles (`aarch64` / `x64`), Windows NSIS & MSI updater artifacts, Linux AppImage signatures, and cryptographically verified `latest.json` alongside `SHA256SUMS.txt`.

## [0.3.1] - 2026-12-15

Reliability, data-integrity, and cross-device hardening release — automatic exponential-backoff reconnects, ID-bound capture destinations across channel renames, and 45 storage, backup, desktop, sampler, and companion-client bug fixes.

### Highlights

- **Smooth Cross-Device Connect & Recovery:** Automatic exponential-backoff retries (`250ms → 600ms → 1400ms`) for transient network/5xx hiccups during initial hub connect, remote Tailscale cold startup, and feed loads; full bootstrap + WebSocket recovery on **Retry**; stale-channel fallback on hub switch; and an `8s` connection test timeout for cold Tailscale/TLS handshakes.
- **ID-Bound Destinations Across Channel Renames:** Composer, Quick Capture, Pointer Drop Palette, Shelf, Sample Editor, Tab Dumps, macOS Dock/native file drops, PWA share target, Browser Extension, and Android Share Sheet now track live channel IDs and display current channel names — fixing stale `#general` labels/fallbacks, silent Enter failures on missing targets, startup/WebSocket `since_seq = 0` rename races, and onboarding local-item transfer ordering.
- **Storage Migration, Backup & Data Integrity:** Full SHA-256 + size verification across every file before migration cleanup, overlapping/aliased/reverse-migration guards, draining in-flight blob writes prior to storage cutover, SQLite `file:` URI path escaping for `#` and `%` directories, atomic clone/stream hashing, verified deduplication before discarding re-uploads, verified snapshot membership & SHA-256 checks before DB restore, permanent original restoration alongside evictable offline pins, interrupted chunked-upload offset reconciliation, streaming Workspace ZIP hash verification, fresh `no-store` linked-file serving, and collision-safe CLI exports.
- **Desktop Drag, Sampler DSP & Companion Client Hardening:** Atomic unique download filenames and cancelled-transfer cleanup in Tauri drag staging, drag preview metadata collision avoidance, one-shot recovery for evicted drag cache files while dragging, non-finite PCM / empty-clip / legacy-edit guards in Akai S950 & Grain DSP, stripped API tokens from Raycast Copy URLs and synced browser settings, origin-scoped credential handling across hub switches in Browser & Android, library-ID verification on Android share retries, and live tab/window/hub verification in Browser **Dump & Close** and **Snap**.

## [0.3.0] - 2026-12-14

Major recall, media browsing, audio studio, and UI craft release — Global Quick Find, Shelf, Contact Sheet with Smart Duplicate Stacks, Lightbox Pro, Audio Browser & bespoke Sample Editor with Akai S950 and Grain (Texture) timestretch, Clipboard Search, cross-device Recently Used ledger, Open With editors, Workspace Export, Tab Session Resume, Quiet Mode, and 97 visual micro-craft refinements.

### Highlights

- **Global Quick Find, Clipboard Search & Recently Used:** System-wide desktop Quick Find (`Cmd/Ctrl+Shift+K`), natural language filter parsing (`wav last week`, `screenshots from phone`) with highlighted match excerpts, paste-image exact/visual similarity and canonical URL **Clipboard Search**, persisted cross-device SQLite **Recently Used** ledger (`used:7d`, `used:drag`), zero-model **Visual Search** (color swatches, orientation, **More like this**), **Saved Around This Time** cross-channel timelines, reversible navigation history, and persistent reading positions.
- **Bespoke Sample Editor & Audio Browser:** Dense per-file **Audio Browser** with BPM/key filtering, arrow-key auto-audition, A/B comparison, loudness matching, and persistent playback dock. Redesigned **Sample Editor** with Start/End flag markers & fade ramps, vertical ADSR faders with live engine-drawn curve controls, 270° center-bipolar pitch/gain/stretch dials, wheel/Shift/double-click parameter gestures, inline WAV renaming, real-time allocation-free **Akai S950 / S1000** cyclic and **Grain (Texture)** timestretch engines, and bit-exact AudioWorklet ↔ 16/24-bit WAV rendering.
- **Contact Sheet, Duplicate Stacks, Files List & Quiet Mode:** Responsive **Media** Contact Sheet (Square/Justified layouts, live thumbnail size slider, Tight/Comfortable spacing, collapsible day groups, right-edge timeline scrubber, Shift-drag marquee, and opt-in **Smart Duplicate Stacks** via `blob_hash` + dHash), sortable **Files** list view with extension filters and Hold-`Space` Peek, full **Saved View Layouts**, and distraction-free **Quiet Mode** (`Cmd/Ctrl+Shift+.`) with subtle titlebar `Exit Quiet Mode` pill.
- **Lightbox Pro, Shelf, Open With & Workspace Export:** 1:1 double-click zoom, trackpad pinch/pan, Hold-`Space` Peek, bottom filmstrip, 4 image backdrops, pixel magnifier eyedropper loupe (`E`), linked A/B Compare, full-res PNG crop copy/drag, visual video trim & frame capture, cross-channel **Shelf** with **Save as Reference** and **Workspace Export** (native folder + `INDEX.md` on desktop, streaming ZIP in browser), and desktop **Open with…** installed editor discovery & launch (macOS `NSWorkspace`/`UTType`, Linux GIO, Windows).
- **Are.na Archiving, File Tags, Already Saved & Tab Resume:** Archive Are.na blocks and channel collections (Grid/List, original media, multi-select drag/Shelf/export); per-file **Attachment Tags** separated from inherited post tags; **Already saved** browser extension badge & popup card showing prior notes/tags/dates; and **Tab Session Resume** (**Reopen missing**) diffing Tab Dumps against open browser windows.
- **Calm Workspace, Trust, Undo & Reliability:** Simplified workspace header with dedicated right utility rail, calm `Drop anything…` composer (`Save`/`Reply`, per-channel drafts, staged drag-reorder, Split posts, sidebar drop, modifier pointer drop palette, and voice memo recording), **Recent** cross-device arrivals & Android clipboard handoff, exact single-asset remove/share/drag with recipient share preview, Scratchpad inline **Keep**, recoverable transfers, full-archive bidirectional pagination, and unified `Cmd/Ctrl+Z` **Undo** & **Recently Deleted**.
- **Polish & Bug Fixes:** 97 UI micro-craft and 5-theme WCAG-AA status contrast improvements across `Light`, `Paper`, `Mono`, `Dark`, and `Charcoal`; macOS native drag-session crash protection & top-layer drag preview above modal dialogs; desktop window dragging over all open modals/overlays; clean unclipped `<dialog>` borders; exclusive video/audio playback coordination on preview open; and accurate video hover-scrub proportions & pointer alignment in Grid view with Inspector open.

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

[Unreleased]: https://github.com/user1303836/wzyrm/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/user1303836/wzyrm/compare/v0.3.2...v0.4.0
[0.3.2]: https://github.com/user1303836/wzyrm/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/user1303836/wzyrm/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/user1303836/wzyrm/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/user1303836/wzyrm/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/user1303836/wzyrm/releases/tag/v0.1.0
