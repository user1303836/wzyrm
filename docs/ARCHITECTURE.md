# `wzyrm` — Architecture & Design Specification (v1.0)

> *The z is silent.*
> A self-hosted, single-player, chronological channel stash, media locker, and agent-native personal hub running over Tailscale / Headscale.

---

## 1. Product Thesis & Core Tenets

`wzyrm` sits in the gap between **Discord** (effortless chronological capture into topic channels) and **Obsidian** (local-first ownership, fast cross-cutting retrieval, zero lock-in, and agent-friendly primitives)—without Discord's multiplayer clutter/size limits or Obsidian's filing/taxonomy guilt.

### Five Non-Negotiable Principles
1. **Zero-ceremony capture:** Paste, drag-and-drop, or OS Share Sheet → Enter → move on. No required titles, no templates, no upload wizards, no taxonomy homework.
2. **Instant perceived speed:** Channel switching, scrolling, and search resolve locally in milliseconds via metadata/thumbnail caching, virtualized feeds/grids, and a lean non-Electron desktop shell.
3. **Pluggable source of truth without reckless duplication:** One canonical hub owns the database and content-addressed media store (local disk, synced folder, or optional S3-compatible remote store); clients stream heavy media on demand with bounded local caching; local giant files use copy-on-write clones or path references.
4. **Agent-native, zero AI mandatory:** No embedded LLM runtime, no mandatory API keys, no model bloat. Every feature works 100% deterministically without AI, while exposing clean, typed primitives (CLI, REST/WS API, MCP, Hermes Gateway protocol, cross-channel item references) so external agents can work at full fidelity.
5. **Local-first & hackable:** Plain SQLite (FTS5) + real files on disk + language-agnostic out-of-process plugins.

---

## 2. System Architecture (The Rex Split)

Inspired by Superlogical's Rex architecture, `wzyrm` cleanly decouples a **persistent Go hub daemon & CLI** from **thin, fast native/web clients**:

```mermaid
flowchart LR
    subgraph Clients["Clients (Windows, macOS, Android S25)"]
        Tauri["Desktop App (Tauri v2 + Svelte 5 UI)"]
        PWA["Mobile / Browser PWA (Web Share Target + Offline Queue)"]
        CLI["wzyrm CLI (Go, --json, piping)"]
    end

    subgraph Network["Tailscale / Headscale Layer"]
        TS["tailscale serve / tailscaled / tsnet"]
    end

    subgraph Hub["Hub Node (Mac Mini / Linux / NAS)"]
        Daemon["wzyrmd (Go Single Binary)"]
        DB["SQLite + FTS5 (wzyrm.db)"]
        Blobs["Pluggable BlobStore (Local CoW / Linked / Sync Dir / S3-R2)"]
        Workers["Workers (Unfurl, ffmpeg Thumbs/Waveforms, TTL)"]
    end

    subgraph External["External Agents & Plugins"]
        Hermes["Hermes Message Gateway Adapter"]
        MCP["MCP / Coding Agents"]
        Plugins["Out-of-Process Plugins (yt-dlp, Obsidian, OCR)"]
    end

    Tauri <--> TS
    PWA <--> TS
    CLI <--> TS
    TS <--> Daemon
    Daemon <--> DB
    Daemon <--> Blobs
    Daemon <--> Workers
    Hermes <--> TS
    MCP <--> CLI
    Plugins <--> Daemon
```

### Locked Technology Stack
| Component | Technology | Rationale |
| :--- | :--- | :--- |
| **Hub Daemon (`wzyrmd`)** | **Go** | Native Tailscale library support (`tsnet`, `tailscaled` LocalAPI, Headscale control URLs), rock-solid concurrent HTTP/2 + WebSockets + multi-GB streaming I/O, trivial single-binary cross-compilation. |
| **CLI (`wzyrm`)** | **Go** | Shares client/domain types with `wzyrmd`; instant startup; scriptable `--json` output for scripts and coding agents. |
| **Database & Search** | **SQLite (WAL) + FTS5** (`modernc.org/sqlite`, pure Go) | Zero-CGO single-file DB, native FTS5 full-text search, effortless backups. |
| **Media Processing** | **`ffmpeg` / `ffprobe`** (optional graceful degradation) | Video poster frames, audio waveform peaks, and media metadata without heavy native bindings. |
| **Shared UI** | **Svelte 5 + TypeScript + Vite + Tailwind CSS v4** | Compiled fine-grained reactivity (no VDOM overhead), tiny bundle, full CSS/Canvas/WebGL visual freedom, zero React memoization footguns; embedded inside `wzyrmd` for PWA *and* bundled in Tauri. |
| **Desktop Shell** | **Tauri v2 (Rust)** (Phase 2) | Small footprint (~40–60 MB), fast startup, native tray/menu bar, global capture and search hotkeys, native drag-out to Finder/Explorer/DAWs, OS clipboard integration. |
| **Mobile (Galaxy S25)** | **Installable PWA** (Phase 1) | Served over `https://*.ts.net`, Android **Web Share Target API**, IndexedDB metadata cache + offline capture queue. |

---

## 3. Source of Truth, Pluggable Storage & Client Caching

### 3.1 Canonical Hub Directory (`$WZYRM_DATA_DIR`)
```text
~/.wzyrm/
├── wzyrm.db                # Authoritative SQLite + FTS5 state
├── blobs/                  # Content-addressed raw originals: blobs/ab/cd/<sha256>
├── derived/                # Regenerable thumbnails, display previews, video posters and audio waveforms
├── views/                  # Auto-maintained symlink mirror: views/<channel-slug>/<date>_<name>
├── plugins/                # Out-of-process plugin manifests & configs
└── config.toml             # Server, Tailscale, storage backend, TTL defaults
```

### 3.2 Pluggable `BlobStore` + Three Ingest Modes
The storage layer exposes a clean `BlobStore` interface (`Put`, `OpenRange`, `Stat`, `Delete`, `CloneLocal`):

1. **Local Filesystem Store (Default — `backend = "local"`):**
   - **`managed` (default for network uploads, mobile drops, screenshots):** Resumable chunked streaming uploads written directly to `blobs/<sha256>` (deduplicated automatically; zero RAM buffering for multi-GB files).
   - **`cow_clone` (automatic for local hub files on same volume):** Uses APFS `clonefile` (macOS) or `FICLONE` (Linux Btrfs/XFS) into `blobs/`—takes **0 extra disk blocks** while staying safe if the original file moves or is deleted.
   - **`linked` (opt-in for external drives / NAS mounts):** Stores canonical path + fingerprint + thumbnails/waveforms without copying raw bytes; cleanly marks `source_offline` if the external drive is unmounted.
   - **Synced folders.** Prefer a separate encrypted backup. A custom `storage.blob_dir` moves live files and can expose their contents to the sync provider. Keep the SQLite database and hub secrets on private local storage.
   - **Auto-Maintained `views/` Projection (Enabled by Default):** Maintains human-readable symlinks (`views/<channel-slug>/<YYYY-MM-DD>_<filename> -> ../../blobs/...`) so files are directly browsable in Finder, Terminal, or DAWs while keeping deduplication intact.
2. **Optional Remote S3-Compatible Store (`backend = "s3"`):**
   - Native AWS SigV4 client supporting **Cloudflare R2, Backblaze B2, AWS S3, and MinIO** with a local bounded read-through cache (`blobs/` acts as a hot cache while S3/R2 holds canonical durable blobs).
   - Supports HTTP Range pass-through so video/audio seeking works seamlessly against remote buckets too.

### 3.3 Client caching and transfer recovery
* **Incremental Metadata & Thumbnail Sync:** Clients maintain an IndexedDB cache synced via `GET /api/v1/sync?since_seq=N` + WebSocket live events. The client can display a cached head while it requests the current channel, filtered archive or search matches from the hub.
* **On-Demand Heavy Media Streaming:** Full-res images, lossless audio, and multi-GB videos stream via HTTP `Range` requests with zero transcoding/compression.
* **Audio previews.** AIFF attachments advertise `preview_url` for playback. `GET /api/v1/attachments/{id}/preview` presents uncompressed integer PCM as a seekable WAV without storing a second file. Other AIFF encodings fall back to the original. Downloads and drags always use the original `content_url`.
* `GET /api/v1/blobs/{hash}` requires `attachments:read` and a readable live post referencing the original, cover, favicon or cached article figure. The hub checks current item and channel grants in the same snapshot as the references. Retired channel slugs do not confer access through redirects.
* **Image previews.** Attachments keep `content_url` for the original. PNG, JPEG and WebP images of at least 2 MiB or 6 megapixels also advertise `preview_url` and `thumb_url`. `GET /api/v1/attachments/{id}/thumb` repairs missing thumbnails on demand. `GET /api/v1/attachments/{id}/preview` returns a still up to 2400 px on its longest edge, using JPEG for opaque pixels and PNG for transparency. The hub applies EXIF orientation. Small images, animations and unsupported formats such as SVG pass through unchanged with `Content-Location` set to the original. All three routes require `attachments:read` and support HEAD and byte ranges.
* **Preview cache.** The hub generates a display preview on first use. Concurrent requests share work by SHA-256. Two slots limit full image decodes, with a ceiling of 8192² pixels per image. Atomic writes to `derived/display-v1/` keep partial results private. The hub evicts the oldest files above 512 MiB or 2048 entries and removes the cached preview when purging the last reference. Managed responses use private immutable caching and separate ETags for each rendition. Linked display previews use temporary files and `no-store`.
* **Sync pages.** The `limit` on `GET /api/v1/sync` applies to items and deleted IDs together. Use each page's `latest_seq` as the next `since_seq` until the page is empty. Offline clients receive deleted IDs even after a purge or deletion of the entire channel or thread.
* **Transfers** commits the capture ID, destination, text and file blobs to a per-library IndexedDB outbox before upload. A split save commits all parts together. Upload locks expire with the tab. Unacknowledged saves retry on reconnect, while rejected saves need attention. Restored drafts and interrupted voice memos stay linked to an `editing` row that retries skip. Acknowledgement or explicit discard removes the copy. If local storage fails, keep the window open as prompted.
* `POST /api/v1/channels/{idOrSlug}/items` accepts an optional `capture_id` in JSON or multipart requests. The composer and Transfers address the channel by ID across renames. Retrying the same capture for the same actor returns the saved item without publishing it twice. Conflicting content returns 409. When a rule changes the destination or adds tags, the creation response includes `routing_applied` with the original channel, original expiry, rule name and added tags. A PATCH can reverse the move and remove only rule assignments via `remove_rule_tags`.
* `POST /share-target` with no `channel` prefers `general` and then the first permanent channel in hub order. Automatic destinations exclude Scratchpad and channels with a default expiry. If none qualifies, the hub returns 409. Explicit destinations must resolve and pass the channel's write scope. Desktop file drops without a destination use the same selection rule via `GET /api/v1/channels` and require `channels:read`. The shell reports success through `wzyrm://stashed` and sends a message string through `wzyrm://stash-error` on a background save failure. Quick Capture includes `source: "quick-capture"`, `item_id` and `library_id` in its success event so the main window can show the exact post in the matching library.

### 3.4 Encrypted backups and recovery

Backups start only after opt-in. The pure-Go hub writes to one destination at a time. A separate WAL reader takes a consistent SQLite snapshot with [`VACUUM INTO`](https://www.sqlite.org/lang_vacuum.html). A private staging directory under the hub’s `tmp/` holds plaintext. The snapshot excludes hub access, transfers and backup configuration. Managed originals are deduplicated by SHA-256. Opted-in linked files become managed attachments in the snapshot. The last complete point survives a missing original.

* **Format v1.** The hub generates 256 random bits with a checksum. HKDF-SHA-256 separates encryption and object naming keys. [XChaCha20-Poly1305](https://pkg.go.dev/golang.org/x/crypto/chacha20poly1305) encrypts blocks up to 4 MiB with fresh random nonces. Associated data binds version, keyed library identity, type and object name. Original filenames and hashes stay inside encrypted records. HMAC-SHA-256 produces opaque object names. An observer can see sizes, object types, timing and reuse within a backup set.
* **Linked originals.** The hub checks for file replacement during upload. The encrypted inventory records each included linked attachment's digest so a retry after a lost acknowledgement can detect edits made outside the hub. Older inventories remain readable.
* **Folder identity.** The hub checks the selected directory at review and setup. It creates a marker inside `wzyrm-backup/encrypted/` and stops writing if the marker disappears. A retrieved copy can be restored with the key even if the sync service omitted empty directories.
* **Verification and retention.** Encrypted inventories bind block order, digests and destination revisions. Incremental runs compare listings, read back new ciphertext and publish the encrypted recovery point last. Folder checks cannot prove cloud delivery. Full checks read all retained data weekly or on request. Backup attempts, successes, verification and errors are recorded separately per destination. Failures back off from five minutes to an hour. Cleanup retires descriptors before sweeping unreachable blocks in that library’s namespace and skips uncertain inventories.
* **Unattended use.** Persist the private hub data volume on a NAS or in Docker. `backup-secrets/` stores the key and OAuth tokens outside SQLite, with directory mode `0700` and files `0600` or a restricted Windows access list. These secrets are readable by the hub account. Protect that volume, use encrypted disks where appropriate, and keep a separate recovery key. Never sync the data directory. Mount a folder destination separately. The desktop `save_backup_key` command uses a user-selected directory and never overwrites a key file.
* **API.** Owner or admin requests under `/api/v1/backups/` use `GET providers`, `GET status`, `POST review`, `POST key`, `PUT config` and `POST run`, `verify`, `cancel` or `disconnect`. Setup requires a hub-issued `recovery_key` and `key_saved`. Use `POST oauth/start` and poll `POST oauth/status` with the temporary `connection_id`, or use `POST oauth/cancel`. Status and `backup.updated` omit secrets. The compatibility field `last_run_at` reports the last success.
* **Restore.** `POST inspect` and `POST restore` accept a folder path or signed-in provider and a key for encrypted data. Pass the selected `snapshot`, `library_id`, inspected `target` and explicit `confirm_replace` for existing work. The hub checks space, stages every required file independently, preserves a private database safety copy, replaces tables in a transaction and rebuilds search and previews. Device access and API tokens stay local. Old shares, pairings and schedules stay inactive. Only completed recovery reports `restore_tested`. Use `legacy: true` to read a v0.3.2 copy alongside an encrypted set. The former `copy_blobs` flag cannot bypass verification.
* **Hub handoff.** The destination verifies every managed original and cached link image before replacing the library. Backup and handoff omit unavailable preview images from the snapshot and let Reader retry missing article figures. A newly cached image arriving after inventory requires a retry before handoff can retire the source. Offline pins do not count as originals. Retirement requires a successful acknowledgement for the same library and an unchanged source sequence. If a save arrives during the final commit or the reply is lost, the source stays active and the destination may already hold the snapshot. Review both hubs before retrying. Retired hubs suspend folder imports until reactivated.

#### Direct provider setup

Register the same app for each installation that needs to rediscover its files. Supply client IDs to the **hub process**. A missing registration leaves the folder workflow available. The browser completes authorization with single-use state and S256 PKCE. Register the exact callback `<base>/api/v1/backups/oauth/<provider>/callback`.

| Provider | Hub environment | Requested access | Default local base |
| --- | --- | --- | --- |
| `gdrive` | `WZYRM_GDRIVE_CLIENT_ID` | [Drive per-file access](https://developers.google.com/workspace/drive/api/guides/api-specific-auth) with `drive.file` and a visible app-created folder | `http://127.0.0.1:<port>` |
| `dropbox` | `WZYRM_DROPBOX_CLIENT_ID` | [App Folder](https://www.dropbox.com/developers/reference/oauth-guide) with `account_info.read`, `files.metadata.read`, `files.content.read`, `files.content.write` | `http://localhost:<port>` |
| `onedrive` | `WZYRM_ONEDRIVE_CLIENT_ID` | [Graph app folder](https://learn.microsoft.com/en-us/graph/onedrive-sharepoint-appfolder) with `Files.ReadWrite.AppFolder` and `offline_access` | `http://localhost:<port>` |

The port is the hub listen port. For a remote or headless hub use the browser-reachable HTTPS origin in `WZYRM_BACKUP_OAUTH_BASE_URL` or the configured HTTPS server base URL. Use HTTPS for remote setup and recovery. If registration requires a client secret, supply the matching `WZYRM_<PROVIDER>_CLIENT_SECRET` to the hub and keep it out of the UI and repository. Restart the hub after configuration. Test consent, account types and recovery with the registered apps before distribution.

---

## 4. Core Domain & Data Model

* **`categories`**: `id`, `name`, `position`, `collapsed`. A live `categories.updated` event signals clients to refresh their sidebar after a category changes.
* **`saved_view_states`** stores optional layout and filter preferences as JSON alongside each saved query. `POST /api/v1/views` and `PATCH /api/v1/views/{id}` accept `view_state`. Omitting the object on update preserves the previous state. Older rows can omit individual fields, including both grouping flags. Explicit `false` survives a round trip.
  * `view_mode` accepts `stream`, `grid` or `list`. `sort` accepts `newest`, `oldest` or `relevance`. `type_filter` and `date_filter` scope the search.
  * Grid stores `grid_density` (compact, standard or large), `contact_layout` (square or justified), `contact_spacing` (tight or comfortable), `tile_size` (110–340 pixels), `group_by_date` and `stack_duplicates`. List stores `files_sort` with a `key` of `name`, `kind`, `size`, `channel` or `saved` and a `dir` of `asc` or `desc`. Optional `files_filter` holds the filename substring in `filename` and the suffix in `extension`. Omitting the extension matches all files. An empty string selects files without an extension.
* **`channels`**: `id`, `slug`, `name`, `icon`, `category_id`, `position`, `kind` (`stream` | `scratchpad`), `default_view` (`stream` | `grid`), `default_ttl_sec`, `settings_json`
* **`threads`**: `id`, `channel_id`, `parent_item_id` *(nullable: `NULL` = standalone named sub-thread like `Cron: DSP`; non-null = inline reply thread off a specific item)*, `title`, `archived`, `created_at`, `last_activity_at`
* **`items`**:
  * `id` (ULID), `seq` (strictly monotonic `INTEGER`), `channel_id`, `thread_id` (nullable)
  * `author_kind` (`user` | `agent` | `plugin` | `webhook`), `author_name`, `actor_id` *(stamps `Tailscale-User-Login` / token subject for future fine-grained multi-user sharing while keeping v1 UI strictly single-user)*
  * `source_device` (e.g. `s25`, `mac-mini`, `mbp`, `win-pc`)
  * `body` (Markdown), `pinned`, `expires_at`, `metadata_json`, `created_at`, `updated_at`, `deleted_at`
  * Moving an item to another channel carries its replies with it and emits an `item.updated` event for each moved item. The moved item becomes a top-level post unless the caller supplies a valid destination thread. Moving from a temporary channel into a permanent one clears the expiration deadline. `PATCH /api/v1/items/{id}` accepts `clear_expiry: true` to keep a save without pinning it, or `expires_at` to restore a deadline.
  * `GET /api/v1/items` and `GET /api/v1/channels/{slug}/items` accept `type` or `kind` across the full archive. Both honor `thread_id`, including MCP requests that omit the channel. Use `page=1` for `items`, `total_count`, `archive_count`, `has_older` and `has_newer`. Supply one item ID in `before` (older), `after` (newer) or `around` (centered). Use `before_id` or `after_id` alongside date parameters. The new `kind`, `around` and newer-ID requests also select the page format. Legacy bare arrays retain their shape and include `X-Total-Count`, `X-Has-Older` and `X-Has-Newer` headers.
* **`attachments`**: `id`, `item_id`, `kind` (`image` | `video` | `audio` | `document` | `file`), `storage_mode` (`managed` | `linked`), `storage_backend` (`local` | `s3`), `blob_hash`, `linked_path`, `filename`, `mime_type`, `size_bytes`, `width`, `height`, `duration_ms`, `thumb_path`, `waveform_json`, `extracted_text`, `created_at`, `deleted_at`
* **`link_embeds`**: `id`, `item_id`, `url`, `canonical_url`, `domain`, `title`, `description`, `image_blob_hash`, `favicon_hash`, `article_markdown`, `article_text`, `status`
* **`tags`** are shared by `item_tags(item_id, tag_id, source)` and `attachment_tags(attachment_id, tag_id, source)`. Each object returns its own assignments in `tags`. Files inherit post tags. FTS indexes both sets, and a tag's count includes each live post once.
* **`item_refs`**: `(source_item_id, target_item_id, relation ['embed' | 'reply' | 'derived' | 'copy'], position)` — live cross-channel reference/collection cards with zero duplication
  * Derived posts use `ref_relation: "derived"` and `metadata.derived_kind`. Media saves record `source_item_id`, `source_attachment_id` and `source_filename`. A PNG carries `image_crop` with natural-pixel `crop` coordinates or `video_frame` with `timestamp_ms`. A `video_clip` attaches a managed MP4 and records the original `start_ms` and `end_ms` for **From**. Older clips without attachments and `audio_loop` posts export the recorded range from the source on demand. An `audio_edit` attaches the rendered stereo WAV and saves its serializable `SamplerPatch` under `metadata.patch`. A saved `article_quote` records the URL, title, text and offset. A `tab_collection` references the selected `tab_ids` and records the dump ID as its source.
  * Shelf Send uses `POST /api/v1/channels/{id}/items` with unique `ref_item_ids` and optional `body`, `thread_id` and `capture_id`. The JSON route `POST /api/v1/items` also accepts `channel_slug`. Each creates one post with `metadata.kind` set to `shelf_collection`. Ordered `metadata.shelf_entries` pairs each `item_id` with an optional `attachment_id`, so several files can share a reference. Missing references fail the entire save with HTTP 400. `GET /api/v1/items/{id}/text` exports notes as plain text with `channels:read` for native mixed-file drags.
  * The per-library `wzyrm_shelf:<library_id>` record contains lightweight snapshots, order, collapsed state, the current drop destination and up to 50 undo operations. Windows read the latest record inside a Web Lock where available, write it atomically and listen for storage events and coalesced `wzyrm://shelf-changed` signals. The desktop commands `open_shelf_window` and `close_shelf_window` control the single floating window independently of its contents.
  * Live updates and reconnects refresh moved items and prune deleted posts, missing files and orphaned clips from both the Shelf and undo history. The folder and ZIP exporters resolve stored originals. Virtual cuts use the exact audio or video slice URL and download separately.
* **`api_tokens`**: `id`, `name`, `token_hash`, `scopes_json`, `actor_id`, `created_at`, `last_used_at`, `revoked_at`
* **`upload_sessions`**: `id`, `filename`, `mime_type`, `total_size`, `received_bytes`, `temp_path`, `sha256`, `status`, `attached`, `created_at`
  * A positive `total_size` is the expected byte count. Oversized chunks return 413 and incomplete finalization returns 409 with the current offset. Both leave the session open for retry. Streams of unknown length can send zero.
* **`items_fts` (SQLite FTS5)**: Indexes body, attachment filenames, extracted text, link titles/descriptions/domains, and tag names, with structured filter tokens (`type:`, `in:`, `tag:`, `domain:`, `from:`, `has:`, `pinned:`, `before:`, `after:`).
* **`file_index`** holds one row per live attachment, including a natural filename sort key, normalized extension and searchable audio metadata. Schema version 7 backfills it from SQLite. Mutations maintain it in the same transaction as the source records. Restoring a snapshot rebuilds it.

---

### Are.na archives

The `arena` media worker uses Are.na API v3 directly. It reads up to 100 entries per page, caps each channel at 200 blocks, budgets 30 guest API requests per minute, and shares four download slots across imports. A 429 pauses the affected API or CDN requests until `Retry-After`. The worker retries once, leaving longer waits for manual retry. The hub sends its optional read token only to the API.

A standalone block keeps its original post URL and stores the source in `canonical_url`. Text uses the same article fields as Reader. Channel imports share the parent’s reply thread. Each child records `arena_parent_id`, `arena_channel_slug`, `arena_block_id`, `arena_block_type` and `arena_source_url`. The search index includes both URLs, the title, article text and attachment names. Nested channels remain links.

`item.updated` publishes `metadata.arena_collection` with `thread_id`, `slug`, `title`, `owner`, `total_blocks`, `archived_blocks`, `downloaded_files`, `failed_files`, `truncated` and `status` (`archiving`, `done` or `partial`). Extra channels in the same post use `arena_collections[slug]`. Reads also return current `remaining_blocks`, `remaining_files` and up to four `preview_attachment_ids`. On `GET /api/v1/channels/{id}/items?thread_id=…`, add `arena_slug=…&limit=200` for one collection or `replies_only=true` for ordinary replies. `POST /api/v1/items/{id}/retry-media` reuses the thread and block IDs. Extracted blocks keep their origin and stay out of the collection on retry.

### Saved pages, workspace export and tab resume

* `GET /api/v1/links/lookup?url=…` returns `{saved, matches}` with up to ten live items, newest first. Each match includes `item_id`, `channel_slug`, `channel_name`, `created_at`, `body`, `tags`, `title` and `url`. The hub searches indexed hosts, then compares body URLs, embed URLs and canonical URLs. It folds HTTP/HTTPS and `www.`, drops trailing slashes and fragments, sorts the query and ignores `utm_*`, `fbclid`, `gclid`, `igshid`, `s` and `t`. A popup link uses `#channel/<slug>/item/<id>`.
* `POST /api/v1/export/bundle` takes `{title, targets: [{item_id, attachment_id?}]}` with 1–2,000 targets. The hub checks all parent channels and file associations before opening any originals. It groups targets by item, keeps the first occurrence of each attachment and streams a ZIP. Omitting `attachment_id` includes all live files on that post.
* Both endpoints accept `items:read` or channel grants (`items:read:<slug>`, `channels:read:<slug>`). With only the legacy `channels:read` grant, exporting files also requires `attachments:read`. Explicit channel grants narrow legacy read access on these endpoints. Lookup omits inaccessible posts. A forbidden export returns 403 before any ZIP bytes.
* Desktop `export_workspace_folder(title, entries)` uses the native picker. Each entry carries a title, channel slug, timestamp, tags, source URLs, body and original attachment descriptors. Cancel returns `null`. Success returns `{folder_path, file_count, skipped_count}`. Both formats use a UTC-dated root, `files/` with collision suffixes, and `INDEX.md` with relative links and any unavailable originals listed.
* `list_open_with_apps(filename, mime_type?, local_path?)` returns compatible `{name, path, bundle_id, is_default}` handlers, default first. `open_attachment_with(attachment, app_path?, open_original?)` rechecks installed handlers and rejects a changed copy/original target. A loopback hub must confirm the linked path before an editor can open an original. Other files get an editable copy under `open-cache/<scoped_id>/`, separate from the originals used for dragging and export. The directory key includes the hub, session, library and file identity. Older unscoped copies remain on disk and are never reused automatically.
* Tab resume compares the original saved URLs with `detect_browser_tabs` results from all readable windows or `tabs.query({})` in the extension. Capture and resume keep meaningful query values, including `s` and `t`, and app routes. They ignore tracking IDs and ordinary anchors. **Reopen missing** checks again before opening the missing URLs. The web app retains **Open all**.

### Attachment actions

* Desktop `prepare_drag_files` accepts optional `library_id`, `blob_hash` and `linked` on each attachment. A digest of the hub, credentials, library and file identity scopes each cache entry. Linked files get a fresh copy because external edits can change their contents and size. Downloads time out after 15 seconds without response headers or another body chunk. Each batch has a 15-minute ceiling. The UI retires lost preparation replies after one minute for batches up to 25 MiB and 15 minutes for larger batches.
* `open_float_window` and `get_float_payload` carry an optional `preview_url` alongside each file's `thumb_url` and `content_url`. Float can display up to eight references. File actions always use the original.
* Return staged originals immediately. Render previews in the background with a five-second wait limit and use the bundled badge when a preview is unavailable. Cache eviction checks active and preparing paths at removal time.
* Desktop `start_native_drag` emits `wzyrm://outbound-drag-start` and `wzyrm://outbound-drag-end` with `{filenames, generation}`. Each window matches events by generation and ignores its own drops through a 750 ms grace period. On macOS the command returns when the session starts. A missing end callback clears after two consecutive released-button samples.
* File selections, Shelf entries and Stream post grips use pointer capture in the main desktop workspace. A file drag can warm the export cache within 80 CSS pixels of a window edge away from a drop target. Native handoff starts within 3 pixels of any edge or beyond the window. Returning inside while staging keeps the internal gesture active. The post grip exports all of the post's files together. Lightbox, Quick Find, Inspector and the detached Shelf still export directly.
* On macOS an app-local event monitor retains the initiating left press. Main-thread dispatch checks the press generation, source window and physical button. If AppKit returns `nil` for the original event, retry once with a fresh drag event while the same press remains held. Windows and Linux use the `drag` crate.
* `POST /api/v1/attachments/{id}/tags` accepts `add`, `remove` and optional `source`, like `POST /api/v1/items/{id}/tags`, and returns the updated parent post. Removing a file tag leaves the post's tags intact.
* `POST /api/v1/channels/{id-or-slug}/items/copy` accepts `{"thread_id":"…","entries":[{"item_id":"…","attachment_id":"…"},{"item_id":"…"}]}`. Omit `thread_id` for channel posts. Send 1–500 distinct entries with `channels:read`, `attachments:read` and destination `items:write` scope. Explicit read grants restrict all source posts, even with the legacy channel list permission. The hub commits one new post per entry in a single transaction, returns the hydrated array in request order (201) and publishes one `item.created` per post. Omitting `attachment_id` copies the whole post. File picks retain post text, links and tags. Attachments reuse the managed blob or linked path, retain file metadata and get fresh IDs. Copies follow destination expiry and keep a `copy` reference to the source ID without expanding all its files. Delete the returned IDs with the batch API to undo.
* `GET /api/v1/channels/{id-or-slug}/threads` lists named threads and reply threads. Read a thread via `GET /api/v1/items?channel=visual&thread_id=…` or the channel items route. `wzyrm --json ls visual --thread Website-redesign` and MCP `get_channel_items` with `channel` and `thread` resolve a unique standalone title ignoring case. Use a thread ID to disambiguate, or MCP `thread_id` for direct lookup. Request `include_paths=true` on item lists (CLI `--paths`, MCP `include_paths`) to resolve available attachments on the hub as `local_path`. The path may be a linked source, a view symlink or the underlying read-only blob. Remote clients should use `content_url`.
* `POST /api/v1/items/batch` with `action: "tag"` accepts 1–500 distinct `attachment_ids` and `add_tags` or `remove_tags`. File IDs take precedence over `item_ids`. The transaction checks write access to every parent channel before any edit, emits one `item.updated` per post, and reports file and post counts in `affected` and `affected_items`.
* Item lists accept `?tag=pick`. In search, one file must satisfy all file filters and any tags absent from the post. For example, `#shoot #pick type:image` finds selected images in posts tagged `#shoot` when only those images carry `#pick`. Results retain the full post and identify matching files in `matched_attachment_ids`. A tag inherited by every file needs no ID list.
* `DELETE /api/v1/attachments/{id}` requires write access to the source channel. It soft-deletes the file, removes it from search, pins and the mirror, and preserves its siblings. If it is the only content of a post without replies, the hub soft-deletes the post with its file and sets `item_deleted`.
* `GET /api/v1/trash` lists deleted posts and files newest first, limited to writable channels. It requires `channels:read` and an item write grant. Use `count_only=true` for the count. `POST /api/v1/items/{id}/restore` and `POST /api/v1/attachments/{id}/restore` rebuild search and publish item changes. Restore the post first if both were deleted. Both restore endpoints accept `?version=` with the exact `deleted_at` returned by DELETE or the Trash list. A later deletion of the same ID returns 409. Undo uses this guard when the hub supports it.
* `DELETE /api/v1/trash/{kind}/{id}` permanently removes an `item` or `attachment`. `POST /api/v1/trash/empty` checks all affected channels before deleting anything. For a confirmed deletion, pass `?version=` with the entry's exact `deleted_at` for one entry or the full Trash list's `version` for Empty Trash. A changed version returns 409 without deleting anything. Omitting the parameter retains unconditional API behavior. The UI requires a hub that supplies versions. Purge reclaims unused managed blobs and preserves linked originals. `cleanup_pending` reports incomplete storage cleanup.
* `POST /api/v1/shares` takes `item_ids` for whole posts and `attachment_id` or `attachment_ids` for exact files. Explicit files exclude the note and siblings by default. `include_body` adds only the note. `include_post` grants the entire parent post. An optional RFC 3339 `expires_at` overrides `ttl_sec` (one minute to 30 days, default 24 hours).
* Schema 8 freezes approved text, link metadata and file identities in `shares.snapshot_json`. The optional `preview` array of `SharedItem` values must match the hub’s selection or creation returns 409. Only `live: true` and legacy links with no snapshot follow later edits. `GET /api/v1/shares` reports `live` without returning snapshot contents. Both `/s/{token}` and `/s/{token}/a/{id}` honor deletion, revocation and expiry. Linked files must still match the frozen SHA-256. Revocation clears the snapshot immediately. The expiry sweep clears expired snapshots.
* Shared PCM AIFF playback uses `GET /s/{token}/a/{id}?preview=1` for a seekable WAV under the same grant. The bare URL and `?download=1` return the original file.
* `GET /api/v1/status` exposes `hub.share_snapshots`, the bound `hub.lan_url` and configured `hub.share_base_url` (`[server].share_base_url` or `WZYRM_SHARE_BASE_URL`, falling back to `base_url`). The CLI probe verifies the hub against a root proxy matching its protocol, host and port. It separately reports `tailscale.share_url` for the matching `/s/` route and `tailscale.funnel_active` for public access on that origin. An empty share URL disables that Serve route. The dialog checks `?view=sharing` for network details only, then rechecks before creating a link.
* The UI deletes a post with the same conditional batch action used by Undo. `DELETE /api/v1/attachments/{id}/at/{seq}` checks the parent post revision before removing a file or deleting a last-file post. `DELETE /api/v1/views/{id}/if-current` accepts the displayed saved view as JSON and checks its name, query, icon, position and layout in the delete transaction. Stale actions return 409. Legacy unguarded endpoints remain available to older clients.
* Undo uses the item revisions returned by the original move or copy. `PATCH /api/v1/items/{id}/at/{seq}` applies an item patch only at the requested positive revision. `POST /api/v1/items/batch` accepts `action: "delete_if_current"`, `item_ids` and an `expected_seqs` map from each ID to its revision. The hub checks revisions inside the write transaction. A mismatch returns HTTP 409 and leaves the entire batch intact. On success, `deletion_versions` maps each deleted ID to its deletion timestamp for guarded tab restoration. Clients never fall back to unconditional Undo on an older hub.
* When editing a note, `PATCH /api/v1/items/{id}` accepts an optional `expected_body` alongside `body`. The hub compares the original text inside the write transaction and rejects the whole patch with HTTP 409 if the text has changed. Omitting `expected_body` keeps unconditional edits available. Inspector retains both versions for review on conflict.
* `PATCH /api/v1/items/{id}` accepts a JSON merge patch in `metadata_patch` or a full replacement in `metadata`. The two fields are mutually exclusive. Named regions live under `audio_regions[attachment_id][region_id]` in the item metadata. Each value contains `name`, `start_ms` and `end_ms`. Patch a region to `null` to remove it without replacing siblings.
* `GET /api/v1/status` reports `ffmpeg_enabled`, `ffmpeg_managed`, `ffmpeg_installing`, `ffmpeg_path` and `ffprobe_path` under `hub`. Each tool resolves from an explicit path, then `<data_dir>/bin`, then PATH and Homebrew. An invalid explicit override permits a managed replacement but suppresses system discovery.
* Managed yt-dlp updates verify the release digest and run `--version` before replacing the installed binary. A missing configured path permits the managed copy while still suppressing system discovery.
* Owner/admin `POST /api/v1/tools/ffmpeg/install` verifies pinned ZIP digests and both executables before activation. The hub publishes `status.updated` at start and finish. With processing enabled, one worker scans 64 attachments at a time, fills missing media details and previews, and publishes `attachment.ready`. The builds come from [Martin Riedl](https://ffmpeg.martin-riedl.de/) for macOS and Linux (x64 and arm64) and [Gyan](https://github.com/GyanD/codexffmpeg/releases/tag/9.1) for Windows x64. The Linux builds need glibc 2.35 or newer and the system C++ runtime.
* Desktop `get_double_copy_capabilities` returns `supported`, `supports_images` and an optional `reason`. macOS and Windows support text and images. Linux has no repeated-copy reader.
* `get_file_type_icon` returns a registered PNG data URL or null. `GET /api/v1/ext-icons/{ext}` provides the shared fallback. `PUT` accepts a PNG up to 64 KiB and 512 × 512 pixels. Registered icons carry `X-Wzyrm-Icon-Source: registered` to replace an existing entry. Older clients can only fill empty entries.
* `POST /api/v1/attachments/{id}/clips` requires `attachments:read` and `items:write` for the destination channel. Send JSON with `channel_id` (ID or slug) and integer milliseconds `0 <= start_ms < end_ms`. The hub clamps the end to the probed duration and rejects an empty range. Optional fields include `tags`, `source_device` (alias `device`), `capture_id` (up to 128 bytes) and either `parent_id` for a reply or `thread_id` for an existing thread.
  * The hub renders the cut with FFmpeg, stores it by SHA-256 and generates its poster, scrub frames and media details. It returns the saved item with HTTP 201. Retrying the same request with the same actor and capture ID returns the item with HTTP 200. Reusing the ID for a different cut or destination returns 409. Missing tools return 503 with `code` set to `media_tools_missing`. An offline source also returns 503, without that code.
* `GET /api/v1/attachments/{id}/video-slice?start_ms=…&end_ms=…` returns an MP4. The audio route remains `/slice`. Both require ffmpeg and ffprobe. Desktop commands `copy_png_bytes_to_clipboard` and `prepare_png_drag` take raw PNG bytes. `prepare_wav_drag` takes a raw stereo 16-bit or 24-bit PCM WAV up to 512 MiB. Drag preparation accepts a URL-encoded filename in `X-Wzyrm-Filename` and returns a staged path for `start_native_drag`.

### Cross-device arrivals

* Bootstrap returns `device_id` and `device_name` for a paired session. The hub stamps its registered name on new posts. `GET /api/v1/items?lens=recent&device=…` excludes the current device before limiting results. A paired identity takes precedence over the supplied label. Live events echo the sending tab’s `X-Wzyrm-Client` as `client_id`. Replayed events carry `replayed: true`. Live Trash restores carry `restored: true` on `item.created` for a post or `item.updated` for an attachment. Clients refresh the item without announcing a new transfer.
* Creating a post with `metadata.send_to_clipboard: true` publishes `item.created`, then a live-only `clipboard.handoff` with `item_id`, `attachment_id`, optional `attachment_ids`, `source_device`, `kind`, `preview` and `trusted`. Only paired devices and direct local owners can request an automatic clipboard write. `POST /api/v1/items/{id}/clipboard` resends an existing post or its selected files using `source_device` and optional `attachment_id` or `attachment_ids`. It creates no new item.
* Desktop IPC `set_device_preferences` persists `deviceName` and `acceptClipboardHandoffs` locally. The main window writes accepted requests with `copy_text_to_clipboard` or `copy_attachment_to_clipboard`. Auxiliary windows refresh results without writing the clipboard.

### Desktop updates

* `get_updater_info` reports the desktop version and install support. The tray sends `wzyrm://check-updates` to the main window. Its `check_for_update` command retains one Tauri update in Rust. Only the matching `install_update({ updateId })` can install it. GitHub metadata alone grants no install handle.
* `wzyrm://update-progress` reports download, verification, installation, restart or failure. After verifying the signature and version, Rust blocks concurrent hub starts and reaps only its own child before installation. On macOS a separately running bundled hub blocks the swap. If installation fails, the app tries to restore the hub it stopped.
* Local startup and **Use This Computer** share the update lock. The desktop sets `WZYRM_DESKTOP_PIPE=1` and holds the writer of the child's stdin pipe. EOF requests a graceful shutdown even if the app crashes. The daemon binds its listener before opening SQLite.
* On macOS and Linux, startup can replace a verified older desktop orphan on `127.0.0.1:7433`. The desktop checks health, library identity, process ownership, executable, launch arguments and log descriptors. The bundled `wzyrmd --desktop-probe` reports its version, role and database path without opening the database. The old process must already hold that database. Only a verified process handle can receive SIGTERM. A missing check leaves the listener running. `check_local_hub` and `start_local_hub` expose `version`, `server_role`, `library_id` and an optional `warning` for an older local hub.

## 5. UI/UX Design ("Zero-Guilt Capture, Instant Discovery")

* **Aesthetic Direction:** Modern, minimal, high-craft dark workspace—high information density, refined hairline borders, crisp monospace metadata badges, smooth micro-interactions, and zero multiplayer chat clutter (no Server Boosts, Events, Member Lists, Voice Docks, GIF/Sticker/Nitro buttons).
* **Left Rail:**
  * Global lenses include **Everything**, **Devices** (opens **From devices** at `#lens/recent`), **Media** (visual grid across all channels), **Audio**, **Links**, **Files** and **Pinned**. Quick Find opens with `Cmd/Ctrl+K`.
  * Scratchpad (`#_`) stays in its own position and shows its expiry.
  * Drag channels or press Alt+Up/Down to move them within or across categories. Favorites stay in their own section.
* **Main Canvas:**
  * Header with channel title, inline type filter pills (`All | Images | Videos | Audio | Links | Files`), **Stream ↔ Grid** toggle, and channel/plugin actions.
  * **Stream View** groups posts by date. Streams and reply threads open at the latest message and follow new arrivals until you scroll up or jump to a post. Sending returns you to the bottom. Grid and From devices open at the top. User posts show a compact timestamp and device label. Automated posts also identify the author.
  * **Grid** groups loaded images locally when **Stack similar** is enabled. Exact duplicates (matching nonempty `blob_hash`) stack together; near-duplicates stack pairwise against the lead image within the same local day when both have informative (non-flat) 64-bit `metadata.dhash` values within six bits (no transitive chaining across unrelated images). Clicking a stack badge expands its members inline with Collapse, Select all, and Compare actions. Stream and the underlying records stay intact.
  * **Files List and Audio** page through matching attachments, including media saved on its own. For Audio, embedded tempo and key tags take priority, followed by file tags, post tags, filename hints and optional in-browser estimates. The shared Web Audio engine owns playback, A/B pins, RMS matching and preview volume.
  * **Sample Editor** uses the same sampler voice in an AudioWorklet and a worker that renders one pass to stereo WAV. Register a self-contained processor factory through `registerTimeStretchAlgorithm` in `ui/src/lib/sampler/dsp/registry.ts` so both bundles see it. Keep per-frame reads allocation-free. The voice owns timing, gain, ADSR and fades. Both Akai cyclic stretching and **Grain (Texture)** read the original samples with shared stereo timing. Grain seeds its source and hop jitter on reset. Older patches default to 65 ms grains and 25% Flux. The worker builds peak, RMS and band-energy levels from the same output blocks. Renaming the WAV reuses the rendered blob.
  * **Message text** stays as Markdown source in the API, SQLite and full-text search. `internal/db/markdown.go` skips fenced and inline code when extracting tags and preview URLs on save or edit. `RichText.svelte` renders typed blocks and inline nodes as escaped text, with a local syntax highlighter and no HTML injection. Public share pages show escaped source. Explicit link clicks pass HTTP, HTTPS or a validated mail link to `open_external_url` on desktop. Tab actions still accept only HTTP and HTTPS.
  * **Rich Cards:** Lightbox image viewer, HTTP Range video player, interactive canvas waveform player for audio, locally cached OpenGraph cards, live cross-channel `item_refs` cards, 1-click Copy / Download / Pin / Tag / Move / Delete.
* **Bottom Drop Bar:** Paste anywhere (`Cmd/Ctrl+V`), full-window drag-and-drop overlay, inline `#tag` extraction, concurrent chunked upload progress pills, and offline queue indicator.

---

## 6. Tailscale & Headscale Networking

* The desktop starts `wzyrmd` on loopback (default `127.0.0.1:7433`). Direct loopback requests have owner access. Forwarded requests never inherit it.
* `GET /api/v1/discovery/config` reads the saved Local Wi-Fi setting. Posting `{"enabled":true}` adds an HTTP listener on a private IPv4 address at the same port and advertises that address via mDNS. The daemon restores the setting on restart and follows address changes. Disabling closes the extra socket and its WebSockets. An explicit network `--listen` remains bound.
* Local Wi-Fi or an explicit network bind requires a paired session or scoped token for remote library access, even in `none` mode. The app shell, health check, public pairing handshake and expiring share links retain their own access rules. Without enforced pairing, a trusted loopback Serve proxy or embedded `tsnet` identity can authenticate a Tailscale peer.
* `POST /api/v1/pairing` accepts `{"method":"lan"}` or `{"method":"tailscale"}`. The latter requires active HTTPS through Serve or embedded `tsnet`. Both require a successful health check for this library before issuing a five-minute link. Unavailable routes return HTTP 409 with `method`, `error`, `message` and `action`. Older callers can omit the method.
* The API and live events expose `state` alongside legacy `status`. Waiting includes `requested`. Approval reserves the device ID. Only a successful `POST /api/v1/pairing/claim` registers the device, returns its session credential and emits `device.paired` with `status: claimed` and `state: connected`. Pairing tokens and device credentials are stored as hashes.

---

## 7. Agent-Native & Plugin Architecture

* **CLI (`wzyrm`):** Scriptable `--json` output on every command (`post`, `ls`, `search`, `get`, `tag`, `ref`, `watch`, `channel`, `thread`, `token`, `export`, `mcp`).
* **REST + WebSocket Event Bus (`/api/v1/*`, `/api/v1/events?since_seq=N`):** Versioned JSON API + cursor-replayable real-time events for Hermes Message Gateway adapters, coding agents, and reactive plugins.
  * WebSocket replay reads all pages through the sequence recorded at subscription. Without a cursor, live delivery starts at the handshake. The optional comma-separated `channels` filter accepts IDs or slugs and includes global events during replay and live delivery. The hub recovers durable events from the log when concurrent writers publish out of order or the live queue fills. Ephemeral status messages can still drop.
  * `GET /api/v1/search?q=…` returns `results`, `total_count`, `has_more`, `has_older` and `has_newer` with or without `page=1`. Quick Find uses relevance with an item ID tie-breaker. Saved views use `sort=newest` for descending item IDs. Apply `limit` and `offset` to the ordered matches.
  * `GET /api/v1/files` and `GET /api/v1/audio` return ordered `rows` of `attachment_id` with optional `bpm` and `key`. Resolve IDs against `items`, which includes each parent once with all its files. Channel read grants, `channel`, `kind`, `date` or `after`/`before` and filters apply before `limit` (default 100, maximum 200) and `offset`. `total_count` counts matching files and `has_more` signals another page. Sort by `date`, `name`, `size`, `type` or `channel` with `_asc` or `_desc`. The default is `date_desc`.
  * Files accepts a structured search in `q` and a literal substring in `filename`. `extensions` and `total_files` cover matches before `ext`. Use `ext=` for files without an extension. Stream and Grid use `/items?lens=files` for posts with any attachment. In Files, `kind=document` selects only documents and `kind=other` selects generic files. The legacy `lens=file` still selects both.
  * Audio matches all words of `q` across filenames, notes, tags, channels, named regions, transcripts and metadata. Use `bpm_min`, `bpm_max` and `key` to narrow results. Sorts also include `bpm` and `key`. `total_files` precedes channel and key filters. Each facet (`channels`, `keys`) applies the other filter. `POST /api/v1/audio` accepts the same parameters and a temporary JSON map of attachment IDs to `{bpm?, key?}` for local estimates. The hub discards the map after the query.
  * On a 404 from either indexed endpoint the UI pages through older item metadata, deduplicates posts and applies filters, sorting and counts locally. Audio reads `type=audio`. Files combines `type=file`, `type=audio` and `type=media` or uses the saved view's search. Other failures remain retryable. The UI omits the tab ID on reads and on writes to pre-0.3 hubs. Cross-origin Web Audio requests use `cors=1` to avoid reusing a cached inline preview without CORS headers.
  * `url:https://example.com/guide` looks up saved links, canonical links and URLs in notes through the derived `item_urls` index. Page keys ignore HTTP versus HTTPS, leading `www.`, fragments, trailing slashes and tracking parameters (`utm_*`, `fbclid`, `gclid`, `ref`, `s`, `t`). Paths and values such as `?v=AbC` retain case. Results identify the matched embed in `match_context.link_id` or the saved body URL in `match_context.url`.
  * `POST /api/v1/usage` records `item_id`, optional `attachment_id`, `action` (`drag`, `copy`, `download`, `share`, `open_with`), `source_device` and an optional RFC 3339 `used_at` (defaults to now). Clients queue actions per library and include `library_id` on retry. The hub deduplicates retries and keeps the newest 500 events within 90 days. Snapshots include `asset_usage`. The ephemeral `usage.updated` WebSocket event carries no asset details and prompts open windows to refresh with their own read grants.
  * `GET /api/v1/usage?limit=50&action=drag&channel=general` returns an array of hydrated items, newest matching use per item and attachment first. `last_used` carries the action, time, device and optional file ID. The optional `q` accepts search filters, and `limit` caps at 500. Both usage routes require `channels:read` or an item read grant. Explicit `items:read:<slug>` grants narrow access even with `channels:read`. Deleted posts and files are excluded before pagination.
  * Search supports `used:true`, rolling windows such as `used:7d` or `used:30d`, and `action:drag` (also `used:drag`). Combine them with other filters, for example `used:7d action:drag type:image`. The search endpoint also requires `search:read` and groups matching files by post. Quick Find requests individual files through the usage endpoint.
  * Quick Find translates memory phrases into structured queries on the device. Local date ranges use inclusive ISO bounds. `last week` includes today and the preceding six days, weeks start Monday and seasons use the last completed Northern Hemisphere calendar season. `device:` matches part of a device name, with `phone` also matching common phone names and paired mobile devices. `duration:` accepts comparisons in milliseconds, seconds, minutes or hours. `orient:`, `is:screenshot`, `color:` and duration constraints return `matched_attachment_ids` for files satisfying the constraints together.
  * Full-text results can include `match_context` with `source`, `label`, `snippet` and `highlights`. Each `{start,end}` span counts Unicode code points in the snippet, with an exclusive end. Sources are `body`, `tag`, `title`, `link`, `article`, `filename`, `ocr` and `transcript`. Specific sources include `attachment_id`, `link_id` or `timestamp_ms` when available. `PATCH /api/v1/attachments/{id}/text` accepts `transcript_cues` as an array of `{start_ms,text}` objects. Their joined text must agree with `extracted_text` if supplied. Replacing text alone clears old timing data.
  * `GET /api/v1/attachments/{id}/similar` excludes the reference attachment. `POST /api/v1/search/similar` compares a temporary raw or multipart image up to 32 MiB. The hub reuses a stored signature for identical bytes and can decode new PNG, JPEG, GIF or WebP references up to 40 megapixels. Other formats can still match an exact copy. Resubmit the returned `signature` as JSON to refine a search.
  * Both similarity endpoints require `search:read`, accept `q`, `limit` and `offset`, and return an item per matching attachment with `similarity` containing `attachment_id`, `exact` and `distance`. Exact copies rank first, then smaller distances. An optional `indexing: true` signals that older images are still being processed.
  * The `auto_download_media` master switch governs both `media_platforms` and the independent `auto_download_direct_files` preference (default on). Platform matches take precedence. Native downloads validate public addresses on every hop and check signatures before ingest. The `max_download_mb` budget applies per file. Extractors save readable metadata in link embeds and keep `source_platform`, `source_position`, title, creator and license alongside file metadata when available.
  * Media downloads send ephemeral `xdl.started` and `xdl.finished` events keyed by `item_id` and canonical `url`. A finish reports `ok` for new attachments, `skipped` for no new media (including text-only posts), or `failed` with an `error` for a retryable failure.
  * `POST /api/v1/channels/reorder` requires `channels:write`. Send `channel_id`, `category_id` (null for top level) and optional `before_id`. Omit the anchor to append to that group. The transaction preserves hidden channels, excludes Scratchpad, updates positions and publishes a replayable `channels.reordered` event with the move as its payload. A stale anchor returns 409.
  * `GET /api/v1/status` and bootstrap include `hub.host_name` for the computer holding the offline cache. `POST /api/v1/offline-pins` keeps managed blobs on that hub. Removing a file pin leaves post and channel pins intact.
  * `PATCH /api/v1/channels/{idOrSlug}` keeps the channel ID stable. Submitting `name` regenerates the slug using the creation rules, even when confirming an unchanged name. An explicit `slug` overrides that choice. A slug change moves the local `views/` directory and updates routing rules, saved search scopes, the last channel preference and channel-specific read and write grants. The response and `channel.updated` payload include `old_slug` only when the slug changes. A duplicate slug or occupied destination returns 409. The `#_` scratchpad cannot be renamed.
  * `POST /api/v1/rules` and `PATCH /api/v1/rules/{id}` return 400 if an enabled rule lacks a match condition or an action. Disabled rules can be saved for later editing.
  * Deleting a channel removes its channel-specific read and write grants from API tokens. Reusing the slug does not restore those grants. Broader scopes and grants for other channels remain in effect.
  * `GET /api/v1/items/{id}/around?window_sec=3600&limit=80` requires `channels:read`. A missing or deleted anchor returns 404. The inclusive window extends 60 seconds to 30 days on each side. The limit includes the anchor and caps at 200. Two indexed scans in one read transaction select live item IDs by creation time and then ID across all channels and threads. A single page is hydrated in chronological order. The response includes `anchor`, `items`, the effective `window_sec`, returned neighbor counts (`before_count`, `after_count`), and flags for additional matches inside the window (`has_earlier`, `has_later`).
* **Hermes Gateway Readiness:** Channels/Threads map 1:1 to Hermes canonical sessions; `author_kind: "agent"`, streaming `PATCH /api/v1/items/:id` edits, ephemeral `agent.status` WS frames, and `item_refs` cross-channel collection replies work natively.
* **Out-of-Process Plugins (`plugins/*.toml`):** Reactive event triggers (e.g., `yt-dlp` on `#twt-download`, optional OCR) + declarative UI actions (e.g., *Export Channel → Obsidian Vault*) callable in any language with zero daemon crash risk.
    HTTP actions must return a complete response of at most 64 KiB. Interrupted or oversized replies produce an action error.

---

## 8. Phased Roadmap

* **Phase 1 (Current — Daily-Driver Vertical Slice):**
  * `wzyrmd` Go daemon, SQLite/FTS5, pluggable `BlobStore` (`local` w/ APFS CoW + `linked` + `views/` symlinks + optional `s3` SigV4 backend), chunked resumable uploads, HTTP Range streaming, `ffmpeg` posters/waveforms, async OpenGraph unfurler, TTL pruner.
  * `tailscale serve`, `tailscaled` LocalAPI awareness, embedded `tsnet` (with Headscale `--control-url`), scoped API tokens.
  * Svelte 5 Web/PWA UI (Discord-inspired single-player layout, Channels + Standalone & Reply Threads + Categories, Stream ↔ Global Media Grid, `Cmd/Ctrl+K` structured search, `#tags`, `item_refs`, inline waveform/video/image lightbox, Android Web Share Target, IndexedDB cache + offline capture queue).
  * `wzyrm` Go CLI (`--json`, piping, `watch`, `mcp` stdio server, `export`).
* **Phase 2 — Tauri v2 Desktop App (macOS + Windows):**
  * Native window, menu bar / system tray, independent Quick Capture and Quick Find shortcuts, local cache, native clipboard hooks, native drag-out to Finder/Explorer/DAWs.
* **Phase 3 — Ecosystem & Integrations:**
  * Reference plugins (`yt-dlp` channel pipe, Obsidian vault exporter, local OCR indexer) + reference Hermes Message Gateway adapter.
