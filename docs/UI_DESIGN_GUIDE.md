# `wzyrm` UI Design Guide

This document defines the concrete visual tokens, typography, iconography, layout anatomy, and interaction rules for `wzyrm` (`ui/` and `desktop/`).

**Aesthetic north star:** Calm, sunlit desktop software modeled on the restraint of **Hermes desktop**, **Things 3**, and **Linear**—paired with **Discord's** compact multi-image message density and **Raycast's** instant `memory → find → act` keyboard ergonomics.

---

## 1. Design Tokens (Light Theme Default + Dark Parity)

All colors MUST live as CSS custom properties in `ui/src/app.css`. Components reference semantic tokens (via Tailwind v4 `@theme` / CSS variables), never hardcoded hex values.

### 1.1 Surface, Border, Ink & Semantic Palette

| Token | Light Default (`:root`) | Dark (`[data-theme="dark"]`) | Role |
| :--- | :--- | :--- | :--- |
| `--bg-frame` | `#F4F4F6` | `#0F1013` | Outer desktop chrome & bottom status strip |
| `--bg-sidebar` | `#F6F6F8` | `#121317` | Left navigation rail |
| `--bg-canvas` | `#FFFFFF` | `#16181D` | Primary feed/grid workspace & drawers |
| `--bg-subtle` | `#F2F2F5` | `#1C1F26` | Inset surfaces, search bar, segmented track, media placeholders |
| `--bg-hover` | `#ECECF0` | `#22252E` | Subtle row/button hover |
| `--bg-selected` | `#E6E6EC` | `#282C37` | Active nav row / selected segmented button (calm neutral, NOT neon accent) |
| `--bg-elevated` | `#FFFFFF` | `#1D2028` | Floating modals, Quick Find, popovers, selection pill |
| `--border-hairline` | `#EAEAEF` | `rgba(255, 255, 255, 0.065)` | Pane dividers, date rules, subtle separators |
| `--border-subtle` | `#DFDFE6` | `rgba(255, 255, 255, 0.10)` | Inputs, composer, media tiles, compact buttons |
| `--border-strong` | `#CCCCD6` | `rgba(255, 255, 255, 0.18)` | Hover borders, focused neutral controls |
| `--ink-primary` | `#18181B` | `#ECEEF2` | Primary prose, headings, active labels (Light contrast: 17.7:1) |
| `--ink-secondary` | `#52525B` | `#A1A7B5` | Secondary labels, inactive nav, link descriptions (Light contrast: 7.4:1) |
| `--ink-muted` | `#6E6E78` | `#7D8494` | Timestamps, byte sizes, counts, placeholders (Light contrast: 5.0:1 — clears AA) |
| `--ink-faint` | `#A1A1AA` | `#565C6B` | Non-text only: decorative dividers, quiet glyphs, disabled chrome |
| `--action-primary-bg` | `#1F1F23` | `#ECEEF2` | Primary submit / CTA fill (calm high-contrast neutral like Hermes composer) |
| `--action-primary-ink` | `#FFFFFF` | `#121317` | Text/icon inside primary CTA |
| `--accent` | `#2B4BF2` | `#6B84FF` | Restrained cobalt accent: active toggles, selection rings, focus outlines, inline links |
| `--accent-soft` | `rgba(43, 75, 242, 0.09)` | `rgba(107, 132, 255, 0.16)` | Selected-tile tint, active drop target, tag highlight |
| `--accent-border` | `rgba(43, 75, 242, 0.32)` | `rgba(107, 132, 255, 0.38)` | Active selection border, focused composer ring |
| `--status-ok` | `#16A34A` | `#34D399` | Connected / ready dot (solid, static—never pulsing) |
| `--status-warn` | `#D97706` | `#F59E0B` | Offline queue / linked source offline |
| `--status-danger` | `#DC2626` | `#F43F5E` | Destructive hover / revoke / error |
| `--wave-idle` | `#D4D4DC` | `rgba(255, 255, 255, 0.22)` | AudioPlayer canvas unplayed bars |
| `--wave-hover` | `#9CA8F8` | `rgba(107, 132, 255, 0.48)` | AudioPlayer canvas scrub preview bars |
| `--wave-played` | `#1F1F23` | `#ECEEF2` | AudioPlayer canvas played bars (or `--accent` when playing) |

### 1.2 Theme Persistence & Switching
* Default to `'light'` on fresh installs (`data-theme="light"` or default `:root`).
* Support `'light' | 'dark' | 'system'` in Settings, persisted via `PUT /api/v1/prefs` (`theme`) and mirrored to `localStorage` so there is zero flash-of-wrong-theme before bootstrap resolves.
* Update `<meta name="theme-color">` dynamically (`#F4F4F6` in light, `#0F1013` in dark).
* Canvas components (`AudioPlayer.svelte`) MUST read `--wave-idle`, `--wave-hover`, `--wave-played` from `getComputedStyle(document.documentElement)` and redraw when theme changes.

---

## 2. Typography, Spacing, Radii & Elevation

### 2.1 Font Stacks
```css
--font-sans: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif;
--font-mono: ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace;
```
* Apply `font-variant-numeric: tabular-nums` to all counts, timestamps, durations, file sizes, percentages, and keycaps so numbers never jitter.
* Never force-load external web fonts just to mimic Inter; native system rendering looks crisper on macOS Retina and Windows ClearType.

### 2.2 Type Ladder

| Role | Size | Weight | Line Height | Tracking | Font |
| :--- | :--- | :--- | :--- | :--- | :--- |
| Channel / Modal Title | `14.5px`–`15px` | `600` | `1.3` | `-0.015em` | Sans |
| Empty / Onboarding Heading | `17px`–`18px` | `600` | `1.25` | `-0.02em` | Sans |
| Body Prose (Feed items, composer) | `13.5px` | `400` | `1.55` | `0` | Sans |
| Navigation Row / Button | `13px` | `400` (active `500`) | `1.35` | `-0.005em` | Sans |
| Compact Control / Chip | `12px` | `500` | `1.3` | `0` | Sans |
| Section Label (Sidebar groups) | `11px` | `500` | `1.2` | `0.01em` (Sentence case preferred over shouting ALL CAPS) | Sans |
| Metadata / Timestamp / Count / Status | `11px`–`11.5px` | `400` | `1.25` | `0` | Mono (`tabular-nums`) |
| Keycap (`⌘K`) | `10.5px` | `500` | `1` | `0` | Mono |

### 2.3 Spatial Rhythm & Window Proportions
* **Base grid:** `4px` increments (`4, 8, 12, 16, 20, 24`).
* **Left sidebar:** `240px` desktop fixed (collapsible via `Mod+\`), calm `--bg-sidebar` surface.
* **macOS Tauri Overlay Titlebar:** When running inside Tauri on macOS, reserve a `36px` top drag strip (`data-tauri-drag-region`) above the sidebar header (or `76px` left padding if single-row header) so native traffic lights never collide with the brand mark or search trigger.
* **Main header:** `44px` height, `--bg-canvas`, `1px` `--border-hairline` bottom rule (no gratuitous `backdrop-blur`).
* **Right drawer (Pinned OR Reply Thread):** `360px`–`400px`, mutually exclusive (opening Pinned closes Reply Thread and vice versa), `1px` `--border-hairline` left rule, `--bg-canvas`.
* **Bottom status strip:** `26px`–`28px` full-width footer sitting in `--bg-frame`, separated by `1px` `--border-hairline` on top.

### 2.4 Radius & Shadow Tokens (Strict Hierarchy)

| Element Class | Radius | Elevation |
| :--- | :--- | :--- |
| Keycaps, inline tags, tiny count badges | `4px` (`rounded-sm`) | None |
| Buttons, nav rows, hover toolbar actions, segmented tabs | `6px` (`rounded-md`) | None |
| Inputs, media tiles, link embeds, audio cards, file tiles | `8px` (`rounded-lg`) | `1px` `--border-subtle` only (no shadow) |
| Composer shell, modals, Quick Find, floating selection bar | `12px` (`rounded-xl`) | Floating overlays only: `0 12px 32px rgba(15, 23, 42, 0.10), 0 1px 3px rgba(15, 23, 42, 0.06)` (light) |
| Status dots, circular send/play controls | `9999px` (`rounded-full`) | None |

---

## 3. Iconography System (`ui/src/components/Icon.svelte`)

Build a single lightweight, zero-dependency SVG icon component (`Icon.svelte`) modeled on thin-stroke monochrome desktop glyphs (similar to SF Symbols / Lucide light weight):

* **Geometry:** `viewBox="0 0 24 24"`, `fill="none"`, `stroke="currentColor"`, `stroke-width="1.5"`, `stroke-linecap="round"`, `stroke-linejoin="round"`.
* **Optical sizing:**
  * `13px`–`14px`: Status strip icons, metadata indicators, hover action buttons, close `×`, chevrons.
  * `15px`–`16px`: Sidebar lenses, channel `#` hash, header toolbar buttons, composer `+`.
  * `18px`–`20px`: Empty-state mark, full-window drop target arrow.
* **No emoji chrome, no raw Unicode symbols.** Replace every v0.1 symbol with named vector icons:

| v0.1 Anti-Slop Glyph | Replacement `<Icon name="..." />` |
| :--- | :--- |
| `◈` (Everything / empty state) | `layers` or `inbox` |
| `▦` (Media lens) | `image` or `grid` |
| `♫` (Audio lens & grid tile) | `waveform` / `music` |
| `↗` (Links lens) | `link` |
| `◫` (Files lens) | `file` |
| `★` (Pinned lens & card action) | `pin` (angled pushpin—distinct from favorite star; filled subtle tint when active) |
| `📁+` (New category) | `folder-plus` |
| `⚡` (Agent author prefix) | `bot` or `terminal` (12px monochrome glyph) |
| `📄` (Document/file card) | `file-text` / `file` |
| `↳` (Reply thread action) | `message-square` / `corner-down-right` |
| `⎘` / `✓` (Copy action) | `copy` / `check` |
| `✕` (Close / delete) | `x` / `trash` |
| `☰` (Mobile menu) | `menu` |
| `⬇` (Window drop overlay) | `upload` / `arrow-down-to-line` |
| `‹` / `›` (Lightbox arrows) | `chevron-left` / `chevron-right` |
| `⋮⋮` (Drag-out handle) | `grip-vertical` |

---

## 4. Layout & Component Specifications

### 4.1 Sidebar (`Sidebar.svelte`)
Inspired directly by Hermes desktop's left rail:
* **Top row:** Compact monochrome `wzyrm` wordmark (clean geometric mark, no glowing purple badge) + quiet search icon button (or sleek slim search input with `⌘K` keycap).
* **Global Lenses (Single-column vertical list, NOT a 2-col boxed grid):**
  * `Everything`, `Media`, `Audio`, `Links`, `Files`, `Pinned` — each a calm `30px` row with a `15px` thin-stroke icon left and label right; active row gets `--bg-selected` neutral fill and `--ink-primary` `500` weight.
* **Scratchpad (`#_`):** Separated by a subtle spacer, shows quiet mono TTL hint (`24h`) and item count.
* **Channels & Categories:** Quiet sentence-case group label (`Channels`) with subtle hover `+` and `folder-plus` SVG buttons. Active channel uses `--bg-selected` neutral fill. Sub-threads indent cleanly under a `1px` `--border-hairline` guide rail.
* **Bottom utility anchor (Hermes pattern):** `Settings` row (with subtle gear icon) pinned at the bottom of the sidebar, keeping the top chrome clean and uncluttered.

### 4.2 Feed Stream & Compact Media Grids (`ItemCard.svelte`, `MediaGrid.svelte`)
* **Calm feed entries (eliminate card-inside-card clutter):**
  * In the chronological stream, render each drop as a clean, breathable row/entry directly on `--bg-canvas` (subtle `rounded-lg` hover wash `--bg-hover/50`, hairline spacing rather than heavy dark boxes around every message). Pinned items get a quiet `2px` left accent bar or subtle hairline + small monochrome `pin` indicator—not a glowing purple border.
  * Keep metadata ultra-quiet on a single `11px` mono line: timestamp, optional compact device label (lowercase `mac-mini`, `s25`, never screaming `UPPERCASE` pills), and agent badge only when `author_kind !== 'user'`.
  * Floating top-right hover action pill (`--bg-elevated`, `1px` `--border-subtle`, subtle shadow): Pin, Tag, Reply, Copy, Move-handle (explicit drag handle for moving to a sidebar channel), Delete.
* **Discord-Inspired Multi-Image Grid Layout:**
  * Match the tight, scannable composition of the user's 4-image Discord reference:
    * **1 image:** Single natural-aspect container, `max-w-[440px]`, `max-h-[380px]`, `rounded-lg`, `1px` `--border-subtle`.
    * **2 images:** `grid-cols-2`, `gap-1`, `max-w-[500px]`, `aspect-[4/3]` or `h-52`.
    * **3 images:** `grid-cols-2`, `gap-1`, `max-w-[500px]` (first tile spans 2 rows or 2 cols so there is never a ragged empty cell).
    * **4 images:** **`grid-cols-2` (`2×2` balanced square/4:3 mosaic), `gap-1` (`4px`), `max-w-[480px]`** — reads as one cohesive visual block (fixes v0.1's awkward 3+1 orphan row).
    * **5+ images:** `grid-cols-3`, `gap-1`, `max-w-[540px]`, square tiles.
  * **No `scale-[1.03]` hover zoom.** Keep tiles rock-steady on hover; show only subtle metadata (`1200×800 · 1.4 MB`) in a quiet bottom-right scrim and the selection checkbox top-left.

### 4.3 Multi-Select & Native Drag-Out (Images, Audio, Video, Files)
This is a signature realization of `Memory → Find → Act`:

* **Zero Drag Conflict:** Remove `draggable` from the outer `<article>` wrapper! Internal "move item to channel" uses an explicit small drag handle in the hover action bar, leaving every image tile, video frame, audio card, and file chip free for **direct external drag-out**.
* **Selection Mechanics (works in `ItemCard`, `MediaGrid`, and `PinnedDrawer`):**
  * Every attachment tile renders a crisp `18px` circular/rounded-square checkbox in its top-left corner—hidden at rest, revealed smoothly on hover (`120ms opacity`) or persistently visible whenever `selectedIds.size > 0`.
  * Clicking the checkbox OR `Mod+Click` anywhere on the attachment toggles selection (without opening Lightbox).
  * `Shift+Click` selects a contiguous range within the current item/grid.
  * `Escape` clears all selections.
  * Selected state: `2px` solid `--accent` ring (`ring-2 ring-[var(--accent)]`) + checked accent checkbox.
* **Drag-Out Gestures & Pre-Warming:**
  * **Single-file instant drag:** Dragging any image, file chip, video footer grip, or `AudioPlayer` left-side 6-dot grip handle drags that single file straight into Figma, Ableton Live, REAPER, Renoise, or Finder/Explorer.
  * **Multi-file drag:** Dragging *any* selected attachment OR dragging the floating **Selection Pill** exports ALL selected attachments together in one OS drag session.
  * **Pre-warm cache:** Call `prepare_drag_files(...)` eagerly on selection change (and on `pointerdown` for single-file drags) so the files sit ready in `<app_cache>/drag-cache/<id>/<original_filename>` before the drag gesture leaves the window—making native drag feel instantaneous.
  * **Browser/PWA fallback:** When not inside Tauri, set HTML5 `DownloadURL` for single files and offer 1-click Download / Batch Download in the Selection Pill.
* **Floating Bottom-Center Selection Pill:**
  * Appears smoothly (`translateY(4px) → 0`, `140ms`) centered just above the Composer whenever `selected.length >= 1`.
  * Surface: `--action-primary-bg` (`#1F1F23` in light) with `--action-primary-ink` text (high contrast, unmistakably a live tool bar without neon noise), `rounded-full` or `rounded-xl`, soft overlay shadow.
  * Anatomy: `[grip-vertical icon] 3 selected · Drag to export` | `[Download]` | `[Clear ×]`.

### 4.4 AudioPlayer (`AudioPlayer.svelte`)
* Compact horizontal strip (`max-w-[520px]`, `--bg-subtle` fill, `1px` `--border-subtle`, `rounded-lg`):
  * Far left: Selection checkbox (on hover/selection mode) + subtle `grip-vertical` drag handle (`title="Drag audio file into DAW or Finder"`).
  * Play/Pause circular button (`32px`, `--action-primary-bg` / subtle fill) with crisp vector play/pause icon.
  * Title (`12.5px` medium) + mono metadata (`48kHz · 14.2 MB`) above interactive `<canvas>` waveform (`h-8`, theme-aware CSS token colors) + quiet mono elapsed/total timestamps (`tabular-nums`).
  * Far right: subtle monochrome download icon button.

### 4.5 Bottom Status Strip (`StatusStrip.svelte`, Hermes-Inspired)
A persistent, ultra-calm `26px`–`28px` footer spanning the full window width in `--bg-frame`, bounded by a `1px` `--border-hairline` top edge:

```text
[● Connected · mac-mini.ts.net]  [Local · CoW · 142 MB]   (2 queued)          [v0.1.0] [?]
```

* **Left cluster (clickable status atoms, `11.5px` mono/sans, muted ink, subtle `--bg-hover` pill hover):**
  1. **Connection + Tailscale atom:** Static `6px` status dot (`--status-ok` connected, `--status-warn` offline/local-only) + plain label:
     * Tailscale serve active: `Tailscale · <dns_name>` (clicking opens Setup/Connection modal)
     * Local only: `Local hub` (clicking opens Setup/Connection modal with gentle hint to connect phone/other devices)
     * Disconnected: `Offline`
  2. **Storage atom:** Quiet icon + `Local · CoW · 142 MB` or `Local · 142 MB` or `S3/R2 · 142 MB` (derived from `/api/v1/status`).
  3. **Offline Queue atom (only rendered when `offlineCount > 0`):** Subtle amber dot + `2 queued`.
* **Right cluster:**
  1. **Version pill:** Subtle `# v0.1.0` chip (matching Hermes's bottom-right `# v1.0.2` aesthetic).
  2. **Hotkeys trigger:** Quiet `?` icon button opening the Hotkeys reference / customization tab.
* **Rules:** No scrolling marquees, no pulsing dots, no marketing banners, no multi-line wrapping.

### 4.6 Channel Pinned Drawer (`PinnedDrawer.svelte`)
* **Header trigger:** Clean pin icon button in the channel header showing a subtle tabular count badge when `channel.pinned_count > 0` (e.g., `[pin icon] 4`). Toggled via click or `Mod+Shift+P`.
* **Drawer anatomy (`360px` right panel, `--bg-canvas`, `1px` left `--border-hairline`):**
  * Compact `44px` header: `Pinned` + count + close `×` button.
  * Lists pinned items for the active channel ordered by `pinned_at DESC, id DESC`.
  * Each compact pinned card shows: pinned date (`pinned 2d ago`), snippet/body, inline thumbnail/audio/file preview with **checkbox + direct drag-out support**, and quiet hover actions (`Jump to item`, `Unpin`, `Download`).
  * Empty state: minimal centered monochrome pin icon + `"Pin important notes, links, or assets here so they're one click away."`

### 4.7 Composer with Rich Media Previews (`Composer.svelte`)
* **Hermes-inspired shell:** Clean `#FFFFFF` (`--bg-canvas`) rounded container (`rounded-xl`, `1px` `--border-subtle`, crisp focus border `--accent-border`), sitting cleanly at the bottom of the main canvas with `12px`–`16px` breathing margin.
* **Staged Media Preview Strip (above textarea when `stagedFiles.length > 0`):**
  * Horizontal scrollable/wrapping tray of visual preview tiles (`gap-2`):
    * **Images (`image/*`):** `64×64px` crisp `object-cover` thumbnail via `URL.createObjectURL(file)`, `rounded-lg`, `1px` `--border-subtle`, subtle hover filename caption, top-right `18px` circular remove `×` button.
    * **Videos (`video/*`):** `88×64px` first-frame thumbnail (extracted once onto an offscreen canvas via `<video>` `loadeddata` event, or clean fallback video-icon tile if codec unsupported) with centered subtle play glyph + mono size badge + remove `×`.
    * **Audio (`audio/*`) & Generic Files:** `h-16 max-w-[200px]` compact tile in `--bg-subtle` with thin-stroke `music`/`file` SVG icon, truncated filename, mono byte size, and remove `×`.
  * **Memory safety:** Revoke every `ObjectURL` immediately when a file is removed, when submitted, or on component destroy.
* **Controls:** Left `+` icon button (`16px` stroke), auto-growing borderless textarea (`13.5px`), right-aligned solid dark neutral circular/compact Send button (`--action-primary-bg`, arrow-up icon or crisp `Send` label).

### 4.8 Ultra-Fast Quick Find (`QuickFind.svelte`)
Replaces `CommandPalette.svelte` around the `Memory → Find → Act` loop:
* **Two entry points:**
  * `Mod+K` — Global Quick Find across everything.
  * `Mod+F` — Scoped immediately to the active channel (displays a removable `in:#channel` chip inside the input bar; Backspace on empty query clears scope to global).
* **Instant feel:** Filter cached channels + recent items synchronously on keystroke `0ms`, merge FTS5 server results on `90ms` debounce.
* **Rich scannable rows (`48px`–`56px`):**
  * Left: `36×36px` rounded thumbnail for images/videos (or crisp `36×36` `--bg-subtle` tile with `16px` vector icon for audio/link/file/note).
  * Center: Single-line primary text with subtle `<mark>` term highlighting (`--accent-soft` fill, bold primary ink—never garish yellow neon), secondary mono line with `#channel`, relative time, link domain or attachment filename/size.
  * Right (visible on active/hovered row): Compact action affordances + direct drag handle for media attachments so users can drag an asset straight out of Quick Find.
* **Direct 1-keystroke actions on the highlighted result:**
  * `Enter` — Jump to item in channel (and highlight/scroll to it)
  * `Mod+C` — Copy text, URL, or image/filename immediately (with brief subtle toast)
  * `Mod+D` — Download / export primary attachment immediately
  * `↑ / ↓` — Navigate smoothly with `scrollIntoView({ block: 'nearest' })`
* **Footer bar:** Quiet single-line keycap legend (`↵ Jump · ⌘C Copy · ⌘D Save · Esc Close`).

### 4.9 Hotkeys, Settings & Radical-Ease Onboarding
* **Settings Modal (`SettingsModal.svelte`):** Clean horizontal tabs (`General`, `Connection`, `Hotkeys`, `Tokens & Agents`)—keep the default tab warm and simple:
  * **General:** Theme (`Light` / `Dark` / `System`), Device Name (`mac-mini`, `mbp`, `s25`).
  * **Connection:** Current Hub URL, Tailscale reachability badge, 1-click Copy Phone/Remote URL, "Open Setup Guide" button.
  * **Hotkeys:** Clean two-column list of actions + clickable keycap recorder (`Mod+K`, `Mod+F`, `Mod+Shift+G`, `Mod+Shift+P`, `Mod+\`, `/`, `Mod+,`, `Escape`), live conflict detection, and `Reset defaults`, persisted via `/api/v1/prefs`.
  * **Tokens & Agents:** Scoped API tokens + hub diagnostics (neatly tucked away so non-experts never trip over them).
* **Onboarding / Connect Modal (`OnboardingModal.svelte`):**
  * Shown on first launch (or when hub is unreachable / opened from Status Strip).
  * Plain-English two-option picker:
    1. **Use This Computer** — starts or connects to the local `wzyrmd` hub automatically with one click (`127.0.0.1:7433`).
    2. **Connect to Another Computer** — paste your Tailscale address (`https://mac-mini.your-tailnet.ts.net`) and optional access token, test connection live, done.
  * When connected locally and Tailscale is detected, display a calm, copyable "Open on your phone or laptop" URL card—zero networking jargon.

---

## 5. v0.1 Codebase Anti-Slop Audit Checklist

Every item below was observed directly in v0.1 `ui/src/` and must be resolved in the redesign:

1. **Hardcoded dark-indigo palette & 12+ ad-hoc surface hexes** across `ui/src/app.css`, `ui/index.html`, `App.svelte`, `Sidebar.svelte`, `ItemCard.svelte`, `Composer.svelte`, `MediaGrid.svelte`, `CommandPalette.svelte`, `SettingsModal.svelte`, `ThreadDrawer.svelte` → Replace with light-default semantic CSS variables (`--bg-*`, `--border-*`, `--ink-*`, `--accent`).
2. **Emoji & raw Unicode chrome** (`Sidebar.svelte:49-54,251,269`, `ItemCard.svelte:83,106,126-158,318`, `MediaGrid.svelte:72,80,109`, `App.svelte:616,738,811`, `Lightbox.svelte:70,83,111`, `SettingsModal.svelte:65`, `ThreadDrawer.svelte:50`) → Replace 100% with shared `1.5px`-stroke `<Icon />`.
3. **Pulsing ambient dots & jittery hover zoom** (`Sidebar.svelte:137` `animate-pulse`, `App.svelte:726` `animate-pulse`, `ItemCard.svelte:250` & `MediaGrid.svelte:61,68` `group-hover:scale-[1.03]`) → Remove all pulsing dots and image zoom jitter.
4. **Low-contrast muted grays** (`#5d6475`, `#5f6678`, `#62697d` on dark surfaces failing AA) → Enforce `--ink-muted` ($\ge 4.5:1$).
5. **Card-inside-card feed clutter & uppercase device pill noise** (`ItemCard.svelte:70-76,99-103`) → Calm stream entries on `--bg-canvas`, quiet lowercase mono metadata.
6. **4-image grid orphan bug** (`ItemCard.svelte:239` `sm:grid-cols-3` makes 4 images render 3+1) → Dedicated `2×2` grid for 4 images (`max-w-[480px]`, `gap-1`).
7. **Whole-card drag hijacking attachment drag-out** (`ItemCard.svelte:68-69`) → Move channel-refile drag to an explicit hover handle; make images, audio, video, and files directly selectable & natively draggable.
8. **Hardcoded dark Canvas colors in waveform** (`AudioPlayer.svelte:57-61`) → Read `--wave-*` CSS tokens dynamically.
9. **Plain text filename chips in Composer** (`Composer.svelte:96-113`) → Visual image/video thumbnail previews + ObjectURL cleanup.
10. **No Pinned Drawer, no Bottom Status Strip, no Quick Find direct actions, no macOS Tauri titlebar inset, and developer-first Settings** → Implement `PinnedDrawer.svelte`, `StatusStrip.svelte`, `QuickFind.svelte`, `OnboardingModal.svelte`, tabbed `SettingsModal.svelte`, and Tauri overlay safe area.
