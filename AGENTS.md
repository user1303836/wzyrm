# AGENTS.md — `wzyrm` Engineering & Design Guide

*The z is silent.*

`wzyrm` is a self-hosted, single-player chronological channel stash, media locker, and agent-native personal hub running over Tailscale / Headscale (`wzyrmd` Go daemon + `wzyrm` Go CLI + Svelte 5 UI + Tauri v2 desktop shell).

This file is the operating contract for every contributor and coding agent working in this repository. Follow it strictly.

---

## 1. Core Philosophies (Non-Negotiable)

Every product decision, API shape, and UI interaction must satisfy these three principles. If a feature or screen fights them, redesign it.

### 1.1 Core Product Philosophy: Memory → Find → Act in Minimum Steps
**Reduce the friction for finding something you stashed away in the past quickly, and immediately doing something with that thing.**

* **Capture has zero ceremony:** Paste, drop, or OS Share Sheet → Enter → move on. Never require titles, folders, categories, or metadata dialogs before saving.
* **Finding is instant and forgiving:** Whether you remember a phrase, a domain, a filename, a tag, a channel, or only what an image looked like, `Quick Find` (`Mod+K` / `Mod+F`), cross-channel lenses (`Media`, `Audio`, `Links`, `Files`), and per-channel `Pinned` drawers surface it in milliseconds.
* **Acting requires zero intermediate busywork:** Finding an asset is only half the job. Users must be able to act directly on what they found—multi-selecting 3 of 4 images and dragging them straight onto a Figma canvas, grabbing a `.wav` bounce directly into Ableton Live or REAPER, dragging files to Finder/Explorer, or copying/exporting in a single keystroke from Quick Find. Never force a "Download → open Finder → locate file → drag → delete temp file" loop when direct action is possible.

### 1.2 Radical Ease-of-Use Philosophy: Effortless Onboarding for Non-Experts
**Make setup and getting started effortless for regular people—Tailscale, storage, and networking must never feel like an infrastructure burden.**

* **One-minute first run:** A new user should open the desktop app, pick "Use This Computer" (or paste an existing hub URL), and immediately start dropping items.
* **Invisible plumbing, plain-English language:** Never greet newcomers with reverse-proxy diagrams, S3 IAM policies, CLI flags, port numbers, or raw JSON fields (`storage_backend`, `tailscale_mode`). Detect local hubs and Tailscale automatically, provide guided one-click actions (`wzyrm setup`, `wzyrm doctor`, in-app connection setup), and copy-ready shareable URLs for connecting a phone or second computer.
* **Progressive disclosure:** Keep power-user capabilities (Headscale, S3/R2, APFS CoW / linked drives, scoped API tokens, MCP, Hermes Gateway, out-of-process plugins) clean and first-class, tucked behind clear secondary tabs or docs rather than crowding day-one workflows.

### 1.3 Agent-Native, Zero AI Mandatory (Obsidian Philosophy)
* Core `wzyrm` works 100% locally and deterministically with **zero embedded LLMs, zero mandatory API keys, and zero model bloat**.
* Expose clean, typed primitives (REST/WebSocket API, `--json` CLI, stdio MCP server, `item_refs`, out-of-process `~/.wzyrm/plugins/*.toml`) so external agents (e.g., Hermes) and optional local indexers (e.g., OCR or visual search—see [docs/IMAGE_QUICK_FIND.md](docs/IMAGE_QUICK_FIND.md)) integrate cleanly without bloating the core daemon.

---

## 2. Anti-Slop UI Craft Rules

`wzyrm` should look and feel like refined, human-crafted native desktop software (comparable in restraint and clarity to Hermes desktop, Things 3, Linear, and Raycast)—never like a generic LLM-generated web template.

Read [docs/UI_DESIGN_GUIDE.md](docs/UI_DESIGN_GUIDE.md) before editing anything in `ui/` or `desktop/`. These rules are mandatory:

### 2.1 Theme, Surfaces & Color Restraint
* **Light-first calm workspace:** Default to a crisp, sunlit light theme using subtle tonal surface layering (tinted neutral sidebar `#F5F5F7` → crisp `#FFFFFF` content canvas → delicate `1px` hairlines) with an optional Light / Dark / System preference. Never default to generic dark charcoal + electric purple/indigo (`#7c8aff`) washes.
* **Semantic tokens only:** Define all surfaces, borders, inks, and semantic colors as CSS custom properties in `ui/src/app.css`. Never scatter ad-hoc hex codes (`bg-[#141720]`, `text-[#7c8499]`) through component markup. Canvas renderers (e.g., audio waveforms) must read resolved CSS tokens so they adapt across themes.
* **Restrained color budget:** Use **one** disciplined chromatic accent strictly for interactive focus, active selection rings, active toggles, and links. Primary buttons use calm high-contrast neutral ink (`#1F1F23` on light). Ban decorative gradients, neon glows, and colored drop shadows.
* **Strict contrast floor:** All readable text must clear WCAG AA ($\ge 4.5:1$ normal text, $\ge 3:1$ large text/UI controls). Never use washed-out gray text on tinted surfaces.

### 2.2 Typography & Information Density
* **Native clarity over generic defaults:** Use the OS native UI sans stack (`-apple-system`, `SF Pro Text`, `Segoe UI`, `system-ui`) paired with a crisp monospace (`ui-monospace`, `SF Mono`, `JetBrains Mono`) with `font-variant-numeric: tabular-nums` for timestamps, counts, durations, sizes, and keycap shortcuts.
* **Real weight & tracking hierarchy:** Do not slap `font-semibold` on everything. Use tight tracking (`-0.015em` to `-0.02em`) on titles, calm `400`/`500` weights for body and navigation, and reserve small muted labels strictly for genuine structural grouping—no decorative ALL-CAPS eyebrow clutter.
* **Dense but calm:** Pack useful desktop information cleanly without sprawling mobile-sized cards. Let user media and text dominate visual weight; chrome recedes.

### 2.3 Iconography & Visual Hygiene
* **Unified thin-stroke vector icons:** Use a single shared `<Icon />` component (`ui/src/components/Icon.svelte`) with consistent `1.5px` stroke, round caps/joins, monochrome `currentColor`, and optical sizing (`14px` dense metadata/status/actions, `16px` navigation/toolbars, `18px` empty states).
* **Zero emoji or raw Unicode UI chrome:** Never use emojis (`⚡`, `📁`, `📄`, `🔖`, `✨`) or raw Unicode characters (`◈`, `▦`, `♫`, `★`, `✕`, `☰`, `⬇`, `↳`, `⎘`, `‹`, `›`) for app navigation, action buttons, file icons, badges, or close icons. User-authored text and optional user-selected channel emojis are content; application chrome is strictly vector SVG.

### 2.4 Borders, Radii, Elevation & Motion
* **No cards-inside-cards:** Rely on subtle background tone shifts, `1px` hairlines, and whitespace instead of wrapping every feed entry, attachment, and sub-element in nested bordered rounded boxes.
* **Hierarchical radius scale:** Match corner radius to element scale—`4px` keycaps/micro-tags, `6px` buttons/nav rows, `8px` media tiles/inputs, `12px` composer/modals/overlays. Never apply uniform `rounded-2xl` blobs to everything.
* **Elevation is earned:** Flat layout panes use borders or tonal shifts, never `shadow-lg`/`shadow-2xl`. Reserve soft, low-opacity shadows exclusively for genuine floating overlays (Quick Find, modals, popovers, floating multi-select bar, toasts).
* **Functional motion only:** Transitions must explain spatial change in $\le 150\text{ms}$ on specific properties (`opacity`, `transform`, `background-color`, `border-color`)—never `transition-all`. Ban looping `animate-pulse`, `animate-bounce`, idle shimmers, and twitchy `scale-[1.03]` hover zoom on media grids.
* **No badge stuffing or marketing copy in app chrome:** Show metadata pills only when they carry live actionable meaning (e.g., offline queue count, channel pin count, agent author). Keep helper text terse and human.

### 2.5 Native Desktop Craft
* **Window chrome:** In Tauri on macOS (`titleBarStyle: "Overlay"`), reserve clean top-left clearance for window traffic lights and mark top header strips as drag regions (`data-tauri-drag-region`) while keeping interactive buttons non-draggable.
* **Calm bottom status strip:** Surface live connection, Tailscale reachability, storage state, offline queue count, version, and hotkeys in a quiet ~26px footer strip—not pulsing header dots or intrusive alert banners.
* **Direct manipulation:** Never let whole-card HTML5 drag handlers hijack attachment drag-out. Grabbing an image, audio loop, video, file, or floating multi-select bar must initiate clean native OS file drag-out (with graceful browser fallback).

---

## 3. Repository Map & Ownership Boundaries

| Path | Role |
| :--- | :--- |
| `cmd/wzyrmd/` | Go hub daemon entrypoint |
| `cmd/wzyrm/` | Go CLI (`post`, `ls`, `search`, `watch`, `export`, `mcp`, `setup`, `doctor`) |
| `internal/db/` | SQLite (WAL) + FTS5 schema, migrations, queries, search parser |
| `internal/api/` | Versioned `/api/v1/*` REST API, chunked uploads, Range streaming, WebSocket bus |
| `internal/storage/` | Pluggable `BlobStore` (local CoW/linked/`views/` mirror + S3/R2 SigV4) |
| `internal/media/` | Async thumbnails, video posters, audio waveform extraction (`ffmpeg`/`ffprobe`) |
| `internal/tailscale/` | `tailscale serve` / `tsnet` / Headscale / LAN networking |
| `internal/plugins/` | Out-of-process TOML plugin triggers & UI actions |
| `internal/webui/` | Embedded `ui/dist/` static bundle served by `wzyrmd` |
| `ui/` | Shared Svelte 5 + TypeScript + Vite + Tailwind CSS v4 frontend (PWA + Tauri) |
| `desktop/` | Tauri v2 (Rust) native desktop shell (native drag-out, local hub lifecycle, tray) |
| `site/` | Static marketing homepage & docs (`wzyrm.com`, Cloudflare Workers static assets) |
| `docs/` | Architecture, UI design system, onboarding, and future feature specs |

---

## 4. Engineering Guardrails

### Documentation & Code Hygiene
* **Documentation hygiene:** Keep existing docs (`README.md`, `AGENTS.md`, `docs/*.md`) accurate and updated whenever features, CLI commands, or API/IPC contracts change, **but do NOT spam new markdown docs unnecessarily**. Avoid bloating agent context and the repository with redundant specs, changelogs, or summary files.
* **Minimal code comments:** Keep code comments to what is minimally, absolutely necessary—only non-obvious invariants, edge-case traps, concurrency/lifecycle rules, or public contract caveats. Never narrate obvious code, restate symbol names, or add decorative banner comments.

### Release & Website Sync (`site/`)
* **Keep `site/` in lockstep on every release:** Whenever deploying or publishing a new `wzyrm` release (`vX.Y.Z`), update `site/package.json` via `./scripts/bump-version.sh` and—**once the GitHub Release assets are published**—update the website's bundled release fallback catalog and exact asset byte sizes in `site/public/assets/releases.js` (`fallback = catalog('X.Y.Z')` and `bytes`), sync the test fixtures/assertions in `site/test/release.mjs` and `site/test/releases.test.mjs`, verify with `npm --prefix site test && npm --prefix site run build`, and redeploy `site/`. Never leave `site/` pointing at a stale fallback version after a release.
* Keep the canonical `install.sh` at the repository root. On every GitHub Release, `.github/workflows/release.yml` runs `scripts/stamp-macos-installer.mjs` to pin the tag and both verified Mac DMG digests in an upload copy, adds its checksum to `SHA256SUMS.txt` and attaches `install.sh` to the release.
* After each stable release, verify both DMG digests against the published `SHA256SUMS.txt`. Sync `release`, `arm_sha` (aarch64) and `intel_sha` (x64) in root `install.sh` with the GitHub Release installer and `site/public/assets/releases.js`. Before deploying, verify the latest GitHub installer URL works. The build checks all three pins and copies the script to `site/dist/install.sh` for existing links.

### Go Backend (`internal/`, `cmd/`)
* **Zero-CGO purity:** Keep `wzyrmd` and `wzyrm` pure Go (`modernc.org/sqlite`). Heavy optional tooling (ffmpeg, OCR, visual embeddings) runs out-of-process with graceful degradation.
* **Migration-safe SQLite:** Never assume a fresh database. When adding columns to existing tables, check `PRAGMA table_info(<table>)` before running `ALTER TABLE` so existing `~/.wzyrm/wzyrm.db` files upgrade losslessly.
* **Streaming I/O:** Never buffer full attachment payloads in RAM. Preserve HTTP Range support and SHA-256 content addressing.
* **Graceful host probes:** External CLI probes (e.g., `tailscale status --json`, `ffmpeg`) must use short contexts/timeouts and degrade cleanly when binaries are absent.

### Svelte 5 Frontend (`ui/`)
* Use Svelte 5 runes (`$state`, `$derived`, `$effect`, `$props`) consistently.
* Always clean up `ObjectURL`s (`URL.revokeObjectURL`), event listeners, timers, and WebSocket handles on teardown/removal.
* Keep `ui/src/lib/api.ts` configurable for both same-origin PWA/embedded mode and configurable remote/local Hub Base URLs in Tauri.
* Keep `internal/webui/dist/` synced from `ui/dist/` whenever shipping UI changes embedded in `wzyrmd`.

### Tauri v2 Desktop (`desktop/`)
* Preserve **exact original filenames** in the drag cache (`<app_cache>/drag-cache/<id>/<sanitized_filename>`) so Figma, DAWs, and Finder receive meaningful names (`acid_loop_128bpm.wav`), never content hashes.
* Always supply a valid fallback drag icon on macOS (`NSDraggingSession` requires a non-empty drag image).
* Keep IPC command names, payload structs, and TypeScript wrappers (`ui/src/lib/native.ts`) strictly aligned.

---

## 5. Verification Checklist

Run the relevant checks before considering any change complete:

```bash
# Go backend & CLI tests + race detector
GOCACHE=/tmp/wzyrm-gocache go test -race ./...
GOCACHE=/tmp/wzyrm-gocache go build -o bin/wzyrmd ./cmd/wzyrmd
GOCACHE=/tmp/wzyrm-gocache go build -o bin/wzyrm ./cmd/wzyrm

# Svelte 5 type-check (must be 0 errors, 0 warnings) & production bundle
cd ui && ./node_modules/.bin/svelte-check --tsconfig ./tsconfig.json && ./node_modules/.bin/vite build

# Tauri v2 desktop app (when desktop/ exists)
cd desktop/src-tauri && cargo check && cargo test
```

## 6. Key Design Documents
* [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — System architecture, storage, API, and plugin model
* [docs/UI_DESIGN_GUIDE.md](docs/UI_DESIGN_GUIDE.md) — Light/dark tokens, typography, icons, status strip, multi-select drag-out, Quick Find, and v0.1 audit checklist
* [docs/IMAGE_QUICK_FIND.md](docs/IMAGE_QUICK_FIND.md) — Opt-in local OCR and visual image search architecture
* [docs/GETTING_STARTED.md](docs/GETTING_STARTED.md) — Plain-English user setup walkthrough
* [CHANGELOG.md](CHANGELOG.md) & [docs/RELEASING.md](docs/RELEASING.md) — Semantic release changelog and GitHub Actions release runbook (only tag/publish a release or trigger multi-platform CI when explicitly requested; regular pushes to `main` run zero automatic GitHub Actions builds)
