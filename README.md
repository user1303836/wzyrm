# wzyrm
the z is silent

`wzyrm` is a personal, self-hosted channel inbox and media locker. Drop notes, links, screenshots, raw `.wav` bounces, and multi-GB videos into topic channels like Discord—with local-first ownership like Obsidian, zero compression, and instant retrieval across your Mac, Windows PC, and phone.

It is built around two simple ideas:

1. **Memory -> Find -> Act in minimum steps.** Stash anything with zero ceremony, find it in milliseconds, and use it right away—drag three screenshots straight into Figma or pull an audio loop directly onto an Ableton track without a download-and-hunt detour.
2. **Effortless to get running.** You should not need to read a networking manual just to use your own inbox. One machine holds your files, the desktop app starts it for you, and one command connects your phone and other computers over Tailscale.

No cloud subscription. No mandatory AI runtime or API keys. Plain SQLite and real files on your disk.

---

## 30-Second Quick Start

### 1. Desktop App + Local Hub (1 step)

Prerequisites: Go, Node + `pnpm`, and Rust (`cargo`) for the native desktop app.

```bash
make build-desktop
```

Open the built **wzyrm** desktop app (or run `make dev-desktop` during development) and choose **Use This Computer**. The app starts your local hub automatically in the background, creates `~/.wzyrm`, and lets you start dropping text, links, and files right away.

> **Prefer browser-only?** Run `make build && ./bin/wzyrmd` and open [http://127.0.0.1:7433](http://127.0.0.1:7433).

### 2. Add Your Phone & Other Computers (2 minutes)

To reach your hub privately from your phone or second computer with zero port forwarding:

1. Install and sign in to [Tailscale](https://tailscale.com/download) on your hub computer and on your phone / other devices.
2. On your hub computer, run:

```bash
./bin/wzyrm setup --enable-serve
```

3. Open the printed `https://<your-computer>.<your-tailnet>.ts.net` link on your phone (on Android Chrome, tap **Add to Home screen** to get native Share Sheet support) or paste it into **Connect Existing Hub** in the desktop app on another computer.

Run `./bin/wzyrm doctor` anytime to check your hub, storage, Tailscale, `ffmpeg`, and `yt-dlp` status with plain-English fix hints.

For a complete, jargon-free walkthrough (Mac/Windows desktop app, Android & iOS setup, drag-out workflows, backups, and optional cloud storage), read **[docs/GETTING_STARTED.md](docs/GETTING_STARTED.md)**.

---

## Everyday Highlights

- **Zero-ceremony capture:** Paste anywhere (`Cmd/Ctrl+V`), drag files into the window with live image/video previews, or share directly from your phone. Inline `#tags`, reply threads, standalone sub-threads, and an auto-expiring `#_` scratchpad keep things tidy without filing guilt.
- **Quick Find & Pinned Drawer:** Press `Cmd/Ctrl+K` to search across all channels (`Cmd/Ctrl+F` for the current channel) with structured filters (`type:image`, `in:#audio`, `tag:dsp`, `domain:stripe.press`). Act directly from results (`Enter` to jump, `Cmd/Ctrl+C` to copy, `Cmd/Ctrl+D` to save), or press `Cmd/Ctrl+Shift+P` for a channel's Pinned Drawer.
- **Direct OS multi-file drag-out (Desktop app):** Select one or multiple images, audio clips, videos, or files (hover checkboxes or `Cmd/Ctrl+Click`) and drag them straight out of wzyrm into Figma, Ableton Live, REAPER, or Finder/Explorer—preserving exact original filenames.
- **Automatic X / Twitter media saving:** Dropping an `x.com` or `twitter.com` link automatically downloads attached photos and videos as native attachments (uses `yt-dlp` when installed on the hub, with automatic photo-tweet fetching even without `yt-dlp`). On by default; toggle off anytime in **Settings -> General -> Auto-download X / Twitter media**.
- **Uncompressed media & local ownership:** Resumable chunked uploads, HTTP Range seeking for large videos and lossless audio, SHA-256 deduplication, zero-copy APFS/Linux CoW clones, and an auto-maintained `~/.wzyrm/views/<channel>/` folder of human-readable symlinks for Finder and DAWs.
- **Calm desktop craft:** Light theme by default (with Dark and System options), customizable keyboard shortcuts (`?` or `Cmd/Ctrl+,`), offline capture queue, and a compact bottom status strip showing live hub, Tailscale, and storage state.

---

## Build & Development Targets

```bash
make build          # Build web UI (embedded in Go) + bin/wzyrmd + bin/wzyrm
make build-desktop  # Build UI, Go binaries, and native Tauri v2 desktop bundle
make dev-desktop    # Run Vite HMR + native Tauri v2 desktop app (auto-starts local hub)
make test           # Run Go test suite with race detector
make test-desktop   # Run Rust cargo check and tests in desktop/src-tauri
```

---

## Power-User Features & Configuration

Everything below is optional and tucked out of the way until you need it. See [config.example.toml](config.example.toml) for all configuration options.

### Storage Backends & Zero-Copy Ingest

- **Local disk (default):** Canonical SQLite + FTS5 database and deduplicated blobs under `~/.wzyrm/`, plus a browsable `views/<channel>/` symlink mirror.
- **Synced folder:** Point `storage.blob_dir` in `~/.wzyrm/config.toml` at a Dropbox, iCloud Drive, OneDrive, or Google Drive folder (keep `wzyrm.db` on local disk).
- **Zero-copy local ingest & linked drives:** Use `wzyrm post #audio --local ~/Music/bounce.wav` for instant zero-extra-block APFS/Btrfs/XFS clones, or `--link /Volumes/Samples/pack.wav` to reference files on external drives/NAS without copying.
- **S3-compatible remote storage:** Set `storage.backend = "s3"` to store durable blobs on Cloudflare R2, Backblaze B2, AWS S3, or MinIO with a bounded local read-through cache. See [docs/GETTING_STARTED.md](docs/GETTING_STARTED.md#5-optional-backups-synced-folders-and-s3r2-storage).

### Tailscale, Headscale & LAN Modes

- **`tailscale serve` (default):** `wzyrmd` listens on `127.0.0.1:7433` and pairs with `wzyrm setup --enable-serve` (works with both Tailscale and Headscale).
- **Embedded `tsnet` / Headscale:** Join your tailnet directly inside `wzyrmd` without a separate system Tailscale install:
  ```bash
  # Tailscale
  WZYRM_TS_AUTHKEY=tskey-auth-... ./bin/wzyrmd --ts-mode tsnet --ts-hostname wzyrm

  # Self-hosted Headscale
  WZYRM_TS_AUTHKEY=... ./bin/wzyrmd --ts-mode tsnet --ts-hostname wzyrm --ts-control-url https://hs.example.com
  ```
- **Local / LAN only:** Run `./bin/wzyrmd --ts-mode none` (or set `tailscale.mode = "none"`).

### CLI, Agents, MCP & Plugins

`wzyrm` exposes a versioned REST/WebSocket API (`/api/v1/*`), scoped API tokens, cross-channel live references (`item_refs`), out-of-process TOML plugins (`~/.wzyrm/plugins/*.toml`), Hermes Message Gateway readiness, and a built-in stdio MCP server—all without requiring any LLM inside `wzyrmd`.

```bash
# Guided setup & environment diagnostics
./bin/wzyrm setup
./bin/wzyrm doctor

# Post text, piped input, uploaded files, or zero-copy local hub files
echo "check out https://stripe.press/book/nomad-letters #investing" | ./bin/wzyrm post #dev-inspo
./bin/wzyrm post #audio --file ./bass_v3.wav --tag dsp "acid bassline bounce"
./bin/wzyrm post #audio --local ~/Music/bounce.wav

# Structured cross-channel search (JSON for scripts & agents)
./bin/wzyrm --json search "tacos type:image,link"

# Assemble a live cross-channel reference card without duplicating files
./bin/wzyrm ref #notes --note "Reference board" <item_id_1> <item_id_2>

# Stream real-time NDJSON events (Hermes adapter / automations)
./bin/wzyrm watch --channel twt-download

# Mint a scoped API token, export to Obsidian Markdown, or start stdio MCP
./bin/wzyrm token create hermes --scopes "channels:read,search:read,attachments:read,items:write:notes"
./bin/wzyrm export ./obsidian-export
./bin/wzyrm mcp
```

---

## Documentation

- [docs/GETTING_STARTED.md](docs/GETTING_STARTED.md) — Plain-English setup guide (Desktop app, phone PWA, Tailscale, drag-out, backups, S3/R2)
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — System architecture, storage model, API, and plugin design
- [docs/UI_DESIGN_GUIDE.md](docs/UI_DESIGN_GUIDE.md) — Light/dark design tokens, typography, icons, and desktop craft rules
- [docs/IMAGE_QUICK_FIND.md](docs/IMAGE_QUICK_FIND.md) — Opt-in local OCR and visual image search design
- [config.example.toml](config.example.toml) — Complete annotated configuration reference
- [AGENTS.md](AGENTS.md) — Product philosophies and contributor/agent operating guide
