# Getting Started with wzyrm

This guide walks through setting up `wzyrm` on your computer, connecting your phone and other devices, capturing from anywhere, dragging files and audio slices straight into apps like Figma or Ableton Live, and choosing optional extensions or backups. No networking background required.

---

## How wzyrm Works (The 20-Second Version)

Pick **one** computer to be your **hub**—a Mac Mini, a home desktop, or the laptop you already use every day. All of your notes, archived articles, photos, audio bounces, and videos live safely on that computer under `~/.wzyrm/`.

Every other device you own—another computer, an Android phone, or an iPhone—connects straight to your hub over your private Tailscale network. Nothing is uploaded to a third-party cloud, and your media is never compressed.

---

## 1. Set Up the Desktop App & Daily Capture

The native desktop app wraps `wzyrm` in a lightweight macOS/Windows window, starts your local hub automatically, sits quietly in your menu bar / system tray, and unlocks native multi-file drag-out, Quick Capture, and always-on-top Float windows.

### First Launch

1. Download the desktop installer for macOS, Windows, or Linux from **[GitHub Releases](https://github.com/user1303836/wzyrm/releases/latest)**—the desktop app bundles `wzyrmd` inside itself so no extra setup is required. *(macOS preview builds: run `xattr -dr com.apple.quarantine /Applications/wzyrm.app` once after installing. Prefer building from source? Run `make build-desktop` or `make dev-desktop`; for browser-only mode, run `make build && ./bin/wzyrmd` and open [http://127.0.0.1:7433](http://127.0.0.1:7433).)*
2. On **Connect Your Hub**, pick **Use This Computer** on your primary machine. The desktop app starts your local hub (`wzyrmd`) automatically on `http://127.0.0.1:7433` and shuts it down cleanly when you quit.
3. Drop anything into a channel: paste (`Cmd/Ctrl+V`), drag files in with instant image/video previews, add inline `#tags`, or use **`#_`** for temporary drops that expire automatically unless pinned.

### Global Quick-Capture, Dock Drop & Double-`Cmd+C` (Desktop)

- **Global Quick-Capture (`Cmd/Ctrl+Shift+Space`):** Press the shortcut from any app to toggle a compact floating capture bar. Press `Cmd/Ctrl+J` (or `Tab` on an empty box / `Alt+↑↓`) to fuzzy-switch channels without touching the mouse, paste or type, and hit `Enter` to save and dismiss (`Esc` to cancel). Customize shortcuts in **Settings -> General** / **Hotkeys**.
- **Menu-Bar / Dock Drop:** Drag files directly onto the `wzyrm` macOS Dock icon (or open via tray) to stash them straight into `#_`.
- **Opt-In Double-`Cmd+C` Silent Stash:** Disabled by default. Enable it anytime from the menu-bar/tray icon or **Settings -> General**. When enabled, pressing `Cmd+C` twice quickly on text, a URL, or an image in any app silently stashes it into `#_` with zero Accessibility permission prompts.

### Automatic Media Downloads & Readable Articles

- **Multi-platform media saving (11 platforms):** Paste a link from **X/Twitter, YouTube, Instagram, TikTok, SoundCloud, Bandcamp, Pinterest, Reddit, Bluesky, Vimeo, or Twitch** and `wzyrm` saves the media as native attachments (with YouTube auto-captions indexed for search, photo-post fallbacks for X/Pinterest/Reddit/Bluesky/Instagram, and a default `500 MB` single-file safety cap). Toggle the master switch or individual platforms anytime in **Settings -> General**.
- **Readable article archiving:** Regular web links automatically extract clean Markdown article text into your hub. Click **Read** on any archived link card for a calm reading view (`Copy Markdown` included), and search inside saved articles offline via `Cmd/Ctrl+K`.

---

## 2. Connect Your Phone & Other Computers (Tailscale)

[Tailscale](https://tailscale.com) creates a private, encrypted link strictly between your own devices—no router port forwarding, no public exposure, and automatic HTTPS.

1. **Install Tailscale** from [tailscale.com/download](https://tailscale.com/download) on your hub computer, your phone, and any second computer, signing in to the **same account**.
2. **Enable private HTTPS** on your hub computer:
   ```bash
   ./bin/wzyrm setup --enable-serve
   ```
   `wzyrm setup` creates `~/.wzyrm/config.toml` if absent (preserving existing settings), configures `tailscale serve --bg http://127.0.0.1:7433`, and prints your private URL (e.g. `https://mac-mini.your-tailnet.ts.net`). You can copy it anytime from the bottom status strip or **Settings -> Connection**.
3. **Connect each device:**
   - **Android (Native APK or PWA):** Download and sideload `wzyrm-android-v*.apk` from **[GitHub Releases](https://github.com/user1303836/wzyrm/releases/latest)** (or build via `make build-android` / [mobile/android/README.md](../mobile/android/README.md)) for background 4 MiB resumable Share Sheet uploads—even for multi-GB 4K videos with the screen off. Prefer zero-install? Open your `https://...ts.net` URL in Chrome, tap the **three-dot menu**, and choose **Add to Home screen** for instant PWA Share Sheet support and offline queueing.
   - **iPhone / iPad:** Open the same URL in Safari -> **Share** -> **Add to Home Screen**.
   - **Second Mac / Windows PC:** Open the desktop app, choose **Connect Existing Hub**, and paste your `https://...ts.net` URL.

---

## 3. Check Health with `wzyrm setup` and `wzyrm doctor`

Run `./bin/wzyrm doctor` anytime (add `--json` for scripts) to check `data_dir`, `storage`, `hub`, `ffmpeg`, `ytdlp`, `tailscale`, and `tailscale_serve` with plain-English pass/warn/fail fix hints.

Both `ffmpeg` and `yt-dlp` are optional—`wzyrm` detects them automatically once installed. You can also install or update a SHA-256-verified managed `yt-dlp` binary in one click from **Settings -> General** (or via `./bin/wzyrm setup --install-ytdlp`), with zero manual PATH setup:

| Platform | `ffmpeg` (waveforms, audio slices, video thumbs/sprites) | `yt-dlp` (multi-platform video/audio & YouTube captions) |
| :--- | :--- | :--- |
| **macOS (Homebrew)** | `brew install ffmpeg` | `brew install yt-dlp` |
| **Windows (winget)** | `winget install Gyan.FFmpeg` | `winget install yt-dlp.yt-dlp` |
| **Linux (Debian/Ubuntu)** | `sudo apt install ffmpeg` | `pipx install yt-dlp` |

---

## 4. Finding Fast, Creative Drag-Out & Themes

### Quick Find, Saved Views & Pinned Drawer
- **`Cmd/Ctrl+K` (Global) / `Cmd/Ctrl+F` (Current Channel):** Search words, filenames, archived article bodies, YouTube transcripts, OCR text, and filters (`type:image`, `type:audio`, `in:#inspo`, `tag:dsp`, `domain:stripe.press`). Act in one keystroke: `Enter` jumps, `Cmd/Ctrl+C` copies, `Cmd/Ctrl+D` saves, or grab a media row's drag handle directly.
- **Saved Views:** Type any useful query in Quick Find and click **Pin View** to keep it in the sidebar under **Views**.
- **Pinned Drawer (`Cmd/Ctrl+Shift+P`):** Click the Pin badge in any channel header to keep key assets one click away.
- **Quick Look & Audio Auto-Audition:** Press `Space` on a focused image, video, or archived article to preview it. In the **Audio** lens (or audio filter), press `↑`/`↓` to step through tracks and auto-audition them (`Space` pauses/resumes).
- **Custom Shortcuts:** Press `?` or open **Settings -> Hotkeys** (`Cmd/Ctrl+,`) to rebind any shortcut.

### Dragging Files, Audio Slices & Floating References (Desktop App)
- **Single or multi-file drag-out:** Grab any image, audio card, video, or file directly—or select multiple items with hover checkboxes / `Cmd/Ctrl+Click` / `Shift+Click` (such as 3 of 4 photos in a post) and drag the bottom selection pill (**"3 files selected · Drag anywhere to export"**) straight into Figma, Ableton Live, REAPER, or Finder/Explorer. Exact original filenames are always preserved.
- **Waveform slice drag-out:** Hold `Shift` and drag across any audio waveform (or click the **Trim** icon) to select a region, loop-audition it, and drag the **Drag slice** handle straight onto a DAW track (requires `ffmpeg` on the hub; downloads the trimmed clip in browsers).
- **Video hover-scrub:** Hover left-to-right over video tiles in the **Media** grid to scrub smoothly across generated preview frames.
- **Always-on-top Float window:** Select 1–8 images in the desktop app and click **Float** on the selection bar to pin a borderless reference moodboard (with opacity slider and layout toggle) above Figma, Blender, or your editor.

### Built-In & Custom `.css` Themes
Open **Settings -> General** to pick between 5 built-in WCAG-AA themes (`Light`, `Paper`, `Mono`, `Dark`, `Charcoal`) or `System`. To customize further or share a theme, click **Copy Starter CSS**, tweak any color/font/radius or `data-wzyrm-part` surface hook, and click **Import `.css`** (saved in `~/.wzyrm/themes/<slug>.css` and hot-reloaded across all your devices with zero JavaScript). See [docs/UI_DESIGN_GUIDE.md](./UI_DESIGN_GUIDE.md) for the full token contract.

---

## 5. Tab Dump, Auto-Routing, Watched Folders & 24h Share Links

### Tab Dump (Browser Extension & macOS Desktop)
Clear a cluttered browser window in one move without losing tabs:
- **Browser Extension (`Tabs` tab):** Click the toolbar icon -> **Tabs**, optionally uncheck tabs or toggle **Keep pinned tabs open** (on by default), and click **Dump & Close Tabs** or **Dump (Keep Open)**. Tabs are only closed after the hub confirms they are safely saved.
- **macOS Desktop (`Dump Tabs`):** Click **Dump Tabs** in any channel header to detect tabs from your running browser (Chrome, Brave, Arc, Safari, Edge, Vivaldi, or Dia), review the count, and save + close safely.
- **Triage Workspace:** Click any collapsed Tab Dump card in your feed to group tabs by **Chronological**, **Site**, **Tag**, or **Type** (Articles, Media, Links, App Tabs), drag tabs into sidebar channels, run **Auto-Extract (Rules)**, or reopen selected tabs in a fresh browser window.

### Local Auto-Tagging & Deterministic Routing Rules
- **Auto-Tagging:** Lightweight local tagging runs with zero models (capped at 2 tags by default; auto-tags show a subtle dashed outline and dismiss in 1 click). Configure or switch to existing-tags-only mode under **Settings -> General**.
- **Auto-Routing Rules:** Open **Settings -> Rules** to route drops automatically as they arrive—for example, sending any `.wav` dropped in `#_` straight to `#audio`, or tagging every `github.com` link with `#dev`.

### Watched Local Folders (`[[watch]]`)
To automatically ingest screenshots or audio bounces from a local folder on your hub computer without duplicating disk space, add one or more `[[watch]]` blocks to `~/.wzyrm/config.toml` and restart `wzyrmd`:

```toml
[[watch]]
path = "~/Desktop/Screenshots"
channel = "inspo"
tags = ["screenshot"]
mode = "cow"           # "cow" (zero-copy APFS/Linux clone) or "linked" (external drive)
interval_seconds = 5
```

### Expiring 24h Read-Only Share Links
Hover any item and click **Share** (or select multiple items and click **Share** on the selection bar) to create a clean 24-hour read-only web page at `/s/<token>` showing **only** the shared item(s) and their attachments—never exposing the rest of your hub. Manage or revoke active links anytime under **Settings -> Tokens & Shares**.

> **Sharing outside your Tailnet:** By default, `/s/<token>` links work for devices on your Tailscale network (or LAN). If you want to send a 24-hour share link to someone outside your tailnet, expose only your hub's `/s/` path via Tailscale Funnel (e.g. `tailscale funnel --bg --set-path /s http://127.0.0.1:7433/s`) or a reverse proxy restricted strictly to `/s/*`.

---

## 6. Optional Add-Ons (100% Optional)

`wzyrm` works completely standalone. Add only the companions you want:

### Browser Extension (Chrome, Arc, Brave, Edge, Firefox)
Zero build step—load directly from `extensions/browser/`:

1. Open `chrome://extensions` (`arc://extensions`, `brave://extensions`, or `edge://extensions`) and enable **Developer mode**.
2. Click **Load unpacked** and select `extensions/browser/`.
3. Click the **wzyrm** toolbar icon. It connects automatically to `http://127.0.0.1:7433` (click the gear icon to set a Tailscale URL and optional token). For Firefox, open `about:debugging#/runtime/this-firefox` -> **Load Temporary Add-on...** -> `extensions/browser/manifest.json`.

Supports **Save Page**, **Images** (harvest & multi-select high-res images from any page into one drop), **Snap** (hover any DOM element and click for a Retina-cropped PNG), **Tabs** (safe Tab Dump), and right-click context menus.

### macOS Apple Vision OCR Plugin (0 MB On-Device)
Automatically extracts text from dropped screenshots using macOS `Vision` so captionless screenshots appear in `Cmd/Ctrl+K` search:

```bash
cd plugins/apple-vision-ocr && ./install.sh
```

Restart `wzyrmd` after installing. Backfill existing images anytime with `./run.sh --backfill` (or via the channel plugin action).

### Raycast Extension
Search items, browse the visual media grid, and quick-capture straight from Raycast:

```bash
cd extensions/raycast && npm install
```

Import `extensions/raycast/` in Raycast via **Import Extension** (or `npm run dev`) and confirm your **Hub URL** preference (default `http://127.0.0.1:7433`).

---

## 7. Optional Backups, Synced Folders, and S3/R2 Storage

By default, everything lives locally in `~/.wzyrm/` (`wzyrm.db`, deduplicated `blobs/`, regenerable `derived/`, and human-readable `views/<channel>/` symlinks browsable in Finder and DAWs).

- **Synced folder (Dropbox, iCloud Drive, OneDrive, Google Drive):** Set `blob_dir` under `[storage]` in `~/.wzyrm/config.toml` (for example `blob_dir = "~/Dropbox/wzyrm-blobs"`). Keep `wzyrm.db` on local disk to avoid SQLite sync conflicts; export plain Markdown + attachments anytime via `./bin/wzyrm export ~/Backups/wzyrm-export`.
- **Cloud object storage (Cloudflare R2, Backblaze B2, AWS S3, MinIO):** Set `storage.backend = "s3"` and configure `[storage.s3]` in `~/.wzyrm/config.toml` (see [config.example.toml](../config.example.toml)), passing `WZYRM_S3_ACCESS_KEY_ID` and `WZYRM_S3_SECRET_ACCESS_KEY` via environment variables. Local `blobs/` acts as a bounded hot cache while the bucket holds durable originals.
- **Zero-copy local files & external drives:** On the hub computer, ingest giant files with zero extra disk blocks via `./bin/wzyrm post #audio --local ~/Music/bounce.wav`, or link an external drive without copying via `./bin/wzyrm post #video --link /Volumes/Archive/shoot_raw.mov`.

---

## More Documentation

- Full configuration reference: [config.example.toml](../config.example.toml)
- System architecture, API & plugin model: [docs/ARCHITECTURE.md](./ARCHITECTURE.md)
- Themes & custom `.css` ricing contract: [docs/UI_DESIGN_GUIDE.md](./UI_DESIGN_GUIDE.md)
- Optional local OCR & visual image search roadmap: [docs/IMAGE_QUICK_FIND.md](./IMAGE_QUICK_FIND.md)
