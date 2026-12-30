PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

INSERT OR IGNORE INTO meta (key, value) VALUES ('seq', '0');
INSERT OR IGNORE INTO meta (key, value) VALUES ('schema_version', '1');

CREATE TABLE IF NOT EXISTS categories (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    icon TEXT NOT NULL DEFAULT '',
    tint TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL DEFAULT 0,
    collapsed INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS channels (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    icon TEXT NOT NULL DEFAULT '',
    tint TEXT NOT NULL DEFAULT '',
    category_id TEXT REFERENCES categories(id) ON DELETE SET NULL,
    position INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT 'stream',
    default_view TEXT NOT NULL DEFAULT 'stream',
    default_ttl_sec INTEGER,
    settings_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS channel_local_folders (
    channel_id TEXT PRIMARY KEY REFERENCES channels(id) ON DELETE CASCADE,
    path TEXT NOT NULL,
    identity TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS channel_redirects (
    source_kind TEXT NOT NULL CHECK (source_kind IN ('id', 'slug')),
    source_key TEXT NOT NULL,
    target_channel_id TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (source_kind, source_key)
);

CREATE INDEX IF NOT EXISTS idx_channel_redirects_target ON channel_redirects(target_channel_id);

CREATE TABLE IF NOT EXISTS threads (
    id TEXT PRIMARY KEY,
    channel_id TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    parent_item_id TEXT REFERENCES items(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    icon TEXT NOT NULL DEFAULT '',
    archived INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    last_activity_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_threads_channel ON threads(channel_id, archived, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_threads_parent_item ON threads(parent_item_id);

CREATE TABLE IF NOT EXISTS items (
    id TEXT PRIMARY KEY,
    seq INTEGER NOT NULL UNIQUE,
    channel_id TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    thread_id TEXT REFERENCES threads(id) ON DELETE CASCADE,
    author_kind TEXT NOT NULL DEFAULT 'user',
    author_name TEXT NOT NULL DEFAULT 'me',
    actor_id TEXT NOT NULL DEFAULT '',
    source_device TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL DEFAULT '',
    pinned INTEGER NOT NULL DEFAULT 0,
    pinned_at TEXT,
    pinned_by TEXT NOT NULL DEFAULT '',
    expires_at TEXT,
    metadata_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    deleted_at TEXT
);

CREATE TABLE IF NOT EXISTS capture_receipts (
    actor_id TEXT NOT NULL,
    capture_id TEXT NOT NULL,
    item_id TEXT UNIQUE REFERENCES items(id) ON DELETE SET NULL,
    digest BLOB NOT NULL,
    PRIMARY KEY (actor_id, capture_id)
);

CREATE TABLE IF NOT EXISTS capture_upload_receipts (
    actor_id TEXT NOT NULL,
    capture_id TEXT NOT NULL,
    request_digest BLOB NOT NULL,
    PRIMARY KEY (actor_id, capture_id, request_digest),
    FOREIGN KEY (actor_id, capture_id) REFERENCES capture_receipts(actor_id, capture_id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_items_channel_created ON items(channel_id, thread_id, deleted_at, id DESC);
CREATE INDEX IF NOT EXISTS idx_items_thread ON items(thread_id, id) WHERE thread_id IS NOT NULL AND deleted_at IS NULL;
-- Keep ID first so broad date filters can stop at LIMIT without sorting.
CREATE INDEX IF NOT EXISTS idx_items_active_date ON items(id DESC, julianday(created_at)) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_items_tab_dump ON items(id DESC)
    WHERE deleted_at IS NULL AND CASE WHEN json_valid(metadata_json) THEN json_extract(metadata_json, '$.kind') END = 'tab_dump';
CREATE UNIQUE INDEX IF NOT EXISTS idx_items_arena_import ON items(
    json_extract(metadata_json, '$.arena_parent_id'), json_extract(metadata_json, '$.arena_channel_slug'),
    json_extract(metadata_json, '$.arena_block_type') = 'Channel', json_extract(metadata_json, '$.arena_block_id')
) WHERE actor_id = 'system:arena';
CREATE INDEX IF NOT EXISTS idx_items_seq ON items(seq);
CREATE INDEX IF NOT EXISTS idx_items_expires ON items(expires_at) WHERE expires_at IS NOT NULL AND pinned = 0 AND deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS attachments (
    id TEXT PRIMARY KEY,
    item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    storage_mode TEXT NOT NULL DEFAULT 'managed',
    storage_backend TEXT NOT NULL DEFAULT 'local',
    blob_hash TEXT NOT NULL DEFAULT '',
    linked_path TEXT NOT NULL DEFAULT '',
    filename TEXT NOT NULL,
    mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes INTEGER NOT NULL DEFAULT 0,
    width INTEGER,
    height INTEGER,
    duration_ms INTEGER,
    sample_rate INTEGER,
    bit_depth INTEGER,
    audio_channels INTEGER,
    thumb_path TEXT NOT NULL DEFAULT '',
    sprite_path TEXT NOT NULL DEFAULT '',
    sprite_frames INTEGER,
    waveform_json TEXT NOT NULL DEFAULT '',
    extracted_text TEXT NOT NULL DEFAULT '',
    transcript_cues_json TEXT NOT NULL DEFAULT '',
    metadata_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    deleted_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_attachments_item ON attachments(item_id);
CREATE INDEX IF NOT EXISTS idx_attachments_kind ON attachments(kind, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_hash ON attachments(blob_hash);
CREATE INDEX IF NOT EXISTS idx_attachments_linked_path ON attachments(linked_path) WHERE storage_mode = 'linked';

CREATE TABLE IF NOT EXISTS file_index (
    id TEXT PRIMARY KEY REFERENCES attachments(id) ON DELETE CASCADE,
    item_id TEXT NOT NULL,
    channel_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    extension TEXT NOT NULL,
    filename TEXT NOT NULL,
    name_key BLOB NOT NULL,
    type_key TEXT NOT NULL,
    size_bytes INTEGER NOT NULL,
    saved_at TEXT NOT NULL,
    posted_at TEXT NOT NULL,
    bpm REAL,
    music_key TEXT,
    audio_text TEXT
);
CREATE INDEX IF NOT EXISTS idx_files_item ON file_index(item_id);
CREATE INDEX IF NOT EXISTS idx_files_ext ON file_index(extension, saved_at DESC, id);
CREATE INDEX IF NOT EXISTS idx_files_date ON file_index(saved_at DESC, id);
CREATE INDEX IF NOT EXISTS idx_files_size ON file_index(size_bytes, id);
CREATE INDEX IF NOT EXISTS idx_files_name ON file_index(name_key, id);
CREATE INDEX IF NOT EXISTS idx_files_type ON file_index(type_key, id);
CREATE INDEX IF NOT EXISTS idx_files_channel ON file_index(channel_id, kind, extension);
CREATE INDEX IF NOT EXISTS idx_files_kind ON file_index(kind, saved_at DESC, id, extension);
CREATE INDEX IF NOT EXISTS idx_audio_facets ON file_index(music_key, channel_id, id) WHERE kind='audio';
CREATE INDEX IF NOT EXISTS idx_audio_bpm ON file_index(bpm, id, channel_id, music_key) WHERE kind='audio';

CREATE TABLE IF NOT EXISTS asset_usage (
    id TEXT PRIMARY KEY,
    item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    attachment_id TEXT REFERENCES attachments(id) ON DELETE CASCADE,
    action TEXT NOT NULL CHECK (action IN ('drag', 'copy', 'download', 'share', 'open_with')),
    source_device TEXT NOT NULL DEFAULT '',
    used_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_asset_usage_used_at ON asset_usage(used_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_usage_item ON asset_usage(item_id, used_at DESC);

CREATE TABLE IF NOT EXISTS link_embeds (
    id TEXT PRIMARY KEY,
    item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    canonical_url TEXT NOT NULL DEFAULT '',
    domain TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    image_blob_hash TEXT NOT NULL DEFAULT '',
    favicon_hash TEXT NOT NULL DEFAULT '',
    article_markdown TEXT NOT NULL DEFAULT '',
    article_text TEXT NOT NULL DEFAULT '',
    archive_version INTEGER NOT NULL DEFAULT 0,
    capture_mode TEXT NOT NULL DEFAULT '',
    media_hydrated INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_links_item ON link_embeds(item_id);
CREATE INDEX IF NOT EXISTS idx_links_domain ON link_embeds(domain);
CREATE INDEX IF NOT EXISTS idx_links_status ON link_embeds(status);

CREATE TABLE IF NOT EXISTS link_embed_media (
    link_id TEXT NOT NULL REFERENCES link_embeds(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    blob_hash TEXT NOT NULL,
    mime_type TEXT NOT NULL DEFAULT '',
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    size_bytes INTEGER NOT NULL DEFAULT 0,
    transparent INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    PRIMARY KEY (link_id, url)
);
CREATE INDEX IF NOT EXISTS idx_link_embed_media_blob ON link_embed_media(blob_hash);

CREATE TABLE IF NOT EXISTS item_urls (
    page TEXT NOT NULL,
    item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    PRIMARY KEY (page, item_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_item_urls_item ON item_urls(item_id);

CREATE TABLE IF NOT EXISTS tags (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE COLLATE NOCASE,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS item_tags (
    item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    tag_id TEXT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    source TEXT NOT NULL DEFAULT 'manual',
    PRIMARY KEY (item_id, tag_id)
);

CREATE INDEX IF NOT EXISTS idx_item_tags_tag_item ON item_tags(tag_id, item_id DESC);
DROP INDEX IF EXISTS idx_item_tags_tag;

CREATE TABLE IF NOT EXISTS attachment_tags (
    attachment_id TEXT NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    tag_id TEXT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    source TEXT NOT NULL DEFAULT 'manual',
    PRIMARY KEY (attachment_id, tag_id)
);

CREATE INDEX IF NOT EXISTS idx_attachment_tags_tag ON attachment_tags(tag_id, attachment_id);

CREATE TABLE IF NOT EXISTS item_refs (
    source_item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    target_item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    relation TEXT NOT NULL DEFAULT 'embed',
    position INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (source_item_id, target_item_id, relation)
);

CREATE INDEX IF NOT EXISTS idx_item_refs_target ON item_refs(target_item_id);

CREATE TABLE IF NOT EXISTS api_tokens (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    prefix TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    scopes_json TEXT NOT NULL DEFAULT '[]',
    actor_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    last_used_at TEXT,
    revoked_at TEXT
);

CREATE TABLE IF NOT EXISTS upload_sessions (
    id TEXT PRIMARY KEY,
    filename TEXT NOT NULL,
    mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    total_size INTEGER NOT NULL DEFAULT 0,
    received_bytes INTEGER NOT NULL DEFAULT 0,
    temp_path TEXT NOT NULL,
    sha256 TEXT NOT NULL DEFAULT '',
    attached INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'open',
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user_prefs (
    key TEXT PRIMARY KEY,
    value_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS saved_views (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    icon TEXT NOT NULL DEFAULT '',
    query TEXT NOT NULL,
    position INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS saved_view_states (
    view_id TEXT PRIMARY KEY REFERENCES saved_views(id) ON DELETE CASCADE,
    view_state_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS routing_rules (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    priority INTEGER NOT NULL DEFAULT 0,
    match_channel TEXT NOT NULL DEFAULT '',
    match_domain TEXT NOT NULL DEFAULT '',
    match_kind TEXT NOT NULL DEFAULT '',
    match_ext TEXT NOT NULL DEFAULT '',
    match_contains TEXT NOT NULL DEFAULT '',
    action_channel_slug TEXT NOT NULL DEFAULT '',
    action_add_tags_json TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS shares (
    id TEXT PRIMARY KEY,
    token TEXT NOT NULL UNIQUE,
    item_ids_json TEXT NOT NULL,
    attachment_ids_json TEXT NOT NULL DEFAULT '[]',
    include_post INTEGER NOT NULL DEFAULT 0,
    include_body INTEGER NOT NULL DEFAULT 0,
    snapshot_json TEXT NOT NULL DEFAULT '',
    is_live INTEGER NOT NULL DEFAULT 0,
    title TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_shares_token ON shares(token);

CREATE TABLE IF NOT EXISTS watched_files (
    path TEXT PRIMARY KEY,
    mtime_ns INTEGER NOT NULL,
    size_bytes INTEGER NOT NULL,
    blob_hash TEXT NOT NULL DEFAULT '',
    item_id TEXT NOT NULL,
    ingested_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS devices (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'web',
    platform TEXT NOT NULL DEFAULT '',
    session_hash TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    last_seen_at TEXT,
    revoked_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_devices_session_hash ON devices(session_hash);

CREATE TABLE IF NOT EXISTS pairing_sessions (
    id TEXT PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    verify_code TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'waiting',
    device_name TEXT NOT NULL DEFAULT '',
    device_kind TEXT NOT NULL DEFAULT '',
    device_platform TEXT NOT NULL DEFAULT '',
    issued_device_id TEXT NOT NULL DEFAULT '',
    failed_code_attempts INTEGER NOT NULL DEFAULT 0,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_pairing_token_hash ON pairing_sessions(token_hash);

CREATE TABLE IF NOT EXISTS offline_pins (
    target_kind TEXT NOT NULL,
    target_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (target_kind, target_id)
);

CREATE TABLE IF NOT EXISTS events (
    seq INTEGER PRIMARY KEY,
    type TEXT NOT NULL,
    channel_id TEXT NOT NULL DEFAULT '',
    thread_id TEXT,
    item_id TEXT NOT NULL DEFAULT '',
    actor_id TEXT NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_events_channel ON events(channel_id, seq);
CREATE INDEX IF NOT EXISTS idx_events_deleted ON events(seq, item_id) WHERE type = 'item.deleted';

CREATE TABLE IF NOT EXISTS import_batches (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    mode TEXT NOT NULL,
    status TEXT NOT NULL,
    label TEXT NOT NULL,
    source_summary_json TEXT NOT NULL DEFAULT '{}',
    scope_json TEXT NOT NULL DEFAULT '{}',
    mapping_json TEXT NOT NULL DEFAULT '{}',
    filter_json TEXT NOT NULL DEFAULT '{}',
    options_json TEXT NOT NULL DEFAULT '{}',
    selection_json TEXT NOT NULL DEFAULT '{}',
    checkpoint_json TEXT NOT NULL DEFAULT '{}',
    stats_json TEXT NOT NULL DEFAULT '{}',
    warnings_json TEXT NOT NULL DEFAULT '[]',
    error_message TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    completed_at TEXT,
    rolled_back_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_import_batches_status ON import_batches(status, updated_at DESC);

CREATE TABLE IF NOT EXISTS import_records (
    batch_id TEXT NOT NULL REFERENCES import_batches(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    entity_kind TEXT NOT NULL,
    external_key TEXT NOT NULL,
    wzyrm_id TEXT NOT NULL,
    created_new INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    PRIMARY KEY (provider, entity_kind, external_key)
);

CREATE INDEX IF NOT EXISTS idx_import_records_batch ON import_records(batch_id, entity_kind);
CREATE INDEX IF NOT EXISTS idx_import_records_wzyrm ON import_records(entity_kind, wzyrm_id);

CREATE VIRTUAL TABLE IF NOT EXISTS items_fts USING fts5(
    item_id UNINDEXED,
    body,
    filenames,
    extracted_text,
    link_text,
    tags,
    tokenize = 'unicode61 remove_diacritics 2'
);
