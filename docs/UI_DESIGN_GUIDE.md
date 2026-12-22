# `wzyrm` UI Design Guide

This document defines the concrete visual tokens, typography, iconography, layout anatomy, and interaction rules for `wzyrm` (`ui/` and `desktop/`).

**Aesthetic north star:** Calm, sunlit desktop software modeled on the restraint of **Hermes desktop**, **Things 3**, and **Linear**—paired with **Discord's** compact multi-image message density and **Raycast's** instant `memory → find → act` keyboard ergonomics.

---

## 1. Design Tokens (5 Curated Themes + `system` Follow)

All colors MUST live as CSS custom properties in `ui/src/app.css`. Components—including `AudioPlayer.svelte` waveform canvas, `ReaderModal`, `QuickCaptureView`, and `FloatBoardView`—reference semantic tokens exclusively, never hardcoded hex values.

### 1.1 Curated Non-Slop Theme Roster

All five palettes use WCAG AA contrast targets of 4.5:1 for normal text and 3:1 for large text and controls. Check text over its actual fill, including translucent layers.

| Theme ID | Display Name | Inspiration | `color-scheme` | `theme-color` | Character |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `light` *(default)* | **Light** | Hermes / Things 3 | `light` | `#F4F4F6` | Crisp neutral daylight, hairline calm, cobalt accent |
| `paper` | **Paper** | Flexoki Light / iA Writer | `light` | `#ECE9DC` | Warm archival cream stock, soft ink, ideal for `ReaderModal` |
| `mono` | **Mono** | Studio E-Ink / Teenage Engineering | `light` | `#ECECEC` | Pure achromatic daylight—zero color cast next to photos & design inspo |
| `dark` | **Dark** | Linear / macOS Graphite | `dark` | `#0F1013` | True neutral dark slate, restrained indigo-blue accent |
| `charcoal` | **Charcoal** | Flexoki Dark / Analog Studio | `dark` | `#100F0F` | Warm matte darkroom ink, quiet studio copper accent |
| `system` | **System** | OS `prefers-color-scheme` | auto | auto | Resolves dynamically to `light` or `dark` |

### 1.2 Complete Semantic Token Matrix (`ui/src/app.css`)

| Token | `light` (`:root`) | `paper` | `mono` | `dark` | `charcoal` |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `--bg-frame` | `#f4f4f6` | `#ece9dc` | `#ececec` | `#0f1013` | `#100f0f` |
| `--bg-sidebar` | `#f6f6f8` | `#f2f0e5` | `#f3f3f3` | `#121317` | `#141312` |
| `--bg-canvas` | `#ffffff` | `#fffcf0` | `#ffffff` | `#16181d` | `#191816` |
| `--bg-subtle` | `#f2f2f5` | `#edeade` | `#f0f0f0` | `#1c1f26` | `#21201d` |
| `--bg-hover` | `#ececf0` | `#e7e4d7` | `#e6e6e6` | `#22252e` | `#272622` |
| `--bg-selected` | `#e6e6ec` | `#e3e0d3` | `#dfdfdf` | `#282c37` | `#2c2b27` |
| `--bg-elevated` | `#ffffff` | `#fffdf4` | `#ffffff` | `#1d2028` | `#201f1c` |
| `--bg-overlay` | `rgba(15, 23, 42, 0.34)` | `rgba(16, 15, 15, 0.34)` | `rgba(17, 17, 17, 0.36)` | `rgba(0, 0, 0, 0.65)` | `rgba(0, 0, 0, 0.68)` |
| `--border-hairline` | `#eaeaef` | `#e5e2d5` | `#e5e5e5` | `rgba(255, 255, 255, 0.065)` | `rgba(236, 234, 226, 0.075)` |
| `--border-subtle` | `#dfdfe6` | `#dad6c7` | `#d8d8d8` | `rgba(255, 255, 255, 0.1)` | `rgba(236, 234, 226, 0.11)` |
| `--border-strong` | `#ccccd6` | `#c5c1b0` | `#bdbdbd` | `rgba(255, 255, 255, 0.18)` | `rgba(236, 234, 226, 0.2)` |
| `--ink-primary` | `#18181b` | `#100f0f` | `#111111` | `#eceef2` | `#eceae2` |
| `--ink-secondary` | `#52525b` | `#4e4d49` | `#4a4a4a` | `#a5abb9` | `#b4b1a7` |
| `--ink-muted` | `#666670` | `#64635e` | `#636363` | `#8c93a4` | `#969389` |
| `--ink-faint` | `#a1a1aa` | `#9b988e` | `#9a9a9a` | `#565c6b` | `#5e5c56` |
| `--action-primary-bg` | `#1f1f23` | `#1c1b1a` | `#111111` | `#eceef2` | `#eceae2` |
| `--action-primary-hover` | `#2e2e34` | `#302f2c` | `#2b2b2b` | `#d8dce4` | `#dad7cc` |
| `--action-primary-ink` | `#ffffff` | `#fffcf0` | `#ffffff` | `#121317` | `#141312` |
| `--accent` | `#2b4bf2` | `#205ea6` | `#171717` | `#8ea3ff` | `#da8a42` |
| `--accent-hover` | `#203cd4` | `#194c87` | `#333333` | `#a7b8ff` | `#e49b57` |
| `--accent-fg` | `#ffffff` | `#fffcf0` | `#ffffff` | `#0f1013` | `#141312` |
| `--accent-soft` | `rgba(43, 75, 242, 0.09)` | `rgba(32, 94, 166, 0.1)` | `rgba(23, 23, 23, 0.08)` | `rgba(142, 163, 255, 0.16)` | `rgba(218, 138, 66, 0.16)` |
| `--accent-soft-hover` | `rgba(43, 75, 242, 0.15)` | `rgba(32, 94, 166, 0.16)` | `rgba(23, 23, 23, 0.13)` | `rgba(142, 163, 255, 0.24)` | `rgba(218, 138, 66, 0.24)` |
| `--accent-border` | `rgba(43, 75, 242, 0.32)` | `rgba(32, 94, 166, 0.34)` | `rgba(23, 23, 23, 0.34)` | `rgba(142, 163, 255, 0.42)` | `rgba(218, 138, 66, 0.42)` |
| `--status-ok` | `#15803d` | `#4d6608` | `#1d6f42` | `#34d399` | `#879a39` |
| `--status-ok-soft` | `rgba(21, 128, 61, 0.1)` | `rgba(77, 102, 8, 0.11)` | `rgba(29, 111, 66, 0.1)` | `rgba(52, 211, 153, 0.14)` | `rgba(135, 154, 57, 0.15)` |
| `--status-warn` | `#b45309` | `#a6530a` | `#9a5b06` | `#f59e0b` | `#d0a215` |
| `--status-warn-soft` | `rgba(180, 83, 9, 0.11)` | `rgba(166, 83, 10, 0.11)` | `rgba(154, 91, 6, 0.1)` | `rgba(245, 158, 11, 0.14)` | `rgba(208, 162, 21, 0.15)` |
| `--status-danger` | `#c32121` | `#af3029` | `#b91c1c` | `#f87171` | `#f07a6d` |
| `--status-danger-soft` | `rgba(220, 38, 38, 0.1)` | `rgba(175, 48, 41, 0.1)` | `rgba(185, 28, 28, 0.09)` | `rgba(248, 113, 113, 0.14)` | `rgba(226, 99, 86, 0.15)` |
| `--wave-idle` | `#d4d4dc` | `#d6d2c3` | `#d4d4d4` | `rgba(255, 255, 255, 0.22)` | `rgba(236, 234, 226, 0.22)` |
| `--wave-hover` | `#9ca8f8` | `#7aa4d6` | `#8f8f8f` | `rgba(142, 163, 255, 0.55)` | `rgba(218, 138, 66, 0.52)` |
| `--wave-played` | `#1f1f23` | `#1c1b1a` | `#111111` | `#eceef2` | `#eceae2` |
| `--shadow-popover` | `0 12px 32px rgba(15, 23, 42, 0.1), 0 1px 3px rgba(15, 23, 42, 0.06)` | `0 12px 32px rgba(28, 27, 26, 0.11), 0 1px 3px rgba(28, 27, 26, 0.06)` | `0 12px 32px rgba(0, 0, 0, 0.1), 0 1px 3px rgba(0, 0, 0, 0.06)` | `0 16px 40px rgba(0, 0, 0, 0.5), 0 1px 4px rgba(0, 0, 0, 0.35)` | `0 16px 40px rgba(0, 0, 0, 0.55), 0 1px 4px rgba(0, 0, 0, 0.38)` |
| `--shadow-toolbar` | `0 4px 12px rgba(15, 23, 42, 0.08), 0 1px 2px rgba(15, 23, 42, 0.05)` | `0 4px 12px rgba(28, 27, 26, 0.08), 0 1px 2px rgba(28, 27, 26, 0.05)` | `0 4px 12px rgba(0, 0, 0, 0.08), 0 1px 2px rgba(0, 0, 0, 0.05)` | `0 6px 18px rgba(0, 0, 0, 0.45), 0 1px 2px rgba(0, 0, 0, 0.3)` | `0 6px 18px rgba(0, 0, 0, 0.5), 0 1px 2px rgba(0, 0, 0, 0.34)` |
| `--scrollbar-thumb` | `rgba(24, 24, 27, 0.14)` | `rgba(28, 27, 26, 0.16)` | `rgba(17, 17, 17, 0.15)` | `rgba(255, 255, 255, 0.12)` | `rgba(236, 234, 226, 0.14)` |
| `--scrollbar-thumb-hover` | `rgba(24, 24, 27, 0.26)` | `rgba(28, 27, 26, 0.28)` | `rgba(17, 17, 17, 0.28)` | `rgba(255, 255, 255, 0.24)` | `rgba(236, 234, 226, 0.26)` |

### 1.3 Theme Persistence, FOUC-Free Boot & Appearance Picker
* Default to `'light'` on fresh installs (`:root` / `[data-theme="light"]`).
* `ThemeMode = 'light' | 'paper' | 'mono' | 'dark' | 'charcoal' | 'system'`, persisted via `PUT /api/v1/prefs` (`theme`) and mirrored to `localStorage['wzyrm_theme']`.
* In `ui/index.html` boot script and `ui/src/lib/theme.ts`:
  * Resolve `'system'` → `'dark'` if `prefers-color-scheme: dark`, else `'light'`; any of the 5 named themes resolves directly to itself.
  * Set `document.documentElement.dataset.theme = resolved`.
  * Set `isDark = resolved === 'dark' || resolved === 'charcoal'`, toggling `.dark` class and `style.colorScheme = isDark ? 'dark' : 'light'`.
  * Set `<meta name="theme-color">` to the built-in frame above. A custom theme can override this with an opaque `--bg-frame` resolved to sRGB. Empty, invalid and translucent values fall back to the base frame. Detached windows refresh the saved palette and cached CSS on focus and theme changes.
* In `SettingsModal.svelte` Appearance section: render compact minimal swatch cards showing each theme's 3-tone mini preview (`--bg-sidebar` | `--bg-canvas` + `--accent` dot) + concise name, plus a clean `Follow System` toggle/option.
* Canvas components (`AudioPlayer.svelte`) MUST read `--wave-idle`, `--wave-hover`, `--wave-played`, and `--accent-soft` (for slice selection overlays) from `getComputedStyle(document.documentElement)` and redraw whenever `data-theme` changes.

### 1.4 Extensible / Shareable Custom Themes ("Ricing" Contract)

Users can author, share, and hot-reload custom `.css` themes stored at `$WZYRM_DATA_DIR/themes/<slug>.css` (synced automatically across all devices on the tailnet, **zero JS execution**, max 512 KB per file, slug regex `^[a-z0-9][a-z0-9-]{0,47}$`).

#### Standard Metadata Header (`/* @wzyrm-theme ... */`)
The first CSS block comment containing `@wzyrm-theme` (within the first 4 KB) declares optional `key: value` lines (strip leading whitespace and optional `*`):

```css
/* @wzyrm-theme
 * name: Nordic Frost
 * author: @alex
 * appearance: light
 * description: Cool alpine paper with subtle frosted chrome
 * swatches: #f4f7fb, #ffffff, #2563eb
 */
```

| Key | Required | Semantics |
| :--- | :--- | :--- |
| `name` | Optional | Display name in Settings → Appearance (fallback: title-cased `<slug>`). |
| `author` | Optional | Creator handle or name. |
| `appearance` | Optional | `light` *(default)* or `dark` — selects the base built-in token layer (`data-theme`) and OS `color-scheme` inherited underneath custom overrides. |
| `description` | Optional | One-line summary shown in the theme picker. |
| `swatches` | Optional | Up to 4 comma-separated `#RGB` / `#RRGGBB` hex colors rendered on the picker swatch card. |

#### Stable Surface Hooks (`data-wzyrm-part`)
Major layout surfaces expose stable `data-wzyrm-part="..."` attributes so custom CSS themes never rely on fragile Tailwind utility selectors:

| Hook | Surface |
| :--- | :--- |
| `rail` | Left navigation sidebar (`Sidebar.svelte`) |
| `lenses` | Sidebar field tiles. Target a destination by `data-lens` and the active tile by `[aria-current="page"]`. |
| `header` | Top channel / lens header (`App.svelte`) |
| `active-filters` | Contextual row for active filters, Save view and Clear |
| `utility-rail` | Desktop workspace tools (`RightUtilityRail.svelte`) |
| `feed` | Scrollable Stream, Grid or List viewport (`App.svelte`) |
| `contact-sheet`, `contact-sheet-toolbar` | Grid canvas and its size, layout and spacing controls |
| `files-list` | Files extension filters and details table |
| `card` | Individual stream entry (`ItemCard.svelte`) |
| `composer` | Bottom composer & staged preview bar (`Composer.svelte`) |
| `status-strip` | Persistent bottom status footer (`StatusStrip.svelte`) |
| `pinned-drawer` | Channel Pinned right drawer (`PinnedDrawer.svelte`) |
| `thread-drawer` | Inline reply Thread right drawer (`ThreadDrawer.svelte`) |
| `inspector-drawer` | Item inspector (`InspectorDrawer.svelte`) |
| `incoming` | Live cross-device arrival above the status strip |
| `recent` | Newest saves from other devices, with one action row per file |
| `quick-find` | In-app and global Quick Find (`QuickFind.svelte`) |
| `shelf` | Dock, collapsed stack and grid/list browser above the composer or in the detached window |
| `shelf-window` | Always-on-top Shelf window and its drop target |
| `shelf-collection` | Ordered references in a saved Shelf post |
| `around-time` | Cross-channel timeline with the original save marked by `[data-anchor="true"]` |
| `asset-preview` | Live media, reader and file preview (`AssetPreview.svelte`) |
| `lightbox` | Image and video preview, header actions and media stage |
| `video-player` | Video canvas, playback controls and trim timeline within Lightbox |
| `quick-capture` | Floating `⌘⇧Space` capture shell (`QuickCaptureView.svelte`) |
| `float-board` | Always-on-top moodboard window (`FloatBoardView.svelte`) |
| `reader` | Clean Markdown article reader modal (`ReaderModal.svelte`) |
| `modal` | Standard modal dialogs (`SettingsModal.svelte`, `OnboardingModal.svelte`) |

#### Status and interaction colors
* Use `--status-ok`, `--status-warn` and `--status-danger` for indicators. Use their `-ink` companions for text on the corresponding `-soft` fill. These mix 70 percent status color with primary ink, or 68 percent for Charcoal success. Across the seven built-in grounds in each theme, all 105 combinations must reach 4.97:1.
* Use `--status-danger-fg` for text on solid danger buttons, `--accent-fg` on accent fills and `--accent-hover-ink` on stronger hover tints. Selected text in reading surfaces uses `--selection-bg` and `--selection-ink`.

#### Overridable Token & Animation Contract
* **Color & canvas tokens:** All semantic custom properties in §1.2 (`--bg-*`, `--border-*`, `--ink-*`, `--action-primary-*`, `--accent*`, `--status-*`, `--wave-*`, `--shadow-*`, `--scrollbar-*`).
* **Typography & radius tokens** (defined on `:root` in `ui/src/app.css` and consumed by layout/cards):
  * `--font-sans` (`-apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif`)
  * `--font-mono` (`ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace`)
  * `--radius-control` (`6px`), `--radius-card` (`8px`), `--radius-overlay` (`12px`)
  * Optional overrides include `--wzyrm-composer-radius`, `--wzyrm-thumbnail-edge`, `--wzyrm-keycap-bottom` and `--wzyrm-popover-top-edge`. The radius takes a length and the three edges take colors.
* **Runtime injection & live reload:** Selecting `custom:<slug>` sets `data-theme="<appearance>"` + `data-custom-theme="<slug>"`, injects/replaces `<style id="wzyrm-custom-theme">` from `/api/v1/themes/<slug>.css` (cached in `localStorage` for FOUC-free startup and refreshed on `themes.updated` WS events), and dispatches `window.dispatchEvent(new CustomEvent('wzyrm-theme-changed'))` so `AudioPlayer.svelte` redraws canvas waveforms immediately.
* **Custom `@keyframes`, glass & fonts:** Custom themes may define `@font-face`, `backdrop-filter`, and subtle `@keyframes` animations targeting `[data-wzyrm-part="..."]`—authors should guard non-essential motion with `@media (prefers-reduced-motion: reduce)`.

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
* **Left sidebar** starts at `240px` on desktop. Drag its `4px` edge between `196px` and `360px`. Drag past the stop to `136px` to snap to icons. From the rail, drag out to `112px` to restore the previous width. Allow `16px` of travel before reversing either snap. Double-click to expand or reset. Show a single accent hairline on keyboard focus. Escape cancels a drag.
* **macOS Tauri Overlay Titlebar** reserves the first `44pt` above the sidebar as a drag region. Leave `88pt` clear for the traffic lights when the main header or Lightbox reaches the left window edge. Beside the compact rail, subtract `--utility-width` from the zoom-adjusted inset. Keep the controls centered at `22pt` as the webview zoom changes. Tao 0.35.3 adds the configured `y` to the native button frame height. On macOS 27, `y = 24` gives a `22pt` center. Recheck the button frames when updating Tao.
* **Modal windows** keep the top `38px` of the backdrop draggable on desktop, excluding the left `78px` on macOS. Use `showDialog` for native dialogs or `overlayDrag` on fixed backdrops with `focusPanel` on the panel. Mark header space with `data-tauri-drag-region`. Keep focus rings on individual controls and the dialog border at rest when focus lands on the container.
* **Main and drawer headers** share a `44px` row at default zoom with a `1px` bottom rule in `--border-hairline`. Compact the toolbar according to the remaining column width.
* **Workspace header** keeps the sidebar toggle, title, nonzero count, Filter and view switch on one line. Files adds List to Stream and Grid. Show Quick Find when the sidebar is hidden. Let active type, date and tag chips wrap below it. Keep Save view and Clear in the same visible strip, including on phones.
* **Right utility rail** uses `42px` of `--bg-sidebar` with a left hairline. At `48rem` and above, show Pinned items, Filter by date, New thread and Dump browser tabs in channels, Quiet Mode, Inspector, and Plugin actions when available. Each `16px` icon shows an immediate label and any shortcut to its left on hover or keyboard focus. Narrow windows offer the same actions in More.
* **Right drawers** for Inspector, Pinned, Thread and Saved around this time sit immediately left of the rail. Show one at a time. Preserve the first visible item and its offset when a drawer opens or closes. Below `720px` of available workspace width, the drawer covers the feed.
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

The [full wyrm](assets/wzyrm.png) is a transparent render of the resting model from `site/pages/home/mark.js`. Use the [compact vector](assets/logo.svg) on its white tile in both themes. The UI and share page use `/icon.svg`, the site uses `/favicon.svg` and the browser extension uses `icons/icon.svg`. All three are copies of the same vector.

To regenerate the app icons from these two files, run the following from the repository root. Use macOS to include the ICNS bundle. The renderer uses Chrome by default, or the executable at `CHROMIUM_PATH`.

```sh
tools_dir=$(mktemp -d)
npm install --prefix "$tools_dir" --no-save playwright@1.63.0
NODE_PATH="$tools_dir/node_modules" node scripts/render-icons.mjs
```

* The Dock PNG and ICNS use an 824px tile on a 1024px canvas. The macOS menu bar uses a 44px black silhouette on transparency so AppKit can tint it.
* Windows and Linux use the white tile for the tray. Keep the 256px PNG and ICO frame first for Tauri's default window icon.
* Apple touch and maskable web icons use an opaque white background. Keep the maskable glyph inside the central circle with an 80% diameter.

Build a single lightweight, zero-dependency SVG icon component (`Icon.svelte`) modeled on thin-stroke monochrome desktop glyphs (similar to SF Symbols / Lucide light weight):

* **Geometry:** `viewBox="0 0 24 24"`, `fill="none"`, `stroke="currentColor"`, `stroke-width="1.5"`, `stroke-linecap="round"`, `stroke-linejoin="round"`.
* **Optical sizing:**
  * `13px`–`14px`: Status strip icons, metadata indicators, hover action buttons, close `×`, chevrons.
  * `15px`–`17px`: Full-width lens, channel `#` hash, header toolbar buttons, composer `+`.
  * `18px`–`20px`: Stacked lens icons, empty-state mark, full-window drop target arrow.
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
* Pair the wordmark with Configure lenses and keep one Quick Find button below it.
* **Field tiles** start with a full-width Everything button and a compact nonzero library count. The next two rows show Devices, Media, Audio, then Links, Files, Pinned. Keep **From devices** as the accessible name. A live save from another device marks Devices with a dot until the user visits the lens or opens the save. Arrivals never reorder the tiles.
* Use `5px` gaps, `8px` corners and a `1px` hairline. Stack a `19px` icon above an `11.5px` label in each `65px` tile. Single destinations span the row with a `17px` icon and a `13px` label at `35px` high (`44px` on touch or narrow screens). Leave room for the focus outline inside the scroll area.
* Keep at least one lens visible. Honor the saved order, keeping Everything full width wherever it appears and balancing the rows on either side. Remember lens order, visibility, expanded width, compact mode and favorites locally for each library. Hiding the sidebar with `Mod+\` or Quiet Mode preserves these settings. Below `48rem` always use the `240px` drawer.
* **Compact icon rail** mirrors the right rail with `--utility-width`, `32px` targets and `16px` symbols. Pin Expand and Quick Find above the scrolling destinations and Recently Deleted, Add a device and Settings below. Show names, counts and shortcuts in a popover to the right, outside the scroller. Keep category disclosures, thread folds, row tints and drop targets. Mark the active channel with an edge line and a thread’s parent with a dot.
* Show favorite channels and saved views once, above Channels. Omit the section when empty. Hide zero counts and collapse a category together with every channel and thread inside it.
* Align channel symbols and names across the rail. In the expanded sidebar, give channels with threads a disclosure. Keep folding available through the channel menu and Left and Right keys in either layout. Remember folds locally per library, reveal the path on thread navigation and highlight the parent if the user folds the current thread away. Rotate chevrons in `120ms` and reveal threads with `100ms` of opacity and translation. Skip both under reduced motion.
* Reorder channels by dragging to a 2px accent line or using Alt/Option with Up/Down. Group headers accept channel drops. Preserve file capture and post moves on rows, and keep Scratchpad fixed.
* A fresh workspace opens permanent `#general`. Fold unused extra starter channels under More channels. Show Scratchpad with its configured expiry (`14d` by default) and retain `#_` for search, capture and automation.
* Keep Add a device and Settings at the bottom.

### 4.2 Stream, contact sheet and Files list
* **Grid** sizes thumbnails against the available canvas, keeping the focused photo in place or preserving the top of the sheet. Square tiles and justified rows use `4px` or `12px` gaps. **Group by date** controls collapsible days and the date scrubber along the right edge. Drag from a gap, margin or date-header space to select files and posts. Option/Alt-drag can start on a tile. Shift adds, Cmd/Ctrl toggles from the starting selection, and Escape cancels. The marquee scrolls at the edges. Click empty space to clear.
* **Stack similar** starts off. When enabled, show the stack count in the toolbar and the number of images on each stack. Keep the leading image available for preview. Its count or Enter expands the group inline for individual picks, Select all and Compare.
* **Files** defaults to List. Include every file and offer All, Images, Video, Audio, Documents and Other. Keep Name, Kind and right-aligned Size visible as the canvas narrows. Reserve `2ch` for units after the last digit. Hide Channel first, then Saved. Show extension counts for the entire filename search when several extensions exist or a filter is selected. Expand one preview directly below its row. Hold Space over an image or video row for a temporary Lightbox preview.
* **Files and Audio** show the full matching file count. Keep a keyboard-accessible **Load more** action at the end of the loaded rows. Show loading or retry feedback until a successful query confirms an empty result.
* **Save view** and Quick Find's **Pin view** store the display mode, sort, filters, thumbnail layout and grouping. Opening a saved view preserves the device's library preferences.
* Unframed bitmaps get a pointer-transparent `1px` inner stroke using `--wzyrm-thumbnail-edge` or 10% primary ink on light surfaces and 14% on dark surfaces. Keep selection inside the photo to preserve the full gutter. Center favicon-only images on `--favicon-mat` at 16px or smaller.
* On return, paint the last channel from a local snapshot scoped to the hub URL and library. Keep up to 40 recent items and reconcile them in place as live data arrives.
* Keep the focused or first visible item in view across Stream and Grid. Follow new items only at the latest end of the feed. While reading history, offer a clickable count of arrivals.
* Reserve thumbnail dimensions before decoding. Keep the initial aspect ratio through metadata updates, using 4:3 for unknown images and 16:9 for unknown videos.
* Keep large originals out of scrolling views and filmstrips. Show a file icon if the thumbnail is missing. In Lightbox, Peek, Compare, Quick Find, Files and Float, keep the thumbnail visible while the display image decodes. Keep the best available image on failure and offer **Try again**. Cancel outstanding loads when switching files.
* Use original dimensions for zoom. Load the original at **1:1**, beyond display resolution, or for Crop and Eyedropper. Wait for original pixels before sampling, drawing a crop or saving it.
* Keep captures directly on `--bg-canvas`. A pinned entry has one quiet `2px` accent rule on its left.
* Share one metadata line across consecutive captures up to five minutes apart from the same device and author in the same channel and thread. Start a new line across local midnight, pins, reply roots, queued posts and tab dumps. Omit the local device name. Every timestamp exposes the full date and time on hover.
* Reveal Copy, Pin, More and the move handle on hover or focus. On touch screens keep More visible. A 450ms press on a card, file or channel opens its menu. Cancel after 8px of movement. Keep Delete at the bottom of the menu, separated from common actions. Show post tag removal controls in the footer only during editing.
* Render message Markdown with `RichText` in Stream, replies, pins and note previews. Keep the composer and editor plain. Use `compact` inside a clickable tile to bound the preview and avoid nested controls.
* Keep collapsed links compact. On expansion, keep the title, source, actions and thumbnail in the header. Give the article the full width below it and keep the opening in view. Use the same `RichText` blocks in Reader, with one title, space between paragraphs and clear section headings. Render locally cached inline figures directly in the article flow with click-to-zoom and a link fallback when unavailable, keeping saved articles offline.
* Give code blocks a quiet language label and Copy action. Keep long lines scrollable inside the block. Resolve `--syntax-*` colors against `--bg-subtle` in each theme and use weight and italics in Mono.
* Render tags with a small tag icon and an unhashed label, or a **Tag** prefix in search chips. Reserve `#` for channel labels in navigation. Keep inline `#tag` input.
* Label attachment actions for one file and parent actions for the entire post. Include file counts on Move and Delete. Distinguish copies from linked originals in editor menus and name the hub on cache controls.
* Tagging a selection affects only those files. Multi-file posts also have **Tag entire post** in the hover toolbar. Show file tags on their tiles, omit inherited duplicates and reveal removal on hover or focus. Keep untagged tiles clear. Inspector separates **This file** and **Post**. In filtered results, show matching files and offer **Show all** in Stream to reveal siblings.
* **Multi-image posts in Stream**
  * Match the tight, scannable composition of the user's 4-image Discord reference:
    * **1 image** uses a natural-aspect container up to 440px wide and 380px tall with the standard thumbnail edge.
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
  * `Escape` dismisses one layer at a time, starting with the innermost menu or editor. Clear selections after overlays and drawers close.
  * Selected state: `2px` solid `--accent` ring (`ring-2 ring-[var(--accent)]`) + checked accent checkbox.
* A post grip or blank header moves the whole post to another channel. Dropping it on a thread adds a new post with all its files. Dropping a file selection or Shelf entries on a thread, drawer or channel adds one post per entry and leaves originals in place. Support the same thread action on the selection bar. Undo only the returned post IDs.
* Draw the preview once per frame at the pointer. Use the accent ring on the actual destination and a plus on a thread. Reveal collapsed categories after 220ms without persisting that change. Show an empty Shelf target over the composer during a drag.
* Increase scroll speed as a drag approaches the top or bottom of the feed, sidebar or drawer. Stop on exit, drop or drag end.
* **Drag-Out Gestures & Pre-Warming:**
  * **Single-file instant drag:** Dragging any image, file chip, video footer grip, or `AudioPlayer` left-side 6-dot grip handle drags that single file straight into Figma, Ableton Live, REAPER, Renoise, or Finder/Explorer.
  * **Multi-file drag:** Dragging *any* selected attachment OR dragging the floating **Selection Pill** exports ALL selected attachments together in one OS drag session.
  * **Pre-warm cache** on selection and primary pointer press. Limit hover prewarming to 25 MiB per file. For images with a display preview, at least 2 MiB or at least 6 megapixels, wait for actual drag movement before staging the original. Keep original filenames in `<app_cache>/drag-cache/<scoped_id>/<original_filename>`. Only start the OS drag while the initiating gesture is still active. If the user releases early, let the download finish for the next drag.
  * In the desktop workspace keep pointer capture for internal drops. Anticipate exports near a window edge and start native drag within 3 CSS pixels of the edge or beyond it. If the pointer comes back inside during preparation, resume targeting. Lightbox, Inspector, Quick Find and detached Shelf keep direct native export.
  * On macOS, accept the activating press in the workspace, Shelf and Quick Find so a drag can start while another app has focus.
  * Drag the original from a referenced thumbnail, Inspector, the Lightbox filmstrip or a fitted image. Zoomed images pan. Crop, color sampling and comparison flick keep their own gestures. Escape cancels a pending drag before dismissing its window.
  * **Browser/PWA fallback:** When not inside Tauri, set HTML5 `DownloadURL` for single files and offer 1-click Download / Batch Download in the Selection Pill.
* **Shelf.** Keep the grip and count visible in the dock, collapsed stack and floating window. Keep the filmstrip steady under the pointer and show a larger thumbnail with details on deliberate hover. Browse opens a windowed grid or list. A selection takes precedence over filtered results. Keep **Send** visible and move secondary actions into **Shelf actions** when space is tight. A visible drop target accepts saved items even on an empty Shelf.
  * For Shelf drags, wait for movement before staging a group. Only prewarm one eligible local file of at most 1 MiB after 220 ms of hover on a loopback hub. Cancel the timer on exit, scroll or press. Skip remote storage, linked files, large images, generated clips, notes and offline files.
* **Floating Bottom-Center Selection Pill:**
  * Appears smoothly (`translateY(4px) → 0`, `140ms`) centered just above the Composer whenever `selected.length >= 1`.
  * Surface: `--action-primary-bg` (`#1F1F23` in light) with `--action-primary-ink` text (high contrast, unmistakably a live tool bar without neon noise), `rounded-full` or `rounded-xl`, soft overlay shadow.
  * Show the selected count and direct drag, copy, share, download and clear actions. Right-clicking a file targets that file. The recipient preview starts with just the chosen files. Keep **Delete entire post** separate from removing a file.
* **Selections within media.** Place **Trim** beside frame capture in the video header, matching **Crop** for images. Expand the scrubbable filmstrip to 44px while trimming. Keep the start and end grips outside the cut, reserve the top edge for moving the range, and loop the selection on playback. Escape leaves fullscreen, Trim or Crop before closing the lightbox. Keep **Save Loop** beside **Drag Slice** on the waveform. Remember reading positions for the last 128 articles per library. Explicit quote and search jumps take priority. Show quote actions only while text is selected in Reader. A single **From** button reopens the source and its selection, including the selected tabs of a reference collection.

### 4.4 AudioPlayer (`AudioPlayer.svelte`)
* Compact horizontal strip (`max-w-[520px]`, `--bg-subtle` fill, `1px` `--border-subtle`, `rounded-lg`):
  * Far left: Selection checkbox (on hover/selection mode) + subtle `grip-vertical` drag handle (`title="Drag audio file into DAW or Finder"`).
  * Play/Pause circular button (`32px`, `--action-primary-bg` / subtle fill) with crisp vector play/pause icon.
  * Title (`12.5px` medium) + mono metadata (`48kHz · 14.2 MB`) above interactive `<canvas>` waveform (`h-8`, theme-aware CSS token colors) + quiet mono elapsed/total timestamps (`tabular-nums`).
  * Use the same sliders icon to open Sample Editor here, in Inspector, on Audio rows and in the dock.
* **Audio lens** (`data-wzyrm-part="audio-browser"`) uses a compact row per file. Keep the play button, drag grip and seek target independent. Keep the preview and A/B controls above the scrolling rows. On narrow screens move channel and length below the filename and keep a full-width waveform.
* **Preview dock** (`audio-dock`) sits above the status strip outside Audio. Keep playback independent of lens navigation and stop it on a library switch.
* **Sample Editor** (`sample-editor`) keeps the trim flags above the waveform, fade handles below the flags and envelope points inside the plot. Draw muted source peaks behind the processed waveform. Resolve `--sample-low`, `--sample-high`, `--wave-played`, `--accent` and `--status-danger` from the current theme. Update the playhead and meters independently of the waveform canvas.
  * Pair trim and fade times with flags and ramps. Plot the audible envelope curves under their faders. Center pitch, gain and stretch dials at noon for zero or unity. Keep vertical drag, wheel, keyboard and direct numeric entry consistent across controls. Switching between Akai S950 and Grain keeps the ratio and output duration in place.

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
  3. The **Transfers** button appears only while saves are pending. Show counts such as `2 waiting · 1 needs attention`. Open the recovery panel from this button.
* **Right cluster:**
  1. Show the desktop version or, in a browser, the hub version. A dismissible **Update** button beside it opens **Settings → General → Updates**. When the connected hub is older than the desktop app, **Older hub** opens the same section with both versions and instructions for that hub. Background checks never open a dialog.
  2. **Hotkeys trigger:** Quiet `?` icon button opening the Hotkeys reference / customization tab.
* **Rules:** No scrolling marquees, no pulsing dots, no marketing banners, no multi-line wrapping.

### 4.6 Channel Pinned Drawer (`PinnedDrawer.svelte`)
* Use the pin icon in the right rail, **Pinned items** in More, or `Mod+Shift+P`. Show a small dot on the rail icon when the channel has pins.
* **Drawer anatomy (`360px` right panel, `--bg-canvas`, `1px` left `--border-hairline`):**
  * Compact `44px` header: `Pinned` + count + close `×` button.
  * Lists pinned items for the active channel ordered by `pinned_at DESC, id DESC`.
  * Each compact pinned card shows: pinned date (`pinned 2d ago`), snippet/body, inline thumbnail/audio/file preview with **checkbox + direct drag-out support**, and quiet hover actions (`Jump to item`, `Unpin`, `Download`).
  * When empty, show the pin icon and “No pinned items”.

### 4.7 Composer with Rich Media Previews (`Composer.svelte`)
* **Hermes-inspired shell:** Clean `#FFFFFF` (`--bg-canvas`) rounded container (`rounded-xl`, `1px` `--border-subtle`, crisp focus border `--accent-border`), sitting cleanly at the bottom of the main canvas with `12px`–`16px` breathing margin.
* **Staged Media Preview Strip (above textarea when `stagedFiles.length > 0`):**
  * Horizontal scrollable/wrapping tray of visual preview tiles (`gap-2`):
    * **Images (`image/*`):** `64×64px` crisp `object-cover` thumbnail via `URL.createObjectURL(file)`, `rounded-lg`, `1px` `--border-subtle`, subtle hover filename caption, top-right `18px` circular remove `×` button.
    * **Videos (`video/*`):** `88×64px` first-frame thumbnail (extracted once onto an offscreen canvas via `<video>` `loadeddata` event, or clean fallback video-icon tile if codec unsupported) with centered subtle play glyph + mono size badge + remove `×`.
    * **Audio (`audio/*`) & Generic Files:** `h-16 max-w-[200px]` compact tile in `--bg-subtle` with thin-stroke `music`/`file` SVG icon, truncated filename, mono byte size, and remove `×`.
  * **Memory safety:** Revoke every `ObjectURL` immediately when a file is removed, when submitted, or on component destroy.
  * Show an insertion line on drag and support `Alt+ArrowLeft` and `Alt+ArrowRight` on a focused tile. With multiple files, offer **One post** by default and **Split (N posts)** for individual saves in staged order. Keep the note on the first post and tags on every post.
* **Controls** keep the `+` and Shelf actions on the left of an auto-growing, borderless `Drop anything...` field. Keep a searchable destination pill visible beside **Save** while typing. Picking a channel targets one capture without navigating. Reply drawers use `Write a reply...` and **Reply** with no destination switcher.
* Show the channel's current display name in the composer, Quick Capture and drop targets. Track the destination by ID. Global views prefer a permanent `#general`, then the first permanent channel. Show **Choose channel** when there is no safe default or a staged capture's destination was removed. Keep the draft visible and explain how to save it.
* **Drafts** belong to a library and channel or thread ID. Debounce text to local storage, up to 32 drafts per library, 65,536 characters per draft and 262,144 total. Preserve newer drafts saved in another window. If a draft cannot be restored in full, offer **Copy text** and warn before leaving. Keep ordinary staged files in memory until Save. Commit files to Transfers before upload and keep restored files and interrupted recordings in **Editing in composer**. Leave the composer ready for the next drop while saving. Retain unsaved files and newer edits after a failure.
* **External files** can go straight to a sidebar channel or a row in the pointer palette. Only show the `Alt` / `Option` hint during a drag. Anchor the palette once so users can reach a row. Rank favorites, recent destinations and popular channels, reserving a row for Scratchpad. If the saved item is hidden, show **Saved to #channel** with **Show**. Open that item and preserve the previous view for Back. Skip the confirmation for a visible save.

### 4.8 Ultra-Fast Quick Find (`QuickFind.svelte`)
Replaces `CommandPalette.svelte` around the `Memory → Find → Act` loop:
* **Entry points:**
  * `Mod+Shift+K` — Desktop global shortcut, independent of Quick Capture. The tray opens the same window. Escape, copy and native drag dismiss it without showing the workspace.
  * `Mod+K` — Global Quick Find across everything.
  * `Mod+F` — Start with an editable channel chip. Backspace at the beginning of the input removes the last filter, then the channel scope.
* **Filters** start with Images, Audio, Videos, Links, Files and More. When, Where, Device, Color and Format open compact pickers. Show filters as editable, removable chips. Keep one continuous rule under the whole tray, including the swatches.
* **Clipboard search** runs on paste in either Quick Find window. Pasting a web address into an empty field finds the same page and shows the channel, date and notes. Keep **Search literally** visible for page matches and interpreted phrases. Leave ordinary text paste alone.
* **Image search** shows swatches from the results and shortcuts for Portrait, Landscape, Square and Screenshot. A pasted or dropped reference or **More like this** opens separate groups for exact duplicates and visually similar files. Keep the source removable and preserve outbound file drag.
* **Empty search** loads the latest 40 saves and up to four captures from other devices across channels. **Recently used** previews up to eight targets with action and time on hover. **Show all** and **More → Recently used** open the full history, with the exact file selected and ready to use again.
* **Preview** follows the highlighted row or grid tile. Match filenames, extensions, types and extracted text. The preview filmstrip can override the file for clipboard, download, and drag actions.
* **Instant results** come from cached channels and recent items while waiting for the ranked response after a `90ms` debounce.
* **Show more results** (`Mod+Enter`) sits below the matches with the current and total counts. Append 40 at a time and keep the highlighted result and scroll position. Show **Searching…** until the hub answers.
* **Result rows** reserve space for thumbnails, badges and up to two lines of excerpt. Keep the row under a stationary pointer stable when ranked results arrive.
  * Left: `36×36px` rounded thumbnail for images/videos (or crisp `36×36` `--bg-subtle` tile with `16px` vector icon for audio/link/file/note).
  * Center: Single-line primary text with subtle `<mark>` term highlighting (`--accent-soft` fill, inherited weight and tracking, thin underline and zero padding), secondary mono line with `#channel`, relative time, link domain or attachment filename/size.
  * The entire result row or grid tile supports dragging the shown attachment out. Keep actions accessible in the footer.
* **Direct 1-keystroke actions on the highlighted result:**
  * `Enter` — Follow the labeled match to a highlighted note, Reader passage, image Text panel or timed video. Fall back to the item when a source lacks timing or recognized text.
  * `Mod+C` — Copy actual image pixels, a native file reference, a link or text. Browser fallback copies an image or a hub URL without adding a token.
  * `Mod+J` — Show keyboard-navigable actions for the highlighted result
  * `Mod+D` — Download / export the highlighted attachment immediately
  * `↑ / ↓` — Navigate smoothly with `scrollIntoView({ block: 'nearest' })`
* **Footer bar:** Quiet single-line keycap legend (`↵ Jump · ⌘C Copy · ⌘D Save · Esc Close`).

### 4.9 Hotkeys, Settings & Radical-Ease Onboarding
* **Quiet Mode** (`Mod+Shift+.`) hides the surrounding controls while keeping the current content, draft and sidebar state. Reveal **Exit Quiet Mode** at the top-right corner or by keyboard focus. Keep it visible for touch. Escape closes the innermost preview or panel first, then restores the workspace and its previous scroll position.
* Show the configured shortcut in control tooltips. Use a `2px` offset accent outline for keyboard focus, inset where an edge would clip it. Keep window-edge panels free of outlines and focus the first available control when opening an overlay sidebar or drawer. Arrow keys step through channels, feed items and drawer rows without intercepting text editing.
* Hold Alt or Option to reveal alternate menu actions in place. Confirm successful copies with a checkmark beside the pointer or focused control for about 900ms.
* **Settings Modal (`SettingsModal.svelte`):** Clean horizontal tabs (`General`, `Connection`, `Hotkeys`, `Tokens & Agents`)—keep the default tab warm and simple:
  * **General** includes theme, device label, clipboard handoffs and per-device update checks. Keep release notes, restart confirmation and download progress inline.
  * **Connection:** Current Hub URL, Tailscale reachability badge, 1-click Copy Phone/Remote URL, "Open Setup Guide" button.
  * **Hotkeys:** Clean two-column list of actions + clickable keycap recorder (`Mod+K`, `Mod+F`, `Mod+Shift+G`, `Mod+Shift+P`, `Mod+\`, `/`, `Mod+,`, `Escape`), live conflict detection, and `Reset defaults`, persisted via `/api/v1/prefs`.
  * **Tokens & Agents:** Scoped API tokens + hub diagnostics (neatly tucked away so non-experts never trip over them).
* **Onboarding / Connect Modal (`OnboardingModal.svelte`):**
  * On first desktop launch, wzyrm starts the local hub automatically and lands directly in an empty `#general` workspace with a calm welcome prompt (*"Your library is ready on this Mac."*). The Connect modal opens when the hub is unreachable or when switching hubs / restoring from backup:
    1. **Use This Computer** — connects to the local `wzyrmd` hub (`127.0.0.1:7433`).
    2. **Connect Existing Hub** — paste a complete pairing link into **Hub Address** to start the six-digit confirmation, select a nearby library or enter an address and optional access token, or choose **Restore from backup**.
  * **Add a device** asks where the library will be used. Show a QR code and copyable link only after checking the chosen Wi-Fi or Tailscale connection. Keep **Approved** visible until the device claims its session. Show the first live save from that device with drag-out and **Show**.
* **Incoming saves** appear in one compact, draggable overlay above the status strip. Pause the 12-second timer during hover, keyboard focus or drag. Keep the active file stable during bursts. On compact screens **From devices** gives each file a thumb-sized Copy, Open and Share or Download action.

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
