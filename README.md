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
  <a href="#download--quick-start">Download</a> &nbsp;·&nbsp;
  <a href="#features">Features</a> &nbsp;·&nbsp;
  <a href="./docs/GETTING_STARTED.md">Getting Started</a> &nbsp;·&nbsp;
  <a href="./docs/ARCHITECTURE.md">Architecture</a>
</p>

<br>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/preview-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="./docs/assets/preview-light.png">
    <img src="./docs/assets/preview-light.png" alt="wzyrm desktop app showing chronological channel feed, 2x2 image grid, audio waveform player, and live status strip" width="100%">
  </picture>
</p>

---

`wzyrm` combines Discord's zero-ceremony chronological channels with Obsidian's local-first ownership—without chat clutter, file size caps, cloud subscriptions, or mandatory AI runtimes. Plain SQLite and real files live on one computer you own.

---

## Download & Quick Start

### 1. Download & open on your computer (macOS, Windows, Linux)

Grab the latest self-contained installer from **[GitHub Releases](https://github.com/user1303836/wzyrm/releases/latest)**—the desktop app bundles the local `wzyrmd` hub inside itself with zero Go, Rust, or terminal setup:

| Platform | Download |
| :--- | :--- |
| **macOS** (Apple Silicon / Intel) | `wzyrm_*_aarch64.dmg` or `wzyrm_*_x64.dmg` |
| **Windows** (x64) | `wzyrm_*_x64-setup.exe` or `.msi` |
| **Linux** (x64) | `wzyrm_*_amd64.AppImage` or `.deb` |
| **Android** (API 29–35 / Galaxy S25) | `wzyrm-android-v*.apk` (sideloadable) |
| **Browser Extension** (Chrome / Arc / Brave / Edge / Firefox) | `wzyrm-browser-extension-v*.zip` |
| **Standalone Hub & CLI** (Mac / Linux / Windows / NAS) | `wzyrm-hub-v*-<os>-<arch>.tar.gz` (`.zip` on Windows) |
| **Docker / NAS** (`linux/amd64`, `linux/arm64`) | `ghcr.io/user1303836/wzyrm:latest` ([docker-compose.yml](./docker-compose.yml)) |

1. Open **wzyrm** and click **Use This Computer** — `wzyrm` starts your local hub automatically in the background and stores everything privately in `~/.wzyrm`.
2. Paste screenshots, links, raw `.wav` bounces, or notes straight into `#general` or use **Scratchpad** (`#_`) for temporary 14-day drops.

> **macOS unsigned preview note:** Until Developer ID notarization is enabled, clear Gatekeeper once after dragging `wzyrm.app` to `/Applications`: `xattr -dr com.apple.quarantine /Applications/wzyrm.app`.

### 2. Add your phone & other computers (1 minute)

Click **Add a device** in the sidebar — no terminal commands or manual URLs required:

1. **Private access from anywhere (Tailscale):** Click **Enable private access** (or **Continue with built-in Tailscale** if Tailscale isn't installed) to activate encrypted private HTTPS, then scan the local QR code on your phone and confirm the 6-digit code.
2. **Home Wi-Fi only (no Tailscale needed):** Switch **Add a device** to **Local Wi-Fi** — Android (`NsdManager`) and second computers on the same Wi-Fi discover your hub automatically for 1-tap 6-digit pairing.
   - **Android:** Sideload `wzyrm-android-v*.apk` from [Releases](https://github.com/user1303836/wzyrm/releases/latest) for 1-tap Wi-Fi/QR pairing and background 4 MiB resumable Share Sheet uploads, or scan the QR in Chrome and tap **Add to Home screen**.
   - **iPhone / iPad:** Scan the QR in Safari, approve the 6-digit code, and tap **Share -> Add to Home Screen**.
   - **Second Mac / Windows PC:** Open the desktop app, click **Connect to your existing library**, and pick your nearby hub or paste the pairing link.
3. Manage, rename, or immediately revoke any device anytime in **Settings -> Devices**, and toggle **Keep running in background** + **Launch at login** on your hub computer.

For a complete plain-English walkthrough—including QR pairing, drag-out workflows, NAS migration, automatic backups, and Docker—see **[docs/GETTING_STARTED.md](./docs/GETTING_STARTED.md)**.

<details>
<summary><strong>Building from source &amp; development commands</strong></summary>

<br>

Prerequisites: Go, Node + `pnpm`, and Rust (`cargo`) for the native Tauri v2 desktop app.

```bash
# Build web UI, Go hub/CLI binaries, and native desktop app bundle
make build-desktop

# Run the desktop app in dev mode (Vite HMR + auto-started local hub)
make dev-desktop

# Browser-only mode (no Rust required): embeds UI into a single Go binary
make build && ./bin/wzyrmd
# Then open http://127.0.0.1:7433

# Build native Android debug APK (requires JDK 17 + Android SDK; see mobile/android/README.md)
make build-android

# Check hub, storage, Tailscale, ffmpeg, and yt-dlp status
./bin/wzyrm doctor

# Test suites
make test            # Go tests with race detector
make test-desktop    # Rust cargo check + tests in desktop/src-tauri
make test-extensions # Browser extension MV3 manifest + script tests
```

</details>

---

## Features

### Capture Without Friction
- **Capture in place.** Paste screenshots, links or text, add `#tags`, and use the channel beside **Save** to pick a destination without leaving your view. Channels and threads keep their own drafts. Drag attachments into order and save them together or as separate posts.
- **Drop directly into a channel.** Drag files onto its sidebar name, or hold `Option` on Mac or `Alt` on Windows and Linux to pick a channel beside the pointer. Captures from global views and desktop file drops default to `#general`. Pick Scratchpad (`#_`) for temporary saves. **Keep** beside an expiry removes the deadline.
- **Global Quick-Capture & Double-`Cmd+C` (Desktop):** Hit `Cmd/Ctrl+Shift+Space` from any app to open a borderless floating capture bar with fuzzy keyboard channel switching (`Cmd/Ctrl+J`), drop files onto the Dock/tray icon, or enable opt-in **Double-`Cmd+C` Silent Stash** to copy twice quickly and save directly to `#_`.
- **Tab Dump:** Capture an entire browser window into one collapsed Tab Dump card (via the Browser Extension's `Tabs` mode or the macOS **Dump browser tabs** action, closing tabs only after confirmed save while keeping pinned tabs open). Group tabs by site, tag or type, or file them with rules. Choose **Reopen missing** to skip pages already open in detected browser windows. **Open all** is available everywhere.
- **Readable article archiving:** Web links automatically archive clean Markdown article text so you can read distraction-free (`Read`) and search full article bodies offline in `Cmd/Ctrl+K`.
- **Are.na archiving** saves a block’s original file, readable text, or link preview. A channel becomes one collection with up to 200 searchable blocks. Open it in Grid or List to preview, drag, copy, add to Shelf, or move a selection into a channel. [Setup and private channels](docs/GETTING_STARTED.md#automatic-media-downloads--readable-articles)
- **Multi-platform media archiving:** Dropping links from X/Twitter, YouTube (including auto-captions indexed for search), Instagram, TikTok, SoundCloud, Bandcamp, Pinterest, Reddit, Bluesky, Vimeo, or Twitch automatically downloads media as native attachments with live progress (1-click SHA-256-verified `yt-dlp` install in **Settings -> General**, on-paste prompt, or `wzyrm setup --install-ytdlp`, with clean fallbacks and per-platform toggles).
- **Local auto-tagging, routing rules & watched folders:** Zero-model local auto-tagging (capped at 2 tags, dismissible in **Edit tags**), deterministic auto-routing rules (**Settings -> Rules**), and `[[watch]]` local folders with zero-copy CoW clones.

### Instant Recall
- **Global Quick Find (Desktop)** opens over your current app with `Cmd/Ctrl+Shift+K` or the tray’s **Quick Find** command. Browse recents across channels, preview the exact file, then drag it out or copy it to paste in the previous app. Change either global shortcut in **Settings → Hotkeys**.
- **Quick Find (`Cmd/Ctrl+K` / `Cmd/Ctrl+F`)** turns phrases like `wav last week` and `screenshots from phone` into editable filters. Choose **Search literally** to look for the words. Structured queries like `type:image in:#audio tag:dsp after:7d` still work. Highlighted excerpts explain matches in notes, filenames, links, articles, transcripts and recognized text. Press `Enter` to jump to the passage, image or video time, `Cmd/Ctrl+C` to copy, `Cmd/Ctrl+D` to save or `Cmd/Ctrl+J` for actions.
- **Clipboard search** in Quick Find leaves the library unchanged. Paste an image to see exact copies followed by visually similar images. Paste a web address into an empty search to find saves of that page, even with different tracking parameters. Choose **Search literally** to search for the original text.
- **Recently used** in Quick Find’s **More** menu brings back the exact file you dragged, copied, saved or shared on any device connected to the hub. Try `used:7d type:image` or `used:drag #audio`. The hub keeps up to 500 actions from the last 90 days. Offline actions sync on reconnect.
- **Visual search** works without a model. Click a color in results or Inspector, choose a shape, drop an image into Quick Find, or right-click a saved image and choose **More like this**.
- **Recent** shows the latest saves from your other devices. Drag, copy, add to the Shelf or jump to a new arrival from any channel. On Android, choose **Copy to computer clipboard** when sharing to paste directly on your computer. Turn off automatic receipt in **Settings → General**.
- **Shelf** gathers files and posts from different channels and searches. Drag the group into another app, detach the shelf to collect files, or save an ordered reference post without copying the originals. The shelf stays on this device for the current library.
- **Saved around this time** opens a timeline across every channel from an item’s menu, Inspector, or Quick Find Actions. Start with the hour on either side of a save, then narrow to 15 minutes or widen to a day or week.
- **Media** opens a contact sheet. Choose square or natural proportions, resize thumbnails, group by date and Shift-drag to select. Turn on **Stack similar** to group duplicate photos. Open a stack to compare the first two images or select individual copies. Every original stays in Stream.
- **Files** opens a sortable list with extension filters. Hold Space over an image or video to peek. Drag selected rows into another app on desktop.
- **Save view** in **Filter** or **Pin view** in Quick Find keeps your search, Stream, Grid or List layout, thumbnail settings, grouping and sort order together in the sidebar.
- **Quiet Mode** (`Cmd/Ctrl+Shift+.`) hides the workspace controls. Press Escape or move to the top-right corner and choose **Exit Quiet Mode** to return to your previous position.
- **File tags.** Select files and use **Tag selected files**, or right-click one file in a group and choose **Tag file**. **Tag entire post** applies to every file. Open a tag to see matching files in Grid or Stream. **Show all** reveals the rest of the post.
- **Inspector** (`I`) shows media metadata, file locations, native file icons, color swatches and extension filters. Use **More** on a post to edit tags, reply, share or archive it in `#archive`.

### Creative Drag-Out & Sharing
- **Inspect and compare.** Hold Space over a file to peek, or tap to keep it open. In the lightbox, double-click for actual size, press **E** to sample a color, or Shift-click a thumbnail to compare two images with linked zoom and pan. Use **X** to pick files as you browse. [Lightbox shortcuts](./docs/GETTING_STARTED.md#lightbox-shortcuts)
- **Open with…** on desktop sends a file to its default app or a compatible installed editor. Local linked files open in place. Managed files open as editable copies.
- **Export** the Shelf or an Are.na collection as a folder on desktop or a ZIP in the browser. Each export includes the original files and a linked `INDEX.md` with notes, tags and sources.
- **Direct OS multi-file drag-out (Desktop):** Select one or multiple images, `.wav`/`.flac` loops, videos, or project files (hover checkboxes, `Cmd/Ctrl+Click`, or `Shift+Click`) and drag straight into Figma, Ableton Live, REAPER, or Finder/Explorer with miniaturized thumbnail/clump previews and exact original filenames.
- **Save a piece.** In an image preview, draw a crop to copy, drag or save a full-resolution PNG. Use **Text** for available OCR. In a video preview, copy or save a frame, or choose **Trim** and drag the ends of the filmstrip. Press **Play** to loop the selection. **Save Clip** and **Save Loop** keep the range without duplicating the source. Dragging a range needs ffmpeg and ffprobe on the hub.
- **Return to the source.** Select text in Reader to save an attributed highlight, or select tabs in a Tab Dump to save a reference collection. Use the **From** link on a saved piece to reopen the selection.
- **Audio** lists each file in a drop separately. Filter by name, tempo or key. Use the arrow keys to audition, `Space` to pause or resume and `L` to loop. Pin two files and press `A`, `B` or `Tab` to compare them. Preview volume and **Match loudness** affect playback only. Switch channels to keep listening in the dock.
- **Sample Editor** opens from Audio, the Stream player, Inspector or the dock. Drag the waveform handles to trim and shape the sound. Adjust any parameter by dragging vertically or scrolling. Hold `Shift` for fine adjustments. Click a number to type a value, then press `Enter` to apply or `Escape` to cancel. Double-click a control or handle to reset it. Hold `Z` to audition a note and release it to hear the tail. **Time stretch** changes length independently of pitch. Choose **Akai S950** for cyclic stretching or **Grain** for overlapping grains with adjustable size and Flux. Edit the WAV name in the header before saving, dragging or downloading.
- **Save region** names a reusable range of the original recording. Click the name to audition or drag it out with ffmpeg on the hub. The Stream player also supports quick slices with `Shift+drag`. For a processed copy, drag a 16-bit or 24-bit stereo WAV from the editor or save it to the source channel. **From** reopens the original with your settings.
- **Always-on-top Float window & video hover-scrub:** Float 1–8 selected reference images above Figma, Blender, or your IDE with adjustable opacity, and scrub video contact-sheet sprites on hover in the Media Grid.
- **Share the selection.** Preview a 24-hour link before copying it. Selecting files in a post or on the Shelf keeps the post note and other files private unless you explicitly include them. Revoke links in **Settings → Tokens & Shares**. Use **Include post note** to share the text with the selected files. **Remove file** leaves the rest of the post in place. **Delete entire post** removes the whole group. Both offer **Undo** and **Recently Deleted** in the sidebar.

### Themes & Ricing
- **5 built-in WCAG-AA themes:** `Light` (default), `Paper`, `Mono`, `Dark`, and `Charcoal`, plus OS `System` follow.
- **Shareable custom `.css` themes:** Drop or import plain `.css` files (`~/.wzyrm/themes/*.css`, zero JS) targeting stable `data-wzyrm-part` layout hooks, hot-reloaded across every device on your tailnet. Grab a ready-to-edit starter template inside **Settings -> General**.

### Optional Extensions & Plugins
`wzyrm` works completely standalone—every add-on below is 100% optional:

- **[Browser Extension](./extensions/browser/):** Save pages, images, regions and tab groups in Chrome, Arc, Brave, Edge or Firefox. **Already saved** shows earlier notes, tags and a direct link to the post.
- **[Android App](./mobile/android/):** Sideloadable native Kotlin client (API 29–35 / Galaxy S25) with edge-to-edge WebView, adaptive Mana Wyrm icon, and background 4 MiB resumable chunked Share Sheet uploads for multi-GB videos and photos.
- **[Apple Vision OCR Plugin](./plugins/apple-vision-ocr/):** 0 MB on-device macOS screenshot text extraction via native `Vision`—makes captionless screenshots immediately searchable in `Cmd/Ctrl+K`.
- **[Raycast Extension](./extensions/raycast/):** Native `Search wzyrm`, `Browse Media` grid, and `Quick Capture` commands.

---

## Storage, Backups, NAS & Agent API

Everything runs locally with uncompressed originals, SHA-256 deduplication, APFS/Linux zero-copy CoW clones, recoverable transfers, and an auto-maintained `~/.wzyrm/views/<channel>/` symlink mirror for Finder and DAWs.

In **Settings -> Storage**, you can move your files to an external drive or mounted NAS (verified SHA-256 background copy, safe offline spooling when the drive is disconnected, and **Keep available offline** pinning for key files), schedule automatic incremental backups with 1-click restore, or hand off your entire library to a 24/7 Docker NAS (`docker compose up -d` via [docker-compose.yml](./docker-compose.yml)) reusing existing files in place.

<details>
<summary><strong>Power-user reference (S3/R2, Headscale, CLI, MCP, Hermes Gateway)</strong></summary>

<br>

- **Storage backends:** Local disk (default), synced folder (`storage.blob_dir`), linked external drives/NAS (`--link`), or S3-compatible object storage (`storage.backend = "s3"` for Cloudflare R2, Backblaze B2, AWS S3, MinIO with a bounded local hot cache). See [config.example.toml](./config.example.toml).
- **Networking modes:** `tailscale serve` (default), embedded `tsnet` for Tailscale or self-hosted Headscale (`WZYRM_TS_AUTHKEY=... ./bin/wzyrmd --ts-mode tsnet --ts-hostname wzyrm --ts-control-url https://hs.example.com`), or local/LAN only (`--ts-mode none`).
- **Agent-native, zero AI mandatory:** Versioned REST/WebSocket API (`/api/v1/*`), scoped API tokens, live cross-channel `item_refs`, out-of-process TOML plugins (`~/.wzyrm/plugins/*.toml`), Hermes Message Gateway readiness, and a built-in stdio MCP server.

```bash
# Guided setup & diagnostics
./bin/wzyrm setup
./bin/wzyrm doctor

# Post text, piped input, uploaded files, or zero-copy local hub files
echo "check out https://stripe.press/book/nomad-letters #investing" | ./bin/wzyrm post #dev-inspo
./bin/wzyrm post #audio --file ./bass_v3.wav --tag dsp "acid bassline bounce"
./bin/wzyrm post #audio --local ~/Music/bounce.wav

# Search across all channels (JSON output for scripts & agents)
./bin/wzyrm --json search "tacos type:image,link"

# Create a live cross-channel reference card without duplicating files
./bin/wzyrm ref #notes --note "Reference board" <item_id_1> <item_id_2>

# Stream real-time NDJSON events, mint scoped tokens, export Markdown, or run stdio MCP
./bin/wzyrm watch --channel twt-download
./bin/wzyrm token create hermes --scopes "channels:read,search:read,attachments:read,items:write:notes"
./bin/wzyrm export ./obsidian-export
./bin/wzyrm mcp
```

</details>

---

## Documentation

- [docs/GETTING_STARTED.md](./docs/GETTING_STARTED.md) — Plain-English guide (desktop app, phone PWA, Quick Capture, drag-out, extensions, watched folders, share links, S3/R2)
- [docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md) — System architecture, storage model, API, and plugin design
- [docs/UI_DESIGN_GUIDE.md](./docs/UI_DESIGN_GUIDE.md) — Built-in themes, custom `.css` ricing contract, and UI craft rules
- [docs/IMAGE_QUICK_FIND.md](./docs/IMAGE_QUICK_FIND.md) — Opt-in local OCR and visual image search design
- [CHANGELOG.md](./CHANGELOG.md) & [docs/RELEASING.md](./docs/RELEASING.md) — Release history and automated multi-platform release runbook
- [config.example.toml](./config.example.toml) — Complete annotated configuration reference
- [AGENTS.md](./AGENTS.md) — Core product philosophies and contributor guide
