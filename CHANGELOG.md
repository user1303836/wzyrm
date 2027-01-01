# Changelog

All notable changes to `wzyrm` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and `wzyrm` adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.4.42] - 2027-01-01

Replaces tiny Inspector-only note editing with full-width inline message editing, an expanded Markdown preview editor, and durable per-post draft recovery that never auto-commits or loses half-written edits when navigating away.

### Added

- **Full-Width Inline & Expanded Message Editor (`ui/`):** Edit any message directly in place across Stream, Threads, and Pinned via the card hover pencil button, **More → Edit message**, `E` on a focused post, or `↑` from an empty channel/thread composer (auto-growing from 3 lines up to half the viewport, `Enter` for newlines, `Cmd/Ctrl+Enter` to save). Press **Expand** (`Cmd/Ctrl+Shift+Enter`) for a wide focus modal with live Markdown **Preview** (`MessageEditorModal.svelte`), carrying your cursor selection seamlessly across inline, expanded, and Inspector surfaces.
- **Durable Multi-Post Edit Recovery (`ui/`):** Removes surprise blur/navigation auto-commits so switching channels, threads, lenses, apps, or opening Quick Find never overwrites saved messages or drops unsaved text. Dirty, conflicting, failed, and in-flight drafts persist per `(libraryId, itemId)` with `beforeunload` protection, automatic post-reload hydration, calm `Unsaved edit · Resume / Discard` indicators on cards, Status Strip, and Quick Find, one-click **Undo** on discard, explicit `expected_body` conflict resolution (**Use latest** / **Save my version** / **Keep draft**), offline **Retry save**, selectable **Copy text** recovery if a post is deleted remotely (`DeletedEdits.svelte`), and revised Markdown rendering for edited Reader quotations.

## [0.4.41] - 2026-12-30

Hardens data integrity, Discord import recovery, Lightbox/Reader interactions, Unicode destination/Tab Dump matching, and content extraction across 19 verified reliability fixes.

### Fixed

- **Linked Channel Folders, Backup Safety & Capture Upload Receipts (`internal/db/`, `internal/storage/`, `internal/backup/`, `internal/api/`):** Reserves missing/offline linked originals in SQLite under the write lock (including case and NFC/NFD aliases across channels and Trash) so new uploads cannot hijack an older post's missing path; treats linked channel-folder bindings as populated state so unconfirmed restores cannot silently clear a folder mapping; consumes and garbage-collects unreferenced blobs on exact chunked capture retries; and records migration-safe `capture_upload_receipts` (with channel-merge lineage lookup) so exact JSON upload retries after purge return `410 capture_deleted` or `200` instead of `400` or false `409`.
- **Discord Importer Lifecycle, Rollback & Poll Races (`internal/db/`, `internal/importer/`, `ui/`):** Retains staging databases and uploaded archives for all resumable/in-flight imports (including `failed` batches and batches beyond the first 500 history rows), commits and checkpoints collected history pages before sleeping on a `429` rate-limit retry cursor, clones cached archive attachment slices so refresh state stays batch-local, reconciles attachment/byte counts post-commit while reclaiming unreferenced blobs after failed chunk commits, and guards Discord poll/control/Undo state merges so delayed responses cannot regress job status or erase `rolled_back` preserved-channel summaries.
- **Lightbox, Reader, Destination Pickers & Unicode Filters (`ui/`):** Refreshes offline linked PDF/document state via `fetchItem` on Lightbox **Try again** so retries run through the bounded Range document preview instead of the image loader; keys Lightbox adjacent neighbor images/video posters by URL so one failed preview cannot leave later neighbors hidden; tracks composer `ChannelDestPicker` keyboard highlight by channel ID across remote channel deletions; computes Reader quote offsets from `renderedText` (preserving paragraph separators for repeated passages) and includes floating quote/highlight controls in the Reader dialog focus trap; and normalizes composer/Quick Capture destination matching and Tab Dump filters to Unicode NFC.
- **Article Archiver & Apple Podcasts Extraction (`internal/unfurl/`, `internal/xdl/`):** Resolves archived article stylesheets, figures, cover images, and links against `<head><base href>` while preserving original page identity and fallback favicon, and prefers exact episode GUID matches over ambiguous title matches in Apple Podcasts feeds.

## [0.4.40] - 2026-12-27

Replaces Lightbox's single-slide touch swipe with a preloaded 3-slot side-by-side carousel that never gets stuck on rapid or diagonal swipes, and completely eliminates pull-down-to-refresh inside the image viewer and mobile overlays.

### Fixed

- **Silky 3-Slot Lightbox Touch Carousel & Stuck-Swipe Elimination (`ui/`):** Renders preloaded adjacent slides (`prev`/`current`/`next`) in a GPU-composited horizontal carousel track with zero-flicker bitmap handoff, velocity-matched full-stride ease-out settling (eliminating 1-frame snap-back flashes and `88px` jump-cuts), Android capacitive lift-jitter velocity filtering, natural one-handed diagonal thumb-arc acceptance, asymptotic edge rubber-banding, instant mid-commit finalization on rapid consecutive 120Hz swipes, pinch-out snap-to-fit (`view = null` when returning to 1×), touch-safe drag/backdrop handling, strict `touch.identifier` tracking, full transform cleanup on `touchcancel`/`blur`/`visibilitychange`/`resize`, and strict `prefers-reduced-motion: reduce` compliance.
- **Complete Image-View & Mobile Pull-to-Refresh Removal (`ui/`, `mobile/android/`):** Adds unconditional `overscroll-behavior: none` and `touch-action` protection across `Lightbox`, `FigureZoomModal`, `ReaderModal`, `VideoPlayer`, `DocumentPreview`, and `LightboxFilmstrip` with a dialog-level non-scrollable vertical `touchmove` guard (while keeping `.recognized` text, `.filmstrip`, video seek sliders, and desktop `Home`-key text navigation untouched), reinforces mobile `.app-viewport`/feed/drawer overscroll containment, and sets `android:overScrollMode="never"` on the Android `WebView`.

## [0.4.39] - 2026-12-27

Unifies the desktop window chrome into a continuous full-width top bar with exact macOS traffic-light alignment and symmetric left/right rails, and compacts the sidebar views into flat 2-column horizontal rows matching the channel list.

### Changed

- **Full-Width Window Top Bar & macOS Traffic-Light Alignment (`desktop/`, `ui/`):** Adjusts `desktop/src-tauri/tauri.conf.json` `trafficLightPosition.y` (`24.0 → 20.0`) so macOS window controls center cleanly with the `44px` top-bar icons; lifts the `44px` workspace header (`WorkspaceHeader.svelte`, shared cleanly across main feed, Are.na collections, and Tab Dumps) to span the full window width on the unified `--bg-sidebar` frame surface with an invariant macOS traffic-light inset across expanded, compact, and collapsed sidebar states; starts both the left sidebar/compact icon rail and right utility rail symmetrically underneath at `y = 44px` (eliminating vertical hairlines cutting through traffic lights and reclaiming the `44px` blank macOS spacer in expanded mode); and positions mobile `ChannelDestPicker` popovers via `position: fixed` so shrunk-viewport pickers never clip.
- **2-Column Flat Horizontal Sidebar Lenses (`ui/`):** Keeps `Everything` as a full-width `30px` row with right-aligned tabular count and arranges the remaining views (`Devices`, `Media`, `Audio`, `Links`, `Files`, `Pinned`) into a dense 2-column grid of flat `28px` horizontal rows (matching channel styling with an inline arrival dot and trailing odd-row span, saving ~`104px` of vertical sidebar height on macOS alongside removing the top spacer while preserving 32×32 compact rail icons and 5-theme WCAG AA contrast).

## [0.4.38] - 2026-12-27

Hardens Shelf Send failure focus, deleted-channel guards, and dropped-response deduplication (`#50`, `#51`, `#53`); replaces raw IndexedDB storage errors with plain-English recovery guidance (`#52`); fixes reference Lightbox source-deletion focus and reference-only Copy behavior (`#54`, `#55`); restores Pinned drawer keyboard focus, multi-page pagination, and `Load more pins` focus (`#57`, `#58`, `#60`); adds honest past-deadline Scratchpad `ExpiryBadge` states (`#59`); and improves Windows Go test and Playwright browser teardown portability (`#56`, `#61`).

### Fixed

- **Shelf Send Focus Recovery, Deleted-Channel Guard & Dropped-Response Dedup (`#50`, `#51`, `#53`, `ui/`):** Restores keyboard focus inside the open Shelf Send dialog to the triggering destination, Save button, note field, or search input after failed sends instead of dropping to `document.body` (`#50`); stops silently falling back to `#general` when an explicitly chosen destination channel is deleted while typing (keeping note/selection intact and requiring a new channel choice while still following renames and merge redirects across main and detached Shelf windows, `#51`); and persists unacknowledged Shelf send `capture_id` fingerprints across dialog dismissal/reopen with plain-English lost-confirmation guidance so retrying after a dropped response deduplicates cleanly via HTTP 200 while deliberate subsequent sends still post normally (`#53`).
- **Plain-English Offline Attachment Recovery (`#52`, `ui/`):** Removes raw IndexedDB/engine error text (`Error preparing Blob/File data to be stored in object store`, `DataCloneError`, etc.) from `describeStorageError`, composer toasts, and Transfers descriptions, explaining clearly that local storage could not keep the attachments, that the window must stay open, and to reconnect and choose **Retry**.
- **Reference Lightbox Source-Deletion Focus & Reference-Only Copy (`#54`, `#55`, `ui/`):** Restores keyboard focus to the closest surviving reference button (or a surviving card control) when the active source of an open Lightbox reference preview is deleted in another window (`#54`); and gives `Copy content` on reference-only posts honest labels and clipboard writes for resolvable targets (`Copy reference links`, `Copy referenced image`, etc.) while disabling the button with an explanation when all sources are unavailable (`#55`).
- **Pinned Drawer Focus, Multi-Page Pagination & `Load more pins` Focus (`#57`, `#58`, `#60`, `ui/`):** Keeps keyboard focus on the matching control (`Unpin item`, `Jump`, or card) of the next/previous row (or `Close pinned drawer` when empty) after local or remote unpins (`#57`); updates Pinned drawer state in place on unpin instead of replacing loaded pages with page 1, preserving all loaded rows past 100, viewport scroll, and `before_id` cursors (`#58`); and moves focus cleanly to the first newly loaded pin after keyboard-activated `Load more pins` while respecting any deliberate focus move during loading (`#60`).
- **Scratchpad `ExpiryBadge` Past-Deadline State & Adaptive Timer (`#59`, `ui/`):** Replaces the `Math.max(1, ...)` countdown clamp with `upcoming` / `<1m` / `Due for removal` states backed by a shared adaptive boundary scheduler (reconciling on tab resume and never contradicting the exact hover timestamp), hides expiry badges on pinned items, and reconciles 404 **Keep** clicks cleanly if the sweep already removed the post.
- **Windows Managed `yt-dlp` Tests & Playwright Route Teardown (`#56`, `#61`, `internal/tools/`, `internal/api/`, `ui/tests/`):** Uses a cached pure-Go native test executable and OS-appropriate checks in managed `yt-dlp` and `deno` tests so Windows Go test suites pass natively (`#56`), and drains active Playwright `route.fetch()` handlers with `unrouteAll({ behavior: 'wait' })` before page/context close without swallowing genuine route errors (`#61`).

## [0.4.37] - 2026-12-27

Adds per-channel linked local directories (direct filesystem folder mapping + one-click existing-file import without duplicating blobs), and lands 27 reliability, accessibility, and multi-client concurrency fixes across drafts, audio/video tools, Lightbox, batch downloads, date rollovers, hotkeys, Shelf, Settings rules, Unicode NFC/NFD search, Sidebar focus, Quick Capture, and Float boards (`#17`, `#18`, `#20`, `#21`, `#27`–`#49`).

### Added

- **Per-Channel Linked Local Directory (`internal/db/`, `internal/storage/`, `internal/api/`, `ui/`, `desktop/`):** Right-click any channel and choose **Local folder…** (using the native Tauri `pick_folder` dialog on desktop or a local path on self-hosted web hubs) to map that channel directly to a folder on disk. New files dropped into the channel write atomically to that folder (collision-safe naming, `storage_mode = "linked"`, zero duplicate copies in `blobs/`), with one-click idempotent **Import existing files**, owner-only path-safety validation (blocking system/symlink/data-dir traps), and non-destructive delete, purge, and unlink behavior that keeps your local files intact.

### Fixed

- **Composer Drafts, Staged-File Reload Safety & Channel Merge Limits (`#17`, `#18`, `#20`, `#21`, `ui/`):** Retires failed text-save Retry transfers cleanly once newer text is submitted so Retry never posts duplicates (`#17`); includes ordinary staged files across active and inactive channels in `beforeunload` warnings and shows a missing-attachment notice after reload (`#18`); removes silent 65,536-character truncation when merging channels with combined drafts and warns in the Merge modal (`#20`); and surfaces local-budget eviction as a local storage warning instead of a false other-window conflict (`#21`).
- **Audio Dock, A/B Slots, Web Audio Fallback & FPS-Aware Video Stepping (`#27`, `#28`, `#29`, `#30`, `internal/media/`, `internal/db/`, `internal/api/`, `ui/`):** Keeps the persistent Audio dock and Sample Editor synced when a playing recording moves to another channel (`#27`); clears dock, cache, and A/B slots when a recording is deleted or purged (`#28`); replaces raw `AudioContext`/`OfflineAudioContext` JS errors with plain-English capability guidance and omits futile Retry buttons (`#29`); and extracts exact rational `frame_rate` metadata with FPS-aware `,`/`.` paused frame stepping across 5/24/30/60fps and unprobed clips (`#30`).
- **Lightbox Focus, Batch Downloads, Copy Labels & Landscape Files List (`#31`, `#32`, `#33`, `#34`, `ui/`):** Retains keyboard focus inside Lightbox across Save Clip, Save Frame, and Save Crop success and failure (`#31`); reports per-file batch download failures by name with **Retry failed** and explicit zero-success feedback (`#32`); uses honest link-copy labels and `"File links copied"` browser feedback when multiple files fall back to URLs (`#33`); and keeps Files List rows readable and tappable during multi-select in phone landscape (`#34`).
- **Midnight Date-Filter Rollover (`#35`, `ui/`):** Automatically advances open relative date filters (`Today`, `Last 7 days`, `Last 30 days`, `This month`) across local midnight and tab resume while keeping explicit fixed calendar ranges pinned.
- **Shifted-Symbol Shortcuts, Shelf `Ctrl+Z` Scoping & Multi-Tab Hotkey Sync (`#36`, `#37`, `#38`, `ui/`):** Normalizes all shifted symbol shortcuts (`!`, `@`, `#`, `_`, etc.) consistently across recording, conflict checks, persistence, and dispatch without disrupting text entry (`#36`); scopes rapid `Delete → Ctrl+Z` Shelf removals with synchronous focus retention so Undo never falls through to an unrelated earlier post deletion (`#37`); and merges concurrent multi-tab shortcut preference updates cleanly across in-flight `PUT /api/v1/prefs` writes (`#38`).
- **Settings Rules Races, Modal Toast Clearance & Restored Thread Replies (`#39`, `#40`, `#41`, `ui/`):** Guards live routing rules with monotonic sequence watermarks, deletion tombstones, and per-operation tracking so delayed PATCH/POST responses never override newer updates or resurrect deleted rules (`#39`); defers `IncomingDeviceToast` while any modal dialog is open so it never covers Settings → Rules **Create Rule** (`#40`); and automatically reconciles recovered unsent replies once a deleted parent post is restored from Recently Deleted, offering **Resume in thread** / **Resume** without overwriting independent drafts (`#41`).
- **Unicode NFC/NFD Quick Find Parity & Sidebar Inline Rename Focus (`#42`, `#43`, `internal/db/`, `internal/api/`, `ui/`):** Normalizes FTS5, `file_index`, search queries, filters, and client Quick Find matching to Unicode NFC across Japanese, Korean, Greek, Cyrillic, and Latin filenames (with an idempotent startup migration for existing libraries) while preserving exact original filenames for display, download, and drag-out (`#42`); and restores Sidebar focus to the renamed channel or category button on `Enter`, `Escape`, and failed renames while respecting pointer-initiated blur (`#43`).
- **Quick Capture Picker Shortcuts, Live Highlight, ARIA Combobox & Offline Sync (`#44`, `#45`, `#46`, `#47`, `#48`, `ui/`):** Consumes `Ctrl+J`/`Cmd+J` keyboard auto-repeats so held shortcuts never flip the channel picker closed into the draft (`#44`); tracks highlighted picker channels by stable ID across live channel changes and refuses silent commits if the highlighted channel disappears (`#45`); wires full WAI-ARIA `combobox`/`listbox`/`aria-activedescendant` semantics (`#46`); clears stale `"Waiting to sync"` promptly once the main window uploads a queued capture while keeping new drafts independent (`#47`); and replays queued captures cleanly when Quick Capture is the sole open window while keeping an independent pending/failed queue indicator visible across newer saves (`#48`).
- **Float Board Cross-Engine Scroll Anchoring (`#49`, `ui/`, `desktop/`):** Forwards known image dimensions (`width`/`height`) to reserve intrinsic `aspect-ratio` space before decode and pairs it with deterministic cross-engine scroll anchoring (`overflow-anchor: none` + anchor delta reconciliation) so delayed off-screen portrait loads never push the bottom reference image out of view in WebKit or Firefox.

## [0.4.36] - 2026-12-27

Eliminates Stream blank frames, scroll teleportation, and `Jump to latest` mid-feed clamps on tall media feeds; fixes Windows attachment rename and channel merge without symlink privileges (`#4`); keeps unsent composer drafts reachable after remote channel deletion (`#5`); hardens saved views, Stream history anchors, Inspector note reload recovery, Trash/Restore concurrency, file-icon lookups, and Recently Deleted keyboard focus (`#15`, `#16`, `#19`, `#22`, `#23`, `#24`, `#25`, `#26`).

### Fixed

- **Tall-Media Desktop Stream Scroll & `Jump to latest` Stability (`ui/`):** Raises virtualization thresholds for single-page feeds, mirrors real `ItemCard` media-grid geometry in row height estimates (`ui/src/lib/streamWindow.ts`), uses synchronous DOM-anchor-locked windowing with larger overscan and a virtual container `min-height` floor during keyed-row teardown (fixing mid-feed clamping when clicking `Jump to latest` after focusing a mid-feed card), and coordinates `feedScroll.ts` compensation writes so upward scrolling never snaps back or renders blank spacer frames.
- **Windows Library Operations Without Symlink Privileges (`#4`, `internal/storage/`, `internal/api/`, `internal/backup/`, `internal/importer/`):** Probes `views/` symlink support once at startup (disabling the optional `views/` mirror cleanly for that run with a single warning mentioning Windows Developer Mode and `--no-views` when symlink creation is denied), routes all mirror operations through a unified helper so attachment rename, channel rename, and channel merge succeed on standard Windows accounts, cleans partial merge staging on mid-run permission loss, and scrubs raw server filesystem paths from HTTP error responses.
- **Composer Draft Recovery After Remote Channel or Thread Deletion (`#5`, `ui/`):** Keeps unsent drafts and staged files in a per-library recovery collection (`ui/src/lib/composerDrafts.ts`, `DraftRecoveryRow.svelte`) when their destination is deleted in another window, restoring the newly clicked channel's own editor while offering explicit Resume, Move, searchable channel picker, Back/Forward recovery, and Discard actions without overwriting destination drafts or auto-submitting.
- **Saved Views Scope & Filter-Strip Deduplication (`#15`, `#16`, `ui/`):** Prevents filter-strip **Save view** from silently widening filtered named threads or `From devices` into channel/library views (`#15`), and stores removable type and relative date presets (`Today`, `Notes`, etc.) solely in structured `view_state` so clearing them later never leaves invisible fixed UTC date bounds or duplicate `type:` filters behind (`#16`).
- **Stream Reading Position Anchors & Inspector Note Reload Protection (`#22`, `#23`, `ui/`):** Always captures primary and fallback post-ID anchors when leaving non-bottom Stream positions (including `<= 100`-item channels) so Back and sidebar return restore the exact reading position even after new posts push the first page (`#22`); persists recoverable Inspector note edits per `(libraryId, itemId)` and wires dirty, failed, conflicting, and in-flight Inspector saves into `beforeunload` protection even when the drawer is closed (`#23`).
- **Multi-Client Trash & Restore Race Guards (`#25`, `#26`, `ui/`):** Tracks authoritative per-item deletion tombstones, revision high-water marks, and in-flight restore/delete operations (`ui/src/lib/trashSync.ts`) so a delayed Restore HTTP response never reinserts an already re-deleted ghost post (`#25`) and a delayed Delete HTTP response never displays a stale Undo toast after another client already restored the post (`#26`).
- **File-Icon Concurrent Failure Handling & Recently Deleted Focus (`#19`, `#24`, `ui/`):** Deduplicates failing `GET /api/v1/ext-icons/:ext` lookups using a rejection-handled shared promise that cleans up on settle so concurrent files produce zero unhandled rejections while allowing retries after transient 503/offline errors (`#19`), and keeps keyboard focus inside the Recently Deleted dialog on the next/previous Restore button or Close button after restoring or purging rows (`#24`).

## [0.4.35] - 2026-12-27

Prevents retried unacknowledged captures from resurrecting permanently purged posts (`#9`), keeps mobile composer controls and destination search onscreen above software keyboards (`#6`, `#7`), fixes Quick Find pinned Semantic layouts and List sort order (`#13`, `#14`), and fixes Windows/cross-platform Go and UI test suite reliability (`#8`, `#10`, `#11`, `#12`).

### Fixed

- **Capture Receipts Survive Permanent Purge (`#9`, `internal/db/`, `internal/api/`, `ui/`):** Changes `capture_receipts.item_id` from `ON DELETE CASCADE` to `ON DELETE SET NULL` (with an idempotent transactional schema migration for existing libraries) so single-item purges, Empty Trash, and channel/thread deletes reclaim post content and blobs while preserving minimal consumed-receipt records across restarts. Retrying an unacknowledged capture after deletion returns terminal `410 Gone` (`capture_deleted`) without creating a duplicate item, advancing `item.created` sync cursors, or rewriting multipart blobs, and the client Transfers queue, ShelfSend, QuickCapture, and ClipSaver cleanly retire the retry instead of looping.
- **Mobile Composer & Destination Picker Above Software Keyboards (`#6`, `#7`, `ui/`):** Constrains the mobile composer's staged-file tray and textarea against the live `visualViewport` height budget so the active typing line, destination pill, and Save button stay visible and tappable above the status strip even with multiline notes and multiple staged files across portrait and landscape viewports. Dynamically bounds the `ChannelDestPicker` popover and scrolling channel list against actual `visualViewport` clearance above the trigger (re-evaluated on keyboard resize/scroll and orientation change) so the focused `Find a channel` search box and selectable results stay onscreen.
- **Quick Find Pin View Layout & List Sort Precedence (`#13`, `#14`, `ui/`):** Adds **Semantic** to Quick Find's Pin view layout picker so Semantic views display and round-trip cleanly instead of showing a blank selector, and ensures explicit `Oldest` / `Newest` choices in Pin view take precedence over a prior workspace's List column sort on initial open and reload.
- **Cross-Platform Windows Go & UI Test Suites (`#8`, `#10`, `#11`, `#12`, `cmd/`, `internal/`, `ui/`):** Isolates Unix-only `syscall.Mkfifo` test cases behind `//go:build !windows` so Windows Go test binaries compile cleanly across all packages; uses explicit distinct `pinned_at` timestamps in `TestArchivePages` plus a dedicated equal-timestamp `id DESC` tie-break test; replaces direct `.sh` invocation in `ui/tests/releaseNotes.test.mjs` with a portable JS changelog extractor (with Unix parity tests against `scripts/extract-changelog.sh`); and fixes `mobile.test.mjs` Android `onPause` brace parsing, cross-platform landscape batch-tag wrapping, and touch drag pacing.

## [0.4.34] - 2026-12-27

Adds full Instagram multi-image and mixed carousel downloads, adds in-app Android APK updates and mobile/web download actions, fixes desktop Stream upward-scroll pagination & anchoring on long/backdated channels, and blocks DNS rebinding via strict hub `Host` header validation (`#3`).

### Added

- **Instagram Multi-Image & Mixed Carousel Downloads (`internal/xdl/`):** Saves all public Instagram carousel photos and videos in slide order (`ig_<user>_<id>_<position>.<ext>`) at highest available resolution with author, searchable caption, and canonical link metadata—without requiring `yt-dlp` for photo posts. Supports author-prefixed URLs (`/<user>/p/<id>/`, `/<user>/reel/<id>/`), `/share/p/` links, targeted video-slide extraction for mixed carousels, SSRF-checked direct/proxy downloads, and retryable partial-gap recovery.
- **Mobile Update Button & Verified Native Android Self-Updater (`ui/`, `mobile/android/`):** Adds a primary **Update Android app** / **Download Android APK** action button inside `Settings → Updates` (and **Download vX.Y.Z** on non-Tauri browsers) alongside dual `App` / `Hub` version tracking so updating your Hub never hides an outdated Android APK. On Android `v0.4.34+`, downloads the verified GitHub Release APK over HTTPS with constant-time SHA-256 verification (against the release digest or `SHA256SUMS.txt`), scoped `FileProvider`, and `REQUEST_INSTALL_PACKAGES` handoff; older `v0.4.32`/`v0.4.33` APKs automatically get a direct verified APK download link.

### Fixed

- **Long-Channel Desktop Stream Pagination & Anchoring (`internal/db/`, `ui/`):** Pages channel history, jumps, and live updates consistently by UTC capture time with ID tie-breaking (fixing backdated/Discord-imported posts jumping out of order across pages), keeps the visible Stream row mounted through virtual-window measurement with sub-pixel anchor stability (including grouped capture-header transitions), and prevents repeat fetches at the same scroll edge.
- **Hub `Host` Header Validation Against DNS Rebinding (`#3`, `internal/api/`):** Requires a trusted `Host` (`localhost`, IP literal, hub Tailscale/MagicDNS/Serve name, or configured `base_url` host) before granting implicit loopback or `Tailscale-User-Login` access on HTTP and WebSockets (while keeping Bearer tokens and paired `wzyrm_session` cookies working behind custom reverse-proxy domains and keeping `share_base_url` isolated to public `/s/` links), with strict RFC 9110 `Host` parsing, `X-Forwarded-Host` validation, and coalesced Tailscale probe caching. Thanks to `@boiledrenkon` for reporting and contributing the initial fix!

## [0.4.33] - 2026-12-26

Removes accidental pull-to-refresh on mobile (Android APK and touch web/PWA) and hardens automatic live refresh on new messages, app resume, and network reconnects.

### Changed

- **Removed Mobile Pull-to-Refresh (`mobile/android/`, `ui/`):** Removed Android's `WebRefreshLayout` / `SwipeRefreshLayout` wrapper, dependency, and `syncRefresh`/`setAtTop` touch hooks so scrolling up through channel history or viewing short channels never triggers unexpected full-page reloads. Added touch-scoped `overscroll-behavior-y: none` in `ui/src/app.css` so mobile browsers and PWAs don't trigger native pull-to-refresh either (without affecting desktop text-field keyboard shortcuts).

### Fixed

- **Automatic Live Refresh on Mobile Resume & Reconnect (`mobile/android/`, `ui/`):** Forwarded `MainActivity` `onPause()` / `onResume()` to the WebView so Android updates page visibility reliably; hardened `connectEventSocket` to replay missed events via `since_seq` after `>= 2s` hidden, persisted `pageshow`, `online`, and transport transitions (coalesced within 1s) without reloading the page or losing composer drafts; prevented sidebar bootstrap refreshes from advancing `latestSeq` past unseen feed items; and retried interrupted item/sidebar fetches after brief connection drops.

## [0.4.32] - 2026-12-26

Fixes Android safe-area/layout rendering across all screen sizes, adds Discord-style swipe gestures for the sidebar and media Lightbox (`#1`), and keeps Inspector updated live as you select items across every view (`#2`).

### Added

- **Touch Swipe Navigation (`#1`):** Swipe right anywhere in the main feed or lenses (avoiding the system Back edge) to slide open the channel sidebar, and swipe left on the sidebar or backdrop to close it—matching Discord-style mobile navigation without hijacking horizontal code blocks, tables, sliders, or Semantic Grid panning. Swipe left/right inside the media Lightbox (including across post and video boundaries) to move between prev/next media, with zoom/pan arbitration when zoomed in.

### Fixed

- **Android Layout, Insets & Mobile Ergonomics (`mobile/android/`, `ui/`):** Fixes doubled top/bottom system-bar and cutout insets by applying `systemBars | displayCutout | ime` once on the native root and consuming handled insets before WebView delivery (with backwards-compatible guards for older APKs); fixes the crushed mobile header and unbalanced right card gutter; hides resting attachment selection checkboxes on touch screens outside multi-select (restoring long-press **Select** across Stream, Grid, Media, Files List, and Are.na collections); replaces stock `SwipeRefreshLayout` interception with direction-locked `WebRefreshLayout` that denies pull-to-refresh inside drawers/Semantic Grid and initializes every pull from its own touch; improves Quick Find keyboard-height layout and safe-area clearance; adds 44px coarse-pointer touch targets for selection/drawer/Grid controls; fixes compact 360px Discord Import and Files List clipping; fixes mobile Pinned drawer Jump/SelectionBar layering and batch-tag draft retention; and clamps action toasts with Retry inside visible mobile keyboard bounds.
- **Live Inspector Selection & Write Ordering (`#2`):** Clicking another post, sibling file, Grid tile, Files row, Semantic node, Quick Find result, Pinned item, Tab Dump, Recent Device item, or Are.na block while Inspector is open now updates Inspector immediately without closing/reopening or pressing `I`; guards note/tag/filename saves against stale delayed responses overwriting newer WebSocket edits or resurrecting deleted posts; and preserves unfinished filename/tag drafts and retryable rename errors across target switches.

## [0.4.31] - 2026-12-26

Fixes repeated re-pairing on Android after scanning a QR code, closing and reopening the app, or unlocking the phone.

### Fixed

- **Persistent Android App & WebView Pairing (`mobile/android/`, `ui/`, `internal/api/`):** Scanning a pairing QR code on Android now checks for an existing session first and offers **Pair in Android app** (handing off the unused invitation via `wzyrm://pair` before redeeming it in Chrome's separate cookie jar), saves the hub URL, device token, and library ID synchronously on an I/O thread before navigation, restores and flushes the `wzyrm_session` cookie prior to WebView loads, clears stale conflicting bearers, acknowledges in-app claims via same-origin top-frame `WzyrmSession` messaging so the Share Sheet stays in sync, ignores already-consumed Recents intents, and strips `/pair` from saved URLs and restored history.
- **Phone Unlock & Reconnect Resilience:** Automatically repairs dropped WebView session cookies and retries failed main-frame loads on resume without discarding the active view; updates `internal/api/server.go` to return `503 auth_unavailable` instead of `401` on transient credential-lookup errors; and updates the web client so transient offline/proxy errors trigger reconnection rather than bouncing back to the pairing screen.

## [0.4.30] - 2026-12-25

Optional Discord-to-wzyrm migration (`Settings → Import` + `wzyrm import` CLI) supporting Bring-Your-Own-Bot live servers, offline archives (DiscordChatExporter, Discrub, Official Data Package, and `second-skin`), and RAM-only Direct Account Sessions for DMs, with native Discord filters, lazy-paginated preview & curation, resumable checkpoints, and 1-click Undo rollback.

### Added

- **Discord Import (`Settings → Import`, `/api/v1/imports/*`, `wzyrm import`):** Optional five-step importer (`Source` → `Channels` → `Filters` → `Preview` → `Import`) bringing Discord servers, channels, threads, DMs, links, and media into wzyrm with all three modes enabled out of the box: **Connect Your Server** (Bring-Your-Own-Bot via official Discord API with Message Content Intent verification and server/private-thread invite URLs), **Import Archive File** (DiscordChatExporter JSON with `os.OpenRoot`-confined `--media` folders, Discrub JSON/ZIP, Discord Official Data Package ZIP, and `second-skin` `full-list`/`full-map`/`list`/`map` JSON, plus optional Bot-token refresh for expired `?ex=` CDN URLs), and **Direct Account Session** (conservative pacing and upfront ToS/suspension risk warning for live DMs and non-administered servers).
- **Destination Mapping, Selective Curation & Live Resumable Runs:** Supports Mirror / One channel / Custom channel mapping, a **What to include** metadata picker (timestamps, threads, local attachments, optional author names for clean solo-server cards, reply context, duplicate skipping, exhaustive scan, and opt-in link archiving / `yt-dlp` / auto-routing rules / batch tag), date/content/author/mention/bot/keyword/domain filters, keyboard-navigable lazy-paginated preview with an inline message inspector and preview media proxy, pause/resume/cancel, a quiet `StatusStrip` background progress pill, and 1-click **Undo** rollback (removing imported items, orphan blobs/previews, and empty batch-created channels while preserving channels containing other posts).
- **Schema v9, RAM-Only Sessions, Backup Safety & CLI:** Adds `import_batches` and `import_records` (schema v9), holds live provider tokens strictly in RAM (`SessionStore`, 30-minute sliding TTL, zero disk or backup persistence), keeps ephemeral staging SQLite DBs and archive uploads under `$WZYRM_DATA_DIR/tmp/imports/` (excluded from encrypted backups; `PrepareBackup` and hub startup normalize interrupted `running` batches to `paused`), gates `/api/v1/imports/*` behind `*` owner/admin scope, emits `import.progress` (ephemeral), `import.batch_committed`, and `import.rolled_back` WebSocket events, and adds `wzyrm import discord` + `ls|status|pause|resume|cancel|rollback` with `--dry-run`, `--json`, and env/stdin-only token input.

## [0.4.29] - 2026-12-25

Lossless, uncompressed original-quality X/Twitter and vertical video downloads with automatic size-cap step-down and ranked FxTwitter variant fallback.

### Fixed

- **Uncompressed Original X/Twitter & Vertical Video Downloads:** Replaces the YouTube-oriented `-f` selector (`+ba[ext=m4a]` and raw `[height<=1080]`, which disqualified 4K/1080p/720p portrait X videos and dropped them to tiny `480×852` / ~735 kbps progressive MP4s) with uncapped lossless format sorting (`-f "bv*+ba/b/bv*" -S "res,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a" --merge-output-format mp4`)—downloading full 4K/1080p original streams without transcoding while also fixing portrait clipping on Instagram, TikTok, Bluesky, Reddit, and Vimeo (leaving YouTube selection unchanged).
- **Retry-Only Size-Cap Step-Down & FxTwitter Variant Ranking:** Avoids false downgrades from X's 3–10× inflated `filesize_approx` estimates by stepping down resolution (`1080 → 720 → 480`) only when real file size exceeds the configured download limit; ranks FxTwitter `media.videos[].variants[]` by highest `(bitrate, W×H)` with a 5-minute video fallback timeout; and preserves quoted-tweet and X Article videos without letting quoted `.info.json` overwrite the parent tweet's `LinkEmbed`.

## [0.4.28] - 2026-12-24

Universal real-browser visual capsules for archived web articles—preserving HTML/CSS Grid & Flexbox diagrams, dark/light theme–aware SVGs, CSS color-swatch legends, and client-rendered `<canvas>` / JS charts cleanly offline in both inline expanded cards and Reader, plus discoverable Refresh controls.

### Added

- **Universal Inert Visual Capsules (`wzyrm.visual_bundle.v1`):** Replaces per-site CSS-in-Go emulation with sanitized, offline-durable visual capsules stored as two deduplicated content-addressed blobs per article (`#wzyrm-style-` shared CSS + `#wzyrm-capsules-` bundle in `link_embed_media`, inheriting channel ACLs, trash GC, copy, backup, and handoff). Preserves whole visual units—HTML/CSS Grid & Flexbox architecture diagrams with nested arrow SVGs, CSS-variable / `oklch()` / `color-mix()` / `light-dark()` inline SVGs, CSS `::before` color-swatch legends, and multi-column figures—rendered natively by the browser/WebView inside scriptless `sandbox="allow-same-origin"` frames with a constant zero-network CSP (`default-src 'none'; script-src 'none'`), pre-mount DOM-clobbering guards, stripped `<a href>` navigation, zero-trust `data-wzyrm-asset` binding, and parent `ResizeObserver` sizing.
- **Native 5-Theme Coherence & Upgraded Figure Zoom:** Synchronizes wzyrm's Light/Paper/Mono/Dark/Charcoal and custom themes directly into archived CSS via zero-width-safe recursive CSSOM `@media (prefers-color-scheme)` overrides (`(min-width: 999999px)`), matching `color-scheme`, and detected site theme hooks—eliminating glaring light mats in Dark Mode while keeping CSS Color 4 (`oklch`/`oklab`/`color(srgb)`) dark charts native and adapting single-theme light diagrams cleanly. Adds `Auto` / `Light` / `Dark` appearance overrides (with palette-matched stage backing), unclipped `1.5×` Zoom scrolling, and full shrink-to-fit on wide fixed layouts in `FigureZoomModal`.
- **Optional SSRF-Isolated Headless Browser Capture (`CGO_ENABLED=0`):** Automatically upgrades dynamic `<canvas>` and JS-hydrated chart articles when a local Chromium/Chrome/Edge/Brave binary is available, routing every subresource request through Go's `safeDialContext` via `--remote-debugging-pipe` + CDP `Fetch.enable` with strict HTTP(S) redirect checks and DNS/QUIC/WebRTC egress locks, feeding captured PNGs and dynamic CSSOM rules through the same pure-Go sanitizer (and degrading cleanly to static capsules + honest omissions when unavailable).
- **Inline Card Parity & Discoverable Refresh Controls:** Renders visual capsules identically in both inline expanded Stream cards (`ItemCard`) and `ReaderModal`, and adds a clear labeled **Refresh** button to both the Reader header (responsively preserving Refresh + Close down to `320px`) and inline expanded card actions.

### Fixed

- **Fail-Closed Refresh Preservation:** Refreshing an existing browser-captured or visual-rich article now returns `503 Service Unavailable` and preserves the previous archive byte-for-byte if headless capture is unavailable, times out, hits blocked dependent subresources, or encounters a local blob write failure—while still allowing genuine source edits and ordinary re-archives to succeed cleanly.
- **Saved Figure Highlights, Share-Bar Filtering & Narrow Viewports:** Reopening a saved highlight whose text lives inside a figure automatically switches Reader to saved plain text and restores the exact highlight range; inline article share-button strips are excluded from visual capsules; viewport-height (`vh`/`dvh`) traps on visual subtrees are neutralized; and long inline `<code>` tokens wrap cleanly on narrow viewports.

## [0.4.27] - 2026-12-24

Holistic offline article archiving and Reader rendering for inline SVG graphs and diagrams, HTML tables, math, Mermaid, callouts, disclosures, honest zero-silent-drop omission placeholders, and one-click article refresh for existing saved posts.

### Added

- **Styled Inline SVG Graphs & Diagrams (Pure Go, Zero New Dependencies):** Archives inline `<svg>` charts and diagrams (including external-stylesheet and CSS-variable–styled diagrams like modern technical & agent-authored essays) by resolving same-origin SSRF-guarded `<link rel="stylesheet">` and `<style>` cascades, CSS custom properties (`var(--...)`), `color-mix()`, `light-dark()`, SVG 2 paint-server `currentColor` inheritance, markers, patterns, gradients, masks, clip paths, and dark-only canvas backdrops into strictly allowlisted, XML-escaped, inert `image/svg+xml` blobs served with `Content-Security-Policy: sandbox` and `nosniff`. Filters out decorative UI icons while keeping labeled sparklines, Mermaid SSR labels, and zoomable vector figures in `FigureZoomModal` with Light/Dark mat controls.
- **Zero-Silent-Drop Omission Honesty:** Detects unarchivable interactive `<canvas>`, JS chart mounts, `<iframe>`, `<video>`/`<audio>`, failed/oversized media, and truncated article tails, placing a calm inline omission placeholder at the exact reading position (preserving `<figcaption>` and `<noscript>` fallback prose) plus a quiet Reader completeness summary that appears only when content was omitted. Escapes author-supplied lookalikes so source text cannot spoof warnings, and keeps synthetic omission chrome excluded from `article_text` and exact-quote search matching.
- **Rich Article Blocks & One-Click Refresh (`POST /api/v1/links/{id}/refresh`):** Extracts and renders scrollable GFM tables (including multiline `<br>` cells), KaTeX / MathJax v2 & v3 / MathML equations (with non-currency `$5`/`$10` guards), Mermaid code blocks with bounded zero-dep SVG preview and Source toggle, callouts (`NOTE`/`TIP`/`IMPORTANT`/`WARNING`/`CAUTION`), `<details>`/`<summary>` disclosures (auto-opened on search jumps), footnotes, definition lists, `<picture>`/lazy/`/_next/image` images, and cleaner code blocks without line-number gutter noise. Adds a **Refresh** button in the Reader header to re-archive existing saved links atomically while preserving IDs and retaining verified media on temporary upstream failures.

## [0.4.26] - 2026-12-24

Find co-saved companion files from any local file on your desk inside Quick Find (`Take…`), plus hardened search evidence dispatch, exact offline original delivery, and context-bounded MCP reads.

### Added

- **Find Files Saved With This (`Take…`):** Empty main-window Quick Find now offers an understated **Find files saved with this…** action (completely hidden while searching, browsing, or in floating Quick Find). Choose one local file up to 32 MB to compute its SHA-256 fingerprint locally—never sending paths, filenames, or file bytes—and recover co-saved originals grouped under **Also on this post** via `POST /api/v1/take/lookup` and `POST /api/v1/take/verify`. Includes an isolated, fixed-gain PCM16/PCM24 WAV audition interval (shown only when eligible WAV companions exist, bounded to ≤7.68 MB live buffers), strict same-volume exclusive APFS/native original publication with non-destructive partial reporting and verified `Reveal in Finder`, and byte-verified browser PWA downloads.
- **Context-Bounded MCP & Exact Field Reads (`POST /api/v1/fields/read`):** Adds opt-in `?compact=1` search/list/item projections, an `octet_length`-guarded 4-column exact field reader (`items.body`, `link_embeds.article_text`, `link_embeds.article_markdown`, `attachments.extracted_text`), a fail-closed `LimitReader` CLI body cap, and compact-by-default `wzyrm mcp` with a new `read_field` tool and exact wire-budget framing (eliminating multi-megabyte MCP stdout dumps while keeping exact indexed passages reachable).

### Fixed

- **Exact Search Evidence, Reader Highlighting & Link Lookup Parity:** Binds Quick Find preview, snippet, drag, history, and `Enter` to the exact matched attachment or honest whole-post attribution; stops Reader from dropping indexed clauses or highlighting stray unrelated words (adding **Show saved text that matched** and fixing whitespace-erasing quote matches); stops local audio transcript hits from launching unrelated sibling YouTube URLs; correlates floating Quick Find dispatches by operation and library; removes source-filename stems from Drag Crop; and aligns the browser extension saved-link badge with `POST /api/v1/links/lookup`.
- **Ordered Selection & Native Destination Identity:** Preserves exact Shelf file order and duplicate occurrences before archive grouping, removes `.trim()` from native folder pickers so whitespace-distinct project directories stay distinct, normalizes subsecond UTC token/item expiry to 9 fractional digits with pin exemption inside single-tx `resolveLive`, stops Escape-canceled macOS drags from logging as uses, and removes destructive drag-cache unlinks on hash mismatch.

## [0.4.25] - 2026-12-23

In-place Tailscale Private HTTPS recovery, actionable Anywhere pairing diagnostics, and iPhone / iOS Safari PWA compatibility fixes.

### Fixed

- **Tailscale Private HTTPS & Anywhere Pairing Recovery:** Embedded `tsnet` now picks up newly enabled MagicDNS and HTTPS Certificates in place without requiring a full app restart (while preserving HTTP fallback for custom Headscale), dials reported node IPs while preserving DNS TLS identity, and surfaces distinct plain-English guidance for disabled MagicDNS/HTTPS (with a direct link to Tailscale DNS settings), initial certificate issuance, network/VPN interference, and listener errors. The Add a device modal automatically retries during initial HTTPS setup, keeps usable status on error, and surfaces incoming direct phone pairing requests even when QR verification fails.
- **iPhone & iOS Safari PWA Pairing, Layout & Media:** Fixes fragment pairing links, spent-link retry loops, cookie/session recovery errors, and WebSocket reconnection after Safari background suspension; adds dynamic viewport (`100dvh`), safe-area insets, `16px` touch inputs, `44px` pairing controls, inline video with iPhone fullscreen support, and HEIF support alongside HEIC and MOV.

## [0.4.24] - 2026-12-23

Hardened custom themes foundation, CSS-driven Semantic Grid & audio/media tokens, safe-mode recovery, transactional preview, filesystem hot-reload, and agent-ready theme tooling.

### Added

- **Emergency Theme Recovery & Safe Mode:** Opening the web app with `?safe-theme=1` (or choosing **Open Without Custom Theme** from the desktop tray / `--safe-theme`) boots into built-in Light before cached custom CSS loads, ignores incoming theme sync while recovering, and shows an inline-protected banner with **Restore Previous Theme** (last-known-good), **Use Light on This Device**, and **Reset Theme on All Devices** without deleting theme files.
- **Transactional Settings Import & Isolated Preview:** Importing a `.css` theme now validates before install, renders an isolated sandboxed preview with **Keep** / **Cancel** (zero hub mutations on cancel), requires explicit confirmation before overwriting an existing slug (`409` conflict guard), preserves your active theme until a deletion succeeds, adds **Export CSS**, and renders up to 4 swatches plus descriptions.
- **Filesystem Hot-Reload, Pure-Go Validator & `wzyrm theme` CLI:** Adds a debounced `<DataDir>/themes` filesystem watcher publishing `themes.updated` on valid external editor saves (retaining last-known-good across broken intermediate saves), a pure-Go CSS3-tokenizer validator (`POST /api/v1/themes/validate`) rejecting remote/unsafe URLs and unsafe inline SVGs, `ETag` / `304` revalidation, a dedicated `themes:write` token scope, and `wzyrm theme ls|get|validate|install|apply|reset|rm`.
- **Generated Theme Contract, Static Validator & 8-View Contact Sheet:** Adds `ui/scripts/theme-contract.mjs` (PostCSS + Svelte AST generator & CI `--check` covering 153 public tokens, 5 overrides, and 69 `data-wzyrm-part` hooks), AA-verified Essential & Full starter templates, `ui/scripts/theme-check.mjs` (130-pair composited WCAG AA matrix + resource/safety checks), and `ui/scripts/theme-preview.mjs` (headless 8-view contact sheet + live DOM contrast audit).

### Improved

- **CSS-Driven Semantic Grid, Audio/Media Overlays & Geometry Bridge:** Drives Semantic Grid from `--sg-*` CSS tokens cached once per theme revision (fixing all 20 Dark/Charcoal hover contrast failures and preserving selection rings when `--shadow-toolbar: none`), protects device-pairing QR codes via `--qr-ground`/`--qr-ink`, unifies `--wave-*` audio tokens (wiring `--wave-hover` and clearing waveform canvases for translucent themes), replaces all 37 raw black/white media overlay classes with `--media-badge-*` / `--media-scrim`, bridges Tailwind radii onto the semantic radius scale for crisp `0px` retro/brutalist themes, adds 18 additive `data-wzyrm-part` / `data-wzyrm-kind` hooks, and syncs theme documentation across [UI_DESIGN_GUIDE.md](docs/UI_DESIGN_GUIDE.md), [GETTING_STARTED.md](docs/GETTING_STARTED.md), and `wzyrm.com/docs/`.

### Fixed

- **Theme Runtime Cache & Synchronization Races:** Replaces split `localStorage` keys with atomic hub+library-scoped `ThemeCacheEntry` records, adds monotonic request generation + `AbortController` + connection-revision checks to reject stale same-slug/cross-hub fetches, deduplicates unchanged revisions, distinguishes bootstrap `custom_themes_error` from deletion so read errors never reset shared preferences to Light, fixes escaped-JSON upload limits, and raises Tab Dump drag-grip contrast above `3:1`.

## [0.4.23] - 2026-12-22

Notched compact icon rail mode for the left sidebar and a fix for the persistent resize-divider highlight.

### Added

- **Notched Compact Icon Rail:** Dragging the left sidebar resize divider past its `196px` minimum (`60px` further left with `16px` hysteresis) snaps into a `42px` icon-only rail mirroring the right utility bar. Channels render with their bespoke vector symbols and soft row-wash tints inside an independently scrollable middle section (keeping `Expand` / `Quick Find` pinned at top and `Recently Deleted` / `Add a device` / `Settings` pinned at bottom), with unclipped top-layer hover/keyboard tooltips, full drag-and-drop and right-click symbol picker support, macOS overlay titlebar clearance, and per-library persistence. Drag right past the notch, double-click the divider, click **Expand sidebar**, or toggle **Configure lenses → Compact icon rail** to return to your saved width.

### Fixed

- **Persistent Sidebar Resize Highlight:** Prevents mouse resizing from leaving keyboard focus trapped on the full-height divider (which caused modifier keys like Caps Lock, Shift, Ctrl, Option, Cmd, or Escape to stick a double-bordered blue focus bar on the edge), cancels and rolls back interrupted drags (`Escape`, `pointercancel`, `lostpointercapture`, blur, or secondary clicks), and draws a single restrained `1px` accent hairline on genuine `Tab` focus.

## [0.4.22] - 2026-12-22

Buttery Retina gallery resizing, broad UI and backend responsiveness gains, and collapsible sidebar channels for threads.

### Added

- **Collapsible Channels with Threads:** Channels containing threads now show an aligned disclosure chevron in the sidebar (with optional right-click **Collapse/Expand threads** and keyboard `ArrowLeft`/`ArrowRight` folding) that persists per library, auto-reveals when navigating to a thread, preserves multi-selection and drag-and-drop targets while folded, and animates thread lists with reversible compositor-only `transform` and `opacity` micro-motion.

### Improved

- **Zero-Flash Retina Gallery Resizing & Scrolling:** Freezes mounted gallery bitmaps during live window resizing and fast flings, pre-decodes sharper crops off-DOM once settled, synchronizes `ResizeObserver` sizing with scroll anchors across drag reversals, and isolates desktop sidebar drag width—eliminating tile flashing, forced layouts, and re-render glitches while resizing.
- **Faster Semantic Grid, Quick Find, Audio & Startup:** Uses live compositor scaling for Semantic Grid zoom (restoring crisp 1:1 cells and territory contours at rest), defers offscreen Quick Find thumbnails and secondary modals/views off the initial bundle (`-73 KiB` gzipped), scales audio waveforms cleanly during live resize, suspends background status polling while hidden, adds `304` weak-ETag revalidation for cached video sprites, and speeds up SQLite `ListTags` queries via the covering index.

## [0.4.21] - 2026-12-21

Ableton-inspired channel & category vector symbols, optional soft row-wash tints, and an inline-flip right-click symbol picker across all themes.

### Added

- **Bespoke Channel & Category Symbols:** Replaces `#` channel prefixes across the sidebar, workspace header, destination pickers, Quick Find, Quick Capture, and Merge Channels with a curated set of 40 bespoke `16×16` vector SVG symbols (Audio & Studio, Visual & Media, Reading & Notes, Code & Systems, Structure & Archive) plus understated default symbols for newly created channels (`Chamfered Slot`), Scratchpad, and categories (`Arch Folder`).
- **Inline-Flip Symbol Picker & Optional Soft Row Wash:** Right-clicking any channel or category opens a compact context menu with a 6-slot Quick Symbol strip (default/no-symbol slot + 5 recent symbols), an optional 7-hue soft row-wash tint strip (`Amber`, `Coral`, `Sage`, `Teal`, `Sky`, `Violet`, `Rose` + monochrome default) tuned across all 5 built-in themes (`Light`, `Paper`, `Mono`, `Dark`, `Charcoal`), and `Symbol…` that morphs in-place into the full keyboard-navigable 40-symbol picker with search and **No symbol** reset (preserving your row tint).
- **Persistence & Live Multi-Device Sync:** Adds migration-safe `icon` and `tint` columns to categories and `tint` to channels with independent clearable `PATCH` semantics, channel merge support, and real-time `channel.updated` / `categories.updated` WebSocket sync.

## [0.4.20] - 2026-12-21

End-to-end attachment/file renaming plus the final Wave 4 UX & data-safety reliability pass (completing 91/91 audited UX fixes across Waves 1–4).

### Added

- **Attachment / File Renaming:** Right-click any saved file and choose **Rename file…** (pre-selecting only the stem so typing preserves the extension) or click the inline pencil in Inspector across Stream, Grid, Files, Audio, Pinned, Thread, Semantic Grid, Shelf, and detached Shelf. `PATCH /api/v1/attachments/{id}` validates filenames (trimmed, ≤240 UTF-8 bytes, no path/control chars), atomically updates SQLite, FTS/file-type metadata, replay events, and `views/` mirror symlinks (rolling back mirror changes on DB failure) without touching linked originals or SHA-256 blobs, syncs live across Lightbox, Float, Quick Find, and open windows, updates downloads and `wzyrm export`, and retires stale desktop drag-cache copies while protecting active native drags.

### Fixed

- **Version-Guarded Saved View, Post & Attachment Deletions (`UX-086`, `UX-087`, `UX-088`):** Enforces sequence checks (`409` on stale state) on saved-view, post, and attachment deletions so stale windows or delayed clicks cannot erase concurrently modified work.
- **Targeted Retry for Pin & Tag Failures (`UX-029`, `UX-050`, `UX-089`, `UX-090`):** Retries failed pin toggles, post tag edits, and Tab Dump tag changes directly against their original targets without losing other unsaved changes.
- **Settings, Shortcuts, Routing Rules & Backup Focus (`UX-073`, `UX-074`, `UX-075`, `UX-076`, `UX-077`, `UX-091`):** Serializes shortcut binding updates and reverts to confirmed hub bindings on error, keeps routing rules current with explicit error feedback on create/delete failure, preserves focus through Backup review recalculations, and advances `Tab` in document order from focused modal headings.
- **Navigation, Focus, Selection, Mobile & Quick Find (`UX-034`, `UX-043`, `UX-063`, `UX-072`, `UX-080`, `UX-081`, `UX-082`, `UX-083`, `UX-084`, `UX-085`):** Prevents dragging across a Tab Dump title from hijacking text selection, restores exact stream reading positions across channel/history navigation, scopes `Select All` to focused Files/Grid collections, shows attachment checkboxes on touch screens before first tap, consistently selects newly created channels on mobile, keeps focus across date-picker resizes, Trash cancellations, and Inspector drawer transitions, fixes menu keyboard routing, and supports retrying failed Quick Find queries.

## [0.4.19] - 2026-12-21

UX & keyboard reliability pass (Wave 3) — fixes mobile sidebar modal focus and touch Tab Dump hit-testing, hardens Undo/drag/sample-region/saved-view concurrency, persists Files filters in saved views, and refines keyboard focus across drawers, Files, Audio, Semantic Grid, and custom shortcuts.

### Fixed

- **Mobile Sidebar Modal Isolation & Touch Tab Dump Safety (`UX-078`, `UX-079`):** Makes the narrow-viewport channel sidebar truly modal (`inert` workspace, shielded keyboard/paste/Shelf/history routing) so typing or pasting while the sidebar is open can never post to the hidden composer, and makes Tab Dump list actions visible with proper touch hit targets (while ignoring invisible desktop hover controls) so tapping blank row space never deletes a tab.
- **Undo, Drag & Thread Drop Safety (`UX-056`, `UX-057`, `UX-058`, `UX-064`):** Guards Undo against later edits and channel moves within the same SQLite transaction, routes external drops onto the active thread when a Thread drawer is open, and routes workspace drags onto the Shelf exactly once without creating duplicate tiles.
- **Tab Dump Filtering, Batch Restore & Saved Views (`UX-065`, `UX-066`, `UX-067`, `UX-068`, `UX-069`):** Scopes Tab Dump selection and bulk actions to visible filtered rows with version-checked exact-batch Undo/retry, PATCHes only modified saved-view fields while keeping in-flight new/edit forms open across updates, and persists Files filename/extension filters (including *No extension*) inside saved views.
- **Keyboard Focus, Shortcuts, Selection & Live Edits (`UX-009`, `UX-010`, `UX-013`, `UX-015`, `UX-016`, `UX-021`, `UX-022`, `UX-024`, `UX-027`, `UX-032`, `UX-041`, `UX-042`, `UX-051`, `UX-052`, `UX-060`, `UX-061`, `UX-062`, `UX-070`, `UX-071`):** Gives explicitly assigned custom shortcuts precedence over Inspector and history aliases, round-trips literal `+` and `Shift+Space` in the shortcut recorder, keeps failed channel/view/category creation forms open for retry, pages through long threads and Pinned lists without clobbering live edits, preserves newer sample region drafts across slow saves, selects attachment ranges in display order, preserves keyboard focus while filtering Files and comparing Audio tracks, lets nested Semantic Grid buttons handle their own activation keys, and resolves `I` / `Shift+S` / `Space` from the focused Pinned or Around-this-time drawer row.

## [0.4.18] - 2026-12-21

UX & data-safety reliability pass (Wave 2) — guards Trash purges and Undo restores with version checks, protects multi-tab and failed-transfer drafts, eliminates accidental Enter submissions and stale Quick Find jumps, and fixes keyboard focus across overlays, threads, and media controls.

### Fixed

- **Version-Guarded Trash Purges & Undo Restores (`UX-031`, `UX-035`):** Ties permanent deletions and Undo/Trash restores to exact deletion timestamps verified inside the SQLite transaction (`409` on stale state), preventing a delayed purge or stale Undo toast from erasing newer Trash items or restoring a superseded deletion from another device.
- **Draft & Failed-Transfer Safety (`UX-012`, `UX-036`, `UX-037`, `UX-039`, `UX-046`, `UX-047`, `UX-055`):** Prevents a stale browser tab from deleting a newer tab's draft on send, warns with **Copy text** and unload protection when drafts hit the storage limit or fail to save, consumes one-time composer destinations immediately at send time, keeps corrected captions synced inside IndexedDB transfers across reloads, Transfers previews, destination changes, Restore, Discard, and Retry.
- **Accidental Send & Quick Find Focus Guards (`UX-038`, `UX-044`, `UX-053`, `UX-054`, `UX-059`):** Consumes held/repeated `Enter` across channel/destination pickers so selecting a destination never immediately submits a draft, isolates Shelf destination search from `Shift+Enter` reference submission, and cancels queued or in-flight Quick Find jumps whenever you type a new query, open a filter menu, focus Pin view, or interact elsewhere.
- **Overlay, Panel, Thread & Media Keyboard Focus (`UX-019`, `UX-020`, `UX-025`, `UX-026`, `UX-028`, `UX-033`, `UX-040`, `UX-045`, `UX-048`, `UX-049`):** Keeps keyboard/mouse Back behind active menus and dialogs, stops Shelf `Escape` from firing underneath Quick Find or Settings, delegates `Tab` cleanly into Quick Find filter menus and nested Reader figure dialogs, moves focus into responsive Inspector drawers, targets the focused Thread reply for `Space` / `Shift+S` / `I`, honors keyboard focus over hovered thumbnails and preserves `Space` play/pause on focused inline videos, includes marquee-selected notes in `Shift+S` Keep on Shelf, and stops untouched inline channel renames from altering custom slugs.

### Improved

- **GitHub-Hosted macOS Installer & Streamlined Mac Setup:** Moves canonical `install.sh` to the repository root, automatically stamps and publishes `install.sh` alongside `SHA256SUMS.txt` on every GitHub Release (`curl -fsSL https://github.com/user1303836/wzyrm/releases/latest/download/install.sh | sh`), and simplifies the macOS download view on `wzyrm.com` to a single copyable command.

## [0.4.17] - 2026-12-21

UX & keyboard reliability pass (Wave 1) — protects native text editing and IME across all editors, hardens note-editing and Quick Capture recovery, and prevents accidental destructive confirmations.

### Fixed

- **Text Editing, Cursor & macOS Shortcut Protection (`UX-001`, `UX-002`, `UX-003`, `UX-005`, `UX-014`):** Guards global history navigation (`Option+Left/Right`), Quick Capture destination cycling (`Option+Up/Down`, `Option+Shift+Up/Down`), Quick Find file stepping, Files/Audio/Shelf/Destination search navigation, and macOS Control editing commands (`Control+K/F/D/J/N/P`) so text fields, rich editors, and ARIA textboxes keep native word movement, selection, and editing untouched.
- **IME Composition Safety (`UX-006`):** Recognizes `keyCode 229` and `Process` IME confirmation/cancellation boundaries across main & reply composers, Quick Capture, Quick Find, tag inputs, and layer dismissal so confirming an IME candidate never prematurely submits an unfinished post or dismisses an overlay.
- **Safe Note Editing & Multi-Device Conflict Protection (`UX-004`, `UX-007`, `UX-011`):** Serializes Inspector note saves so edits typed during a slow save are never overwritten by the older response, retains failed edits per note with **Retry save** recovery even after closing Inspector, refreshes untouched notes on live WebSocket updates, and protects dirty drafts with an explicit conflict prompt backed by transactional `expected_body` (`409`) checks.
- **Quick Capture Failure Isolation & Retry (`UX-017`, `UX-018`):** Keeps failed Quick Captures isolated from newer drafts and destinations so a delayed error never merges old files into another channel's post, and preserves transfer identity when retrying a corrected text draft.
- **Shortcut Persistence, Control Activation & Merge Confirmation Safety (`UX-008`, `UX-023`, `UX-030`):** Persists explicitly unbound shortcuts across reloads, keeps bare `Enter`/`Space` activating focused buttons even when custom shortcuts are bound, focuses **Back** on the irreversible channel-merge confirmation step, and rejects key-repeat `Enter` across the review transition.

## [0.4.16] - 2026-12-21

Nested Markdown code fences and nested message lists.

### Fixed

- **Nested Fenced Code Blocks in Markdown Notes:** Preserves inner ```` ``` ```` and tagged code blocks (such as ```` ```json ```` or ```` ```md ````) inside outer Markdown, text, and untagged code fences instead of prematurely closing the outer block and shattering the post into fragments. Applies consistently across full stream cards, compact Grid previews, Reader/inline article formatting, and backend tag, URL, and article-image extraction so links and `#tags` inside nested code blocks stay untouched.
- **Nested Lists in Messages:** Preserves multi-level indented bullet and numbered lists inside regular messages (including inline `#tag` detection in nested items and distinct nested bullet markers) while keeping equally-indented lists flat.

## [0.4.15] - 2026-12-20

macOS packaging, inside-out sidecar signing, hardened Terminal installer, and clearer Mac download & first-launch experience.

### Fixed

- **macOS Minimum OS & Inside-Out Bundle Sealing:** Aligns `wzyrm.app`'s `LSMinimumSystemVersion` to `13.0` to match the bundled Go `wzyrmd` hub (eliminating the macOS 12/13 metadata mismatch), signs the bundled `wzyrmd` sidecar separately with its own stable identifier (`io.wzyrm.desktop.wzyrmd`) and zero stray microphone entitlement before sealing the outer `wzyrm.app` bundle, pins `@tauri-apps/cli` `2.13.1`, and upgrades CI macOS release verification (`scripts/verify_macos_release.py`) to validate quarantined DMG copies, updater payloads, bundle integrity, and altered-resource negative controls.
- **Hardened Zero-Quarantine macOS Terminal Installer (`https://wzyrm.com/install.sh`):** Verifies downloads against both pinned per-architecture SHA-256 digests and `SHA256SUMS.txt` over HTTPS, supports modern `diskutil image attach` (with quiet `hdiutil` fallback across macOS 13–27), refuses to overwrite running executables or symlinks, prevents silent downgrades, supports non-admin `~/Applications` installs, and rolls back cleanly on any failure.

### Improved

- **Clearer macOS Download & First-Launch Flow (`wzyrm.com`, `README.md`, `docs/GETTING_STARTED.md`):** Leads the `wzyrm.com` Download modal and Mac docs with the 1-click inspectable Terminal installer (`curl -fsSL https://wzyrm.com/install.sh | sh`), keeps direct Apple Silicon / Intel `.dmg` links and local browser SHA-256 verification right alongside it, clearly explains what to do when macOS shows no **Open Anyway** button in Privacy & Security, and adds strict CSP / security headers (`site/public/_headers`) across `wzyrm.com`.

## [0.4.14] - 2026-12-20

Zero-link Tailscale pairing for second computers — automatic tailnet hub discovery, automatic Wi-Fi → Tailscale upgrades, and short hub address + 6-digit code fallback with mandatory owner approval.

### Added

- **Automatic Tailscale Hub Discovery & 1-Click Approval:** Opening **Connect Existing Hub** on a second Mac or PC automatically discovers your online wzyrm hubs over Tailscale alongside Local Wi-Fi (including on brand-new installs before starting a local hub via native desktop discovery). Click **Connect** to trigger a matching 6-digit **Approve / Deny** prompt on your hub showing the requester's Tailscale identity—no copying or messaging secret pairing links across devices.
- **Automatic Local Wi-Fi → Tailscale Upgrade:** Pairing a laptop over Local Wi-Fi automatically verifies and upgrades the connection to your hub's private HTTPS Tailscale address after approval (strictly matching `library_id`), so it keeps working seamlessly away from home.
- **Short Hub Address, 6-Digit Code & Request-Access Fallback:** Keeps QR scanning for phones in **Add a device** and adds a dedicated **Another Mac or PC** section displaying your short Tailscale address and tabular 6-digit pairing code (with **Copy pairing link** preserved as a fallback). Entering a plain hub address in the desktop app or visiting it in a browser lets you click **Request access** or pair with the 6-digit code, protected by atomic per-IP rate limiting, 5-attempt session invalidation, cryptographic claim-token rotation, and explicit owner approval.

### Improved

- **Pairing Modal Polish & Mobile Responsiveness:** Fits both **Add a device** views comfortably on compact `1024×700` laptops without clipping, displays accurate transport icons and spacing on approval prompts, submits 6-digit codes cleanly on `Enter`, surfaces inline error alerts without scrolling, wraps long hub names cleanly on narrow mobile screens, and ensures the browser pairing landing page scrolls smoothly when mobile keyboards open.

## [0.4.13] - 2026-12-19

Comprehensive visual, UX, media, sync, and security polish release addressing 70 verified findings across Stream, Grid, Semantic Grid, Channel Merge, Trash, Search, Audio/Video tools, and macOS storage.

### Fixed

- **Safe Menus, Thread Replies & Drag-to-Channel:** Prevents the narrow-window **Move** submenu from opening directly under the pointer, ensures clicking nested reply counts targets that reply thread, opens Quick Find thread hits with clear thread context instead of hijacking the channel composer, keeps sidebar edge-scrolling from shifting a visible thread out from under a stationary file drag, and stops grouped hover toolbars from intercepting gallery checkboxes or covering post text.
- **Transparent SVG Diagrams & Sharp Media Grids:** Adds readable light mats behind transparent black-ink SVGs across Stream, Lightbox, and Semantic Grid (all five themes), upgrades high-zoom Grid panorama thumbnails for Retina clarity, fits compact Justified filenames/controls to packed tile bounds, and keeps small `.psd` staging previews identifiable.
- **Semantic Grid Framing & Compact Readability:** Keeps edge selections visible when stepping zoom with details open, docks details cleanly on compact desktop widths, draws affinity lines behind tiles so captions stay clear, fits overview cluster labels and compact stack badges cleanly on phones, and keeps Shelf markers clear of durations and filenames.
- **Channel Merge, Trash, Shelf & Quick Capture:** Refreshes live merge counts before confirmation, fits phone merge summaries cleanly, prevents long channel names from pushing **Save** off the Shelf popover, shows distinguishing filenames in Trash permanent-delete prompts (dismissing prompts if another window restores the post and suppressing spurious transfer toasts on restore), keeps Quick Capture save confirmations and channel pickers unclipped at compact sizes, and preserves full offline warnings and audio loop cut ranges on narrow screens.
- **Audio, Video, Public Shares, Tab Dumps & Search:** Enables playable AIFF previews and full distinguishing filenames on public shares, removes revoked/expired shares cleanly from Settings, keeps Audio Browser stop controls accessible when a looping sample is filtered out, preserves sub-second loop/clip intervals and accurate WAV export metadata on WebM voice memo slices, recovers Sample Editor after transient AudioWorklet failures, keeps remaining Tab Dump counts consistent across Stream, Quick Find, Inspector, Grid, Around Time, and Semantic Grid, and hardens search/FTS5 parsing for incomplete qualifiers, non-breaking spaces, and Unicode names.
- **macOS Storage, Sync, Backup, Handoff & Scoped Access:** Excludes macOS internal and hidden APFS system mounts (such as `Recovery`) from external storage suggestions, enforces live channel read grants on shared blobs and post copies after channel merges, routes in-flight download progress to merged channels, verifies cached article figures during Handoff and makes omitted backup figures retryable after restore, hardens Reader figure/SVG/AIFF/AVIF validation, preserves distinct NFC/NFD Unicode filenames on export, and keeps CLI previews valid UTF-8.

## [0.4.12] - 2026-12-19

Multi-channel merge, 36 supported media sources + universal direct-file downloads, inline cached article figures, Semantic Grid & video hover polish, and a redesigned What's New update sheet.

### Added

- **Multi-Channel Merge:** Select two or more channels in the sidebar (`Cmd/Ctrl`-click or `Shift`-click) and right-click **Merge channels…** to consolidate them into a new or existing channel name with an explicit preview and confirmation dialog. Runs atomically in a single SQLite transaction preserving chronological order, threads, replies, pins, post references, Trash restores, unsent drafts & voice memos, Shelf items, and `views/` symlinks—plus persistent `channel_redirects` tombstones so simultaneous or offline writes from other devices, `wzyrm watch`, CLI, MCP, and extensions land safely in the merged channel with zero data loss.
- **36 Supported Media Platforms & Universal Direct-File Downloads:** Expands auto-download coverage from 12 to 36 sources (adding Kick, arXiv, Discord, Imgur, Internet Archive, Streamable, Freesound, Apple Podcasts, Cosmos, Behance, ArtStation, Flickr, Tumblr, Wikimedia Commons, Substack, BandLab, Bilibili, Medal.tv, Facebook, Mastodon, Google Drive, Dropbox, OpenReview, and Hugging Face Papers) alongside universal direct-file auto-download for 24 image, audio (including seekable browser playback for AIFF while keeping the original file), video, PDF/EPUB, MIDI, PSD, and font formats. Settings now groups all 36 sources into five collapsible, searchable categories with an independent **Direct file links** toggle.
- **Inline Cached Article Figures:** Downloads inline images from saved articles (such as essays and diagrams) locally into the hub's blob store without cluttering your Media or Grid lenses, renders them inline in both expanded link embeds and Reader with dark-mode diagram backing and click-to-zoom, and retroactively caches already-saved articles on open.

### Improved

- **Semantic Grid Craft & Multi-Item Discovery:** Eliminates zoomed bitmap blur with crisp screen-space geometry (`3.8×+` sharp text, `1px` borders, and progressive high-res image upgrades), insets cluster territory contours cleanly with zero overlapping edges, fixes dark-mode selection surfaces and viewport focus rings, smoothly reframes tiles when opening the inspector, adds multi-item card stacks & full attachment galleries in the inspector, and promotes **Jump to post** to the primary inspector action and top of the Semantic context menu without increasing menu height.
- **Readable Update Patch Notes:** Replaces the raw scrollable text box in **Settings → Updates** with a structured **What's new** sheet featuring grouped headings, formatted bullets, inline code styling, safe links, expand/collapse controls, and sticky install actions.
- **Private Stash Copy & Mobile Homepage:** Updates product copy across the app, docs, and `wzyrm.com` from `"inbox"` to **"private stash"** and places the interactive preview above the fold on mobile.

### Fixed

- **Regular Grid Video Hover Sharpness:** Upgrades hover-scrub sprite sheets (`_sprite_v3.jpg`) so portrait, landscape, and rotated videos stay sharp with exact aspect ratios on hover instead of blurring or stretching.
- **Semantic Grid Edge Context Menus:** Switches the semantic viewport to `overflow: clip` so right-clicking partially offscreen tiles no longer triggers ghost scroll events that dismiss the context menu.

## [0.4.11] - 2026-12-19

Universal article extraction & inline/Reader formatting overhaul (including retroactive recovery for already-saved plain-text embeds) plus automated CI macOS Gatekeeper package verification.

### Improved

- **Universal Article Extraction (`internal/unfurl/readability.go`, `unfurl.go`):** Preserves blank-line `\n\n` paragraph breaks in both `article_markdown` and `article_text`, deduplicates repeated leading titles/headings (including after cover images), fixes line-wrapped syntax highlighters (Astro/Expressive Code) and language labels (Next.js), handles legacy Windows-1252 punctuation inside UTF-8 essays, and speeds up nested-section scoring ~5×.
- **Editorial Inline Embeds, Reader & Retroactive Legacy Recovery (`ui/src/lib/article.ts`, `ItemCard.svelte`, `ReaderModal.svelte`, `RichText.svelte`, `TabDumpView.svelte`):** Unifies expanded inline link cards, `ReaderModal`, and `TabDumpView` onto one shared structured Markdown formatter. Expanded link cards flow across the full card width below a compact header (`Collapse · Reader · Copy text`) with crisp headings, paragraph rhythm, bold, links, lists, blockquotes, and syntax-highlighted code blocks, retroactively recover paragraph/heading rhythm on already-saved flat plain-text embeds, and preserve exact line breaks and quoted blockquotes on social posts.
- **Automated macOS Release Gatekeeper Checks (`scripts/verify-macos-release.sh`, `.github/workflows/release.yml`):** Verifies every built macOS `.dmg` and `.app.tar.gz` archive before publication (bundle ID, version, CPU arch for both desktop & `wzyrmd`, strict `codesign`, and `gktool scan` on a quarantined copy).

## [0.4.10] - 2026-12-18

Silent automatic media-tool provisioning (`yt-dlp`, `ffmpeg`, and managed **Deno `v2.9.9`**) plus Windows 10/11 YouTube download resilience and invisible-plumbing UX.

### Added

- **Silent Background & Just-in-Time Media Tool Provisioning (`internal/tools/deno.go`, `internal/api/media_tools.go`, `cmd/wzyrmd/main.go`):** Automatically provisions any missing media tools (`yt-dlp`, `ffmpeg`/`ffprobe`, and pinned SHA-256 verified **Deno `v2.9.9`** when no supported system JS runtime is present) silently in the background after hub startup—covering both brand-new installs and existing upgrades without delaying `/api/v1/health`. Also wires a unified `POST /api/v1/tools/media/install` endpoint and seamless just-in-time setup inside the link-download worker if a user pastes a link before startup provisioning finishes or after coming back online.

### Fixed

- **Windows 10/11 & Fresh-Install YouTube Downloads (`internal/xdl/worker.go`, `internal/tools/deno.go`):** Fixes `Requested format is not available. Use --list-formats for a list of available formats` on fresh Windows machines by fixing `.exe` JS runtime discovery (`<dataDir>/bin/deno.exe`, `%USERPROFILE%\.deno\bin\deno.exe`, `%USERPROFILE%\.bun\bin\bun.exe`, `%ProgramFiles%\nodejs\node.exe`), validating runtime versions (`Deno >= 2`, `Node >= 20`, `Bun >= 1`), passing `--remote-components ejs:github` + `--js-runtimes`, adding a resilient `android_vr,web` format/client retry, automatically updating older/stale managed `yt-dlp` binaries (including pre-2025.11 unknown-option upgrades), and translating raw CLI failures into plain English.
- **Zero-Jargon Media Saving UX (`ui/src/lib/downloads.ts`, `ItemCard.svelte`, `OnboardingModal.svelte`, `SettingsModal.svelte`, `App.svelte`):** Removes the `"Install yt-dlp"` onboarding nag and raw tool jargon from normal user flows; displays calm inline `"Preparing media saving…"` → `"Saving YouTube video…"` progress and plain-English failure chips with one-click **Retry** (`POST /api/v1/items/{id}/retry-media`).

## [0.4.9] - 2026-12-18

Fixes Windows local hub auto-start failure (`error sending request for url (http://127.0.0.1:7433/api/v1/health)`), eliminates the spurious Windows Defender Firewall prompt on loopback-only startup, and polishes Connect Your Hub startup diagnostics across Windows, macOS, and Linux.

### Fixed

- **Windows Local Hub Auto-Start (`desktop/src-tauri/src/hub.rs`):** Fixed a Winsock loopback race where connecting to a closed `127.0.0.1:7433` port retries SYN packets for ~2.0s before `WSAECONNREFUSED`, tripping the 1.5s outer health-probe timeout (`is_connect() == false`) and aborting before ever spawning `wzyrmd.exe`. Uses a 600ms connector timeout (within a 2.5s request timeout and `no_proxy()`), extends post-spawn readiness polling to 25s for slow first-run Windows Defender scans while failing fast with exit codes + fresh `wzyrmd.log` tails on early exits, reuses an in-flight managed child on repeated clicks, adds `USERPROFILE` fallback + Windows `\\?\` prefix stripping, and replaces all raw `reqwest` errors with plain-English copy.
- **No Spurious Windows Firewall Prompt & Faster `/api/v1/health` Startup (`internal/discovery/mdns.go`, `cmd/wzyrmd/main.go`, `internal/api/lan.go`):** Made mDNS multicast (`224.0.0.251:5353`) bind lazily only when Local Wi-Fi sharing is enabled or a LAN scan is requested (zero UDP sockets on loopback-only startup), and starts `httpSrv.Serve(ln)` before LAN/Tailscale initialization so `/api/v1/health` responds immediately.
- **Connect Your Hub Onboarding & Local Error UX (`ui/src/lib/localHub.ts`, `OnboardingModal.svelte`, `App.svelte`, `api.ts`):** Handles Tauri string rejections, shows calm `"Starting local hub…"` progress (with a gentle cold-start reassurance after 3.5s) instead of falsely showing `"Local hub is stopped."`, guards against stale probe races and re-entry, retries brief post-start status hiccups, displays plain-English loopback errors + `"Show log in Explorer/Finder"`, and syncs automatically when WebSocket reconnects.

## [0.4.8] - 2026-12-18

Focused macOS packaging & first-launch fix — eliminates the broken linker-only bundle signature (`"wzyrm" is damaged`) and adds the zero-quarantine `https://wzyrm.com/install.sh` one-line installer.

### Fixed

- **Valid macOS Bundle Code Signatures (`APPLE_SIGNING_IDENTITY="-"` fallback + CI verification):** Explicitly ad-hoc signs the `wzyrmd` sidecar and `wzyrm.app` bundle inside-out with `Entitlements.plist` and hardened runtime when no Developer ID certificate is configured, verified by `codesign --verify --deep --strict` in CI. Seals `Info.plist`, `_CodeSignature/CodeResources`, and microphone entitlements so browser-downloaded `.dmg` builds no longer fail bundle validation as `"damaged"` (and instead show the standard macOS **System Settings → Privacy & Security → Open Anyway** prompt).
- **Zero-Quarantine macOS One-Line Installer (`https://wzyrm.com/install.sh`):** Downloads the latest official GitHub Release `.dmg` for Apple Silicon or Intel (including Rosetta detection), verifies its SHA-256 against `SHA256SUMS.txt`, and installs `/Applications/wzyrm.app` without browser quarantine flags. Updated the `wzyrm.com` Download dialog, `/docs/#first-launch`, and `README.md`.

## [0.4.7] - 2026-12-18

**Semantic Grids** (`Stream | Grid | Semantic`) — a 100% local, zero-LLM spatial map of every channel, lens, thread, and search query, paired with refreshed Wyrm icons across desktop, web, mobile, and browser extensions.

### Added

- **Local Multi-Modal Semantic Grid Engine (`internal/semantic/`, `GET /api/v1/semantic-grid`):** Clusters and lays out notes, links, code snippets, images, video, audio samples, and files onto a deterministic 2D semantic territory map with zero cloud calls or embedded LLMs. Combines local TF-IDF unigrams/bigrams, tags, CIELAB dominant color palettes, perceptual hashes (dHash/pHash), and audio BPM/key/Camelot cues via sparse k-NN spectral embedding, k-means++, exact cycle-canceling Laguerre Power Diagram territory partitioning, per-island Jonker-Volgenant linear assignment, and 8-neighbor 2-opt refinement (~23 ms for 500 items cold, ~97 µs cached). Supports both **Meaning** and **Color** (`mode=color`) perspectives with bounded 64-entry auth- and mutation-scoped caching.
- **Full-Bleed `wzyrm`-Native Semantic Canvas (`Stream | Grid | Semantic`):** Adds a third `Semantic` workspace mode alongside `Stream` and `Grid` with a compact top topic-chip strip, inline `Filter map…`, `Meaning | Color` toggle, `1× / 2× / 3× / Fit` adaptive LOD zoom, archival low-chroma territory washes with closed SVG cluster contours (legible across Light, Charcoal, Warm, Twilight, and Mono themes), border-docked curved spatial affinity arcs, collapsible Detail Card with top similar neighbors, inline audio waveform previews, native drag-out, one-click cluster-to-Shelf / Select actions, keyboard arrow navigation, per-channel + **Saved Views** (`view_mode="semantic"`) persistence, live WebSocket refresh, and graceful `404` fallback on older hubs.

### Changed

- **Refreshed Wyrm Brand Icons & README:** Updated desktop (macOS/Windows/Linux/tray), PWA, browser extension, Raycast, and Android icons to the unified Wyrm mark and refreshed `README.md` with updated light/dark previews.
- **Release & Website Sync Guardrails:** Updated `scripts/bump-version.sh`, `AGENTS.md`, and `docs/RELEASING.md` so every release bumps `site/package.json` and syncs the `wzyrm.com` fallback release catalog and asset sizes immediately after GitHub Release publication.

## [0.4.6] - 2026-12-17

Direct **Drag-to-Thread** from Shelf, Grid, and Stream, OS-style **Grid rubber-band marquee drag-select**, a completely overhauled **Shelf** dock & inspector, and major **240 Hz frame-budget virtualization & responsiveness** wins.

### Added

- **Drag to Threads from Shelf, Grid & Stream (`POST /api/v1/channels/{id}/items/copy`):** Drag the Shelf handle, an individual Shelf thumbnail, a Grid tile or multi-selection, or a Stream post/attachment straight onto any sidebar thread, open reply drawer, or channel. The hub creates ordered independent posts in one transaction while reusing existing content-addressed blobs on disk (zero byte duplication, zero original re-uploads, originals stay intact in their source channels, 1-click **Undo**, plus **Add to Thread** in the selection bar). Named threads are directly discoverable for external agents via `wzyrm --json thread ls <channel>`, `wzyrm --json ls <channel> --thread <name> --paths`, and MCP `get_channel_items`.
- **OS-Style Grid Rubber-Band Marquee Drag-Select:** Drag from Grid gaps, margins, date headers, or empty space (plus `Option/Alt`-drag over tiles in Tight mode) to rubber-band select across rows with live per-frame updates, `Shift` add, `Cmd/Ctrl` toggle, `Escape` cancel, proportional edge auto-scroll, and instant drag-to-thread/shelf carrying of the full selection.
- **Overhauled Shelf Dock, Inspector & Floating Panel:** Redesigned into a clean 70 px floating dock (`:: Shelf N · size`, edge-faded wheel-scrollable filmstrip, non-shifting hover preview cards, `Browse`, primary **`Send →`**, `···`, collapse), a draggable 3-thumbnail fanned collapsed stack, a full searchable Grid/List Shelf Inspector with media type filters (`Images · Video · Audio · Links · Notes · Files`), real audio waveform peaks, subset selection, `Send →` channel/thread picker, `Shift+S` quick-collect (`Cmd/Ctrl+Shift+S` in Quick Find), subtle on-Shelf Grid/Stream badges, drop-onto-Shelf everywhere, 50-operation multi-window Undo with cross-window lock serialization, and an elevated floating Shelf window.

### Changed

- **240 Hz Frame-Budget Virtualization & Responsiveness:** Windowed Stream (`StreamWindow.svelte`, 213k → ~4k DOM nodes on 1,000 posts) and Grid (`MediaGrid.svelte`, cutting Grid zoom scrub p95 by **98.7%** from `471 ms → 6.0 ms`, Stream resize by **95.8%**, Grid resize by **92.3%**, Grid selection by **74.7%** to `3.23 ms` p95, and channel/lens switches by **56%**), eliminated forced layouts in Quick Find (`12 → 0`) and during drag/marquee hit-testing (`0` DOM point queries, 1-frame drag preview settle, desktop edge-handoff preserving native OS drag-out), removed eager whole-shelf drag prewarming, and halved Go hub thumbnail/preview handler allocations.

## [0.4.5] - 2026-12-17

Sidebar **Field Tiles** redesign, zero-dependency Discord-style Markdown with 23-language syntax-highlighted code blocks, and resilient Audio/Files compatibility + automatic stale local sidecar recovery.

### Added

- **Sidebar Field Tiles Redesign:** Replaces the plain vertical smart-lens stack with a full-width **Everything** anchor tile (showing abbreviated library totals) above a tactile 3×2 tile grid (**Devices · Media · Audio** / **Links · Files · Pinned**) across all 5 built-in themes and touch drawers — preserving unread device-arrival dots without shifting tile positions, honoring saved lens ordering/visibility, and exposing nested `data-wzyrm-part="lenses"` / `data-lens` custom-theme hooks.
- **Discord-Style Markdown & 23-Language Syntax-Highlighted Code Blocks:** Notes, replies, pins, file details, Quick Find previews, and compact Grid note tiles now unobtrusively render inline code, fenced backtick/tilde code blocks with 23 language lexers + 1-click **Copy** button, `>` / `>>>` blockquotes, bold/italic/underline/strikethrough (preserving `snake_case` & filenames), interactive `||spoilers||`, `# ` headings (keeping `#tags` intact), lists & task checkboxes, `-# ` subtext, dividers, and safe `[label](url)` links (including sanitized desktop `mailto:` validation). Quick Find jumps into matches inside code snippets, while the hub skips inline/fenced code during tag, auto-tag, and URL-preview extraction without sacrificing FTS5 search.

### Fixed

- **Audio & Files Resilience on Older Hubs + Safe Stale Sidecar Upgrade:** When a newer client hits `404` on `/api/v1/audio` or `/api/v1/files` against an older hub (`v0.2.0`–`v0.3.x`), it cleanly falls back to paginated legacy item endpoints with local filtering/sorting and shows an **Older hub** version notice in Settings and the Status Strip; fixes cross-origin `Range`/`HEAD` preflights and Web Audio CORS cache reuse with playback retries; ties desktop-managed `wzyrmd` sidecars to a parent stdin pipe (`WZYRM_DESKTOP_PIPE=1`) so children drain cleanly on crash or update; and safely replaces verified orphaned local desktop sidecars on launch while leaving external/NAS/supervised daemons untouched.

## [0.4.4] - 2026-12-17

Fast, resilient large-image preview architecture — on-demand 2400 px display previews on the hub and progressive, abort-safe viewers across the desktop and web app so 20–40+ MB 4K–7K PNGs open instantly over Tailscale and Wi-Fi without touching originals.

### Added

- **Bounded On-Demand Display Preview Tier (`GET /api/v1/attachments/{id}/preview`):** Advertises `preview_url` for PNG, JPEG, and WebP images ≥ 2 MiB or ≥ 6 MP (and regenerates missing thumbnails on request), serving EXIF-oriented ≤ 2400 px previews (JPEG q86 for opaque images, PNG when alpha is present) while passing small images, SVG, GIF, and animated WebP/APNG through unchanged. Content-addressed by SHA-256 under `derived/display-v1/` with `singleflight` deduplication, 2 bounded decode slots, an `8192²` pixel ceiling, oldest-first eviction above 512 MiB / 2048 files, purge cleanup, `no-store` linked-file previews, separate ETags, Range, and CORS headers. Stored originals in `blobs/` remain 100% uncompressed and untouched.

### Fixed

- **Instant Progressive Previews & Zero Remote Bandwidth Starvation:** Lightbox, Compare, Peek, Quick Find, Inspector, Stream, Grid, Pinned, Tab Dump, and Float windows paint the cached thumbnail immediately (`~31 ms` vs `13.2 s` on throttled links), decode the display preview offscreen (`−99.3%` bytes vs raw 32 MB PNGs), retain the best visible layer on transient errors (distinguishing timeout, network failure, offline storage, and missing sources), and abort stale fetches when stepping rapidly through images.
- **Exact Original Upgrades & Deferred Large-File Drag Prewarm:** Zooming to `1:1`/past preview resolution, Cropping, and Eyedropper color sampling automatically upgrade to and wait for the full uncompressed original; Drag-Out, Copy exact, Download, Open With, and Export always use the original URL; and large images (`≥ 2 MiB` / `6 MP`) wait for deliberate drag movement (`> 6 px`) instead of triggering speculative 30 MB Rust downloads on click, hover, selection, or Lightbox open.

## [0.4.3] - 2026-12-16

Focused macOS desktop drag-out reliability release — fixes six intermittent image drag-out failure paths across WKWebView, AppKit, remote staging, and preview surfaces.

### Fixed

- **WKWebView Pointer & First-Press Image Drag-Out:** Enables `acceptFirstMouse` on the Main, Quick Find, and detached Shelf windows so grabbing an image directly from another focused app works on the first press; captures the stable containing control instead of replaceable thumbnail nodes; preserves activation across `visibilitychange`; and allows trusted captured macOS mouse drags to defer an empty `pointermove` `buttons` mask to AppKit's physical button check instead of silently falling through to Lightbox.
- **Native macOS AppKit Drag Session Stability (`desktop/src-tauri/src/drag/macos.rs`):** Tracks the real initiating `LeftMouseDown`/`LeftMouseUp` event and press generation on the main thread, validates source window and physical button state, safely handles nullable `beginDraggingSessionWithItems` rejections without panicking, retries once with a fresh synthetic drag event while held, validates drag icons with a bundled PNG fallback, and prevents stale completion callbacks from clearing newer sessions.
- **Faster Cold/Remote Staging, Escape Precedence & Preview Drag Surfaces:** Retries transient hover-prewarm download failures once while the pointer stays held, surfaces library-scope aborts instead of failing silently, removes the 50 ms post-staging preview/eviction wait before handing ready originals to AppKit, prioritizes cancelling in-flight drag previews on `Escape` before closing Lightbox or Quick Find, and connects native outbound original-file drag handlers to fitted Lightbox, Lightbox Compare, Lightbox Filmstrip, Inspector previews, and References.

## [0.4.2] - 2026-12-16

Major reliability, data-integrity, and whole-stack performance release — 71 verified frontend, backend, desktop, browser extension, and CLI/MCP bug fixes plus verified SQLite, media, Grid, Quick Find, and Sample Editor speedups.

### Performance

- **Faster Lenses, Search & Recall:** Rewrote global lens counting, single-pass filtered FTS5 ranking, single-pass `Recently Used` grouping, and case-folded device filtering — cutting HTTP **Media** latency by **62.8%** (`18.6 → 6.9 ms`), **Pinned** by **81.2%**, filtered search (`type:`/`ext:`) by **48–53%**, `device:` search by **31.5%**, and **Recently Used** by **21.8%** on a 24,000-post library.
- **Faster Contact Sheet, Duplicate Stacks & Grain Sampler:** Optimized duplicate-stack candidate visits (**−69.0%** on 10k tiles), in-place `packTileRun` row packing (**−34.4%**), Quick Find attachment scoring (**−27.6%**), and early-exit Grain (Texture) timestretch alignment (**−45.3%** render time, bit-identical audio samples).
- **Lower-Allocation Media & Storage Pipeline:** Hash-indexed image signature lookups (**−99.5%**), cached metadata copies (**−98.4%**), zero-allocation RGBA/YCbCr dHash (**−60–70%**), skipping unnecessary resamples on already-small thumbnails (**−62.5%**), pre-sized page/waveform/tag hydration buffers (**−15–19%** B/op on Files/Audio), and pooled 32 KiB SHA-256 verification buffers.

### Fixed

- **Frontend Capture, Grid, Navigation & Media Behavior (22 fixes):** Exact-item jumps from compact Grid notes; narrow justified stack fallback row alignment; keyboard timeline traversal at shared end-of-scroll dates; compact offline-storage recovery controls on small tiles; reconciled rejected multi-file retries across Composer and Quick Capture; Quick Capture outbound drag guard; Quiet Mode composer autofocus on paste/drop; scoped `Escape` during simultaneous voice recordings; cleared Shift-selection ranges in Grid and Files; modal-scoped Workspace Undo and focus-trap recovery; preserved literal/visual search, Tab Dump triage, and Lightbox A/B pairs across Back/Forward history; live Quick Find row updates under hover; Spacebar button handling in Audio Browser, Video Player, and Sample Editor; viewport-bounded touch submenus and mobile Tab Dump extraction controls.
- **Hub, Storage, Sync, Recovery & Media Reliability (22 fixes):** S3 download SHA-256 verification before caching and truncated remote re-upload protection; view symlink durability across offline pin eviction and spool flush; linked-original replacement detection during backup & lost-ack retries; complete paged/filtered WebSocket replay with pre-handshake subscriptions and overflow recovery; consistent single-snapshot sync cursors preserving purged deletions; post-open share revocation checks and fresh linked-file validators; upload staging recovery after SQLite completion errors; verified handoff originals, strict inventory validation, and safe retirement gating; atomic channel-grant removal and cascaded nested deletion cleanup; cutover re-verification and symlink rejection before migration cleanup; terminal pairing expiry; isolated theme staging; bounded plugin responses; exact Tailscale hub-origin detection; MP4 cover-art exclusion and audio waveform backfill; probed managed `yt-dlp` replacement; complete remote preview validation; retryable partial media downloads.
- **Desktop, Browser Extension & CLI/MCP Hardening (27 fixes):** Hub/session/library-scoped desktop Open With and Reveal in Finder copies; verified streamed desktop original exports; serialized atomic desktop hub config switches; monotonic Double-Copy cooldowns; IPv6 loopback desktop Tab Dump filtering; normalized Tailscale/pasted hub URLs; unrenderable URL note preservation in exports; serialized extension preference writes, hub-bound popup/Tab Dump/Already Saved state, body-inclusive fetch timeouts, consistent Image Harvester response validation, byte-level data-URL decoding, and click-time Element Snap resolution; complete `>2,000` Tab Dump resume/routing; strict CLI upload/digest verification, safe symlink-free atomic Markdown exports with filesystem-safe unique names, explicit zero `watch` cursors, base-path CLI URLs, accurate JSON `setup` exit status, dangling-symlink `doctor` checks, and full MCP envelope/schema/thread-filter validation.

## [0.4.1] - 2026-12-16

Focused dogfooding polish release — real saved MP4 video clips with previews, reliable macOS & remote Tailscale drag-out recovery, crisp sidebar focus rings, and compact Grid view cards for text notes and imageless links.

### Fixed

- **Real Saved Video Clips (`POST /api/v1/attachments/{id}/clips`):** Lightbox **Save Clip** now materializes a real, playable `.mp4` attachment with thumbnail, hover-scrub sprite, and duration metadata; **From** reopens the original source trim window, and legacy clip references continue supporting **Drag Clip**.
- **Reliable Desktop Drag-Out & Focus Ring Polish:** Fixes stuck main-view drag-out on macOS and remote Tailscale hubs via bounded staging/thumbnail timeouts, hub-scoped drag caches, stale-selection pruning, and lost native drag-end recovery; fixes the clipped top-left blue sidebar `:focus-visible` corner.
- **Compact Grid View Text & Link Cards:** Sizes pure text-note and imageless-link rows in Grid view tightly to their wrapped text height in both **Justified** and **Square** modes, and caps sparse single-item Justified rows consistently so lone notes, links, or photos never stretch across the full viewport height.

## [0.4.0] - 2026-12-15

Pre-launch trust, encrypted backup, and daily-clarity release — durable persist-before-upload captures, encrypted cloud & folder backups with guided disaster recovery, authenticated Local Wi-Fi phone pairing, full-library retrieval at 50k+ items, frozen snapshot shares, managed FFmpeg/FFprobe tools, sidebar channel reordering, rebuilt Smart Duplicate Stacks, shared cross-device file-type icons, and permanently signed Android APKs.

### Highlights

- **Lossless Capture Durability & Permanent Android Signing:** Persists files, screenshots, replies, and voice memos to IndexedDB with an idempotent `capture_id` before any upload begins; restores interrupted composers into an explicit **Editing in composer** state and recovers unsent voice memos across tab hides or channel switches; isolates Android per-share cancellations and timeout retries; and signs release APKs with a permanent release key (`SHA-256: 462bbf4775670acf4779781a5ce69a619ef1d922cb282bbbb71d86d3bfa00520`). *(Android v0.3.0–v0.3.2 preview users: finish pending uploads and uninstall the earlier debug-signed APK once before installing v0.4.0; future updates install in place.)*
- **Encrypted Backups & Guided Disaster Recovery:** Pure-Go XChaCha20-Poly1305 4 MiB chunked encryption with a 256-bit recovery key, authenticated incremental inventory (including linked-file coverage), 7-point retention/GC, and dedicated **Settings → Backups** supporting external/network/synced folders plus direct Google Drive, Dropbox, and OneDrive PKCE OAuth drivers—alongside welcome-screen **Restore from backup** and a dismissible 100-item reminder.
- **Zero-Friction Local Wi-Fi & Tailscale Device Pairing:** Hot-toggleable authenticated Local Wi-Fi LAN listener (`401` on all non-loopback requests), connection-method-aware reachability checks and QR codes (with fixed v7–10 alignment), honest `waiting → approved → connected` pairing lifecycle ending with a live first-photo arrival banner and drag-out, plus pasting `/pair/...` links directly into desktop Onboarding.
- **Full-Library Retrieval at Scale:** Transactional SQLite `file_index` (schema v7) powering paginated **Files**, **Audio**, and **Quick Find** (**Show more results** / `Cmd/Ctrl+Enter`) across tens of thousands of posts in single-digit milliseconds.
- **Daily Clarity, Sidebar Reordering & Trustworthy Sharing:** Hidden-save **Saved to `#channel` · Show** toast, **From devices** lens label, disjoint Files type filters, distinct tag styling, explicit `Keep on <Host>` / `Download to this device` / `Open copy` vs local linked original labels, drag-to-reorder sidebar channels (`Alt+↑/↓`, synced across devices), **Who can open this?** reachability previews replacing unusable `127.0.0.1` shares, and **frozen snapshot shares by default** (SQLite schema v8, wiped on revoke, opt-in `Live` toggle).
- **Calm First Run, Rebuilt Stack Similar, Managed FFmpeg & Shared File Icons:** Direct local-hub startup into `#general` with verified first-capture recall hints; rebuilt **Stack similar** excluding flat-color dHashes, using pairwise lead-image matching within the same day for near-duplicates, inline stack expansion (**Collapse / Select all / Compare**), and hidden-member-aware Lightbox navigation; 1-click SHA-256-verified **FFmpeg/FFprobe 9.1** installation with live reload and background waveform/video preview backfill; Windows DIB image Double-Copy and honest Linux unsupported state; and cross-device file-type icon protection preventing unregistered OS blank-document icons from overwriting registered app artwork.

## [0.3.2] - 2026-12-15

In-app signed desktop updates release — check for updates quietly in the background or on demand from Settings and the system tray, download and install Minisign-verified updates with live progress, and cleanly restart both the desktop app and bundled local `wzyrmd` hub.

### Highlights

- **1-Click Signed Desktop Updates (macOS, Windows, Linux AppImage):** Powered by Tauri v2's updater with Ed25519/Minisign signature and signed-version verification (`requireSignedVersion: true`). Checks GitHub Releases (`latest.json`) quietly at most every 12 hours (opt-outable in Settings), shows a dismissible status-strip reminder when a newer version is available, streams download/verify/install progress, and confirms before restarting (blocking restarts during active voice recordings, transfers, or memory-only drops).
- **Graceful Local Hub Handoff:** Stops the desktop app's managed local `wzyrmd` child cleanly (`SIGTERM` + SQLite WAL flush wait) right before applying the update and relaunching so the updated bundled hub comes up cleanly without disturbing external or remote hubs.
- **Browser, Remote Hub & NAS Update Awareness:** In-app update checks also work in browser/PWA/Linux `.deb`/dev sessions, displaying differing remote hub versions, release notes, a direct GitHub Release link, and a copyable `docker compose pull && docker compose up -d` command for NAS hubs.
- **Verified Signed Release Pipeline:** GitHub Actions publishes arch-distinct macOS updater bundles (`aarch64` / `x64`), Windows NSIS & MSI updater artifacts, Linux AppImage signatures, and cryptographically verified `latest.json` alongside `SHA256SUMS.txt`.

## [0.3.1] - 2026-12-15

Reliability, data-integrity, and cross-device hardening release — automatic exponential-backoff reconnects, ID-bound capture destinations across channel renames, and 45 storage, backup, desktop, sampler, and companion-client bug fixes.

### Highlights

- **Smooth Cross-Device Connect & Recovery:** Automatic exponential-backoff retries (`250ms → 600ms → 1400ms`) for transient network/5xx hiccups during initial hub connect, remote Tailscale cold startup, and feed loads; full bootstrap + WebSocket recovery on **Retry**; stale-channel fallback on hub switch; and an `8s` connection test timeout for cold Tailscale/TLS handshakes.
- **ID-Bound Destinations Across Channel Renames:** Composer, Quick Capture, Pointer Drop Palette, Shelf, Sample Editor, Tab Dumps, macOS Dock/native file drops, PWA share target, Browser Extension, and Android Share Sheet now track live channel IDs and display current channel names — fixing stale `#general` labels/fallbacks, silent Enter failures on missing targets, startup/WebSocket `since_seq = 0` rename races, and onboarding local-item transfer ordering.
- **Storage Migration, Backup & Data Integrity:** Full SHA-256 + size verification across every file before migration cleanup, overlapping/aliased/reverse-migration guards, draining in-flight blob writes prior to storage cutover, SQLite `file:` URI path escaping for `#` and `%` directories, atomic clone/stream hashing, verified deduplication before discarding re-uploads, verified snapshot membership & SHA-256 checks before DB restore, permanent original restoration alongside evictable offline pins, interrupted chunked-upload offset reconciliation, streaming Workspace ZIP hash verification, fresh `no-store` linked-file serving, and collision-safe CLI exports.
- **Desktop Drag, Sampler DSP & Companion Client Hardening:** Atomic unique download filenames and cancelled-transfer cleanup in Tauri drag staging, drag preview metadata collision avoidance, one-shot recovery for evicted drag cache files while dragging, non-finite PCM / empty-clip / legacy-edit guards in Akai S950 & Grain DSP, stripped API tokens from Raycast Copy URLs and synced browser settings, origin-scoped credential handling across hub switches in Browser & Android, library-ID verification on Android share retries, and live tab/window/hub verification in Browser **Dump & Close** and **Snap**.

## [0.3.0] - 2026-12-14

Major recall, media browsing, audio studio, and UI craft release — Global Quick Find, Shelf, Contact Sheet with Smart Duplicate Stacks, Lightbox Pro, Audio Browser & bespoke Sample Editor with Akai S950 and Grain (Texture) timestretch, Clipboard Search, cross-device Recently Used ledger, Open With editors, Workspace Export, Tab Session Resume, Quiet Mode, and 97 visual micro-craft refinements.

### Highlights

- **Global Quick Find, Clipboard Search & Recently Used:** System-wide desktop Quick Find (`Cmd/Ctrl+Shift+K`), natural language filter parsing (`wav last week`, `screenshots from phone`) with highlighted match excerpts, paste-image exact/visual similarity and canonical URL **Clipboard Search**, persisted cross-device SQLite **Recently Used** ledger (`used:7d`, `used:drag`), zero-model **Visual Search** (color swatches, orientation, **More like this**), **Saved Around This Time** cross-channel timelines, reversible navigation history, and persistent reading positions.
- **Bespoke Sample Editor & Audio Browser:** Dense per-file **Audio Browser** with BPM/key filtering, arrow-key auto-audition, A/B comparison, loudness matching, and persistent playback dock. Redesigned **Sample Editor** with Start/End flag markers & fade ramps, vertical ADSR faders with live engine-drawn curve controls, 270° center-bipolar pitch/gain/stretch dials, wheel/Shift/double-click parameter gestures, inline WAV renaming, real-time allocation-free **Akai S950 / S1000** cyclic and **Grain (Texture)** timestretch engines, and bit-exact AudioWorklet ↔ 16/24-bit WAV rendering.
- **Contact Sheet, Duplicate Stacks, Files List & Quiet Mode:** Responsive **Media** Contact Sheet (Square/Justified layouts, live thumbnail size slider, Tight/Comfortable spacing, collapsible day groups, right-edge timeline scrubber, Shift-drag marquee, and opt-in **Smart Duplicate Stacks** via `blob_hash` + dHash), sortable **Files** list view with extension filters and Hold-`Space` Peek, full **Saved View Layouts**, and distraction-free **Quiet Mode** (`Cmd/Ctrl+Shift+.`) with subtle titlebar `Exit Quiet Mode` pill.
- **Lightbox Pro, Shelf, Open With & Workspace Export:** 1:1 double-click zoom, trackpad pinch/pan, Hold-`Space` Peek, bottom filmstrip, 4 image backdrops, pixel magnifier eyedropper loupe (`E`), linked A/B Compare, full-res PNG crop copy/drag, visual video trim & frame capture, cross-channel **Shelf** with **Save as Reference** and **Workspace Export** (native folder + `INDEX.md` on desktop, streaming ZIP in browser), and desktop **Open with…** installed editor discovery & launch (macOS `NSWorkspace`/`UTType`, Linux GIO, Windows).
- **Are.na Archiving, File Tags, Already Saved & Tab Resume:** Archive Are.na blocks and channel collections (Grid/List, original media, multi-select drag/Shelf/export); per-file **Attachment Tags** separated from inherited post tags; **Already saved** browser extension badge & popup card showing prior notes/tags/dates; and **Tab Session Resume** (**Reopen missing**) diffing Tab Dumps against open browser windows.
- **Calm Workspace, Trust, Undo & Reliability:** Simplified workspace header with dedicated right utility rail, calm `Drop anything…` composer (`Save`/`Reply`, per-channel drafts, staged drag-reorder, Split posts, sidebar drop, modifier pointer drop palette, and voice memo recording), **Recent** cross-device arrivals & Android clipboard handoff, exact single-asset remove/share/drag with recipient share preview, Scratchpad inline **Keep**, recoverable transfers, full-archive bidirectional pagination, and unified `Cmd/Ctrl+Z` **Undo** & **Recently Deleted**.
- **Polish & Bug Fixes:** 97 UI micro-craft and 5-theme WCAG-AA status contrast improvements across `Light`, `Paper`, `Mono`, `Dark`, and `Charcoal`; macOS native drag-session crash protection & top-layer drag preview above modal dialogs; desktop window dragging over all open modals/overlays; clean unclipped `<dialog>` borders; exclusive video/audio playback coordination on preview open; and accurate video hover-scrub proportions & pointer alignment in Grid view with Inspector open.

## [0.2.0] - 2026-12-14

Major multi-device, NAS storage, and studio craft release — zero-CLI device pairing, verifiable storage migration & automatic backups, 24/7 Docker NAS handoff, native OS file icons & metadata inspector, and 33 end-to-end performance optimizations.

### Highlights

- **Device Pairing, Local Wi-Fi & In-App Tailscale:** One-click **Add a device** QR pairing with local zero-dependency SVG QR codes, 6-digit verification codes, revocable per-device Cookie/Bearer sessions (**Settings -> Devices**), pure-Go local Wi-Fi mDNS discovery (`_wzyrm._tcp`) with native Android `NsdManager` 1-tap pairing, dual-listener embedded `tsnet` + in-app Tailscale Serve controls (zero CLI commands required), and desktop **Keep running in background** + cross-platform **Launch at login**.
- **NAS Storage, Resumable Migration, Backups & Server Handoff:** `.wzyrm-volume-id` unmounted-drive safety guard preventing phantom writes with transparent local spooling and SHA-256-verified auto-flush, Storage Picker with native OS folder chooser (`pick_folder`), 7-step SHA-256-verified resumable background migration with explicit post-verification local cleanup, automatic incremental `VACUUM INTO` backups + 1-click live Restore, per-attachment/item/channel **Keep available offline** pins with graceful NAS-unavailable cards, official multi-arch NAS Docker distribution (`ghcr.io/user1303836/wzyrm`, `docker-compose.yml`), and 2-server **Move wzyrm to another computer or NAS** handoff with in-place blob reuse and `409 library_relocated` single-writer protection.
- **Library Trust & Capture Defaults:** Permanent ULID `library_id` across `/health`, `/status`, `/bootstrap`, desktop, and Android; library-scoped IndexedDB caches and lossless Outbox (preserving `4xx`/auth failures with explicit **Retry** / **Discard** controls instead of silently dropping captures); permanent `#general` default landing and share target (`#_` clearly marked `14d` Scratchpad); and a calm empty-hub Welcome flow with **Bring local items along** and **Restore from backup**.
- **Studio UX, Media & Performance:** Multi-window Tab Dump scanning + Grid mode + `Dumps` filter; deduplicated X/YouTube embeds with inline full post text (`fxtwitter` + `yt-dlp` info-json); hardened YouTube `yt-dlp` `--js-runtimes` + separate non-blocking subtitle pass; aspect-preserving v2 video hover-scrub sprites; studio right-click `ContextMenu` (`Reveal in Finder` / `Keep available offline`); persisted desktop `Cmd/Ctrl` + `+`/`-`/`0` zoom; `InspectorDrawer` metadata panel with dominant color swatches, `ext:` search, and native OS file-type icons; chronological Grid day groups with floating scroll-date pill and `DateFilterPopover`; native Retina single-image & tilted multi-item clump drag previews, pointer-event `⋮⋮` move grip, and outbound self-drop guard; plus a 33-commit performance optimization pass across Go hub, SQLite queries, desktop, and Svelte rendering.

## [0.1.0] - 2026-12-13

First public preview release of `wzyrm` — a personal, self-hosted channel inbox and media locker.

### Highlights

- **Self-Contained Desktop App (macOS, Windows, Linux):** Native Tauri v2 desktop app with bundled `wzyrmd` hub for one-click **"Use This Computer"** setup, menu-bar/system tray, Global Quick-Capture (`Cmd/Ctrl+Shift+Space`) with fuzzy channel switching (`Cmd/Ctrl+J`), opt-in Double-`Cmd+C` silent stash, always-on-top Float reference windows, tactile drag previews, and native multi-file OS drag-out into Figma, Ableton Live, REAPER, and Finder/Explorer.
- **Channel Inbox & Instant Recall:** Chronological topic channels, categories, reply & standalone threads, auto-expiring `#_` scratchpad, per-channel Pinned Drawer (`Cmd/Ctrl+Shift+P`), Saved Query Views, `Space` Quick Look, `↑`/`↓` Audio Auto-Audition, and SQLite FTS5 Quick Find (`Cmd/Ctrl+K` / `Cmd/Ctrl+F`) with 1-keystroke Jump, Copy, and Save.
- **Tab Dump:** Capture an entire browser window into one collapsed Tab Dump card via the Browser Extension (`Tabs` mode) or macOS desktop **Dump Tabs** (closing tabs only after confirmed save while keeping pinned tabs open), then triage in a full-canvas workspace grouped by Site, Tag, or Type, run Auto-Extract rules, or reopen in a fresh browser window.
- **Uncompressed Media, Articles & Audio Studio Tools:** Resumable chunked uploads, HTTP Range streaming, SHA-256 deduplication, APFS/Linux zero-copy CoW clones, browsable `views/<channel>/` symlink mirror, optional S3/R2 storage, readable Markdown article archiving, 11-platform media archiving with 1-click SHA-256-verified managed `yt-dlp` install, audio waveform region slice drag-out, video hover-scrub sprites, local zero-model auto-tagging, auto-routing rules, watched local folders (`[[watch]]`), and expiring 24h read-only `/s/<token>` share links.
- **Themes & Ricing:** Five WCAG-AA built-in themes (`Light`, `Paper`, `Mono`, `Dark`, `Charcoal`) plus OS `System` follow and shareable hot-reloaded custom `.css` themes (`~/.wzyrm/themes/*.css`).
- **Mobile & Optional Companions:** Tailscale Serve (`wzyrm setup --enable-serve`) and `wzyrm doctor`, installable Android/iOS PWA with offline capture queue, sideloadable native Kotlin Android app (`mobile/android/`) with 4 MiB background chunked Share Sheet uploads, optional zero-build MV3 Browser Extension, macOS Apple Vision OCR plugin, Raycast extension, scriptable `wzyrm` CLI, and stdio MCP server.

[Unreleased]: https://github.com/user1303836/wzyrm/compare/v0.4.27...HEAD
[0.4.27]: https://github.com/user1303836/wzyrm/compare/v0.4.26...v0.4.27
[0.4.26]: https://github.com/user1303836/wzyrm/compare/v0.4.25...v0.4.26
[0.4.25]: https://github.com/user1303836/wzyrm/compare/v0.4.24...v0.4.25
[0.4.24]: https://github.com/user1303836/wzyrm/compare/v0.4.23...v0.4.24
[0.4.23]: https://github.com/user1303836/wzyrm/compare/v0.4.22...v0.4.23
[0.4.22]: https://github.com/user1303836/wzyrm/compare/v0.4.21...v0.4.22
[0.4.21]: https://github.com/user1303836/wzyrm/compare/v0.4.20...v0.4.21
[0.4.20]: https://github.com/user1303836/wzyrm/compare/v0.4.19...v0.4.20
[0.4.19]: https://github.com/user1303836/wzyrm/compare/v0.4.18...v0.4.19
[0.4.18]: https://github.com/user1303836/wzyrm/compare/v0.4.17...v0.4.18
[0.4.17]: https://github.com/user1303836/wzyrm/compare/v0.4.16...v0.4.17
[0.4.16]: https://github.com/user1303836/wzyrm/compare/v0.4.15...v0.4.16
[0.4.15]: https://github.com/user1303836/wzyrm/compare/v0.4.14...v0.4.15
[0.4.14]: https://github.com/user1303836/wzyrm/compare/v0.4.13...v0.4.14
[0.4.13]: https://github.com/user1303836/wzyrm/compare/v0.4.12...v0.4.13
[0.4.12]: https://github.com/user1303836/wzyrm/compare/v0.4.11...v0.4.12
[0.4.11]: https://github.com/user1303836/wzyrm/compare/v0.4.10...v0.4.11
[0.4.10]: https://github.com/user1303836/wzyrm/compare/v0.4.9...v0.4.10
[0.4.9]: https://github.com/user1303836/wzyrm/compare/v0.4.8...v0.4.9
[0.4.8]: https://github.com/user1303836/wzyrm/compare/v0.4.7...v0.4.8
[0.4.7]: https://github.com/user1303836/wzyrm/compare/v0.4.6...v0.4.7
[0.4.6]: https://github.com/user1303836/wzyrm/compare/v0.4.5...v0.4.6
[0.4.5]: https://github.com/user1303836/wzyrm/compare/v0.4.0...v0.4.5
[0.4.0]: https://github.com/user1303836/wzyrm/compare/v0.3.2...v0.4.0
[0.3.2]: https://github.com/user1303836/wzyrm/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/user1303836/wzyrm/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/user1303836/wzyrm/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/user1303836/wzyrm/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/user1303836/wzyrm/releases/tag/v0.1.0
