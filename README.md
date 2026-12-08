# wzyrm
*The z is silent.*

A self-hosted, single-player, chronological channel inbox, media locker, and agent-native personal hub running over Tailscale / Headscale.

**Design philosophy:** Discord-level zero-ceremony capture + Obsidian-level local ownership and cross-channel discovery—without Discord's multiplayer clutter/size caps or Obsidian's filing guilt.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the full design specification.

---

## Features (Phase 1)

* **Channels, Categories, Standalone & Reply Threads:** Organize drops by topic (`#_` auto-expiring scratchpad, `#audio`, `#dev-inspo`, `#notes`, plus nested sub-threads like `Cron: DSP` and inline reply threads).
* **Global Cross-Channel Retrieval:** `Everything`, `Media` (visual gallery across *all* channels), `Audio`, `Links`, `Files`, `Pinned`, and `Cmd/Ctrl+K` structured SQLite FTS5 search (`tacos type:image in:#inspo tag:dsp domain:stripe.press from:s25`).
* **Uncompressed Multi-GB Media & Pluggable Storage:**
  * Resumable chunked uploads + HTTP Range streaming (seek into 4K video or lossless `.wav` without downloading the whole file).
  * SHA-256 content-addressed deduplication + automatic APFS/Linux zero-copy CoW clones (`clonefile` / `FICLONE`) + opt-in `linked` paths for external drives/NAS.
  * Auto-maintained `views/<channel-slug>/` symlink mirror for direct Finder/DAW browsing.
  * Optional **S3-compatible remote store** (Cloudflare R2, Backblaze B2, AWS S3, MinIO) with local read-through caching.
  * Async `ffmpeg` video poster frames, audio waveform peak extraction, and SSRF-safe locally cached OpenGraph link previews.
* **Tailscale & Headscale Native:** Supports `tailscale serve` (default), embedded `tsnet` (including `--ts-control-url` for self-hosted Headscale), or plain LAN.
* **PWA + Offline Capture Queue:** Installable PWA on Android (with Web Share Target `POST /share-target`) and desktop, with IndexedDB metadata caching and automatic offline capture queueing.
* **Agent-Native, Zero AI Mandatory:**
  * Scriptable `wzyrm` CLI (`--json`, stdin piping, `watch` NDJSON event stream, Markdown `export`).
  * Scoped API tokens + versioned REST & cursor-replayable WebSocket event bus (Hermes Message Gateway ready).
  * Cross-channel `item_refs` live reference cards (pull items from any channel into one collection/thread with zero duplication).
  * Built-in stdio MCP server (`wzyrm mcp`).
  * Out-of-process event triggers and declarative UI actions (`~/.wzyrm/plugins/*.toml`).

---

## Quickstart

### Build
```bash
make build
```

### Run on Mac Mini / Home Server with `tailscale serve` (Recommended)
```bash
./bin/wzyrmd
# In another terminal (persists across reboots):
tailscale serve --bg http://127.0.0.1:7433
```
Open `https://<your-machine>.<your-tailnet>.ts.net` on your Mac, Windows PC, or Galaxy S25 (install as PWA for native Android Share Sheet!).

### Run with embedded `tsnet` (Tailscale or Headscale)
```bash
# Tailscale
WZYRM_TS_AUTHKEY=tskey-auth-... ./bin/wzyrmd --ts-mode tsnet --ts-hostname wzyrm

# Self-hosted Headscale
WZYRM_TS_AUTHKEY=... ./bin/wzyrmd --ts-mode tsnet --ts-hostname wzyrm --ts-control-url https://hs.example.com
```

### CLI & Agent Examples
```bash
# List channels
./bin/wzyrm ls

# Pipe text or upload huge raw files
echo "check out https://stripe.press/book/nomad-letters #investing" | ./bin/wzyrm post #dev-inspo
./bin/wzyrm post #audio "acid bassline bounce" --file ./bass_v3.wav --tag dsp

# Zero-copy APFS CoW ingest of a huge local file on the hub
./bin/wzyrm post #audio --local ~/Music/bounce.wav

# Search across all channels (JSON output for agents)
./bin/wzyrm --json search "tacos type:image,link"

# Assemble a live cross-channel reference collection
./bin/wzyrm ref #notes --note "Everything about tacos" <item_id_1> <item_id_2>

# Stream real-time NDJSON events (Hermes adapter / automation pipelines)
./bin/wzyrm watch --channel twt-download

# Mint a scoped API token for Hermes or plugins
./bin/wzyrm token create hermes --scopes "channels:read,search:read,attachments:read,items:write:notes"

# Export channels to Obsidian-friendly Markdown + attachments
./bin/wzyrm export ./obsidian-export

# Run stdio MCP server
./bin/wzyrm mcp
```
