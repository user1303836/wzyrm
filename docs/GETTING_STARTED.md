# Getting Started with wzyrm

This guide walks through setting up `wzyrm` on your computer, connecting your phone and other devices, dragging files straight into apps like Figma or Ableton Live, and choosing how you want your files backed up. No networking background required.

---

## How wzyrm Works (The 20-Second Version)

Pick **one** computer to be your **hub**—a Mac Mini, a home desktop, or the laptop you already use every day. All of your notes, links, photos, audio bounces, and videos live safely on that computer under `~/.wzyrm/`.

Every other device you own—another computer, an Android phone, or an iPhone—connects straight to your hub over your private Tailscale network. Nothing is uploaded to a third-party server, and your media is never compressed.

---

## 1. Set Up the Desktop App (Mac & Windows)

The native desktop app wraps `wzyrm` in a lightweight macOS/Windows window, manages your local hub automatically, sits quietly in your menu bar / system tray, and unlocks native multi-file drag-out.

### Build or Run the Desktop App

If you are building from source (requires Go, Node + `pnpm`, and Rust):

```bash
# Build the web UI, Go hub/CLI binaries, and native desktop app bundle
make build-desktop
```

Or to launch it right away in development mode:

```bash
make dev-desktop
```

> **Using the browser instead?** Run `make build && ./bin/wzyrmd` and open [http://127.0.0.1:7433](http://127.0.0.1:7433). Everything works in the browser too (except multi-file OS drag-out, which requires the desktop app).

### First Launch

When the desktop app opens for the first time, you will see **Connect Your Hub** with two choices:

1. **Use This Computer** — Pick this on your primary machine. The desktop app automatically starts your local hub (`wzyrmd`) on `http://127.0.0.1:7433` and shuts it down cleanly when you quit.
2. **Connect Existing Hub** — Pick this on a second laptop or desktop after setting up Tailscale below, and paste your hub's `https://...ts.net` address.

Once connected, drop anything into a channel:
- Paste text, links, or screenshots anywhere (`Cmd/Ctrl+V`).
- Drag files straight onto the window (images and videos show instant visual previews in the drop bar before you send).
- Type `#tags` inline (for example `#inspo` or `#drums`) to make items effortless to filter later.
- Use the **`#_`** scratchpad channel at the top of the sidebar for temporary drops that expire automatically unless you pin them.

### Automatic X / Twitter Media Downloads

When you paste or share an `x.com` or `twitter.com` post link, `wzyrm` automatically downloads the post's photos and videos directly into your hub as real attachments—so they stay saved even if the tweet disappears, and multi-photo tweets appear in a clean 2x2 grid ready to drag into Figma.

- **Photo tweets** download automatically with no extra tools required.
- **Video and GIF tweets** use `yt-dlp` when installed on your hub computer (see Step 3 below).
- This feature is **on by default**. If you prefer plain link previews instead, turn it off anytime under **Settings -> General -> Auto-download X / Twitter media**.

---

## 2. Connect Your Phone & Other Computers (Tailscale)

[Tailscale](https://tailscale.com) creates a private, encrypted connection strictly between your own devices. You do not need to touch router settings, open firewall ports, or manage SSL certificates.

### Step A: Install Tailscale

1. Download and sign in to [Tailscale](https://tailscale.com/download) on your **hub computer**.
2. Install Tailscale from Google Play, the App Store, or desktop on your **phone and any other computers**, and sign in with the **same account**.

### Step B: Turn On Private HTTPS in One Command

On your hub computer, run:

```bash
./bin/wzyrm setup --enable-serve
```

(Or run `./bin/wzyrm setup` without flags and press `Enter` when it asks to enable private HTTPS sharing.)

`wzyrm setup` creates `~/.wzyrm/config.toml` if you do not have one yet, checks that your hub and Tailscale are healthy, configures `tailscale serve --bg http://127.0.0.1:7433`, and prints your private address—something like:

```text
https://mac-mini.your-tailnet.ts.net
```

You can also view and copy this link anytime inside the app by clicking the **Tailscale status** in the bottom status strip or opening **Settings -> Connection**.

### Step C: Install on Android (With Native Share Sheet)

1. Open your `https://<machine>.<tailnet>.ts.net` address in **Chrome** on Android.
2. Tap the **three-dot menu** in the top-right corner and choose **Add to Home screen** (or **Install app**).
3. Launch `wzyrm` from your home screen.

Because `wzyrm` is served over private HTTPS, installing it as a PWA registers it directly in Android's **Share** menu. You can tap **Share -> wzyrm** from X/Twitter, Chrome, Photos, YouTube, or your file manager to send links, photos, and files straight into any channel.

If you drop something while offline or disconnected from Tailscale, `wzyrm` queues it safely on your phone and uploads it automatically as soon as you reconnect.

### Step D: Install on iPhone / iPad

1. Open your `https://<machine>.<tailnet>.ts.net` address in **Safari**.
2. Tap the **Share** button at the bottom of the screen and choose **Add to Home Screen**.
3. Open `wzyrm` from your home screen for a full-screen app experience.

### Step E: Connect Another Mac or Windows Computer

Install the `wzyrm` desktop app on your second computer, pick **Connect Existing Hub**, paste your `https://<machine>.<tailnet>.ts.net` URL, and click connect. (Your hub URL is saved so the app reconnects automatically next time.)

---

## 3. Check Everything with `wzyrm setup` and `wzyrm doctor`

Whenever something looks off—or right after you install—run:

```bash
./bin/wzyrm doctor
```

It checks seven things and prints plain-English `[PASS]`, `[WARN]`, or `[FAIL]` lines with exact fix commands:

- **`data_dir`** — Confirms `~/.wzyrm` exists and is writable.
- **`storage`** — Checks blob folder permissions (or S3 settings) and shows total stored size.
- **`hub`** — Confirms `wzyrmd` is reachable and reports item/channel/pin counts.
- **`ffmpeg`** — Optional: generates audio waveform previews and video poster thumbnails.
- **`ytdlp`** — Optional: downloads videos and GIFs from X/Twitter links.
- **`tailscale`** — Confirms Tailscale is installed and signed in.
- **`tailscale_serve`** — Confirms private HTTPS routing to your hub is active.

Add `--json` to either `wzyrm doctor` or `wzyrm setup` if you want machine-readable output.

### Optional Media Helpers (`ffmpeg` & `yt-dlp`)

`wzyrm` works fine without them, and automatically picks them up as soon as they are installed on your hub computer:

| Platform | Install `ffmpeg` (waveforms & video thumbs) | Install `yt-dlp` (X/Twitter videos & GIFs) |
| :--- | :--- | :--- |
| **macOS (Homebrew)** | `brew install ffmpeg` | `brew install yt-dlp` |
| **Windows (winget)** | `winget install Gyan.FFmpeg` | `winget install yt-dlp.yt-dlp` |
| **Linux (Debian/Ubuntu)** | `sudo apt install ffmpeg` | `pipx install yt-dlp` |

---

## 4. Finding Fast & Dragging Files Into Figma, DAWs, and Finder

`wzyrm` is built so finding something and actually using it are one smooth motion.

### Quick Find (`Cmd/Ctrl+K` and `Cmd/Ctrl+F`)

- Press **`Cmd/Ctrl+K`** to search notes, link titles, domains, tags, and filenames across every channel.
- Press **`Cmd/Ctrl+F`** to open Quick Find scoped straight to the channel you are currently viewing.
- Narrow results with filters like `type:image`, `type:audio`, `in:#inspo`, `tag:dsp`, or `domain:stripe.press`.
- Act without touching the mouse:
  - **`Enter`** — Jump straight to that item in its channel.
  - **`Cmd/Ctrl+C`** — Copy the text, link, or asset immediately.
  - **`Cmd/Ctrl+D`** — Save the attachment to your Downloads folder.
  - Or grab the drag handle on any media result to drag it straight out of Quick Find.

### Channel Pinned Drawer (`Cmd/Ctrl+Shift+P`)

Click the **Pin** badge in any channel header (or press `Cmd/Ctrl+Shift+P`) to open the side drawer of everything pinned in that channel. You can jump to an item, unpin it, download it, or drag its files straight out of the drawer.

### Dragging Files Straight Out (Desktop App)

Instead of downloading a file, opening Finder/Explorer, hunting through `Downloads`, and dragging it into your project, pull it straight out of `wzyrm`:

- **Single image, video, or file:** Grab the tile directly and drop it onto a Figma canvas, a Finder/Explorer folder, Slack, or your desktop.
- **Single audio file (`.wav`, `.flac`, `.mp3`):** Grab the drag handle on the audio player card and drop it directly onto an Ableton Live, REAPER, Logic Pro, or FL Studio track.
- **Multiple files at once (e.g., 3 of 4 images from a post):**
  1. Hover over the files you want and click the corner checkbox—or hold **`Cmd/Ctrl` and click** each tile.
  2. A floating bar appears at the bottom: **`3 files selected · Drag anywhere to export`**.
  3. Grab that floating bar (or any of the selected tiles) and drag all selected files straight into Figma, a DAW, or Finder in one move.

Original filenames (such as `acid_loop_128bpm.wav` or `hero-reference.png`) are always preserved, and dragging caches files locally in the background so repeat drags are instant.

> **Keyboard shortcuts:** Press **`?`** anywhere (or open **Settings -> Hotkeys** via `Cmd/Ctrl+,`) to see every shortcut or click any binding to customize it.

---

## 5. Optional Backups, Synced Folders, and S3/R2 Storage

By default, everything lives locally in `~/.wzyrm/`:

```text
~/.wzyrm/
├── wzyrm.db       # Your channels, notes, tags, and search index (SQLite)
├── blobs/         # Original uncompressed files (deduplicated)
├── derived/       # Thumbnails & waveforms (safe to delete; auto-regenerated)
├── views/         # Human-readable symlinks organized by channel for Finder/DAWs
└── config.toml    # Optional settings file created by 'wzyrm setup'
```

Because `views/<channel-slug>/` keeps clean symlinks to your files, you can also browse your channels straight from macOS Finder, Windows Explorer, or an Ableton/REAPER file browser.

### Option A: Sync Media with Dropbox, iCloud Drive, OneDrive, or Google Drive

If you already pay for a synced cloud folder and want your media files backed up automatically, point `blob_dir` at a folder inside your synced drive by editing `~/.wzyrm/config.toml`:

```toml
[storage]
backend = "local"
blob_dir = "~/Dropbox/wzyrm-blobs"
```

Restart `wzyrmd` after editing `config.toml`.

> **Important:** Keep `data_dir` (`wzyrm.db`) on a normal local disk rather than directly inside a cloud-synced folder—live SQLite databases can conflict if synced mid-write. To back up your notes and channels as plain Markdown alongside your files anytime, run:
> ```bash
> ./bin/wzyrm export ~/Backups/wzyrm-export
> ```

### Option B: Cloud Object Storage (Cloudflare R2, Backblaze B2, AWS S3, MinIO)

If you have a very large media archive and want durable cloud storage while keeping your hub disk lean, `wzyrm` supports any S3-compatible bucket. Your local `blobs/` directory automatically becomes a bounded hot cache (default `4096 MB`), and video/audio streaming seeks smoothly over HTTP Range requests.

Add this to `~/.wzyrm/config.toml`:

```toml
[storage]
backend = "s3"

[storage.s3]
endpoint = "https://<account-id>.r2.cloudflarestorage.com"
region = "auto"
bucket = "my-wzyrm-bucket"
prefix = "wzyrm/blobs/"
force_path_style = true
local_cache_max_mb = 4096
```

Supply your keys via environment variables when launching `wzyrmd` (preferred over putting secrets in `config.toml`):

```bash
export WZYRM_S3_ACCESS_KEY_ID="your-access-key"
export WZYRM_S3_SECRET_ACCESS_KEY="your-secret-key"
./bin/wzyrmd
```

Run `./bin/wzyrm doctor` to verify your storage configuration.

### Option C: Huge Local Files & External Drives (Zero Extra Disk Space)

When you are on your hub computer and already have a 2 GB sample pack or video render on disk:

- **Zero-copy clone (same drive on macOS APFS / Linux Btrfs/XFS):**
  ```bash
  ./bin/wzyrm post #audio --local ~/Music/bounce.wav
  ```
  Clones the file into `blobs/` using zero extra disk blocks—safe even if you move or delete the original later.
- **Linked external drive or NAS (no copy at all):**
  ```bash
  ./bin/wzyrm post #video --link /Volumes/Archive/shoot_raw.mov
  ```
  Indexes metadata and thumbnails while leaving the file on the external drive (gracefully marked offline if the drive is unplugged).

---

## Need More Detail?

- Full configuration reference: [config.example.toml](../config.example.toml)
- Architecture, REST/WebSocket API, MCP, and plugins: [docs/ARCHITECTURE.md](./ARCHITECTURE.md)
- Optional future local OCR & visual image search: [docs/IMAGE_QUICK_FIND.md](./IMAGE_QUICK_FIND.md)
