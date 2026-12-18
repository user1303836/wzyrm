<p align="center">
  <img src="./docs/assets/logo.svg" alt="wzyrm" width="64" height="64">
</p>

<h1 align="center">wzyrm</h1>

<p align="center">
  <em>the z is silent</em>
</p>

<p align="center">
  A personal, self-hosted channel inbox and media locker.<br>
  Drop notes, links, screenshots, raw audio, and video across your devices—find anything in milliseconds, and drag it straight into your work.
</p>

<p align="center">
  <a href="https://github.com/user1303836/wzyrm/releases/latest">
    <img src="https://img.shields.io/github/v/release/user1303836/wzyrm?style=flat-square&amp;color=2B4BF2&amp;label=release" alt="Latest release">
  </a>
</p>

<p align="center">
  <a href="#quick-start">Quick Start</a> &nbsp;·&nbsp;
  <a href="#what-it-does">Features</a> &nbsp;·&nbsp;
  <a href="./docs/GETTING_STARTED.md">Guide</a> &nbsp;·&nbsp;
  <a href="./docs/ARCHITECTURE.md">Architecture</a>
</p>

<br>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/preview-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="./docs/assets/preview-light.png">
    <img src="./docs/assets/preview-light.png" alt="wzyrm desktop app showing chronological channels, visual references, audio waveform player, and live status strip" width="100%">
  </picture>
</p>

---

`wzyrm` pairs Discord's zero-ceremony chronological channels with Obsidian's local-first ownership—no chat clutter, file size caps, cloud subscriptions, or mandatory AI. Plain SQLite and real files live on a computer you own.

## Quick Start

### 1. Download & open

Grab an installer from **[GitHub Releases](https://github.com/user1303836/wzyrm/releases/latest)**—the desktop app bundles the local `wzyrmd` hub with zero terminal setup.

| Platform | Asset |
| :--- | :--- |
| **macOS** (Apple Silicon / Intel) | `wzyrm_*_aarch64.dmg` · `wzyrm_*_x64.dmg` |
| **Windows** (x64) | `wzyrm_*_x64-setup.exe` · `.msi` |
| **Linux** (x64) | `wzyrm_*_amd64.AppImage` · `.deb` |
| **Android** (API 29–35) | `wzyrm-android-v*.apk` |
| **Browser Extension** (Chrome / Arc / Brave / Edge / Firefox) | `wzyrm-browser-extension-v*.zip` |
| **Standalone Hub & CLI** | `wzyrm-hub-v*-<os>-<arch>.tar.gz` (`.zip` on Windows) |
| **Docker / NAS** (`amd64` / `arm64`) | `ghcr.io/user1303836/wzyrm:latest` ([docker-compose.yml](./docker-compose.yml)) |

1. Open **wzyrm** — your local hub starts automatically in the background and saves everything privately in `~/.wzyrm` (or switch to another computer via **Connect Existing Hub** / **Restore from backup**).
2. Drop screenshots, links, `.wav` bounces, videos, or notes into `#general` (or **Scratchpad** `#_` for 14-day temporary drops).
3. Click **Add a device** and choose **At home or in the studio** for trusted Local Wi-Fi or **Anywhere** for encrypted Tailscale access. Scan the code on your phone or choose **Copy link** and paste it into **Hub Address** on another computer. Check the six digits before you approve. You can revoke access in **Settings → Devices**.

**[Updates](./docs/GETTING_STARTED.md#updates)** appear beside the version in the status strip. Open **Settings → General → Updates** to check now or turn off automatic GitHub checks. Installation always requires confirmation.

> **macOS unsigned preview:** Clear Gatekeeper once after moving `wzyrm.app` to `/Applications`: `xattr -dr com.apple.quarantine /Applications/wzyrm.app`

<details>
<summary><strong>Build from source</strong></summary>

<br>

Prerequisites: Go, Node + `pnpm`, and Rust (`cargo`) for the native Tauri v2 desktop app.

```bash
make build-desktop    # Build web UI, Go hub/CLI, and native desktop bundle
make dev-desktop      # Run desktop app with Vite HMR + auto-started local hub
make build && ./bin/wzyrmd  # Single-binary browser mode on http://127.0.0.1:7433
make build-android    # Native Kotlin Android APK (JDK 17 + Android SDK)
./bin/wzyrm doctor    # Verify hub, storage, Tailscale, ffmpeg, and yt-dlp
```

</details>

---

## What It Does

### Capture
- **Save formatted notes and code.** Type Markdown for headings, quotes, tasks and spoilers. Add a language to a code fence for syntax highlighting, then copy the snippet in one click or find it again with Quick Find.
- **Drop anything in place.** Paste screenshots, links, files, or `#tags` from anywhere in the app. Each channel keeps its own draft. Reorder files before sending, split posts, or drop files straight onto a sidebar channel. Drag channel rows to reorder them across devices.
- **Global Quick Capture.** Press `Cmd/Ctrl+Shift+Space` from any app and switch channels with `Cmd/Ctrl+J`. On Mac and Windows, opt in to **Double-Copy Silent Stash** to save text, links, or images to Scratchpad.
- **Tab Dump & Session Resume.** Collapse an entire browser window into one searchable card (via the browser extension or macOS **Dump browser tabs**), group by site/tag/type, auto-file with rules, or **Reopen missing** tabs against your live browser windows.
- **Anti-link-rot archiving.** Clean Markdown reader copies for web articles, Are.na blocks and channel collections, and automatic media archiving across 11 platforms (X, YouTube + captions, Instagram, TikTok, SoundCloud, Bandcamp, Pinterest, Reddit, Bluesky, Vimeo, Twitch) with 1-click managed `yt-dlp` install.
- **Zero-model organization.** Lightweight local auto-tags, deterministic routing rules (**Settings → Rules**), per-file tags, and zero-copy watched folders (`[[watch]]`).

### Find
- **Global & in-app Quick Find (`Cmd/Ctrl+Shift+K` / `Cmd/Ctrl+K`).** Natural phrases (`wav last week`, `screenshots from phone`) become editable filters with highlighted match excerpts across notes, files, articles, transcripts, and OCR text. Press `Cmd/Ctrl+Enter` to show more matches without losing your place.
- **Clipboard & visual search.** Paste an image in Quick Find to locate exact duplicates and visually similar files, paste a URL to find previous saves (ignoring tracking params), or filter by color swatches, orientation, and **More like this**—no AI model required.
- **Recently used & Saved around this time.** Recall the exact asset you dragged, copied, saved, or shared across devices (`used:7d`, `used:drag`), or open a cross-channel timeline around any item's capture timestamp.
- **Purpose-built views.** Browse **Media** as a responsive Contact Sheet (Square/Justified, size slider, day groups, marquee from gaps or Alt/Option-drag on tiles, Shift to add, Cmd/Ctrl to toggle, opt-in **Smart Duplicate Stacks**), **Files** with library-wide sorting and extension counts, **From devices** for saves from your other devices, **Saved views** that preserve layout + filters together, and **Quiet Mode** (`Cmd/Ctrl+Shift+.`) for distraction-free browsing.

### Use
- **Gather references in a thread.** Drag the Shelf handle, a thumbnail, a Stream post grip, or a Grid selection to a sidebar thread or open reply drawer. **Add to Thread** also works from the selection bar. The hub reuses the original files and records where each post came from. Undo removes the new posts. Dropping a Stream post grip on a different channel moves the post. File picks and Shelf drops add copies.
- **Shelf.** Press `Shift+S` to gather files or posts across channels. Browse the collection as a grid or list, narrow it to a selection, then drag it to a thread, channel, or external app—or send ordered references directly. The floating Shelf stays above other desktop apps.
- **Direct OS multi-file drag-out & Open With.** Select files from Stream, Grid, Files, Quick Find, or the persistent **Shelf** and drag straight into Figma, Ableton Live, REAPER, or Finder with miniaturized previews—or open a working copy in an editor. Drag to the edge of the desktop window to hand the files to another app. A Stream post grip exports the whole set. Local linked originals open in place.
- **Audio & video tools.** Choose **Enable** in the player or **Settings → General** to export slices and clips. **Save Clip** renders a separate MP4 on the hub and posts it to your channel with a video preview. The hub fills in missing waveforms and video previews in the background.
- **Lightbox Pro & Float.** Hold `Space` to peek, zoom 1:1, sample colors with the eyedropper loupe (`E`), A/B compare with linked zoom/pan, copy/drag full-res crops, visually trim video clips/frames, or float 1–8 references always-on-top above other apps. Large photos and artwork open with a lightweight preview. Zooming to 1:1, cropping and sampling colors load the original pixels.
- **Audio Browser & Sample Editor.** Audition samples with arrow keys, BPM/key filters, A/B compare, loudness matching, and a persistent playback dock. Open any clip in the Sample Editor for tactile trim/fades, curved ADSR faders, 270° pitch/gain/stretch dials, real-time **Akai S950 / S1000** cyclic and **Grain (Texture)** timestretch, inline WAV naming, and 16/24-bit drag/save.
- **Export, scoped sharing & Undo.** Export the Shelf or an Are.na collection as a folder or ZIP with `INDEX.md`. Preview who can open a 24-hour link and what they’ll see. Shares freeze the selection by default. Recover deletes with `Cmd/Ctrl+Z` **Undo** and **Recently Deleted**.

### Own
- **Real files & guided NAS migration.** Uncompressed originals, SHA-256 deduplication, APFS/Linux zero-copy CoW clones, a browsable `~/.wzyrm/views/<channel>/` symlink mirror, verified background NAS migration with offline drive protection, and two-hub Docker handoff in **Settings → Storage**.
- **Optional [encrypted backups](./docs/GETTING_STARTED.md#encrypted-backups).** In **Settings → Backups**, choose an external, network or synced folder, or connect Google Drive, Dropbox or OneDrive when the hub has [provider sign-in configured](./docs/ARCHITECTURE.md#direct-provider-setup). Save the recovery key separately. The hub keeps seven recovery points by default. Use **Restore from backup** on a new computer to get your notes and originals back. No cloud account is required for normal use.
- **Themes & ricing.** Five WCAG-AA built-in themes (`Light`, `Paper`, `Mono`, `Dark`, `Charcoal`) plus OS follow and hot-reloaded custom `.css` themes (`~/.wzyrm/themes/*.css`).
- **Optional companions (zero lock-in):** [Browser Extension](./extensions/browser/) (with **Already saved** notes/badge), native Kotlin [Android App](./mobile/android/) (chunked Share Sheet uploads + clipboard handoff), 0 MB macOS [Apple Vision OCR](./plugins/apple-vision-ocr/), and [Raycast Extension](./extensions/raycast/).

<details>
<summary><strong>Power-user &amp; agent reference (S3/R2, Headscale, CLI, MCP, Hermes)</strong></summary>

<br>

- **Storage backends:** Local disk (default), synced folder (`storage.blob_dir`), linked drives/NAS (`--link`), or S3-compatible object storage (R2, B2, S3, MinIO) — see [config.example.toml](./config.example.toml).
- **Networking:** `tailscale serve` (default), embedded `tsnet` for Tailscale or self-hosted Headscale (`--ts-mode tsnet --ts-control-url https://hs.example.com`), or local LAN (`--ts-mode none`).
- **Agent-native API:** Versioned REST + cursor-replayable WebSocket bus (`/api/v1/*`, `/api/v1/events`), scoped tokens, live cross-channel `item_refs`, out-of-process TOML plugins, Hermes Gateway readiness, and stdio MCP (`wzyrm mcp`).

```bash
./bin/wzyrm post #audio --file ./bass_v3.wav --tag dsp "acid bassline bounce"
./bin/wzyrm --json search "type:image,link after:7d"
./bin/wzyrm --json thread ls visual
./bin/wzyrm --json ls visual --thread Website-redesign --paths
./bin/wzyrm ref #notes --note "Reference board" <item_id_1> <item_id_2>
./bin/wzyrm watch --channel inspo
./bin/wzyrm export ./obsidian-export
./bin/wzyrm mcp
```

`wzyrm ls` accepts a thread ID or a case-insensitive standalone title. An MCP client can call `get_channel_items` with `{"channel":"visual","thread":"Website-redesign","include_paths":true}`. Each file includes its original name and `content_url` relative to the hub. With `--paths` or `include_paths`, files available on the hub computer also include `local_path`. Treat those paths as read-only.

`wzyrm setup --json` prints its report and exits with an error if a requested `--enable-serve` or `--install-ytdlp` action fails.

`wzyrm watch` streams new events. Use `--since 0` to replay all retained events or `--since N` to resume after sequence N.

`wzyrm post --file` verifies each chunk offset and the hub’s final SHA-256 checksum before posting. If the source changes during upload, retry with the saved file.

`wzyrm get <item-id> --download <dir>` keeps existing files and gives duplicate names a suffix. `wzyrm export` continues past unavailable attachments, lists them in the Markdown, and exits with an error if any download failed. Within the export directory, use regular channel folders, attachment folders and Markdown files. Export refuses symbolic links at those locations.

</details>

---

## Documentation

- [docs/GETTING_STARTED.md](./docs/GETTING_STARTED.md) — Walkthrough for desktop, phone pairing, drag-out, NAS migration, backups, and Docker
- [docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md) — Storage model, networking, API, and plugin architecture
- [docs/UI_DESIGN_GUIDE.md](./docs/UI_DESIGN_GUIDE.md) — Built-in themes, custom `.css` ricing contract, and UI guidelines
- [CHANGELOG.md](./CHANGELOG.md) & [docs/RELEASING.md](./docs/RELEASING.md) — Release notes and multi-platform release process
- [config.example.toml](./config.example.toml) — Complete annotated configuration reference
