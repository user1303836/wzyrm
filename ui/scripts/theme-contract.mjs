#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { parse as parseSvelte } from 'svelte/compiler';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
export const UI_DIR = path.resolve(__dirname, '..');
export const REPO_ROOT = path.resolve(UI_DIR, '..');
export const APP_CSS_PATH = path.join(UI_DIR, 'src/app.css');
export const UI_PKG_PATH = path.join(UI_DIR, 'package.json');
export const CONTRACT_JSON_PATH = path.join(UI_DIR, 'src/lib/theme-contract.json');
export const STARTERS_TS_PATH = path.join(UI_DIR, 'src/lib/themeStarters.ts');

export const BUILTIN_THEMES = ['light', 'paper', 'mono', 'dark', 'charcoal'];
export const ROW_TINT_HUES = ['amber', 'coral', 'sage', 'teal', 'sky', 'violet', 'rose'];

export function loadPostcss() {
  const req = createRequire(import.meta.url);
  try {
    return req('postcss');
  } catch {
    const vitePath = req.resolve('vite');
    return createRequire(vitePath)('postcss');
  }
}

const TOKEN_DESCRIPTORS = {
  // Typography
  '--font-sans': { group: 'typography', type: 'font-family', description: 'Primary UI and body sans-serif font stack.' },
  '--font-mono': { group: 'typography', type: 'font-family', description: 'Monospace stack for timestamps, counts, code, and keycaps.' },
  '--font-heading': { group: 'typography', type: 'font-family', description: 'Heading font stack for channel titles, modals, and Reader headings.' },
  '--font-reading': { group: 'typography', type: 'font-family', description: 'Reading prose font stack for Reader articles and expanded notes.' },
  '--font-size-ui': { group: 'typography', type: 'length', description: 'Base UI control font size.' },
  '--font-size-meta': { group: 'typography', type: 'length', description: 'Metadata and timestamp font size.' },
  '--font-size-title': { group: 'typography', type: 'length', description: 'Workspace and modal title font size.' },
  '--weight-ui': { group: 'typography', type: 'number', description: 'Default UI body font weight.' },
  '--weight-heading': { group: 'typography', type: 'number', description: 'Heading font weight.' },

  // Shape
  '--radius-micro': { group: 'shape', type: 'length', description: 'Micro corner radius for keycaps, badges, and inline tags.' },
  '--radius-control': { group: 'shape', type: 'length', description: 'Control corner radius for buttons, nav rows, and segmented controls.' },
  '--radius-card': { group: 'shape', type: 'length', description: 'Card and tile corner radius for inputs, media tiles, audio cards, and menus.' },
  '--radius-overlay': { group: 'shape', type: 'length', description: 'Overlay corner radius for composer shell, modals, Quick Find, and popovers.' },
  '--radius-pill': { group: 'shape', type: 'length', description: 'Pill radius for rounded chips and floating pills.' },
  '--rule-width': { group: 'shape', type: 'length', description: 'Hairline divider and panel border thickness.' },
  '--control-border-width': { group: 'shape', type: 'length', description: 'Interactive control border thickness.' },
  '--control-border-style': { group: 'shape', type: 'keyword', description: 'Interactive control border style.' },
  '--focus-ring-color': { group: 'shape', type: 'color', description: 'Keyboard focus ring color.', minimumContrast: 3 },
  '--focus-ring-width': { group: 'shape', type: 'length', description: 'Keyboard focus ring stroke width.' },

  // Layout (protected native window geometry)
  '--titlebar-height': { group: 'layout', type: 'length', protected: true, description: 'Top header row height; aligns with macOS Tauri overlay traffic lights.' },
  '--utility-width': { group: 'layout', type: 'length', protected: true, description: 'Right utility rail and compact icon rail width.' },

  // Surfaces
  '--bg-frame': { group: 'surface', type: 'color-opaque', description: 'Outer window frame and bottom status strip background; opaque value updates meta theme-color.' },
  '--bg-sidebar': { group: 'surface', type: 'color-opaque', description: 'Left navigation sidebar and right utility rail ground.' },
  '--bg-canvas': { group: 'surface', type: 'color-opaque', description: 'Primary feed, editor, and workspace content canvas.' },
  '--bg-subtle': { group: 'surface', type: 'color', description: 'Subtle recessed fill for code blocks, audio strips, filter chips, and keycaps.' },
  '--bg-hover': { group: 'surface', type: 'color', description: 'Resting-to-hover surface fill for buttons, list rows, and controls.' },
  '--bg-selected': { group: 'surface', type: 'color', description: 'Active/selected row and highlighted option surface fill.' },
  '--bg-elevated': { group: 'surface', type: 'color-opaque', description: 'Floating surface fill for modals, popovers, Quick Find, and context menus.' },
  '--bg-overlay': { group: 'surface', type: 'color', description: 'Modal and lightbox backdrop scrim.' },

  // Borders & Edges
  '--border-hairline': { group: 'border', type: 'color', description: 'Primary structural 1px divider between panes and rows.' },
  '--border-subtle': { group: 'border', type: 'color', description: 'Card, input, button, and menu outer edge.' },
  '--border-strong': { group: 'border', type: 'color', description: 'Emphasized edge for hovered controls, keycap bottom edge, and baselines.' },
  '--brand-edge': { group: 'border', type: 'color', description: 'Fine rim around the wzyrm brand mark tile.' },
  '--popover-top-edge': { group: 'border', type: 'color', description: 'Top highlight border on menus and Quick Find.' },
  '--thumbnail-edge': { group: 'border', type: 'color', description: 'Pointer-transparent 1px inner stroke framing unframed bitmaps.' },

  // Ink
  '--ink-primary': { group: 'ink', type: 'color', minimumContrast: 4.5, description: 'Primary high-contrast text and headings.' },
  '--ink-secondary': { group: 'ink', type: 'color', minimumContrast: 4.5, description: 'Secondary body copy, counts, and button labels.' },
  '--ink-muted': { group: 'ink', type: 'color', minimumContrast: 4.5, description: 'Muted timestamps, placeholders, metadata, and secondary labels.' },
  '--ink-faint': { group: 'ink', type: 'color', minimumContrast: 3, description: 'Quiet decorative icons and subtle hints.' },

  // Actions
  '--action-primary-bg': { group: 'action', type: 'color', description: 'Primary button and floating selection pill background.' },
  '--action-primary-hover': { group: 'action', type: 'color', description: 'Hovered primary button background.' },
  '--action-primary-ink': { group: 'action', type: 'color', minimumContrast: 4.5, description: 'Text and icons on primary action backgrounds.' },

  // Accent & Selection
  '--accent': { group: 'accent', type: 'color', minimumContrast: 3, description: 'Single chromatic accent for focus rings, active toggles, links, and selection borders.' },
  '--accent-hover': { group: 'accent', type: 'color', minimumContrast: 4.5, description: 'Hovered accent color and foreground on accent soft fills.' },
  '--accent-fg': { group: 'accent', type: 'color', minimumContrast: 4.5, description: 'Foreground text/icons on solid --accent fills.' },
  '--accent-soft': { group: 'accent', type: 'color', description: 'Translucent accent wash for active pills, highlights, and drop targets.' },
  '--accent-soft-hover': { group: 'accent', type: 'color', description: 'Stronger translucent accent wash on hover and search highlights.' },
  '--accent-border': { group: 'accent', type: 'color', description: 'Focused composer border and active accent borders.' },
  '--accent-hover-ink': { group: 'accent', type: 'color', minimumContrast: 4.5, description: 'Guarded foreground ink over --accent-soft-hover.' },
  '--selection-bg': { group: 'accent', type: 'color', description: 'Text selection highlight background inside reading/card/code surfaces.' },
  '--selection-ink': { group: 'accent', type: 'color', minimumContrast: 4.5, description: 'Selected text foreground inside reading/card/code surfaces.' },
  '--marquee-fill': { group: 'accent', type: 'color', description: 'Translucent fill for Grid drag-marquee selection rectangle.' },

  // Status
  '--status-ok': { group: 'status', type: 'color', minimumContrast: 3, description: 'Connected / success status dot and indicator.' },
  '--status-ok-ink': { group: 'status', type: 'color', minimumContrast: 4.5, description: 'Readable success text over --status-ok-soft.' },
  '--status-ok-soft': { group: 'status', type: 'color', description: 'Translucent success badge/banner wash.' },
  '--status-warn': { group: 'status', type: 'color', minimumContrast: 3, description: 'Warning / offline indicator.' },
  '--status-warn-ink': { group: 'status', type: 'color', minimumContrast: 4.5, description: 'Readable warning text over --status-warn-soft.' },
  '--status-warn-soft': { group: 'status', type: 'color', description: 'Translucent warning badge/banner wash.' },
  '--status-danger': { group: 'status', type: 'color', minimumContrast: 3, description: 'Destructive action fill and error indicator.' },
  '--status-danger-ink': { group: 'status', type: 'color', minimumContrast: 4.5, description: 'Readable danger text over --status-danger-soft.' },
  '--status-danger-soft': { group: 'status', type: 'color', description: 'Translucent danger badge/banner wash.' },
  '--status-danger-fg': { group: 'status', type: 'color', minimumContrast: 4.5, description: 'Foreground text on solid --status-danger buttons.' },

  // Syntax
  '--syntax-keyword': { group: 'syntax', type: 'color', minimumContrast: 4.5, description: 'Code syntax keyword highlight over --bg-subtle.' },
  '--syntax-name': { group: 'syntax', type: 'color', minimumContrast: 4.5, description: 'Code syntax identifier/type highlight over --bg-subtle.' },
  '--syntax-string': { group: 'syntax', type: 'color', minimumContrast: 4.5, description: 'Code syntax string literal highlight over --bg-subtle.' },
  '--syntax-number': { group: 'syntax', type: 'color', minimumContrast: 4.5, description: 'Code syntax number/constant highlight over --bg-subtle.' },
  '--syntax-comment': { group: 'syntax', type: 'color', minimumContrast: 4.5, description: 'Code syntax comment highlight over --bg-subtle.' },

  // Media & Crop
  '--bg-media': { group: 'media', type: 'color-opaque', description: 'Dark stage background for Lightbox and VideoPlayer.' },
  '--media-light': { group: 'media', type: 'color-opaque', description: 'Light inspection background swatch and brand tile ground.' },
  '--media-gray': { group: 'media', type: 'color-opaque', description: 'Neutral 50% gray inspection background swatch.' },
  '--media-checker': { group: 'media', type: 'image', description: 'Transparency checkerboard pattern in Lightbox.' },
  '--media-grid': { group: 'media', type: 'color', description: 'Subtle rule grid over transparent media stage.' },
  '--media-control-bg': { group: 'media', type: 'color', description: 'Floating control pill background over images/video.' },
  '--media-control-border': { group: 'media', type: 'color', description: 'Border on floating controls over media.' },
  '--media-control-ink': { group: 'media', type: 'color', minimumContrast: 4.5, description: 'Foreground icon/text color on --media-control-bg.' },
  '--media-badge-bg': { group: 'media', type: 'color', description: 'Overlay badge/scrim pill fill on media thumbnails and previews.' },
  '--media-badge-ink': { group: 'media', type: 'color', minimumContrast: 4.5, description: 'Foreground text/icon color on --media-badge-bg.' },
  '--media-badge-border': { group: 'media', type: 'color', description: 'Optional edge border on media overlay badges.' },
  '--media-scrim': { group: 'media', type: 'color', description: 'Subtle hover scrim over media thumbnails and video overlays.' },
  '--favicon-mat': { group: 'media', type: 'color', description: 'Backing mat behind transparent favicons.' },
  '--figure-mat': { group: 'media', type: 'color', description: 'Backing mat behind transparent SVG diagrams and Reader figures.' },
  '--crop-line': { group: 'media', type: 'color', description: 'Image crop selection guideline color.' },
  '--crop-outline': { group: 'media', type: 'color', description: 'Contrasting outer stroke for crop guidelines.' },
  '--crop-mask': { group: 'media', type: 'color', description: 'Dimmed mask outside the active crop region.' },

  // Protected Pairing QR
  '--qr-ground': { group: 'qr', type: 'color-opaque', protected: true, description: 'Light quiet-zone background behind pairing QR codes; keep high contrast against --qr-ink.' },
  '--qr-ink': { group: 'qr', type: 'color-opaque', protected: true, minimumContrast: 7, description: 'Dark module fill for pairing QR codes; keep >= 7:1 contrast against --qr-ground.' },

  // Audio & Sampling
  '--wave-rest': { group: 'audio', type: 'color', description: 'Resting audio waveform bar color across AudioPlayer, AudioWave, and SampleWaveform.' },
  '--wave-idle': { group: 'audio', type: 'color', description: 'Idle waveform color (VoiceMemoRecorder and legacy resting fallback).' },
  '--wave-hover': { group: 'audio', type: 'color', description: 'Hovered audio waveform bar color.' },
  '--wave-played': { group: 'audio', type: 'color', description: 'Played progress bar color in audio waveforms.' },
  '--wave-playing': { group: 'audio', type: 'color', description: 'Active playing waveform highlight color.' },
  '--wave-cursor': { group: 'audio', type: 'color', description: 'Playback / scrub playhead cursor color.' },
  '--wave-baseline': { group: 'audio', type: 'color', description: 'Center baseline rule in waveform renderers.' },
  '--wave-selection': { group: 'audio', type: 'color', description: 'Selected slice/loop highlight wash on waveforms.' },
  '--wave-clip': { group: 'audio', type: 'color', description: 'Peak clipping indicator color in Sample Editor.' },
  '--sample-track': { group: 'audio', type: 'color', description: 'Dial and fader track stroke in Sample Editor.' },
  '--sample-edge': { group: 'audio', type: 'color', description: 'Color swatch and eyedropper ring border.' },
  '--sample-low': { group: 'audio', type: 'color', description: 'Low-frequency band waveform tint in Sample Editor.' },
  '--sample-high': { group: 'audio', type: 'color', description: 'High-frequency band waveform tint in Sample Editor.' },

  // Elevation & Scrollbars
  '--shadow-popover': { group: 'elevation', type: 'shadow', description: 'Floating elevation shadow for modals, Quick Find, and menus (use 0 0 0 transparent for flat themes).' },
  '--shadow-toolbar': { group: 'elevation', type: 'shadow', description: 'Subtle elevation shadow for floating toolbars, tooltips, and selection pills.' },
  '--shadow-control': { group: 'elevation', type: 'shadow', description: 'Optional resting control shadow for tactile or retro themes.' },
  '--shadow-control-pressed': { group: 'elevation', type: 'shadow', description: 'Optional active/pressed control shadow for tactile or retro themes.' },
  '--shadow-input': { group: 'elevation', type: 'shadow', description: 'Optional recessed input shadow.' },
  '--shadow-overlay': { group: 'elevation', type: 'shadow', description: 'Optional outer overlay shadow.' },
  '--scrollbar-thumb': { group: 'scrollbar', type: 'color', description: 'Resting custom scrollbar thumb color.' },
  '--scrollbar-thumb-hover': { group: 'scrollbar', type: 'color', description: 'Hovered custom scrollbar thumb color.' },

  // Semantic Grid
  '--sg-canvas': { group: 'semantic-grid', type: 'color-opaque', description: 'Semantic Grid viewport canvas background.' },
  '--sg-ink': { group: 'semantic-grid', type: 'color', minimumContrast: 7, description: 'Primary cell text ink in Semantic Grid.' },
  '--sg-muted': { group: 'semantic-grid', type: 'color', minimumContrast: 4.5, description: 'Muted cell metadata and topic count ink in Semantic Grid.' },
  '--sg-selected-bg': { group: 'semantic-grid', type: 'color', description: 'Selected cell fill in Semantic Grid.' },
  '--sg-selected-ink': { group: 'semantic-grid', type: 'color', minimumContrast: 7, description: 'Selected cell primary text ink in Semantic Grid.' },
  '--sg-selected-muted': { group: 'semantic-grid', type: 'color', minimumContrast: 4.5, description: 'Selected cell muted ink in Semantic Grid.' },
  '--sg-wash-strength': { group: 'semantic-grid', type: 'number', description: 'Topic wash blend factor for resting Semantic Grid cells (0..1).' },
  '--sg-hover-strength': { group: 'semantic-grid', type: 'number', description: 'Topic wash blend factor for hovered Semantic Grid cells (0..1).' },
  '--sg-territory-strength': { group: 'semantic-grid', type: 'number', description: 'Territory fill opacity/blend strength in Semantic Grid (0..1).' },
  '--sg-contour-strength': { group: 'semantic-grid', type: 'number', description: 'Territory contour stroke opacity/blend strength in Semantic Grid (0..1).' },
  '--sg-affinity': { group: 'semantic-grid', type: 'color', description: 'Affinity arc primary stroke color in Semantic Grid (currentColor inherits per-topic hue).' },
  '--sg-cell-radius': { group: 'semantic-grid', type: 'length', description: 'Corner radius for Semantic Grid cells.' }
};

const OPTIONAL_OVERRIDE_DESCRIPTORS = {
  '--wzyrm-popover-top-edge': { group: 'border', type: 'color', description: 'Optional top highlight border override on floating menus and Quick Find.' },
  '--wzyrm-thumbnail-edge': { group: 'border', type: 'color', description: 'Optional inset edge color override around photo thumbnails.' },
  '--wzyrm-keycap-bottom': { group: 'border', type: 'color', description: 'Optional bottom bevel shadow color on <kbd> keycaps.' },
  '--wzyrm-composer-radius': { group: 'shape', type: 'length', description: 'Optional explicit corner radius override for the Composer shell.' },
  '--wzyrm-wave-rest': { group: 'audio', type: 'color', description: 'Legacy/optional resting waveform bar color override (use --wave-rest when available).' }
};

const INTERNAL_TOKEN_ALLOWLIST = {
  // Contextual app.css implementation aliases
  '--r-bg': { classification: 'contextual', description: 'Resolved row-wash background alias bound by [data-row-tint].' },
  '--r-bg-hover': { classification: 'contextual', description: 'Resolved row-wash hover background alias bound by [data-row-tint].' },
  '--r-bg-active': { classification: 'contextual', description: 'Resolved row-wash active background alias bound by [data-row-tint].' },
  '--r-ink': { classification: 'contextual', description: 'Resolved row-wash symbol ink alias bound by [data-row-tint].' },
  '--lens-active-border': { classification: 'contextual', description: 'Derived active border color inside [data-wzyrm-part="lenses"].' },
  '--rim': { classification: 'contextual', description: 'Device-pixel hairline width on .brand-mark::before.' },
  '--strip-direction': { classification: 'contextual', description: 'Linear-gradient mask direction for clipped filmstrip images.' },
  '--focus-offset': { classification: 'contextual', description: 'Contextual :focus-visible outline offset for flush/cropped controls.' },
  '--traffic-light-inset': { classification: 'contextual', description: 'macOS Tauri zoom-compensated traffic light clearance.' },
  '--rail-inset': { classification: 'contextual', description: 'Computed header clearance beside the compact icon rail on macOS.' },
  '--safe-top': { classification: 'contextual', description: 'Top safe area remaining inside the host window.' },
  '--safe-right': { classification: 'contextual', description: 'Right safe area remaining inside the host window.' },
  '--safe-bottom': { classification: 'contextual', description: 'Bottom safe area remaining inside the host window.' },
  '--safe-left': { classification: 'contextual', description: 'Left safe area remaining inside the host window.' },
  // Tailwind v4 radius bridge vars (when defined via @theme or :root bridge)
  '--radius-xs': { classification: 'tailwind-bridge', description: 'Tailwind rounded-xs utility bridge mapped to --radius-micro.' },
  '--radius-sm': { classification: 'tailwind-bridge', description: 'Tailwind rounded-sm utility bridge mapped to --radius-micro.' },
  '--radius-md': { classification: 'tailwind-bridge', description: 'Tailwind rounded-md utility bridge mapped to --radius-control.' },
  '--radius-lg': { classification: 'tailwind-bridge', description: 'Tailwind rounded-lg utility bridge mapped to --radius-card.' },
  '--radius-xl': { classification: 'tailwind-bridge', description: 'Tailwind rounded-xl utility bridge mapped to --radius-overlay.' },
  // Runtime-only inline variables driven by JS layout/renderers
  '--window-zoom': { classification: 'runtime', description: 'Current Tauri desktop webview zoom factor.' },
  '--strip-cut': { classification: 'runtime', description: 'Clipped filmstrip fade stop coordinate.' },
  '--menu-origin': { classification: 'runtime', description: 'Context menu reveal transform-origin.' },
  '--progress': { classification: 'runtime', description: 'Live playback progress percentage on AudioWave.' },
  '--stack-shift': { classification: 'runtime', description: 'Duplicate stack card parallax offset.' },
  '--position': { classification: 'runtime', description: 'Interactive scrubber/playhead position.' }
};

const PART_DESCRIPTORS = {
  'rail': { description: 'Left navigation sidebar container.', states: ['[data-compact]', '[inert]'] },
  'lenses': { description: 'Sidebar field tiles container (active state is on descendant button).', states: ['descendant [data-lens]', 'descendant [aria-current="page"]'] },
  'channel-row': { description: 'Individual channel row wrapper in the sidebar (active state is aria-current="page" on its descendant destination button).', states: ['[data-row-tint]', '[data-selected]', 'descendant [aria-current="page"]'] },
  'category-row': { description: 'Collapsible category header row in the sidebar.', states: ['[data-row-tint]', '[aria-expanded]'] },
  'thread-row': { description: 'Nested thread row beneath a channel in the sidebar (active state is aria-current="page" on its descendant button).', states: ['descendant [aria-current="page"]'] },
  'header': { description: 'Top workspace, collection, or tab-dump header bar.' },
  'active-filters': { description: 'Contextual active filter chips bar with Save view and Clear actions.' },
  'utility-rail': { description: 'Right desktop workspace utility rail.' },
  'feed': { description: 'Scrollable Stream, Grid, Semantic Grid, or List main viewport.' },
  'contact-sheet': { description: 'Media Grid contact sheet viewport.', states: ['[data-layout="square"]', '[data-layout="justified"]'] },
  'contact-sheet-toolbar': { description: 'Media Grid size, layout, grouping, and stack controls.' },
  'media-tile': { description: 'Individual photo/video/media tile in the Media Grid.', states: ['[aria-selected="true"]'] },
  'media-stack': { description: 'Grouped duplicate image stack in the Media Grid.', states: ['[aria-expanded]'] },
  'marquee': { description: 'Drag-to-select marquee overlay in the Media Grid.' },
  'files-list': { description: 'Files lens extension filters and sortable table.' },
  'card': { description: 'Individual Stream item or Tab Dump entry.' },
  'composer': { description: 'Full-width outer bottom capture composer dock wrapping the inner input card.' },
  'staged-attachments': { description: 'Staged file preview strip inside the Composer.' },
  'status-strip': { description: 'Persistent bottom status footer strip.' },
  'pinned-drawer': { description: 'Right-hand channel Pinned items drawer.' },
  'thread-drawer': { description: 'Right-hand inline reply Thread drawer.' },
  'inspector-drawer': { description: 'Right-hand file and post metadata Inspector drawer.' },
  'around-time': { description: 'Cross-channel Saved around this time drawer.', states: ['[data-anchor="true"]'] },
  'incoming': { description: 'Live cross-device arrival toast above the status strip.' },
  'recent': { description: 'From devices cross-device saves view.' },
  'quick-find': { description: 'In-app and global floating Quick Find command surface.' },
  'search-input': { description: 'Primary query input inside Quick Find.' },
  'search-result': { description: 'Individual result row or tile inside Quick Find.', states: ['[aria-selected="true"]'] },
  'shelf': { description: 'Bottom Shelf dock, collapsed stack, and expanded browser.' },
  'shelf-window': { description: 'Detached always-on-top Shelf window.' },
  'shelf-collection': { description: 'Ordered reference collection inside a saved Shelf post.' },
  'selection-bar': { description: 'Floating bottom-center multi-select action pill.' },
  'drag-preview': { description: 'Custom in-app drag ghost preview.' },
  'asset-preview': { description: 'Inline media, reader, and file preview card.' },
  'lightbox': { description: 'Full-screen image/video inspection lightbox.' },
  'video-player': { description: 'Video playback stage and trim timeline inside Lightbox.' },
  'quick-capture': { description: 'Floating global Quick Capture bar.' },
  'float-board': { description: 'Always-on-top reference Float moodboard window.' },
  'reader': { description: 'Clean Markdown article Reader modal.' },
  'figure-zoom': { description: 'Zoomed inline article figure modal.' },
  'modal': { description: 'Standard modal dialog container; disambiguate with [data-wzyrm-kind].', states: ['[data-wzyrm-kind]'] },
  'share-dialog': { description: 'Expiring 24h read-only share link dialog.' },
  'symbol-picker': { description: 'Inline-flip channel/category symbol and row-wash tint picker.' },
  'context-menu': { description: 'Floating right-click / More action context menu.' },
  'audio-browser': { description: 'Audio lens filter bar and waveform list.' },
  'audio-dock': { description: 'Persistent audio playback dock above the status strip.' },
  'sample-editor': { description: 'Interactive Sample Editor waveform, envelope, and DSP controls.' },
  'semantic-grid': { description: 'Spatial Semantic Grid canvas and territory layer.' },
  'semantic-grid-toolbar': { description: 'Semantic Grid perspective, topic chips, and zoom toolbar.' },
  'semantic-grid-detail': { description: 'Semantic Grid selected item Detail Card.' },
  'semantic-grid-footer': { description: 'Semantic Grid zoom/status footer bar.' },
  'semantic-cell': { description: 'Individual clustered cell on the Semantic Grid.' },
  'semantic-territory': { description: 'SVG territory contour region on the Semantic Grid.' },
  'semantic-edge': { description: 'SVG affinity arc connecting related Semantic Grid cells.' },
  'semantic-topic': { description: 'Topic filter pill in the Semantic Grid toolbar.' },
  'tab-dump': { description: 'Expanded Tab Dump triage workspace.' },
  'arena-collection': { description: 'Archived Are.na channel collection view.' },
  'attachment-sheet': { description: 'Mobile attachment action sheet.' },
  'channel-picker': { description: 'Searchable channel destination picker popover.' },
  'code-block': { description: 'Syntax-highlighted fenced code block.' },
  'copy-feedback': { description: 'Transient checkmark copy confirmation indicator.' },
  'drop-palette': { description: 'Pointer channel drop palette shown during Alt/Option file drag.' },
  'file-drop': { description: 'Individual channel drop target inside the pointer drop palette.' },
  'media-tools': { description: 'Inline ffmpeg / yt-dlp media tools enablement prompt.' },
  'new-items': { description: 'Floating count pill for new arrivals while reading history.' },
  'provenance': { description: 'Saved-selection / From-source provenance chip on a card.' },
  'release-notes': { description: 'Formatted desktop update release notes container.' },
  'trash': { description: 'Recently Deleted view.' },
  'action-toast': { description: 'Transient undo / save-confirmation toast.' }
};

export function classifyRootToken(name) {
  if (TOKEN_DESCRIPTORS[name]) return { ...TOKEN_DESCRIPTORS[name] };

  const tintMatch = name.match(/^--tint-(amber|coral|sage|teal|sky|violet|rose)-(bg|bg-hover|bg-active|ink|swatch)$/);
  if (tintMatch) {
    const [, hue, role] = tintMatch;
    const roleDesc = {
      'bg': `Resting soft row-wash fill for ${hue}-tinted sidebar rows.`,
      'bg-hover': `Hovered soft row-wash fill for ${hue}-tinted sidebar rows.`,
      'bg-active': `Active soft row-wash fill for ${hue}-tinted sidebar rows.`,
      'ink': `Tinted symbol ink for ${hue}-tinted sidebar rows.`,
      'swatch': `Tint picker dot color for ${hue}.`
    }[role];
    return {
      group: 'tint',
      type: 'color',
      ...(role === 'ink' ? { minimumContrast: 3 } : {}),
      description: roleDesc
    };
  }

  const sgHueMatch = name.match(/^--sg-hue-([0-9]+)$/);
  if (sgHueMatch) {
    return {
      group: 'semantic-grid',
      type: 'color',
      description: `Semantic Grid topic palette hue slot ${sgHueMatch[1]}.`
    };
  }

  return null;
}

function splitTopLevelCommas(str) {
  const out = [];
  let depthParen = 0;
  let depthBracket = 0;
  let start = 0;
  for (let i = 0; i < str.length; i++) {
    const ch = str[i];
    if (ch === '(') depthParen++;
    else if (ch === ')') depthParen = Math.max(0, depthParen - 1);
    else if (ch === '[') depthBracket++;
    else if (ch === ']') depthBracket = Math.max(0, depthBracket - 1);
    else if (ch === ',' && depthParen === 0 && depthBracket === 0) {
      out.push(str.slice(start, i).trim());
      start = i + 1;
    }
  }
  out.push(str.slice(start).trim());
  return out.filter(Boolean);
}

function matchThemeRuleTargets(selectorStr) {
  const parts = splitTopLevelCommas(selectorStr);
  const targets = new Set();
  for (const raw of parts) {
    // Unwrap outer :where(...) or :is(...)
    let inner = raw;
    const whereMatch = inner.match(/^:(?:where|is)\(([\s\S]*)\)$/);
    if (whereMatch) inner = whereMatch[1];
    const subSelectors = splitTopLevelCommas(inner);
    for (const sel of subSelectors) {
      if (sel === ':root') {
        targets.add('base');
      } else if (sel === ':root.dark') {
        targets.add('dark');
        targets.add('charcoal');
      } else {
        const m = sel.match(/^:root\[data-theme="(light|paper|mono|dark|charcoal)"\]$/);
        if (m) targets.add(m[1]);
        else return null; // Non-theme selector mixed in; do not treat as pure theme block
      }
    }
  }
  return targets.size > 0 ? targets : null;
}

function walkDir(dir, predicate, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkDir(full, predicate, out);
    } else if (predicate(full)) {
      out.push(full);
    }
  }
  return out;
}

function extractStringValues(attrValue) {
  const vals = new Set();
  if (!attrValue) return vals;
  const nodes = Array.isArray(attrValue) ? attrValue : [attrValue];
  function visit(node) {
    if (!node || typeof node !== 'object') return;
    if (node.type === 'Text' && typeof node.data === 'string' && node.data.trim()) {
      vals.add(node.data.trim());
    } else if (node.type === 'Literal' && typeof node.value === 'string' && node.value.trim()) {
      vals.add(node.value.trim());
    } else if (node.type === 'ExpressionTag' && node.expression) {
      visit(node.expression);
    } else if (node.type === 'ConditionalExpression') {
      visit(node.consequent);
      visit(node.alternate);
    } else if (node.type === 'LogicalExpression') {
      visit(node.left);
      visit(node.right);
    }
  }
  for (const n of nodes) visit(n);
  return vals;
}

function parseAppCss(cssSource) {
  const postcss = loadPostcss();
  const root = postcss.parse(cssSource, { from: APP_CSS_PATH });

  const perTheme = Object.fromEntries(BUILTIN_THEMES.map((t) => [t, new Map()]));
  const rootOrder = [];
  const rootSeen = new Set();
  const contextualDeclared = new Map();
  const bridgeDeclared = new Map();

  for (const node of root.nodes) {
    if (node.type === 'atrule' && node.name === 'theme') {
      node.walkDecls((decl) => {
        if (decl.prop.startsWith('--')) {
          bridgeDeclared.set(decl.prop, decl.value.trim());
        }
      });
      continue;
    }

    if (node.type === 'rule') {
      const targets = matchThemeRuleTargets(node.selector);
      if (targets) {
        node.walkDecls((decl) => {
          if (!decl.prop.startsWith('--')) return;
          const val = decl.value.trim();
          if (targets.has('base')) {
            if (!rootSeen.has(decl.prop)) {
              rootSeen.add(decl.prop);
              rootOrder.push(decl.prop);
            }
            for (const theme of BUILTIN_THEMES) {
              perTheme[theme].set(decl.prop, val);
            }
          }
          for (const theme of BUILTIN_THEMES) {
            if (targets.has(theme)) {
              if (!rootSeen.has(decl.prop)) {
                rootSeen.add(decl.prop);
                rootOrder.push(decl.prop);
              }
              perTheme[theme].set(decl.prop, val);
            }
          }
        });
        continue;
      }
    }

    // Collect non-root contextual custom properties in app.css
    node.walkDecls?.((decl) => {
      if (decl.prop.startsWith('--') && !rootSeen.has(decl.prop) && !bridgeDeclared.has(decl.prop)) {
        if (!contextualDeclared.has(decl.prop)) {
          contextualDeclared.set(decl.prop, decl.value.trim());
        }
      }
    });
  }

  return { rootOrder, perTheme, contextualDeclared, bridgeDeclared };
}

function scanSveltePartsAndOverrides() {
  const srcDir = path.join(UI_DIR, 'src');
  const svelteFiles = walkDir(srcDir, (f) => f.endsWith('.svelte')).sort();
  const allSrcFiles = walkDir(
    srcDir,
    (f) => /\.(svelte|css|ts)$/.test(f) && !f.endsWith('themeStarters.ts') && !f.endsWith('theme.ts')
  ).sort();

  const partsMap = new Map(); // name -> { sites: Set<string>, occurrences: number, kinds: Set<string> }
  const windowsSet = new Set();

  function walkAst(node, fn) {
    if (!node || typeof node !== 'object') return;
    fn(node);
    for (const v of Object.values(node)) {
      if (Array.isArray(v)) {
        for (const c of v) walkAst(c, fn);
      } else if (v && typeof v === 'object' && 'type' in v) {
        walkAst(v, fn);
      }
    }
  }

  let totalOccurrences = 0;
  for (const absFile of svelteFiles) {
    const rel = path.relative(REPO_ROOT, absFile).replaceAll(path.sep, '/');
    const source = fs.readFileSync(absFile, 'utf8');
    const ast = parseSvelte(source, { modern: true });

    walkAst(ast.fragment, (el) => {
      if (!Array.isArray(el.attributes)) return;
      const partAttr = el.attributes.find((a) => a.type === 'Attribute' && a.name === 'data-wzyrm-part');
      const kindAttr = el.attributes.find((a) => a.type === 'Attribute' && a.name === 'data-wzyrm-kind');
      const winAttr = el.attributes.find((a) => a.type === 'Attribute' && a.name === 'data-wzyrm-window');

      if (winAttr) {
        for (const w of extractStringValues(winAttr.value)) windowsSet.add(w);
      }
      if (!partAttr) return;

      const partNames = extractStringValues(partAttr.value);
      const kindNames = kindAttr ? extractStringValues(kindAttr.value) : new Set();

      for (const name of partNames) {
        totalOccurrences += 1;
        if (!partsMap.has(name)) {
          partsMap.set(name, { sites: new Set(), occurrences: 0, kinds: new Set() });
        }
        const rec = partsMap.get(name);
        rec.sites.add(rel);
        rec.occurrences += 1;
        for (const k of kindNames) rec.kinds.add(k);
      }
    });
  }

  // Scan optional --wzyrm-* overrides across CSS, Svelte, and TS
  const overridesMap = new Map(); // name -> Set<relPath>
  const overrideRe = /(?:var\(\s*|getPropertyValue\(\s*['"])(--wzyrm-[a-z0-9-]+)/g;
  for (const absFile of allSrcFiles) {
    const rel = path.relative(REPO_ROOT, absFile).replaceAll(path.sep, '/');
    const source = fs.readFileSync(absFile, 'utf8');
    for (const match of source.matchAll(overrideRe)) {
      const name = match[1];
      if (!overridesMap.has(name)) overridesMap.set(name, new Set());
      overridesMap.get(name).add(rel);
    }
  }

  return { partsMap, totalOccurrences, overridesMap, windows: [...windowsSet].sort() };
}

export function buildContract() {
  const pkg = JSON.parse(fs.readFileSync(UI_PKG_PATH, 'utf8'));
  const appCss = fs.readFileSync(APP_CSS_PATH, 'utf8');
  const { rootOrder, perTheme, contextualDeclared, bridgeDeclared } = parseAppCss(appCss);
  const { partsMap, totalOccurrences, overridesMap, windows } = scanSveltePartsAndOverrides();

  const unclassifiedPublic = [];
  const tokens = [];

  for (const name of rootOrder) {
    // If a root var is explicitly marked as an internal tailwind-bridge alias, place in internalTokens
    if (INTERNAL_TOKEN_ALLOWLIST[name]?.classification === 'tailwind-bridge') {
      bridgeDeclared.set(name, perTheme.light.get(name) ?? '');
      continue;
    }
    const desc = classifyRootToken(name);
    if (!desc) {
      unclassifiedPublic.push(name);
      continue;
    }
    const defaults = {};
    for (const theme of BUILTIN_THEMES) {
      defaults[theme] = perTheme[theme].get(name) ?? perTheme.light.get(name) ?? '';
    }
    tokens.push({
      name,
      group: desc.group,
      type: desc.type,
      scope: 'root',
      description: desc.description,
      ...(desc.minimumContrast ? { minimumContrast: desc.minimumContrast } : {}),
      ...(desc.protected ? { protected: true } : {}),
      defaults
    });
  }

  const unclassifiedContextual = [];
  const internalTokens = [];

  for (const [name] of [...bridgeDeclared.entries()].sort(([a], [b]) => a.localeCompare(b))) {
    const info = INTERNAL_TOKEN_ALLOWLIST[name];
    if (!info) {
      unclassifiedContextual.push(name);
      continue;
    }
    internalTokens.push({
      name,
      classification: info.classification,
      description: info.description,
      source: 'ui/src/app.css'
    });
  }

  for (const [name] of [...contextualDeclared.entries()].sort(([a], [b]) => a.localeCompare(b))) {
    const info = INTERNAL_TOKEN_ALLOWLIST[name];
    if (!info) {
      unclassifiedContextual.push(name);
      continue;
    }
    internalTokens.push({
      name,
      classification: info.classification,
      description: info.description,
      source: 'ui/src/app.css'
    });
  }

  // Append documented runtime-only variables
  for (const [name, info] of Object.entries(INTERNAL_TOKEN_ALLOWLIST).sort(([a], [b]) => a.localeCompare(b))) {
    if (info.classification === 'runtime') {
      internalTokens.push({
        name,
        classification: 'runtime',
        description: info.description,
        source: 'runtime'
      });
    }
  }

  const unclassifiedOverrides = [];
  const optionalOverrides = [...overridesMap.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, sites]) => {
      const desc = OPTIONAL_OVERRIDE_DESCRIPTORS[name];
      if (!desc) unclassifiedOverrides.push(name);
      return {
        name,
        group: desc?.group ?? 'override',
        type: desc?.type ?? 'color',
        description: desc?.description ?? 'Optional author override.',
        sites: [...sites].sort()
      };
    });

  const parts = [...partsMap.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, rec]) => {
      const meta = PART_DESCRIPTORS[name];
      return {
        name,
        description: meta?.description ?? `Stable surface hook [data-wzyrm-part="${name}"].`,
        ...(rec.kinds.size > 0 ? { kinds: [...rec.kinds].sort() } : {}),
        ...(meta?.states ? { states: meta.states } : {}),
        occurrences: rec.occurrences,
        sites: [...rec.sites].sort()
      };
    });

  if (unclassifiedPublic.length > 0 || unclassifiedContextual.length > 0 || unclassifiedOverrides.length > 0) {
    const msgs = [];
    if (unclassifiedPublic.length > 0) {
      msgs.push(`Unclassified public root CSS token(s) in ui/src/app.css: ${unclassifiedPublic.join(', ')}`);
    }
    if (unclassifiedContextual.length > 0) {
      msgs.push(`Unclassified contextual CSS token(s) in ui/src/app.css: ${unclassifiedContextual.join(', ')}`);
    }
    if (unclassifiedOverrides.length > 0) {
      msgs.push(`Unclassified --wzyrm-* optional override(s): ${unclassifiedOverrides.join(', ')}`);
    }
    throw new Error(msgs.join('\n') + '\nRegister them in ui/scripts/theme-contract.mjs.');
  }

  const contract = {
    contractVersion: 1,
    appVersion: pkg.version,
    format: {
      maxBytes: 524288,
      headerBytes: 4096,
      slugPattern: '^[a-z0-9][a-z0-9-]{0,47}$',
      appearances: ['light', 'dark'],
      headerKeys: ['name', 'author', 'appearance', 'description', 'swatches'],
      maxSwatches: 4
    },
    builtins: BUILTIN_THEMES,
    rowTints: ROW_TINT_HUES,
    windows: windows.length > 0 ? windows : ['main', 'quick-find', 'quick-capture', 'shelf', 'float', 'pair'],
    tokens,
    optionalOverrides,
    internalTokens,
    parts,
    stats: {
      publicTokenCount: tokens.length,
      optionalOverrideCount: optionalOverrides.length,
      internalTokenCount: internalTokens.length,
      partCount: parts.length,
      partOccurrenceCount: totalOccurrences
    }
  };

  return contract;
}

export function generateStarters(contract) {
  const tokenSet = new Set(contract.tokens.map((t) => t.name));
  const hasWaveRest = tokenSet.has('--wave-rest');
  const hasWavePlaying = tokenSet.has('--wave-playing');
  const hasMediaBadge = tokenSet.has('--media-badge-bg') && tokenSet.has('--media-badge-ink');
  const hasRadiusMicro = tokenSet.has('--radius-micro');

  const waveLines = hasWaveRest
    ? [
        '  --wave-rest: #8f9bb0;',
        '  --wave-hover: #53688a;',
        '  --wave-played: #1d4ed8;',
        ...(hasWavePlaying ? ['  --wave-playing: #1e40af;'] : [])
      ]
    : [
        '  --wzyrm-wave-rest: #7b889e;',
        '  --wave-idle: #cfd7e3;',
        '  --wave-played: #1d4ed8;'
      ];

  const mediaLines = hasMediaBadge
    ? [
        '  --media-badge-bg: rgba(15, 23, 42, 0.78);',
        '  --media-badge-ink: #f8fafc;',
        '  --media-badge-border: rgba(248, 250, 252, 0.22);'
      ]
    : [];

  const radiusLines = [
    ...(hasRadiusMicro ? ['  --radius-micro: 4px;'] : []),
    '  --radius-control: 6px;',
    '  --radius-card: 8px;',
    '  --radius-overlay: 12px;'
  ];

  const essentialCss = [
    '/* @wzyrm-theme',
    ' * name: Studio Glass',
    ' * author: @you',
    ' * appearance: light',
    ' * description: Crisp alpine daylight palette with WCAG-AA inks and subtle surface depth',
    ' * swatches: #eef2f6, #ffffff, #1d4ed8, #181a20',
    ' */',
    '',
    '/* Tip: replace :root with :root[data-custom-theme="your-slug"] if you want strict slug scoping. */',
    ':root {',
    '  /* Surfaces */',
    '  --bg-frame: #eef2f6;',
    '  --bg-sidebar: #f4f7fb;',
    '  --bg-canvas: #ffffff;',
    '  --bg-subtle: #eff3f8;',
    '  --bg-hover: #e6ecf4;',
    '  --bg-selected: #dde5ef;',
    '  --bg-elevated: #ffffff;',
    '  --bg-overlay: rgba(15, 23, 42, 0.36);',
    '',
    '  /* Borders */',
    '  --border-hairline: #e4eaf2;',
    '  --border-subtle: #d6dfeb;',
    '  --border-strong: #bcc8d9;',
    '',
    '  /* Inks (AA >= 4.5:1 across all surfaces including --bg-selected) */',
    '  --ink-primary: #161922;',
    '  --ink-secondary: #434a59;',
    '  --ink-muted: #586070;',
    '  --ink-faint: #7c8596;',
    '',
    '  /* Actions & Accent */',
    '  --action-primary-bg: #181c26;',
    '  --action-primary-hover: #282f40;',
    '  --action-primary-ink: #ffffff;',
    '  --accent: #1d4ed8;',
    '  --accent-hover: #1e40af;',
    '  --accent-fg: #ffffff;',
    '  --accent-soft: rgba(29, 78, 216, 0.09);',
    '  --accent-soft-hover: rgba(29, 78, 216, 0.15);',
    '  --accent-border: rgba(29, 78, 216, 0.34);',
    '',
    '  /* Audio Waveforms */',
    ...waveLines,
    ...(mediaLines.length > 0 ? ['', '  /* Media Overlays */', ...mediaLines] : []),
    '',
    '  /* Shape & Typography */',
    '  --font-sans: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif;',
    '  --font-mono: ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace;',
    ...radiusLines,
    '}',
    '',
    '@supports (backdrop-filter: blur(8px)) or (-webkit-backdrop-filter: blur(8px)) {',
    '  @media (width < 48rem) and (forced-colors: none) and (prefers-reduced-transparency: no-preference) {',
    '    [data-wzyrm-part="rail"] {',
    '      --bg-sidebar: rgba(244, 247, 251, 0.88);',
    '      -webkit-backdrop-filter: blur(8px);',
    '      backdrop-filter: blur(8px);',
    '    }',
    '  }',
    '}',
    '',
    '@media (hover: hover) and (prefers-reduced-motion: no-preference) {',
    '  [data-wzyrm-part="card"]:hover {',
    '    transition: background-color 90ms ease-out;',
    '  }',
    '}',
    ''
  ].join('\n');

  // Group all public tokens for the full starter
  const groupOrder = [
    ['surface', 'Surfaces'],
    ['border', 'Borders & Edges'],
    ['ink', 'Ink Hierarchy'],
    ['action', 'Primary Actions'],
    ['accent', 'Accent & Selection'],
    ['status', 'Status Indicators & Pills'],
    ['syntax', 'Code Syntax Highlighting'],
    ['media', 'Media, Lightbox & Mats'],
    ['qr', 'Pairing QR (Protected — Keep High Contrast)'],
    ['audio', 'Audio Waveforms & Sample Editor'],
    ['semantic-grid', 'Semantic Grid'],
    ['tint', 'Sidebar Row-Wash Tints (7 Hues)'],
    ['typography', 'Typography'],
    ['shape', 'Shape & Borders'],
    ['elevation', 'Elevation & Shadows (use 0 0 0 transparent for flat themes)'],
    ['scrollbar', 'Scrollbars'],
    ['layout', 'Window Geometry (Protected — macOS Traffic Lights)']
  ];

  const byGroup = new Map();
  for (const token of contract.tokens) {
    if (!byGroup.has(token.group)) byGroup.set(token.group, []);
    byGroup.get(token.group).push(token);
  }

  const fullLines = [
    '/* @wzyrm-theme',
    ' * name: Full Token Reference',
    ' * author: @you',
    ' * appearance: light',
    ` * description: Complete wzyrm v${contract.appVersion} theme contract (${contract.stats.publicTokenCount} public tokens, ${contract.stats.partCount} surface hooks)`,
    ' * swatches: #f4f4f6, #ffffff, #2b4bf2, #18181b',
    ' */',
    '',
    ':root {'
  ];

  for (const [groupKey, groupTitle] of groupOrder) {
    const list = byGroup.get(groupKey);
    if (!list || list.length === 0) continue;
    fullLines.push(`  /* === ${groupTitle} === */`);
    for (const token of list) {
      const lightVal = token.defaults.light;
      const darkVal = token.defaults.dark;
      const diffNote = darkVal && darkVal !== lightVal ? ` /* dark: ${darkVal} */` : '';
      if (token.protected) {
        fullLines.push(`  /* ${token.name}: ${lightVal}; (protected: ${token.description}) */`);
      } else {
        fullLines.push(`  ${token.name}: ${lightVal};${diffNote}`);
      }
    }
    fullLines.push('');
  }

  if (contract.optionalOverrides.length > 0) {
    fullLines.push('  /* === Optional Component Overrides === */');
    for (const ov of contract.optionalOverrides) {
      fullLines.push(`  /* ${ov.name}: ...; (${ov.description}) */`);
    }
    fullLines.push('');
  }

  fullLines.push('}');
  fullLines.push('');
  fullLines.push('/* === Stable Surface Hooks ([data-wzyrm-part="..."]) ===');
  for (const part of contract.parts) {
    const extra = [];
    if (part.kinds?.length) extra.push(`kinds: ${part.kinds.join('|')}`);
    if (part.states?.length) extra.push(`states: ${part.states.join(', ')}`);
    const suffix = extra.length ? ` (${extra.join('; ')})` : '';
    fullLines.push(` *   ${part.name} — ${part.description}${suffix}`);
  }
  fullLines.push(' */');
  fullLines.push('');

  const fullCss = fullLines.join('\n');

  const tsContent = [
    '// Generated by ui/scripts/theme-contract.mjs — do not edit by hand.',
    `// Contract v${contract.contractVersion} for wzyrm v${contract.appVersion} (${contract.stats.publicTokenCount} public tokens, ${contract.stats.partCount} surface hooks).`,
    '',
    `export const THEME_CONTRACT_VERSION = ${contract.contractVersion} as const;`,
    '',
    `export const ESSENTIAL_THEME_STARTER = ${JSON.stringify(essentialCss)};`,
    '',
    `export const FULL_THEME_STARTER = ${JSON.stringify(fullCss)};`,
    ''
  ].join('\n');

  return { essentialCss, fullCss, tsContent };
}

export function formatContractJson(contract) {
  return JSON.stringify(contract, null, 2) + '\n';
}

export function checkContract() {
  const contract = buildContract();
  const expectedJson = formatContractJson(contract);
  const { tsContent: expectedTs } = generateStarters(contract);

  const diffs = [];
  if (!fs.existsSync(CONTRACT_JSON_PATH)) {
    diffs.push('Missing generated file: ui/src/lib/theme-contract.json');
  } else if (fs.readFileSync(CONTRACT_JSON_PATH, 'utf8') !== expectedJson) {
    diffs.push('Stale generated file: ui/src/lib/theme-contract.json (run `npm --prefix ui run theme:contract`)');
  }

  if (!fs.existsSync(STARTERS_TS_PATH)) {
    diffs.push('Missing generated file: ui/src/lib/themeStarters.ts');
  } else if (fs.readFileSync(STARTERS_TS_PATH, 'utf8') !== expectedTs) {
    diffs.push('Stale generated file: ui/src/lib/themeStarters.ts (run `npm --prefix ui run theme:contract`)');
  }

  return { ok: diffs.length === 0, diffs, contract };
}

function main() {
  const args = process.argv.slice(2);
  const checkOnly = args.includes('--check');
  const printJson = args.includes('--json');

  if (checkOnly) {
    const res = checkContract();
    if (printJson) {
      console.log(JSON.stringify({ ok: res.ok, diffs: res.diffs, stats: res.contract.stats }, null, 2));
    } else if (!res.ok) {
      for (const d of res.diffs) console.error('ERROR:', d);
    } else {
      console.log(
        `Theme contract up to date: ${res.contract.stats.publicTokenCount} public tokens, ` +
          `${res.contract.stats.optionalOverrideCount} optional overrides, ` +
          `${res.contract.stats.partCount} parts (${res.contract.stats.partOccurrenceCount} sites).`
      );
    }
    process.exit(res.ok ? 0 : 1);
  }

  const contract = buildContract();
  const jsonText = formatContractJson(contract);
  const { tsContent } = generateStarters(contract);

  fs.writeFileSync(CONTRACT_JSON_PATH, jsonText, 'utf8');
  fs.writeFileSync(STARTERS_TS_PATH, tsContent, 'utf8');

  if (printJson) {
    console.log(JSON.stringify(contract.stats, null, 2));
  } else {
    console.log(
      `Generated theme-contract.json & themeStarters.ts: ${contract.stats.publicTokenCount} public tokens, ` +
        `${contract.stats.optionalOverrideCount} optional overrides, ` +
        `${contract.stats.partCount} parts (${contract.stats.partOccurrenceCount} sites).`
    );
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    main();
  } catch (err) {
    console.error(err instanceof Error ? err.message : String(err));
    process.exit(1);
  }
}
