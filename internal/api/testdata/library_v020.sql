-- Populated tables from v0.2.0 (schema 3), before attachment trash and file_index.
CREATE TABLE IF NOT EXISTS meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS channels (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    icon TEXT NOT NULL DEFAULT '',
    category_id TEXT REFERENCES categories(id) ON DELETE SET NULL,
    position INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT 'stream',
    default_view TEXT NOT NULL DEFAULT 'stream',
    default_ttl_sec INTEGER,
    settings_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL
);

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
    metadata_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS item_refs (
    source_item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    target_item_id TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    relation TEXT NOT NULL DEFAULT 'embed',
    position INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (source_item_id, target_item_id, relation)
);

INSERT INTO meta VALUES ('schema_version','3'),('seq','3'),('library_id','legacy-library');
INSERT INTO channels (id,slug,name,created_at) VALUES ('c','audio','Audio','2026-01-01T00:00:00Z');
INSERT INTO items (id,seq,channel_id,metadata_json,created_at,updated_at,deleted_at) VALUES
    ('original',1,'c','{}','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',NULL),
    ('edit',2,'c','{"derived_kind":"audio_edit","source_item_id":"original","source_attachment_id":"take"}',
        '2026-01-02T00:00:00Z','2026-01-02T00:00:00Z',NULL),
    ('deleted',3,'c','{}','2026-01-03T00:00:00Z','2026-01-03T00:00:00Z','2026-01-04T00:00:00Z');
INSERT INTO item_refs (source_item_id,target_item_id,relation) VALUES ('edit','original','derived');
INSERT INTO attachments (id,item_id,kind,filename,mime_type,metadata_json,created_at) VALUES
    ('take','original','audio','take.m4a','audio/mp4','{}','2026-01-01T00:00:00Z'),
    ('loop','original','audio','loop_128_Am.flac','audio/flac','{}','2026-01-01T00:00:01Z'),
    ('mix','original','audio','mix.mp3','audio/mpeg','{"TBPM":"92"}','2026-01-01T00:00:02Z'),
    ('score','original','document','score.pdf','application/pdf','{}','2026-01-01T00:00:03Z'),
    ('zip','original','file','session.zip','application/zip','{}','2026-01-01T00:00:04Z'),
    ('bounce','edit','audio','bounce.wav','audio/wav','{}','2026-01-02T00:00:00Z'),
    ('gone','deleted','audio','gone.wav','audio/wav','{}','2026-01-03T00:00:00Z');
