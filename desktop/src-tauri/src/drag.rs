use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant, SystemTime};

use futures_util::future::try_join_all;
use futures_util::StreamExt;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
#[cfg(any(target_os = "macos", target_os = "windows", target_os = "linux"))]
use tauri::Emitter;
use tauri::{AppHandle, Manager, State, WebviewWindow};
use tokio::io::{AsyncWriteExt, BufWriter};
#[cfg(any(target_os = "macos", target_os = "windows", target_os = "linux"))]
use tokio::sync::oneshot;
use tokio::sync::Semaphore;
use url::Url;

use crate::drag_preview::{
    generate_drag_preview_png, infer_preview_kind, write_preview_png_atomic, PreviewItemInput,
};
use crate::AppState;

#[cfg(target_os = "macos")]
pub(crate) mod macos;

const FALLBACK_DRAG_ICON_PNG: &[u8] = include_bytes!("../icons/drag-badge.png");
const FALLBACK_DRAG_ICON_FILENAME: &str = "_fallback_drag_badge.png";
const MAX_CONCURRENT_DOWNLOADS: usize = 4;
const DOWNLOAD_IDLE: Duration = Duration::from_secs(15);
const DOWNLOAD_TIMEOUT_MESSAGE: &str =
    "File download timed out. Check the hub connection and try again.";
pub const OUTBOUND_DRAG_GRACE_MS: u64 = 750;
pub const EAGER_PREWARM_MAX_BYTES: u64 = 25 * 1024 * 1024;
pub const DRAG_CACHE_MAX_BYTES: u64 = 512 * 1024 * 1024;

static PART_COUNTER: AtomicU64 = AtomicU64::new(1);

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct DragAttachment {
    pub id: String,
    pub filename: String,
    #[serde(alias = "contentUrl")]
    pub content_url: String,
    #[serde(default)]
    pub kind: Option<String>,
    #[serde(default, alias = "thumbUrl")]
    pub thumb_url: Option<String>,
    #[serde(default, alias = "sizeBytes")]
    pub size_bytes: Option<u64>,
    #[serde(default)]
    pub library_id: Option<String>,
    #[serde(default)]
    pub blob_hash: Option<String>,
    #[serde(default)]
    pub linked: bool,
}

pub type DragFileInput = DragAttachment;

fn cache_scope(fields: &[&str]) -> String {
    // Credentials and URLs must never appear in a cache path.
    let mut hash = Sha256::new();
    for field in fields {
        hash.update((field.len() as u64).to_le_bytes());
        hash.update(field);
    }
    let digest = format!("{:x}", hash.finalize());
    digest[..24].to_owned()
}

impl DragAttachment {
    fn managed_original(&self) -> bool {
        // Derived audio/video URLs still carry the byte count of the original.
        let route = self
            .content_url
            .split(['?', '#'])
            .next()
            .unwrap_or_default();
        !self.linked && route.ends_with("/content")
    }

    fn expected_size(&self) -> Option<u64> {
        self.size_bytes.filter(|_| self.managed_original())
    }

    fn expected_hash(&self) -> Option<&str> {
        self.blob_hash.as_deref().filter(|hash| {
            self.managed_original()
                && hash.len() == 64
                && hash.bytes().all(|c| c.is_ascii_hexdigit())
        })
    }

    fn valid_size(&self, size: u64) -> bool {
        self.expected_size()
            .map_or(size > 0, |expected| size == expected)
    }

    pub(crate) fn cache_path(&self, root: &Path, hub: &str, token: Option<&str>) -> PathBuf {
        if !self.linked && !self.managed_original() {
            return self.scoped_path(root, hub, token);
        }
        // Group name revisions without ever sharing paths with another hub, session or blob.
        let name = sanitize_filename(&self.filename);
        let identity = cache_scope(&[
            hub,
            token.unwrap_or_default(),
            self.library_id.as_deref().unwrap_or_default(),
            &self.id,
            &self.content_url,
            self.blob_hash.as_deref().unwrap_or_default(),
        ]);
        let dir = format!(
            "{}_{identity}.{}",
            sanitize_id(&self.id),
            cache_scope(&[&name])
        );
        if self.linked {
            return fresh_path(root, &dir, &name);
        }
        root.join(dir).join(name)
    }

    fn scoped_path(&self, root: &Path, hub: &str, token: Option<&str>) -> PathBuf {
        let name = sanitize_filename(&self.filename);
        let id = sanitize_id(&self.id);
        let scope = cache_scope(&[
            hub,
            token.unwrap_or_default(),
            self.library_id.as_deref().unwrap_or_default(),
            &self.id,
            &self.content_url,
            &name,
            self.blob_hash.as_deref().unwrap_or_default(),
        ]);
        root.join(format!("{id}_{scope}")).join(name)
    }

    async fn cached(&self, path: &Path) -> bool {
        tokio::fs::symlink_metadata(path)
            .await
            .is_ok_and(|meta| meta.is_file() && self.valid_size(meta.len()))
    }
}

#[derive(Debug, Clone, Serialize)]
pub struct OutboundDragEventPayload {
    pub filenames: Vec<String>,
    pub generation: u64,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub accepted: Option<bool>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub cancelled: Option<bool>,
}

#[derive(Debug, Default)]
struct OutboundDragState {
    generation: u64,
    active_paths: Option<Vec<PathBuf>>,
    preparing: HashMap<u64, CachePreparation>,
    revisions: HashMap<String, (u64, String)>,
    last_ended_at: Option<Instant>,
}

// A late drop callback and a new start must never update the guard and its paths separately.
#[derive(Debug, Clone, Default)]
pub struct OutboundDragTracker(Arc<Mutex<OutboundDragState>>);

#[derive(Debug)]
struct CachePreparation {
    paths: Vec<PathBuf>,
    previews_done: bool,
}

struct CacheReservation {
    tracker: OutboundDragTracker,
    id: u64,
}

impl CacheReservation {
    fn finish_previews(&self, root: &Path, max_bytes: u64) {
        if let Some(job) = self.tracker.0.lock().unwrap().preparing.get_mut(&self.id) {
            job.previews_done = true;
        }
        evict_drag_cache_lru(root, max_bytes, &self.tracker);
    }

    fn staged(&self, ready: &[(DragAttachment, PathBuf)]) {
        let mut state = self.tracker.0.lock().unwrap();
        for (_, path) in ready {
            let Some((scope, name)) = path.parent().and_then(cache_revision) else {
                continue;
            };
            // A slow prewarm of the old name can finish after the new drag.
            let latest = state.revisions.entry(scope.to_owned()).or_default();
            if latest.0 < self.id {
                *latest = (self.id, name.to_owned());
            }
        }
    }

    fn warm_in_background(
        self,
        root: PathBuf,
        max_bytes: u64,
        previews: impl std::future::Future<Output = ()> + Send + 'static,
    ) {
        // Let slow previews finish in the background without pinning originals indefinitely.
        tokio::spawn(async move {
            let _ = tokio::time::timeout(Duration::from_secs(5), previews).await;
            let _ =
                tokio::task::spawn_blocking(move || self.finish_previews(&root, max_bytes)).await;
        });
    }
}

impl Drop for CacheReservation {
    fn drop(&mut self) {
        let mut state = self.tracker.0.lock().unwrap();
        state.preparing.remove(&self.id);
        if state.preparing.is_empty() {
            state.revisions.clear();
        }
    }
}

impl OutboundDragTracker {
    fn reserve(&self, paths: Vec<PathBuf>) -> CacheReservation {
        let id = PART_COUNTER.fetch_add(1, Ordering::Relaxed);
        self.0.lock().unwrap().preparing.insert(
            id,
            CachePreparation {
                paths,
                previews_done: false,
            },
        );
        CacheReservation {
            tracker: self.clone(),
            id,
        }
    }

    pub fn new() -> Self {
        Self::default()
    }

    pub fn begin(&self) -> u64 {
        self.begin_with_paths(Vec::new())
    }

    pub fn begin_with_paths(&self, paths: Vec<PathBuf>) -> u64 {
        let mut state = self.0.lock().unwrap();
        state.generation += 1;
        state.active_paths = Some(paths);
        state.generation
    }

    fn is_current(&self, generation: u64) -> bool {
        let state = self.0.lock().unwrap();
        state.generation == generation && state.active_paths.is_some()
    }

    pub fn end(&self, generation: u64) -> bool {
        self.end_at(generation, Instant::now())
    }

    pub fn end_at(&self, generation: u64, now: Instant) -> bool {
        let mut state = self.0.lock().unwrap();
        if state.generation != generation || state.active_paths.take().is_none() {
            return false;
        }
        state.last_ended_at = Some(now);
        true
    }

    pub fn protected_paths(&self) -> Vec<PathBuf> {
        self.0
            .lock()
            .unwrap()
            .active_paths
            .clone()
            .unwrap_or_default()
    }

    pub fn is_active(&self) -> bool {
        self.is_active_at(Instant::now())
    }

    pub fn is_active_at(&self, now: Instant) -> bool {
        let state = self.0.lock().unwrap();
        state.active_paths.is_some()
            || state.last_ended_at.is_some_and(|ended| {
                now.saturating_duration_since(ended) < Duration::from_millis(OUTBOUND_DRAG_GRACE_MS)
            })
    }

    #[cfg(target_os = "macos")]
    async fn wait_for_release(
        &self,
        generation: u64,
        interval: Duration,
        buttons: impl Fn() -> usize,
    ) {
        // A single button snapshot can disagree with the event stream during a drag.
        let mut released = false;
        loop {
            tokio::time::sleep(interval).await;
            if !self.is_current(generation) {
                return;
            }
            let down = primary_pressed(buttons());
            if !down && released {
                return;
            }
            released = !down;
        }
    }
}

#[cfg(target_os = "macos")]
fn primary_pressed(buttons: usize) -> bool {
    buttons & 1 != 0
}

#[cfg(any(target_os = "macos", target_os = "windows", target_os = "linux"))]
fn finish_outbound_drag(app: &AppHandle, payload: &OutboundDragEventPayload, accepted: bool) {
    if app
        .state::<AppState>()
        .outbound_drag
        .end(payload.generation)
    {
        let mut ended = payload.clone();
        ended.accepted = Some(accepted);
        ended.cancelled = Some(!accepted);
        let _ = app.emit("wzyrm://outbound-drag-end", &ended);
    }
}

pub fn should_skip_eager_prewarm(att: &DragAttachment, eager: bool) -> bool {
    eager && att.size_bytes.is_some_and(|b| b > EAGER_PREWARM_MAX_BYTES)
}

#[tauri::command]
pub fn is_outbound_drag_active(state: State<'_, AppState>) -> bool {
    state.outbound_drag.is_active()
}

/// Sanitize an attachment ID into a safe single directory component.
pub fn sanitize_id(raw: &str) -> String {
    let cleaned: String = raw
        .chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() || c == '-' || c == '_' {
                c
            } else {
                '_'
            }
        })
        .take(128)
        .collect();
    let trimmed = cleaned.trim_matches('_');
    if trimmed.is_empty() {
        "item".to_string()
    } else {
        trimmed.to_string()
    }
}

const MAX_FILENAME_BYTES: usize = 240;
const MAX_EXT_BYTES: usize = 32;

fn truncate_utf8_bytes(s: &str, max_bytes: usize) -> &str {
    if s.len() <= max_bytes {
        return s;
    }
    let mut end = 0;
    for (idx, ch) in s.char_indices() {
        let next = idx + ch.len_utf8();
        if next > max_bytes {
            break;
        }
        end = next;
    }
    &s[..end]
}

pub fn sanitize_filename(raw: &str) -> String {
    let base = raw
        .rsplit(['/', '\\'])
        .next()
        .unwrap_or("")
        .trim();

    let mut out = String::with_capacity(base.len());
    for ch in base.chars() {
        if ch.is_control() || matches!(ch, '<' | '>' | ':' | '"' | '/' | '\\' | '|' | '?' | '*') {
            out.push('_');
        } else {
            out.push(ch);
        }
    }

    // Strip all trailing dots and spaces (Windows rejects filenames ending in either).
    let mut trimmed = out.trim().trim_end_matches(['.', ' ']).to_string();

    if trimmed.is_empty() || trimmed == "." || trimmed == ".." {
        return "attachment".to_string();
    }

    let stem_upper = trimmed
        .split('.')
        .next()
        .unwrap_or("")
        .to_ascii_uppercase();
    let is_windows_reserved = matches!(
        stem_upper.as_str(),
        "CON"
            | "PRN"
            | "AUX"
            | "NUL"
            | "COM1"
            | "COM2"
            | "COM3"
            | "COM4"
            | "COM5"
            | "COM6"
            | "COM7"
            | "COM8"
            | "COM9"
            | "LPT1"
            | "LPT2"
            | "LPT3"
            | "LPT4"
            | "LPT5"
            | "LPT6"
            | "LPT7"
            | "LPT8"
            | "LPT9"
    );
    if is_windows_reserved {
        trimmed.insert(0, '_');
    }

    if trimmed.len() > MAX_FILENAME_BYTES {
        let p = Path::new(&trimmed);
        let ext = p.extension().and_then(|e| e.to_str()).unwrap_or("");
        let stem = p.file_stem().and_then(|s| s.to_str()).unwrap_or("");
        if !ext.is_empty() && ext.len() <= MAX_EXT_BYTES && !stem.is_empty() {
            let max_stem_bytes = MAX_FILENAME_BYTES.saturating_sub(ext.len() + 1);
            let short_stem = truncate_utf8_bytes(stem, max_stem_bytes)
                .trim_end_matches(['.', ' ']);
            let stem_final = if short_stem.is_empty() {
                "attachment"
            } else {
                short_stem
            };
            trimmed = format!("{stem_final}.{ext}");
        } else {
            let short = truncate_utf8_bytes(&trimmed, MAX_FILENAME_BYTES)
                .trim_end_matches(['.', ' ']);
            trimmed = if short.is_empty() || short == "." || short == ".." {
                "attachment".to_string()
            } else {
                short.to_string()
            };
        }
    }

    trimmed
}

fn parse_hub_base_url(hub_url: &str) -> Result<Url, String> {
    let trimmed_hub = hub_url.trim().trim_end_matches('/');
    if trimmed_hub.is_empty() {
        return Err("hub_url is empty".to_string());
    }
    let base_str = if trimmed_hub.contains("://") {
        format!("{trimmed_hub}/")
    } else {
        format!("http://{trimmed_hub}/")
    };
    Url::parse(&base_str).map_err(|e| format!("invalid hub_url '{hub_url}': {e}"))
}

pub fn resolve_attachment_url(hub_url: &str, content_url: &str) -> Result<String, String> {
    let trimmed_content = content_url.trim();
    if trimmed_content.is_empty() {
        return Err("attachment content_url is empty".to_string());
    }
    let parsed = if trimmed_content.starts_with("http://") || trimmed_content.starts_with("https://")
    {
        Url::parse(trimmed_content)
            .map_err(|e| format!("invalid attachment URL '{trimmed_content}': {e}"))?
    } else {
        let base = parse_hub_base_url(hub_url)?;
        base.join(trimmed_content)
            .map_err(|e| format!("failed to resolve '{trimmed_content}' against '{hub_url}': {e}"))?
    };

    if !matches!(parsed.scheme(), "http" | "https") {
        return Err(format!("unsupported attachment URL scheme '{}'", parsed.scheme()));
    }
    Ok(parsed.to_string())
}

/// Only send the hub's Bearer token when the resolved URL shares the exact
/// scheme/host/port origin with `hub_url` (blocks cross-origin & `//host` leaks).
pub fn auth_token_for_url<'a>(
    hub_url: &str,
    resolved_url: &str,
    token: Option<&'a str>,
) -> Option<&'a str> {
    let tok = token.map(str::trim).filter(|t| !t.is_empty())?;
    let hub = parse_hub_base_url(hub_url).ok()?;
    let target = Url::parse(resolved_url).ok()?;
    if hub.origin() == target.origin() {
        Some(tok)
    } else {
        None
    }
}

/// Strip Windows verbatim path prefix (`\\?\`) so OS drag targets, Explorer,
/// Figma, and DAWs always receive standard filesystem paths.
pub fn normalize_os_path(path: PathBuf) -> PathBuf {
    #[cfg(target_os = "windows")]
    {
        if let Some(s) = path.to_str() {
            if let Some(stripped) = s.strip_prefix(r"\\?\UNC\") {
                return PathBuf::from(format!(r"\\{stripped}"));
            }
            if let Some(stripped) = s.strip_prefix(r"\\?\") {
                return PathBuf::from(stripped);
            }
        }
    }
    path
}

pub(crate) fn drag_cache_root(app: &AppHandle) -> Result<PathBuf, String> {
    let cache_base = app
        .path()
        .app_cache_dir()
        .map_err(|e| format!("failed to locate app cache dir: {e}"))?;
    Ok(cache_base.join("drag-cache"))
}


#[derive(Debug, Deserialize)]
pub struct OriginalAttachment {
    #[serde(flatten)]
    pub file: DragAttachment,
    pub mime_type: Option<String>,
    pub storage_mode: String,
    #[serde(default)]
    pub source_offline: bool,
}

impl OriginalAttachment {
    pub(crate) fn validate(&self) -> Result<(), String> {
        if self.file.id.is_empty()
            || sanitize_id(&self.file.id) != self.file.id
            || self.file.content_url != format!("/api/v1/attachments/{}/content", self.file.id)
        {
            return Err("Invalid attachment reference.".into());
        }
        Ok(())
    }

    async fn linked_path(
        &self,
        client: &reqwest::Client,
        hub: &crate::hub::HubConfig,
    ) -> Option<PathBuf> {
        #[derive(Deserialize)]
        struct Location {
            kind: String,
            local_path: String,
        }
        // A path on a remote hub may point to an unrelated file on this computer.
        if !crate::hub::is_loopback_url(&hub.url) {
            return None;
        }
        let route = format!("/api/v1/attachments/{}/location", self.file.id);
        let url = resolve_attachment_url(&hub.url, &route).ok()?;
        let mut request = client.get(&url).timeout(Duration::from_secs(5));
        if let Some(token) = auth_token_for_url(&hub.url, &url, hub.token.as_deref()) {
            request = request.bearer_auth(token);
        }
        let response = request.send().await.ok()?.error_for_status().ok()?;
        if response.url().as_str() != url {
            return None;
        }
        let location = response.json::<Location>().await.ok()?;
        let path = PathBuf::from(location.local_path);
        if location.kind != "linked"
            || !path.is_absolute()
            || !tokio::fs::metadata(&path).await.ok()?.is_file()
        {
            return None;
        }
        Some(normalize_os_path(path))
    }

    pub(crate) async fn materialize(
        &self,
        client: &reqwest::Client,
        hub: &crate::hub::HubConfig,
        cache: &Path,
        export_to: Option<&Path>,
    ) -> Result<PathBuf, String> {
        self.validate()?;
        if self.source_offline {
            return Err("This file is offline.".into());
        }
        let linked = self.storage_mode == "linked";
        let source = if linked {
            self.linked_path(client, hub).await
        } else {
            let cached = self.file.cache_path(cache, &hub.url, hub.token.as_deref());
            tokio::fs::symlink_metadata(&cached)
                .await
                .ok()
                .filter(|m| m.is_file() && self.file.size_bytes.is_none_or(|size| m.len() == size))
                .map(|_| cached)
        };

        // Editors may write in place. Keep their working copies separate from
        // immutable drag originals, while opening local linked files directly.
        let dest = if let Some(dest) = export_to {
            dest.to_owned()
        } else {
            if linked && crate::hub::is_loopback_url(&hub.url) {
                return source.ok_or_else(|| {
                    "Could not open the linked original. Check the file and its drive.".to_owned()
                });
            }
            let path = self.file.scoped_path(
                &cache.with_file_name("open-cache"),
                &hub.url,
                hub.token.as_deref(),
            );
            let dir = path.parent().ok_or("Missing editor folder.")?;
            tokio::fs::create_dir_all(dir)
                .await
                .map_err(|e| e.to_string())?;
            if !tokio::fs::symlink_metadata(dir)
                .await
                .is_ok_and(|m| m.is_dir())
            {
                return Err("Could not prepare the editor folder.".into());
            }
            path
        };
        match tokio::fs::symlink_metadata(&dest).await {
            Ok(m) if export_to.is_none() && m.is_file() => return Ok(normalize_os_path(dest)),
            Ok(_) => return Err("This file name is already in use.".into()),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
            Err(e) => return Err(e.to_string()),
        }

        let expected_size = if linked { None } else { self.file.size_bytes };
        let expected_hash = if linked {
            None
        } else {
            self.file.expected_hash()
        };
        if let Some(source) = source {
            let (pending, file) = PendingFile::create(dest.clone()).map_err(|e| e.to_string())?;
            copy_checked(&source, file, expected_size, expected_hash).await?;
            pending.persist();
        } else {
            let url = resolve_attachment_url(&hub.url, &self.file.content_url)?;
            let token = auth_token_for_url(&hub.url, &url, hub.token.as_deref());
            download_with_limits(
                client,
                &url,
                token,
                &dest,
                expected_size,
                expected_hash,
                DOWNLOAD_IDLE,
            )
            .await?;
        }
        Ok(normalize_os_path(dest))
    }
}

fn checked_icon(path: &Path, format: Option<image::ImageFormat>) -> Option<Vec<u8>> {
    let meta = path.symlink_metadata().ok()?;
    if !meta.is_file() || meta.len() > 1024 * 1024 {
        return None;
    }
    let bytes = std::fs::read(path).ok()?;
    let mut reader = image::ImageReader::new(std::io::Cursor::new(&bytes))
        .with_guessed_format()
        .ok()?;
    if format.is_some() && format != reader.format() {
        return None;
    }
    let mut limits = image::Limits::default();
    limits.max_image_width = Some(512);
    limits.max_image_height = Some(512);
    reader.limits(limits);
    reader.decode().ok()?;
    Some(bytes)
}

fn cached_preview_png(path: &Path) -> Option<Vec<u8>> {
    checked_icon(path, Some(image::ImageFormat::Png))
}

fn drag_badge(preview: Option<&Path>) -> Vec<u8> {
    preview
        .and_then(cached_preview_png)
        .unwrap_or_else(|| FALLBACK_DRAG_ICON_PNG.to_vec())
}

/// Check if an optional user-supplied `icon_path` points to a readable image
/// format supported by OS drag sessions.
pub fn is_supported_drag_icon_path(path: &Path) -> bool {
    if !path.is_file() {
        return false;
    }
    matches!(
        path.extension()
            .and_then(|e| e.to_str())
            .map(|s| s.to_ascii_lowercase())
            .as_deref(),
        Some("png" | "jpg" | "jpeg" | "gif" | "webp" | "bmp" | "tif" | "tiff" | "icns" | "ico")
    )
}

// Dropping a peer future in try_join_all skips async error handling.
struct PendingFile {
    path: PathBuf,
    keep: bool,
}

impl PendingFile {
    fn create(path: PathBuf) -> std::io::Result<(Self, std::fs::File)> {
        let file = std::fs::File::create_new(&path)?;
        Ok((Self { path, keep: false }, file))
    }

    fn persist(mut self) -> PathBuf {
        self.keep = true;
        std::mem::take(&mut self.path)
    }
}

impl Drop for PendingFile {
    fn drop(&mut self) {
        if !self.keep {
            let _ = std::fs::remove_file(&self.path);
        }
    }
}

fn reserve_download_path(dir: &Path, filename: &str) -> std::io::Result<PendingFile> {
    let safe_name = sanitize_filename(filename);
    let p = Path::new(&safe_name);
    let stem = p.file_stem().and_then(|s| s.to_str()).unwrap_or(&safe_name);
    let ext = p.extension().and_then(|e| e.to_str());

    for n in 0..10_000u32 {
        let name = match (n, ext) {
            (0, _) => safe_name.clone(),
            (_, Some(e)) if !e.is_empty() => format!("{stem} ({n}).{e}"),
            _ => format!("{stem} ({n})"),
        };
        match PendingFile::create(dir.join(name)) {
            Ok((pending, _)) => return Ok(pending),
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(e) => return Err(e),
        }
    }
    Err(std::io::ErrorKind::AlreadyExists.into())
}

fn verify_original(
    written: u64,
    expected_size: Option<u64>,
    digest: Option<Sha256>,
    expected_hash: Option<&str>,
) -> Result<(), String> {
    if expected_size.is_some_and(|size| size != written) {
        return Err("The downloaded file is incomplete. Try again.".into());
    }
    if let (Some(digest), Some(expected)) = (digest, expected_hash) {
        if !expected.eq_ignore_ascii_case(&format!("{:x}", digest.finalize())) {
            return Err("The file does not match the original. Try downloading it again.".into());
        }
    }
    Ok(())
}

async fn copy_checked(
    source: &Path,
    file: std::fs::File,
    expected_size: Option<u64>,
    expected_hash: Option<&str>,
) -> Result<(), String> {
    use tokio::io::AsyncReadExt;
    let mut input = tokio::fs::File::open(source)
        .await
        .map_err(|e| e.to_string())?;
    let mut output = tokio::fs::File::from_std(file);
    let mut digest = expected_hash.map(|_| Sha256::new());
    let mut buf = vec![0; 128 * 1024];
    let mut written = 0;
    loop {
        let n = input.read(&mut buf).await.map_err(|e| e.to_string())?;
        if n == 0 {
            break;
        }
        if let Some(hash) = digest.as_mut() {
            hash.update(&buf[..n]);
        }
        output
            .write_all(&buf[..n])
            .await
            .map_err(|e| e.to_string())?;
        written += n as u64;
    }
    output.flush().await.map_err(|e| e.to_string())?;
    verify_original(written, expected_size, digest, expected_hash)
}

async fn download_to_path(
    client: &reqwest::Client,
    url: &str,
    token: Option<&str>,
    dest: &Path,
) -> Result<(), String> {
    download_with_limits(client, url, token, dest, None, None, DOWNLOAD_IDLE).await
}

async fn download_with_limits(
    client: &reqwest::Client,
    url: &str,
    token: Option<&str>,
    dest: &Path,
    expected_size: Option<u64>,
    expected_hash: Option<&str>,
    idle: Duration,
) -> Result<(), String> {
    if let Some(parent) = dest.parent() {
        tokio::fs::create_dir_all(parent)
            .await
            .map_err(|e| format!("failed to create directory '{}': {e}", parent.display()))?;
    }

    let mut req = client.get(url);
    if let Some(tok) = token.map(str::trim).filter(|t| !t.is_empty()) {
        req = req.bearer_auth(tok);
    }

    let resp = tokio::time::timeout(idle, req.send())
        .await
        .map_err(|_| DOWNLOAD_TIMEOUT_MESSAGE)?
        .map_err(|e| format!("Could not reach the hub: {}", e.without_url()))?;

    if resp.status() != reqwest::StatusCode::OK {
        return Err(format!(
            "Could not download the file (HTTP {}).",
            resp.status()
        ));
    }

    let nonce = PART_COUNTER.fetch_add(1, Ordering::Relaxed);
    let part_name = format!(".wzyrm.part.{}.{}", std::process::id(), nonce);
    let part_path = dest.with_file_name(part_name);

    let (part, file) = tokio::task::spawn_blocking(move || PendingFile::create(part_path))
        .await
        .map_err(|e| format!("failed to start download: {e}"))?
        .map_err(|e| format!("failed to create temp file: {e}"))?;
    {
        let file = tokio::fs::File::from_std(file);
        let capacity = resp.content_length().unwrap_or(u64::MAX).min(128 * 1024) as usize;
        let mut file = BufWriter::with_capacity(capacity, file);
        let mut stream = resp.bytes_stream();
        let mut written = 0;
        let mut digest = expected_hash.map(|_| Sha256::new());
        while let Some(chunk) = tokio::time::timeout(idle, stream.next())
            .await
            .map_err(|_| DOWNLOAD_TIMEOUT_MESSAGE)?
        {
            let bytes = chunk.map_err(|e| format!("Download interrupted: {}", e.without_url()))?;
            written += bytes.len() as u64;
            if let Some(hash) = digest.as_mut() {
                hash.update(&bytes);
            }
            file.write_all(&bytes)
                .await
                .map_err(|e| format!("failed to write temp file: {e}"))?;
        }
        verify_original(written, expected_size, digest, expected_hash)?;
        file.flush()
            .await
            .map_err(|e| format!("failed to flush temp file: {e}"))?;
        file.get_ref()
            .sync_data()
            .await
            .map_err(|e| format!("failed to sync temp file: {e}"))?;
    }

    tokio::fs::rename(&part.path, dest)
        .await
        .map_err(|e| format!("failed to finalize downloaded file '{}': {e}", dest.display()))?;
    part.persist();
    Ok(())
}

fn clump_preview_cache_path<'a>(
    root: &Path,
    paths: impl IntoIterator<Item = &'a PathBuf>,
) -> PathBuf {
    let mut hash = Sha256::new();
    for path in paths {
        hash.update(path.as_os_str().as_encoded_bytes());
        hash.update([0]);
    }
    root.join("_previews")
        .join(format!("clump_{:x}.png", hash.finalize()))
}

fn drag_sidecar(staged_path: &Path, name: &str) -> PathBuf {
    if staged_path.file_name().is_some_and(|file| file.eq_ignore_ascii_case(name)) {
        staged_path.with_file_name(format!("_{name}"))
    } else {
        staged_path.with_file_name(name)
    }
}

fn single_preview_path_for(staged_path: &Path) -> Option<PathBuf> {
    staged_path.parent()?;
    Some(drag_sidecar(staged_path, "_preview_single.png"))
}

fn build_preview_input_from_staged(
    staged_path: &Path,
    explicit_kind: Option<&str>,
    explicit_filename: Option<&str>,
) -> PreviewItemInput {
    let filename = explicit_filename
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(str::to_string)
        .or_else(|| {
            staged_path
                .file_name()
                .and_then(|n| n.to_str())
                .map(str::to_string)
        })
        .unwrap_or_else(|| "attachment".to_string());

    let thumb_path = staged_path
        .parent()
        .map(|_| drag_sidecar(staged_path, "_thumb.bin"))
        .filter(|p| std::fs::metadata(p).map(|m| m.is_file() && m.len() > 0).unwrap_or(false));

    PreviewItemInput {
        staged_path: staged_path.to_path_buf(),
        kind: infer_preview_kind(explicit_kind, &filename),
        filename,
        thumb_path,
    }
}

async fn ensure_cached_preview_png(dest: PathBuf, items: Vec<PreviewItemInput>) {
    static RENDERS: Semaphore = Semaphore::const_new(2);
    let Ok(permit) = RENDERS.acquire().await else {
        return;
    };
    let _ = tokio::task::spawn_blocking(move || {
        let _permit = permit;
        if cached_preview_png(&dest).is_none() {
            if let Ok(bytes) = generate_drag_preview_png(&items) {
                let _ = write_preview_png_atomic(&dest, &bytes);
            }
        }
    })
    .await;
}

fn touch_mtime(path: &Path) {
    let _ = std::fs::OpenOptions::new()
        .write(true)
        .open(path)
        .and_then(|f| f.set_modified(SystemTime::now()));
}

fn dir_size_and_newest_mtime(dir: &Path) -> (u64, SystemTime) {
    let mut total = 0u64;
    let mut newest = std::fs::metadata(dir)
        .and_then(|m| m.modified())
        .unwrap_or(SystemTime::UNIX_EPOCH);
    let Ok(read_dir) = std::fs::read_dir(dir) else {
        return (total, newest);
    };
    for entry in read_dir.flatten() {
        let p = entry.path();
        if let Ok(meta) = entry.metadata() {
            if meta.is_dir() {
                let (sub_bytes, sub_time) = dir_size_and_newest_mtime(&p);
                total = total.saturating_add(sub_bytes);
                if sub_time > newest {
                    newest = sub_time;
                }
            } else if meta.is_file() {
                total = total.saturating_add(meta.len());
                if let Ok(mt) = meta.modified() {
                    if mt > newest {
                        newest = mt;
                    }
                }
            }
        }
    }
    (total, newest)
}

fn cache_revision(dir: &Path) -> Option<(&str, &str)> {
    let (scope, suffix) = dir.file_name()?.to_str()?.split_once('.')?;
    let name = suffix.split('-').next()?;
    (name.len() == 24 && name.bytes().all(|c| c.is_ascii_hexdigit())).then_some((scope, name))
}

fn obsolete_name(dir: &Path, revisions: &HashMap<String, (u64, String)>) -> bool {
    cache_revision(dir).is_some_and(|(scope, name)| {
        revisions
            .get(scope)
            .is_some_and(|(_, latest)| name != latest)
    })
}

fn evict_drag_cache_lru(cache_root: &Path, max_bytes: u64, tracker: &OutboundDragTracker) -> u64 {
    let Ok(read_dir) = std::fs::read_dir(cache_root) else {
        return 0;
    };

    struct CacheEntry {
        path: PathBuf,
        is_dir: bool,
        obsolete: bool,
        bytes: u64,
        mtime: SystemTime,
    }

    let mut entries = Vec::new();
    let mut total_bytes = 0u64;
    let revisions = tracker.0.lock().unwrap().revisions.clone();

    for dirent in read_dir.flatten() {
        let path = dirent.path();
        let name = dirent.file_name();
        if name == FALLBACK_DRAG_ICON_FILENAME {
            continue;
        }
        let Ok(meta) = dirent.metadata() else {
            continue;
        };

        if meta.is_dir() && name == "_previews" {
            if let Ok(prev_dir) = std::fs::read_dir(&path) {
                for p_entry in prev_dir.flatten() {
                    let p_path = p_entry.path();
                    if let Ok(p_meta) = p_entry.metadata() {
                        if p_meta.is_file() {
                            let bytes = p_meta.len();
                            let mtime = p_meta.modified().unwrap_or(SystemTime::UNIX_EPOCH);
                            total_bytes = total_bytes.saturating_add(bytes);
                            entries.push(CacheEntry {
                                path: p_path,
                                is_dir: false,
                                obsolete: false,
                                bytes,
                                mtime,
                            });
                        }
                    }
                }
            }
        } else if meta.is_dir() {
            let (bytes, mtime) = dir_size_and_newest_mtime(&path);
            total_bytes = total_bytes.saturating_add(bytes);
            let obsolete = obsolete_name(&path, &revisions);
            entries.push(CacheEntry {
                path,
                is_dir: true,
                obsolete,
                bytes,
                mtime,
            });
        } else if meta.is_file() {
            let bytes = meta.len();
            let mtime = meta.modified().unwrap_or(SystemTime::UNIX_EPOCH);
            total_bytes = total_bytes.saturating_add(bytes);
            entries.push(CacheEntry {
                path,
                is_dir: false,
                obsolete: false,
                bytes,
                mtime,
            });
        }
    }

    if total_bytes <= max_bytes && !entries.iter().any(|entry| entry.obsolete) {
        return 0;
    }

    entries.sort_by(|a, b| {
        b.obsolete
            .cmp(&a.obsolete)
            .then_with(|| a.mtime.cmp(&b.mtime))
            .then_with(|| a.path.cmp(&b.path))
    });

    let mut reclaimed = 0u64;
    for entry in entries {
        if !entry.obsolete && total_bytes <= max_bytes {
            break;
        }
        // Downloads and native starts can race a slow directory scan.
        let canonical = std::fs::canonicalize(&entry.path)
            .map(normalize_os_path)
            .unwrap_or_else(|_| entry.path.clone());
        let state = tracker.0.lock().unwrap();
        if entry.obsolete && !obsolete_name(&entry.path, &state.revisions) {
            continue;
        }
        let mut in_use = state
            .active_paths
            .iter()
            .flatten()
            .chain(state.preparing.values()
                .filter(|job| !entry.obsolete || !job.previews_done)
                .flat_map(|job| &job.paths),
        );
        if in_use.any(|p| p.starts_with(&entry.path) || p.starts_with(&canonical)) {
            continue;
        }
        let removed = if entry.is_dir {
            std::fs::remove_dir_all(&entry.path).is_ok()
        } else {
            std::fs::remove_file(&entry.path).is_ok()
        };
        if removed {
            total_bytes = total_bytes.saturating_sub(entry.bytes);
            reclaimed = reclaimed.saturating_add(entry.bytes);
        }
    }

    reclaimed
}

struct PrepareDragOptions {
    eager: bool,
    tracker: OutboundDragTracker,
    max_cache_bytes: u64,
}

async fn prepare_drag_files_in_dir(
    client: &reqwest::Client,
    cache_root: &Path,
    hub_url: &str,
    token: Option<&str>,
    items: Vec<DragAttachment>,
    opts: PrepareDragOptions,
) -> Result<Vec<String>, String> {
    let PrepareDragOptions {
        eager,
        tracker,
        max_cache_bytes,
    } = opts;
    if items.is_empty() {
        return Err("no attachments provided for drag preparation".to_string());
    }

    tokio::fs::create_dir_all(cache_root)
        .await
        .map_err(|e| format!("failed to create drag-cache dir: {e}"))?;
    let root = normalize_os_path(
        tokio::fs::canonicalize(cache_root)
            .await
            .map_err(|e| e.to_string())?,
    );
    let files: Vec<_> = items
        .into_iter()
        .map(|file| {
            let path = file.cache_path(&root, hub_url, token);
            (file, path)
        })
        .collect();
    let clump =
        (files.len() > 1).then(|| clump_preview_cache_path(&root, files.iter().map(|(_, p)| p)));
    let reserved = tracker.reserve(
        files
            .iter()
            .map(|(_, path)| path.clone())
            .chain(clump.clone())
            .collect(),
    );

    let semaphore = Semaphore::new(MAX_CONCURRENT_DOWNLOADS);
    let tasks = files.iter().map(|(file, path)| async {
        if file.cached(path).await {
            let touch_path = path.clone();
            let _ = tokio::task::spawn_blocking(move || touch_mtime(&touch_path)).await;
        } else {
            if should_skip_eager_prewarm(file, eager) {
                return Ok::<String, String>(String::new());
            }
            let _permit = semaphore
                .acquire()
                .await
                .map_err(|_| "Download queue closed.")?;
            if !file.cached(path).await {
                let url = resolve_attachment_url(hub_url, &file.content_url)?;
                let scoped_token = auth_token_for_url(hub_url, &url, token);
                download_with_limits(
                    client,
                    &url,
                    scoped_token,
                    path,
                    file.expected_size(),
                    file.expected_hash(),
                    DOWNLOAD_IDLE,
                )
                .await?;
            }
        }
        Ok(path.to_string_lossy().into_owned())
    });
    let paths = tokio::time::timeout(Duration::from_secs(15 * 60), try_join_all(tasks))
        .await
        .map_err(|_| DOWNLOAD_TIMEOUT_MESSAGE)??;

    let client = client.clone();
    let hub_url = hub_url.to_owned();
    let token = token.map(str::to_owned);
    let ready: Vec<_> = files
        .into_iter()
        .zip(&paths)
        .filter_map(|(file, path)| (!path.is_empty()).then_some(file))
        .collect();
    let clump = clump.filter(|_| ready.len() == paths.len());
    reserved.staged(&ready);
    reserved.warm_in_background(root, max_cache_bytes, async move {
        let tasks: Vec<_> = ready
            .iter()
            .map(|(file, path)| warm_preview(&client, &hub_url, token.as_deref(), file, path))
            .collect();
        let previews = futures_util::stream::iter(tasks)
            .buffered(MAX_CONCURRENT_DOWNLOADS)
            .collect::<Vec<_>>()
            .await;
        if let Some(dest) = clump {
            ensure_cached_preview_png(dest, previews).await;
        }
    });
    Ok(paths)
}

async fn warm_preview(
    client: &reqwest::Client,
    hub_url: &str,
    token: Option<&str>,
    file: &DragAttachment,
    path: &Path,
) -> PreviewItemInput {
    let mut input =
        build_preview_input_from_staged(path, file.kind.as_deref(), Some(&file.filename));
    if let Some(raw) = file
        .thumb_url
        .as_deref()
        .filter(|_| input.thumb_path.is_none())
    {
        if let Ok(url) = resolve_attachment_url(hub_url, raw) {
            let dest = drag_sidecar(path, "_thumb.bin");
            let token = auth_token_for_url(hub_url, &url, token);
            let download = download_to_path(client, &url, token, &dest);
            if let Ok(Ok(())) = tokio::time::timeout(Duration::from_secs(1), download).await {
                input.thumb_path = Some(dest);
            }
        }
    }
    if let Some(dest) = single_preview_path_for(path) {
        ensure_cached_preview_png(dest, vec![input.clone()]).await;
    }
    input
}

#[tauri::command]
pub async fn prepare_drag_files(
    app: AppHandle,
    state: State<'_, AppState>,
    hub_url: String,
    token: Option<String>,
    items: Vec<DragAttachment>,
    eager: Option<bool>,
) -> Result<Vec<String>, String> {
    let cache_root = drag_cache_root(&app)?;
    prepare_drag_files_in_dir(
        &state.http_client,
        &cache_root,
        &hub_url,
        token.as_deref(),
        items,
        PrepareDragOptions {
            eager: eager.unwrap_or(false),
            tracker: state.outbound_drag.clone(),
            max_cache_bytes: DRAG_CACHE_MAX_BYTES,
        },
    )
    .await
}

pub(crate) fn png_bytes<'a>(request: &'a tauri::ipc::Request<'_>) -> Result<&'a [u8], String> {
    match request.body() {
        tauri::ipc::InvokeBody::Raw(bytes)
            if bytes.starts_with(b"\x89PNG\r\n\x1a\n")
                && bytes.len() as u64 <= DRAG_CACHE_MAX_BYTES =>
        {
            Ok(bytes)
        }
        _ => Err("Expected a PNG image up to 512 MiB".into()),
    }
}

fn generated_path(root: &Path, encoded: &str, ext: &str) -> Result<PathBuf, String> {
    let (_, name) = url::form_urlencoded::parse(encoded.as_bytes())
        .next()
        .ok_or("Missing export filename")?;
    let safe = sanitize_filename(&name);
    if !safe.ends_with(&format!(".{ext}")) {
        return Err(format!("Expected a .{ext} filename"));
    }
    Ok(fresh_path(root, ext, &safe))
}

fn fresh_path(root: &Path, prefix: &str, filename: &str) -> PathBuf {
    let time = SystemTime::now()
        .duration_since(SystemTime::UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let id = PART_COUNTER.fetch_add(1, Ordering::Relaxed);
    root.join(format!("{prefix}-{time}-{id}")).join(filename)
}

fn is_stereo_pcm_wav(bytes: &[u8]) -> bool {
    if bytes.len() <= 44 || bytes.len() as u64 > DRAG_CACHE_MAX_BYTES {
        return false;
    }
    let bits = u16::from_le_bytes([bytes[34], bytes[35]]);
    bytes.starts_with(b"RIFF")
        && bytes[4..8] == ((bytes.len() - 8) as u32).to_le_bytes()
        && &bytes[8..24] == b"WAVEfmt \x10\0\0\0\x01\0\x02\0"
        && matches!(bits, 16 | 24)
        && &bytes[36..40] == b"data"
        && bytes[40..44] == ((bytes.len() - 44) as u32).to_le_bytes()
        && (bytes.len() - 44).is_multiple_of(bits as usize / 4)
}

#[tauri::command]
pub async fn prepare_wav_drag(
    app: AppHandle,
    state: State<'_, AppState>,
    request: tauri::ipc::Request<'_>,
) -> Result<String, String> {
    let tauri::ipc::InvokeBody::Raw(bytes) = request.body() else {
        return Err("Expected a stereo WAV".into());
    };
    if !is_stereo_pcm_wav(bytes) {
        return Err("Expected a stereo PCM WAV up to 512 MiB".into());
    }
    stage_generated_drag(&app, &state, &request, bytes, "wav").await
}

#[tauri::command]
pub async fn prepare_png_drag(
    app: AppHandle,
    state: State<'_, AppState>,
    request: tauri::ipc::Request<'_>,
) -> Result<String, String> {
    stage_generated_drag(&app, &state, &request, png_bytes(&request)?, "png").await
}

async fn stage_generated_drag(
    app: &AppHandle,
    state: &AppState,
    request: &tauri::ipc::Request<'_>,
    bytes: &[u8],
    ext: &str,
) -> Result<String, String> {
    let encoded = request
        .headers()
        .get("x-wzyrm-filename")
        .and_then(|value| value.to_str().ok())
        .ok_or("Missing export filename")?;
    let root = drag_cache_root(app)?;
    let path = generated_path(&root, encoded, ext)?;
    tokio::fs::create_dir_all(path.parent().ok_or("Missing drag cache")?)
        .await
        .map_err(|e| e.to_string())?;
    let reserved = state.outbound_drag.reserve(vec![path.clone()]);
    tokio::fs::write(&path, bytes)
        .await
        .map_err(|e| e.to_string())?;
    let path = normalize_os_path(path);
    let staged = path.clone();
    let kind = if ext == "wav" { "audio" } else { "image" };
    reserved.warm_in_background(root, DRAG_CACHE_MAX_BYTES, async move {
        if let Some(dest) = single_preview_path_for(&staged) {
            let input = build_preview_input_from_staged(&staged, Some(kind), None);
            ensure_cached_preview_png(dest, vec![input]).await;
        }
    });
    Ok(path.to_string_lossy().into_owned())
}

#[tauri::command]
pub async fn start_native_drag(
    app: AppHandle,
    state: State<'_, AppState>,
    window: WebviewWindow,
    paths: Vec<String>,
    icon_path: Option<String>,
    items: Option<Vec<DragAttachment>>,
) -> Result<u64, String> {
    #[cfg(target_os = "macos")]
    let press = macos::press_generation();
    if paths.is_empty() {
        return Err("cannot start native drag with zero files".to_string());
    }

    let _reserved = state
        .outbound_drag
        .reserve(paths.iter().map(PathBuf::from).collect());
    let mut resolved_paths = Vec::with_capacity(paths.len());
    for (index, raw) in paths.into_iter().enumerate() {
        let p = PathBuf::from(&raw);
        let file = items.as_ref().and_then(|items| items.get(index));
        if !p
            .symlink_metadata()
            .is_ok_and(|m| m.is_file() && file.is_none_or(|att| att.valid_size(m.len())))
        {
            return Err(format!("file does not exist on disk: {raw}"));
        }
        let canonical = std::fs::canonicalize(&p).unwrap_or(p);
        resolved_paths.push(normalize_os_path(canonical));
    }

    let explicit_icon = icon_path
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(PathBuf::from)
        .filter(|p| is_supported_drag_icon_path(p))
        .map(|p| normalize_os_path(std::fs::canonicalize(&p).unwrap_or(p)));

    let preview = if resolved_paths.len() == 1 {
        single_preview_path_for(&resolved_paths[0])
    } else {
        drag_cache_root(&app)
            .ok()
            .map(|root| clump_preview_cache_path(&root, &resolved_paths))
    };

    // Pass only Send data to the main thread. AppKit objects and DragItem stay there.
    #[cfg(any(target_os = "macos", target_os = "windows", target_os = "linux"))]
    {
        let filenames: Vec<String> = resolved_paths
            .iter()
            .filter_map(|p| p.file_name().and_then(|n| n.to_str()).map(str::to_string))
            .collect();
        let mut active_protected = resolved_paths.clone();
        active_protected.extend(explicit_icon.clone());
        #[cfg(target_os = "macos")]
        let preview_icon = explicit_icon
            .as_deref()
            .and_then(|path| checked_icon(path, None))
            .unwrap_or_else(|| drag_badge(preview.as_deref()));
        #[cfg(not(target_os = "macos"))]
        let preview_icon = explicit_icon
            .map(drag::Image::File)
            .unwrap_or_else(|| drag::Image::Raw(drag_badge(preview.as_deref())));
        #[cfg(target_os = "macos")]
        if press != macos::press_generation() {
            return Err(macos::RELEASED.into());
        }
        let drag_gen = state.outbound_drag.begin_with_paths(active_protected);
        let payload = OutboundDragEventPayload {
            filenames,
            generation: drag_gen,
            accepted: None,
            cancelled: None,
        };
        let _ = app.emit("wzyrm://outbound-drag-start", &payload);

        let tracker = state.outbound_drag.clone();
        let app_for_cb = app.clone();
        let payload_for_cb = payload.clone();

        let (tx, rx) = oneshot::channel::<Result<(), String>>();
        let win_for_ui = window.clone();

        let dispatch = window.run_on_main_thread(move || {
            if tx.is_closed() || !tracker.is_current(drag_gen) {
                let _ = tx.send(Err("Drag cancelled.".to_string()));
                return;
            }
            #[cfg(target_os = "linux")]
            let source = match win_for_ui.gtk_window() {
                Ok(source) => source,
                Err(err) => {
                    let _ = tx.send(Err(err.to_string()));
                    return;
                }
            };
            #[cfg(target_os = "windows")]
            let source = win_for_ui.clone();

            // OLE blocks until drop. AppKit and GTK need the source mapped until the session starts.
            let is_find = win_for_ui.label() == crate::windows::QUICK_FIND_LABEL;
            #[cfg(target_os = "macos")]
            let result = macos::start(
                &win_for_ui,
                press,
                &resolved_paths,
                preview_icon,
                move |accepted| finish_outbound_drag(&app_for_cb, &payload_for_cb, accepted),
            );
            #[cfg(target_os = "windows")]
            if is_find {
                let _ = crate::windows::QuickWindow::Find.hide(win_for_ui.app_handle(), true);
            }
            #[cfg(not(target_os = "macos"))]
            let result = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
                drag::start_drag(
                    &source,
                    drag::DragItem::Files(resolved_paths),
                    preview_icon,
                    move |drag_res, _| {
                        finish_outbound_drag(
                            &app_for_cb,
                            &payload_for_cb,
                            matches!(drag_res, drag::DragResult::Dropped),
                        )
                    },
                    drag::Options::default(),
                )
            }))
            .map_err(|_| {
                "Native drag session could not start (drag again while holding the mouse button)."
                    .to_string()
            })
            .and_then(|r| r.map_err(|e| format!("native drag failed: {e}")));
            #[cfg(not(target_os = "windows"))]
            if is_find && result.is_ok() {
                let _ = crate::windows::QuickWindow::Find.hide(win_for_ui.app_handle(), true);
            }
            let _ = tx.send(result);
        });

        let final_res = match dispatch {
            Ok(()) => {
                let receipt = async {
                    rx.await
                        .unwrap_or_else(|_| Err("Native drag dispatch cancelled.".into()))
                };
                // DoDragDrop blocks through the entire user gesture. AppKit and GTK return on start.
                #[cfg(not(target_os = "windows"))]
                let receipt = async {
                    tokio::time::timeout(Duration::from_secs(5), receipt)
                        .await
                        .unwrap_or_else(|_| {
                            Err("Native drag did not start in time. Drag again.".into())
                        })
                };
                receipt.await
            }
            Err(e) => Err(format!("failed to dispatch native drag onto main thread: {e}")),
        };

        if final_res.is_err() || cfg!(target_os = "windows") {
            finish_outbound_drag(&app, &payload, false);
        } else {
            #[cfg(not(target_os = "windows"))]
            tauri::async_runtime::spawn(async move {
                #[cfg(target_os = "macos")]
                app.state::<AppState>()
                    .outbound_drag
                    .wait_for_release(
                        drag_gen,
                        Duration::from_secs(1),
                        objc2_app_kit::NSEvent::pressedMouseButtons,
                    )
                    .await;
                #[cfg(target_os = "linux")]
                tokio::time::sleep(Duration::from_secs(30)).await;
                finish_outbound_drag(&app, &payload, false);
            });
        }

        final_res.map(|()| drag_gen)
    }

    #[cfg(not(any(target_os = "macos", target_os = "windows", target_os = "linux")))]
    {
        let _ = (&state, &window, &resolved_paths, &preview, &explicit_icon);
        Err("Dragging files out requires macOS, Windows or Linux.".into())
    }
}

fn revealed_attachment_path(
    cache_base: &Path,
    scope: &str,
    attachment_id: &str,
    filename: &str,
) -> PathBuf {
    let safe_id = sanitize_id(attachment_id);
    let short_id = truncate_utf8_bytes(&safe_id, 48);
    let safe_name = sanitize_filename(filename);
    let combined = sanitize_filename(&format!("{short_id}_{safe_name}"));
    cache_base.join("revealed").join(scope).join(combined)
}

pub fn resolve_existing_local_path(local_path: Option<&str>) -> Option<PathBuf> {
    let trimmed = local_path?.trim();
    if trimmed.is_empty() {
        return None;
    }
    let path = PathBuf::from(trimmed);
    if path.is_absolute() && path.exists() {
        Some(normalize_os_path(path))
    } else {
        None
    }
}

fn reveal_path_in_os_file_manager(target: &Path) -> Result<String, String> {
    if !target.exists() {
        return Err(format!("path does not exist: {}", target.display()));
    }

    #[cfg(target_os = "macos")]
    {
        Command::new("open")
            .arg("-R")
            .arg(target)
            .spawn()
            .map_err(|e| format!("failed to launch Finder: {e}"))?;
    }

    #[cfg(target_os = "windows")]
    {
        let normalized = normalize_os_path(target.to_path_buf());
        Command::new("explorer")
            .arg("/select,")
            .arg(&normalized)
            .spawn()
            .map_err(|e| format!("failed to launch Explorer: {e}"))?;
    }

    #[cfg(all(unix, not(target_os = "macos")))]
    {
        let dbus_ok = Url::from_file_path(target)
            .ok()
            .and_then(|uri| {
                // Escape commas so dbus-send array:string does not split filenames containing ','.
                let escaped = uri.as_str().replace(',', "%2C");
                Command::new("dbus-send")
                    .args([
                        "--session",
                        "--print-reply",
                        "--reply-timeout=1500",
                        "--dest=org.freedesktop.FileManager1",
                        "--type=method_call",
                        "/org/freedesktop/FileManager1",
                        "org.freedesktop.FileManager1.ShowItems",
                    ])
                    .arg(format!("array:string:{escaped}"))
                    .arg("string:")
                    .stdout(std::process::Stdio::null())
                    .stderr(std::process::Stdio::null())
                    .status()
                    .ok()
            })
            .map(|s| s.success())
            .unwrap_or(false);

        if !dbus_ok {
            let dir = if target.is_dir() {
                target
            } else {
                target.parent().unwrap_or(Path::new("/"))
            };
            Command::new("xdg-open")
                .arg(dir)
                .spawn()
                .map_err(|e| format!("failed to open file manager: {e}"))?;
        }
    }

    Ok(normalize_os_path(target.to_path_buf())
        .to_string_lossy()
        .into_owned())
}

#[tauri::command]
pub fn reveal_in_finder(path: String) -> Result<(), String> {
    let target = PathBuf::from(path.trim());
    reveal_path_in_os_file_manager(&target).map(|_| ())
}

async fn prepare_reveal(
    client: &reqwest::Client,
    hub_cfg: &crate::hub::HubConfig,
    cache_base: &Path,
    attachment_id: &str,
    filename: &str,
    download_url: Option<&str>,
    local_path: Option<&str>,
) -> Result<PathBuf, String> {
    if crate::hub::is_loopback_url(&hub_cfg.url) {
        if let Some(existing) = resolve_existing_local_path(local_path) {
            return Ok(existing);
        }
    }
    let scope = cache_scope(&[
        &hub_cfg.url,
        hub_cfg.token.as_deref().unwrap_or_default(),
        hub_cfg.library_id.as_deref().unwrap_or_default(),
        attachment_id,
        download_url.unwrap_or_default(),
    ]);
    let dest = revealed_attachment_path(cache_base, &scope, attachment_id, filename);

    let cached_ok = tokio::fs::symlink_metadata(&dest)
        .await
        .is_ok_and(|m| m.is_file() && m.len() > 0);
    if !cached_ok {
        let raw_url = download_url
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .ok_or("attachment is not available locally and no downloadUrl was provided")?;
        let full_url = resolve_attachment_url(&hub_cfg.url, raw_url)?;
        let scoped_token = auth_token_for_url(&hub_cfg.url, &full_url, hub_cfg.token.as_deref());
        download_to_path(client, &full_url, scoped_token, &dest).await?;
    }
    Ok(normalize_os_path(dest))
}

#[tauri::command]
pub async fn reveal_in_file_manager(
    app: AppHandle,
    state: State<'_, AppState>,
    attachment_id: String,
    filename: String,
    download_url: Option<String>,
    local_path: Option<String>,
) -> Result<String, String> {
    let cache_base = app
        .path()
        .app_cache_dir()
        .map_err(|e| format!("failed to locate app cache dir: {e}"))?;
    let target = prepare_reveal(
        &state.http_client,
        &crate::hub::load_hub_config(&app),
        &cache_base,
        &attachment_id,
        &filename,
        download_url.as_deref(),
        local_path.as_deref(),
    )
    .await?;

    tokio::task::spawn_blocking(move || reveal_path_in_os_file_manager(&target))
        .await
        .map_err(|e| format!("failed to reveal file: {e}"))?
}

/// Save an attachment directly to the user's Downloads folder, preserving its
/// original filename (deduplicating with ` (1)`, ` (2)` if needed) and reusing
/// any already-cached drag file when available. Returns the saved file path.
#[tauri::command]
pub async fn save_attachment_to_downloads(
    app: AppHandle,
    state: State<'_, AppState>,
    hub_url: String,
    token: Option<String>,
    att: DragAttachment,
) -> Result<String, String> {
    let downloads_dir = app
        .path()
        .download_dir()
        .or_else(|_| app.path().home_dir().map(|h| h.join("Downloads")))
        .map_err(|e| format!("failed to locate Downloads directory: {e}"))?;

    tokio::fs::create_dir_all(&downloads_dir)
        .await
        .map_err(|e| format!("failed to ensure Downloads directory: {e}"))?;

    let filename = att.filename.clone();
    let dest = tokio::task::spawn_blocking(move || reserve_download_path(&downloads_dir, &filename))
        .await
        .map_err(|e| format!("failed to start save: {e}"))?
        .map_err(|e| format!("failed to reserve a name in Downloads: {e}"))?;

    // Fast path: reuse drag-cache copy if already downloaded locally.
    if let Ok(cache_root) = drag_cache_root(&app) {
        let cached = att.cache_path(&cache_root, &hub_url, token.as_deref());
        if att.cached(&cached).await {
            let output = std::fs::OpenOptions::new()
                .write(true)
                .open(&dest.path)
                .map_err(|e| e.to_string())?;
            copy_checked(&cached, output, att.expected_size(), att.expected_hash())
                .await
                .map_err(|e| format!("failed to copy cached file to Downloads: {e}"))?;
            let normalized = normalize_os_path(dest.persist());
            return Ok(normalized.to_string_lossy().into_owned());
        }
    }

    let full_url = resolve_attachment_url(&hub_url, &att.content_url)?;
    let scoped_token = auth_token_for_url(&hub_url, &full_url, token.as_deref());
    download_with_limits(
        &state.http_client,
        &full_url,
        scoped_token,
        &dest.path,
        att.expected_size(),
        att.expected_hash(),
        DOWNLOAD_IDLE,
    )
    .await?;

    let normalized = normalize_os_path(dest.persist());
    Ok(normalized.to_string_lossy().into_owned())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn main_window_delivers_the_activating_press_to_image_drag_handlers() {
        let config: tauri::utils::config::Config =
            serde_json::from_str(include_str!("../tauri.conf.json")).unwrap();
        let main = config.app.windows.iter().find(|w| w.label == "main").unwrap();
        assert!(main.accept_first_mouse);
        assert!(!main.drag_drop_enabled);
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn appkit_can_reject_a_session_without_panicking_or_replaying_a_release() {
        use objc2_app_kit::{NSEvent, NSEventModifierFlags, NSEventType};
        let send = |kind| {
            let event = NSEvent::mouseEventWithType_location_modifierFlags_timestamp_windowNumber_context_eventNumber_clickCount_pressure(
                kind, Default::default(), NSEventModifierFlags::empty(), 12.0,
                7, None, 41, 1, 1.0,
            ).unwrap();
            macos::track_mouse(&event);
            macos::press_generation()
        };
        let down = || send(NSEventType::LeftMouseDown);
        let never = |_: Option<&NSEvent>| panic!("cannot start a stale or foreign drag");

        macos::begin_session(0, 7, || true, |event| Ok(event.is_none())).unwrap();
        let stale = down();
        let press = down();
        assert_eq!(send(NSEventType::MouseMoved), press);
        assert!(macos::begin_session(stale, 7, || true, never).is_err());
        assert!(macos::begin_session(press, 8, || true, never).is_err());
        let mut attempts = Vec::new();
        macos::begin_session(
            press,
            7,
            || true,
            |event| {
                attempts.push(event.map(NSEvent::eventNumber));
                Ok(true)
            },
        )
        .unwrap();
        assert_eq!(attempts, [Some(41)]);
        assert!(macos::begin_session(press, 7, || true, never).is_err());

        attempts.clear();
        macos::begin_session(
            down(),
            7,
            || true,
            |event| {
                attempts.push(event.map(NSEvent::eventNumber));
                Ok(event.is_none())
            },
        )
        .unwrap();
        assert_eq!(attempts, [Some(41), None]);

        attempts.clear();
        assert!(macos::begin_session(
            down(),
            7,
            || true,
            |event| {
                attempts.push(event.map(NSEvent::eventNumber));
                Ok(false)
            }
        )
        .is_err());
        assert_eq!(attempts, [Some(41), None]);

        let mut checks = [true, false].into_iter();
        attempts.clear();
        assert!(macos::begin_session(
            down(),
            7,
            || checks.next().unwrap(),
            |event| {
                attempts.push(event.map(NSEvent::eventNumber));
                Ok(false)
            }
        )
        .is_err());
        assert_eq!(attempts, [Some(41)]);
        assert!(macos::begin_session(down(), 7, || false, never).is_err());
        let released = send(NSEventType::LeftMouseUp);
        assert!(macos::begin_session(released, 7, || true, never).is_err());
    }

    #[tokio::test]
    async fn handing_off_staged_paths_never_waits_for_preview_work() {
        let tracker = OutboundDragTracker::new();
        let root = std::env::temp_dir().join(format!("wzyrm_preview_{}", std::process::id()));
        let reserved = tracker.reserve(vec![root.join("image.png")]);
        let (tx, mut rx) = tokio::sync::oneshot::channel();
        reserved.warm_in_background(root, DRAG_CACHE_MAX_BYTES, async move {
            tx.send(()).unwrap();
        });
        // On this single-thread runtime the preview cannot run until we yield.
        assert_eq!(
            rx.try_recv(),
            Err(tokio::sync::oneshot::error::TryRecvError::Empty)
        );
        assert_eq!(tracker.0.lock().unwrap().preparing.len(), 1);
        rx.await.unwrap();
        wait_for_preview_jobs(&tracker).await;
    }

    #[test]
    fn generated_crops_use_distinct_safe_cache_paths() {
        let root = Path::new("cache");
        let name = "filename=..%2F%C3%A9tude%20_crop.png";
        let a = generated_path(root, name, "png").unwrap();
        let b = generated_path(root, name, "png").unwrap();
        assert_ne!(a, b);
        assert!(a.ends_with("étude _crop.png"));
        assert_eq!(a.parent().unwrap().parent(), Some(root));
        assert!(generated_path(root, "filename=oops.png.exe", "png").is_err());
    }

    #[test]
    fn generated_samples_require_a_safe_wav_and_consistent_stereo_pcm() {
        let root = Path::new("cache");
        let file = generated_path(root, "filename=..%2Fhat%20loop.wav", "wav").unwrap();
        assert_eq!(file.parent().unwrap().parent(), Some(root));
        assert!(file.ends_with("hat loop.wav"));
        assert!(generated_path(root, "filename=file.wav.exe", "wav").is_err());
        let mut wav = *b"RIFF(\0\0\0WAVEfmt \x10\0\0\0\x01\0\x02\0\x80\xbb\0\0\0\xee\x02\0\x04\0\x10\0data\x04\0\0\0\0\0\0\0";
        assert!(is_stereo_pcm_wav(&wav));
        assert!(!is_stereo_pcm_wav(&wav[..46]));
        wav[34] = 32;
        assert!(!is_stereo_pcm_wav(&wav));
    }

    #[test]
    fn sanitize_filename_preserves_original_media_names() {
        assert_eq!(sanitize_filename("acid_loop_128bpm.wav"), "acid_loop_128bpm.wav");
        assert_eq!(sanitize_filename("Hero Mockup (v2).png"), "Hero Mockup (v2).png");
        assert_eq!(sanitize_filename("Synth Pad 24-bit.flac"), "Synth Pad 24-bit.flac");
        assert_eq!(sanitize_filename("日本語トラック.mp3"), "日本語トラック.mp3");
    }

    #[test]
    fn sanitize_filename_blocks_traversal_and_invalid_chars() {
        assert_eq!(sanitize_filename("../../etc/passwd"), "passwd");
        assert_eq!(sanitize_filename(r"C:\secret\..\track:1?.wav"), "track_1_.wav");
        assert_eq!(sanitize_filename(".."), "attachment");
        assert_eq!(sanitize_filename("   "), "attachment");
        assert_eq!(sanitize_filename("trailing..."), "trailing");
        assert_eq!(sanitize_filename("CON.txt"), "_CON.txt");
        assert_eq!(sanitize_filename("nul.wav"), "_nul.wav");
    }

    #[test]
    fn sanitize_id_restricts_to_safe_segment() {
        assert_eq!(sanitize_id("att_01JABC-99"), "att_01JABC-99");
        assert_eq!(sanitize_id("../bad/id"), "bad_id");
        assert_eq!(sanitize_id("///"), "item");
    }

    #[test]
    fn resolve_attachment_url_handles_relative_and_absolute() {
        assert_eq!(
            resolve_attachment_url("http://127.0.0.1:7433", "/api/v1/attachments/abc/content")
                .unwrap(),
            "http://127.0.0.1:7433/api/v1/attachments/abc/content"
        );
        assert_eq!(
            resolve_attachment_url(
                "https://mac-mini.tail123.ts.net/",
                "api/v1/attachments/abc/content"
            )
            .unwrap(),
            "https://mac-mini.tail123.ts.net/api/v1/attachments/abc/content"
        );
        assert_eq!(
            resolve_attachment_url(
                "http://127.0.0.1:7433",
                "https://other.ts.net/api/v1/attachments/abc/content"
            )
            .unwrap(),
            "https://other.ts.net/api/v1/attachments/abc/content"
        );
    }

    #[test]
    fn drag_metadata_never_uses_an_original_as_its_preview_or_thumbnail() {
        let dir = std::env::temp_dir().join(format!("wzyrm_preview_names_{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let thumb = dir.join("_thumb.bin");
        std::fs::write(&thumb, b"original").unwrap();
        let input = build_preview_input_from_staged(&thumb, None, None);
        assert!(input.thumb_path.is_none());
        let kind = dir.join("_kind.txt");
        assert_ne!(drag_sidecar(&kind, "_kind.txt"), kind);
        for name in ["_preview_single.png", "_PREVIEW_SINGLE.PNG"] {
            let dest = single_preview_path_for(&dir.join(name)).unwrap();
            assert!(!dest.file_name().unwrap().to_str().unwrap().eq_ignore_ascii_case(name));
        }
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn simultaneous_downloads_reserve_distinct_paths_and_release_failed_saves() {
        let dir = std::env::temp_dir().join(format!("wzyrm_reserve_{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let first = reserve_download_path(&dir, "take.wav").unwrap();
        let second = reserve_download_path(&dir, "take.wav").unwrap();
        assert_ne!(first.path, second.path);
        drop(second);
        assert!(!dir.join("take (1).wav").exists());
        drop(first);
        std::fs::remove_dir(&dir).unwrap();
    }

    #[test]
    fn unique_download_path_deduplicates_cleanly() {
        let dir = std::env::temp_dir().join(format!(
            "wzyrm_drag_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let p0 = reserve_download_path(&dir, "acid_loop.wav").unwrap().persist();
        assert_eq!(p0.file_name().unwrap(), "acid_loop.wav");
        std::fs::write(&p0, b"a").unwrap();

        let p1 = reserve_download_path(&dir, "acid_loop.wav").unwrap().persist();
        assert_eq!(p1.file_name().unwrap(), "acid_loop (1).wav");
        std::fs::write(&p1, b"b").unwrap();

        let p2 = reserve_download_path(&dir, "acid_loop.wav").unwrap().persist();
        assert_eq!(p2.file_name().unwrap(), "acid_loop (2).wav");

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn fallback_drag_icon_is_valid_png_signature() {
        assert!(FALLBACK_DRAG_ICON_PNG.len() > 64);
        assert_eq!(&FALLBACK_DRAG_ICON_PNG[0..8], b"\x89PNG\r\n\x1a\n");
        assert!(image::load_from_memory(FALLBACK_DRAG_ICON_PNG).is_ok());
    }

    #[test]
    fn a_missing_or_corrupt_preview_falls_back_without_touching_the_original() {
        let root = std::env::temp_dir().join(format!("wzyrm_badge_{}", std::process::id()));
        let dest = root.join("preview.png");
        assert_eq!(drag_badge(Some(&dest)), FALLBACK_DRAG_ICON_PNG);
        write_preview_png_atomic(&dest, &[0; 512]).unwrap();
        assert_eq!(drag_badge(Some(&dest)), FALLBACK_DRAG_ICON_PNG);
        let png = crate::drag_preview::encode_preview_png(&image::RgbaImage::new(24, 24)).unwrap();
        write_preview_png_atomic(&dest, &png).unwrap();
        assert_eq!(drag_badge(Some(&dest)), png);
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn an_explicit_icon_must_decode_within_the_same_limits_as_a_cached_badge() {
        let root = std::env::temp_dir().join(format!("wzyrm_icon_{}", std::process::id()));
        std::fs::create_dir_all(&root).unwrap();
        let file = root.join("image.jpg");
        std::fs::write(&file, b"bad header").unwrap();
        assert_eq!(checked_icon(&file, None), None);
        image::RgbImage::new(513, 1).save(&file).unwrap();
        assert_eq!(checked_icon(&file, None), None);
        image::RgbImage::new(48, 48).save(&file).unwrap();
        assert_eq!(
            checked_icon(&file, None).unwrap(),
            std::fs::read(&file).unwrap()
        );
        assert_eq!(drag_badge(Some(&file)), FALLBACK_DRAG_ICON_PNG);
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn supported_drag_icon_path_filters_non_image_files() {
        let dir = std::env::temp_dir().join(format!(
            "wzyrm_drag_icon_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let png = dir.join("thumb.png");
        let wav = dir.join("acid_loop_128bpm.wav");
        let missing = dir.join("missing.png");
        std::fs::write(&png, FALLBACK_DRAG_ICON_PNG).unwrap();
        std::fs::write(&wav, b"RIFF....WAVE").unwrap();

        assert!(is_supported_drag_icon_path(&png));
        assert!(!is_supported_drag_icon_path(&wav));
        assert!(!is_supported_drag_icon_path(&missing));

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[tokio::test]
    async fn idle_headers_and_stalled_bodies_expire_without_poisoning_a_retry() {
        use tokio::io::AsyncReadExt;
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let url = format!("http://{}/file", listener.local_addr().unwrap());
        let dir = std::env::temp_dir().join(format!("wzyrm_idle_{}", std::process::id()));
        let dest = dir.join("take.wav");
        let client = reqwest::Client::new();
        for partial in [false, true] {
            let server = async {
                let (mut socket, _) = listener.accept().await.unwrap();
                socket.read_exact(&mut [0; 4]).await.unwrap();
                if partial {
                    socket
                        .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\na")
                        .await
                        .unwrap();
                }
                std::future::pending::<()>().await
            };
            let download = download_with_limits(
                &client,
                &url,
                None,
                &dest,
                Some(4),
                None,
                Duration::from_millis(150),
            );
            tokio::select! {
                _ = server => unreachable!(),
                result = download => assert!(result.unwrap_err().contains("timed out")),
                _ = tokio::time::sleep(Duration::from_secs(3)) => panic!("drag download stalled"),
            }
            assert!(std::fs::read_dir(&dir).unwrap().next().is_none());
        }
        for bytes in ["xx", "take"] {
            let server = async {
                let (mut socket, _) = listener.accept().await.unwrap();
                socket.read_exact(&mut [0; 4]).await.unwrap();
                let response = format!(
                    "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{bytes}",
                    bytes.len()
                );
                socket.write_all(response.as_bytes()).await.unwrap();
            };
            let download = download_with_limits(
                &client,
                &url,
                None,
                &dest,
                Some(4),
                None,
                Duration::from_secs(2),
            );
            let (_, result) = tokio::join!(server, download);
            if bytes == "xx" {
                assert!(result.unwrap_err().contains("incomplete"));
                assert!(std::fs::read_dir(&dir).unwrap().next().is_none());
            } else {
                result.unwrap();
                assert_eq!(std::fs::read(&dest).unwrap(), b"take");
            }
        }
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[tokio::test]
    async fn cancelling_a_drag_removes_incomplete_downloads() {
        use tokio::io::AsyncReadExt;
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let url = format!("http://{}", listener.local_addr().unwrap());
        let dir = std::env::temp_dir().join(format!("wzyrm_cancel_{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let dest = dir.join("take.wav");
        let download = tokio::spawn(async move {
            download_to_path(&reqwest::Client::new(), &url, None, &dest).await
        });
        let (mut socket, _) = listener.accept().await.unwrap();
        socket.read_exact(&mut [0; 4]).await.unwrap();
        socket.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 20\r\n\r\nabc").await.unwrap();
        tokio::time::timeout(Duration::from_secs(5), async {
            while std::fs::read_dir(&dir).unwrap().next().is_none() {
                tokio::time::sleep(Duration::from_millis(5)).await;
            }
        }).await.unwrap();
        download.abort();
        assert!(download.await.unwrap_err().is_cancelled());
        tokio::time::timeout(Duration::from_secs(5), async {
            while std::fs::read_dir(&dir).unwrap().next().is_some() {
                tokio::time::sleep(Duration::from_millis(5)).await;
            }
        }).await.unwrap();
        std::fs::remove_dir(&dir).unwrap();
    }

    #[tokio::test]
    async fn download_to_path_streams_atomically_with_bearer_token() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

        let body = b"RIFF_FAKE_WAV_DATA_128BPM".repeat(6000);
        let expected = body.clone();
        let server = tokio::spawn(async move {
            let (mut sock, _) = listener.accept().await.unwrap();
            let mut req_buf = [0u8; 2048];
            let n = sock.read(&mut req_buf).await.unwrap();
            let req_text = String::from_utf8_lossy(&req_buf[..n]);
            assert!(
                req_text.contains("authorization: Bearer secret-tok")
                    || req_text.contains("Authorization: Bearer secret-tok"),
                "expected Bearer header, got:\n{req_text}"
            );
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                body.len()
            );
            sock.write_all(resp.as_bytes()).await.unwrap();
            for chunk in body.chunks(8192) {
                sock.write_all(chunk).await.unwrap();
            }
        });

        let dir = std::env::temp_dir().join(format!(
            "wzyrm_drag_dl_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        let dest = DragAttachment {
            id: "att_01".to_string(),
            filename: "acid_loop_128bpm.wav".to_string(),
            content_url: "/api/v1/attachments/att_01/content".to_string(),
            ..Default::default()
        }
        .cache_path(&dir, &format!("http://{addr}"), Some("secret-tok"));

        let url = resolve_attachment_url(
            &format!("http://{addr}"),
            "/api/v1/attachments/att_01/content",
        )
        .unwrap();
        let client = reqwest::Client::new();
        download_to_path(&client, &url, Some("secret-tok"), &dest)
            .await
            .unwrap();
        server.await.unwrap();

        assert_eq!(dest.file_name().unwrap(), "acid_loop_128bpm.wav");
        assert!(std::fs::read(&dest).unwrap() == expected);

        // Ensure no leftover .part files exist in the attachment cache directory.
        let entries: Vec<_> = std::fs::read_dir(dest.parent().unwrap())
            .unwrap()
            .filter_map(|e| e.ok())
            .collect();
        assert_eq!(entries.len(), 1);

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn linked_files_can_change_size_after_capture() {
        let file: DragAttachment = serde_json::from_str(
            r#"{"id":"live","filename":"live.wav","content_url":"/api/v1/attachments/live/content","size_bytes":42,"linked":true}"#,
        ).unwrap();
        assert_eq!(file.expected_size(), None);
        assert!(file.valid_size(120));
    }

    #[test]
    fn only_original_files_use_the_reported_byte_count() {
        let mut file: DragAttachment = serde_json::from_str(
            r#"{"id":"a","filename":"a.wav","content_url":"/api/v1/attachments/a/content","size_bytes":42}"#,
        ).unwrap();
        assert_eq!(file.expected_size(), Some(42));
        assert!(!file.valid_size(11));
        assert!(file.valid_size(42));
        file.content_url.push_str("?download=1");
        assert_eq!(file.expected_size(), Some(42));
        for url in [
            "/api/v1/attachments/a/slice?start_ms=0",
            "/api/v1/attachments/a/video-slice?start_ms=0",
            "blob:local",
        ] {
            file.content_url = url.into();
            assert_eq!(file.expected_size(), None);
            assert!(file.valid_size(11));
        }
    }

    #[test]
    fn cached_attachment_path_isolates_hubs_sessions_blobs_and_audio_slices() {
        let root = PathBuf::from("/tmp/wzyrm-cache-test");
        let hub = "https://remote.test";
        let token = Some("private-token");
        let mut file = DragAttachment {
            id: "att_42".into(),
            filename: "acid_loop.wav".into(),
            content_url: "/api/v1/attachments/att_42/content".into(),
            ..Default::default()
        };
        let original = file.cache_path(&root, hub, token);
        assert_eq!(original.file_name().unwrap(), "acid_loop.wav");
        assert_eq!(original, file.cache_path(&root, hub, token));
        assert!(!original.to_string_lossy().contains("private-token"));
        assert_ne!(original, file.cache_path(&root, hub, None));
        assert_ne!(
            original,
            file.cache_path(&root, "https://other.test", token)
        );
        file.library_id = Some("new-library".into());
        let changed = file.cache_path(&root, hub, token);
        assert_ne!(original, changed);
        file.blob_hash = Some("changed".into());
        assert_ne!(changed, file.cache_path(&root, hub, token));

        file.filename = "acid_loop_slice.wav".into();
        file.content_url = "/api/v1/attachments/att_42/slice?start_ms=1000&end_ms=4000".into();
        let a = file.cache_path(&root, hub, token);
        file.content_url = "/api/v1/attachments/att_42/slice?start_ms=5000&end_ms=9000".into();
        let b = file.cache_path(&root, hub, token);
        assert_ne!(a, b);
        assert_eq!(a.file_name().unwrap(), "acid_loop_slice.wav");
        assert_eq!(a.file_name(), b.file_name());

        file.linked = true;
        assert_ne!(
            file.cache_path(&root, hub, token),
            file.cache_path(&root, hub, token)
        );
    }

    #[test]
    fn sanitize_filename_enforces_utf8_byte_budget_and_trailing_dots() {
        assert_eq!(sanitize_filename("foo . ."), "foo");

        let emojis = format!("{}.png", "🎵".repeat(65));
        let clean = sanitize_filename(&emojis);
        assert!(clean.len() <= MAX_FILENAME_BYTES, "len={}", clean.len());
        assert!(clean.ends_with(".png"));

        let huge_ext = format!("a.{}", "x".repeat(230));
        let clean_ext = sanitize_filename(&huge_ext);
        assert!(clean_ext.len() <= MAX_FILENAME_BYTES, "len={}", clean_ext.len());
    }

    #[test]
    fn auth_token_for_url_blocks_cross_origin_and_protocol_relative_leaks() {
        let hub = "http://127.0.0.1:7433";
        let same = resolve_attachment_url(hub, "/api/v1/attachments/1/content").unwrap();
        assert_eq!(auth_token_for_url(hub, &same, Some("secret")), Some("secret"));

        let proto_rel = resolve_attachment_url(hub, "//evil.example/steal").unwrap();
        assert_eq!(auth_token_for_url(hub, &proto_rel, Some("secret")), None);

        let off_host = resolve_attachment_url(hub, "https://evil.example/steal").unwrap();
        assert_eq!(auth_token_for_url(hub, &off_host, Some("secret")), None);

        let off_port = resolve_attachment_url(hub, "http://127.0.0.1:9999/steal").unwrap();
        assert_eq!(auth_token_for_url(hub, &off_port, Some("secret")), None);

        assert!(resolve_attachment_url(hub, "file:///etc/passwd").is_err());
    }

    #[test]
    fn revealed_attachment_path_sanitizes_and_enforces_byte_budget() {
        let base = PathBuf::from("/tmp/wzyrm-cache");
        let folder = base.join("revealed").join("scope");
        let normal = revealed_attachment_path(&base, "scope", "att_01JABC", "acid_loop_128bpm.wav");
        assert_eq!(normal, folder.join("att_01JABC_acid_loop_128bpm.wav"));

        let traversal = revealed_attachment_path(&base, "scope", "../../bad/id", "../../etc/passwd");
        assert_eq!(traversal.parent(), Some(folder.as_path()));
        assert_eq!(traversal.file_name().unwrap(), "bad_id_passwd");

        let long_id = "a".repeat(120);
        let long_name = format!("{}.wav", "🎵".repeat(65));
        let bounded = revealed_attachment_path(&base, "scope", &long_id, &long_name);
        let fname = bounded.file_name().unwrap().to_str().unwrap();
        assert_eq!(bounded.parent(), Some(folder.as_path()));
        assert!(fname.len() <= MAX_FILENAME_BYTES, "len={}", fname.len());
        assert!(fname.ends_with(".wav"));
    }

    #[tokio::test]
    async fn reveal_never_reuses_another_hubs_path_or_session() {
        use crate::hub::HubConfig;
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        let dir = std::env::temp_dir().join(format!("wzyrm-reveal-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let local = dir.join("take.wav");
        std::fs::write(&local, b"unrelated").unwrap();
        let client = reqwest::Client::new();
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let mut hub = HubConfig {
            url: format!("http://{}", listener.local_addr().unwrap()),
            token: Some("one".into()),
            ..Default::default()
        };
        let server = tokio::spawn(async move {
            for response in ["one", "two"] {
                let (mut sock, _) = listener.accept().await.unwrap();
                sock.read_exact(&mut [0; 4]).await.unwrap();
                let msg = format!(
                    "HTTP/1.1 200 OK\r\nContent-Length: 3\r\nConnection: close\r\n\r\n{response}"
                );
                sock.write_all(msg.as_bytes()).await.unwrap();
            }
        });
        let url = Some("/api/v1/attachments/same/content");
        let first = prepare_reveal(&client, &hub, &dir, "same", "take.wav", url, None)
            .await
            .unwrap();
        hub.token = Some("two".into());
        let second = prepare_reveal(&client, &hub, &dir, "same", "take.wav", url, None)
            .await
            .unwrap();
        server.abort();
        assert_eq!(std::fs::read(&first).unwrap(), b"one");
        hub.url = "https://remote.invalid".into();
        let other = prepare_reveal(&client, &hub, &dir, "same", "take.wav", None, local.to_str());
        let got_local = other.await.ok();
        assert_eq!(
            (std::fs::read(&second).unwrap(), got_local),
            (b"two".to_vec(), None)
        );
        hub.url = "http://localhost".into();
        let original = prepare_reveal(&client, &hub, &dir, "same", "take.wav", None, local.to_str());
        assert_eq!(original.await.unwrap(), local);
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn resolve_existing_local_path_handles_files_symlinks_and_rejects_relative() {
        let dir = std::env::temp_dir().join(format!(
            "wzyrm_reveal_local_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let file = dir.join("clip.wav");
        std::fs::write(&file, b"wav").unwrap();

        assert_eq!(
            resolve_existing_local_path(Some(file.to_str().unwrap())),
            Some(file.clone())
        );
        assert_eq!(resolve_existing_local_path(None), None);
        assert_eq!(resolve_existing_local_path(Some("   ")), None);
        assert_eq!(resolve_existing_local_path(Some(".")), None);
        assert_eq!(
            resolve_existing_local_path(Some(dir.join("missing.wav").to_str().unwrap())),
            None
        );

        #[cfg(unix)]
        {
            let link = dir.join("view_clip.wav");
            std::os::unix::fs::symlink(&file, &link).unwrap();
            // Must preserve the symlink path itself rather than dereferencing to the blob target.
            assert_eq!(
                resolve_existing_local_path(Some(link.to_str().unwrap())),
                Some(link.clone())
            );
            let broken = dir.join("broken.wav");
            std::os::unix::fs::symlink(dir.join("nonexistent.wav"), &broken).unwrap();
            assert_eq!(resolve_existing_local_path(Some(broken.to_str().unwrap())), None);
        }

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn outbound_drag_tracker_enforces_active_and_750ms_grace_window() {
        let tracker = OutboundDragTracker::new();
        let t0 = Instant::now();
        assert!(!tracker.is_active_at(t0));

        let g1 = tracker.begin();
        assert!(tracker.is_active_at(t0));

        // Ending g1 keeps outbound guard active across the 750ms grace window.
        tracker.end_at(g1, t0);
        assert!(tracker.is_active_at(t0 + Duration::from_millis(200)));
        assert!(tracker.is_active_at(t0 + Duration::from_millis(OUTBOUND_DRAG_GRACE_MS - 1)));
        assert!(!tracker.is_active_at(t0 + Duration::from_millis(OUTBOUND_DRAG_GRACE_MS)));

        // A stale callback from g1 must never clear a newer active drag g2.
        let g2 = tracker.begin();
        tracker.end_at(g1, t0 + Duration::from_secs(2));
        assert!(tracker.is_active_at(t0 + Duration::from_secs(5)));
        tracker.end_at(g2, t0 + Duration::from_secs(5));
        assert!(tracker.is_active_at(t0 + Duration::from_secs(5) + Duration::from_millis(500)));
        assert!(!tracker.is_active_at(t0 + Duration::from_secs(6)));
    }

    #[cfg(target_os = "macos")]
    #[tokio::test]
    async fn a_lost_appkit_callback_recovers_after_release_and_ignores_transient_samples() {
        use std::cell::Cell;

        let tracker = OutboundDragTracker::new();
        let path = PathBuf::from("held");
        let generation = tracker.begin_with_paths(vec![path.clone()]);
        let samples = [1, 0, 3, 2, 0];
        let index = Cell::new(0);
        let interval = Duration::from_millis(1);
        tracker
            .wait_for_release(generation, interval, || {
                assert_eq!(tracker.protected_paths(), vec![path.clone()]);
                let i = index.replace(index.get() + 1);
                samples[i]
            })
            .await;
        assert_eq!(index.get(), samples.len());
        assert!(tracker.end(generation));
        assert!(!tracker.end(generation));
        assert!(tracker.is_active());
        assert!(tracker.protected_paths().is_empty());
        let next = tracker.begin();
        tracker
            .wait_for_release(generation, interval, || panic!("sampled a new drag"))
            .await;
        assert!(!tracker.end(generation));
        assert!(tracker.is_current(next));
    }

    #[test]
    fn late_drag_ends_cannot_extend_grace_or_unprotect_another_drag() {
        let tracker = OutboundDragTracker::new();
        let start = Instant::now();
        let g1 = tracker.begin_with_paths(vec![PathBuf::from("first")]);
        tracker.end_at(g1, start);
        assert!(tracker.protected_paths().is_empty());
        tracker.end_at(g1, start + Duration::from_secs(2));
        assert!(!tracker.is_active_at(start + Duration::from_secs(2)));

        let path = PathBuf::from("next");
        let g2 = tracker.begin_with_paths(vec![path.clone()]);
        tracker.end(g1);
        assert_eq!(tracker.protected_paths(), vec![path]);
        tracker.end(g2);
        assert!(tracker.protected_paths().is_empty());
    }

    #[test]
    fn drag_attachment_deserializes_legacy_and_extended_fields() {
        let legacy: DragAttachment = serde_json::from_str(
            r#"{"id":"a1","filename":"pic.png","content_url":"/api/v1/attachments/a1/content"}"#,
        )
        .unwrap();
        assert_eq!(legacy.kind, None);
        assert_eq!(legacy.thumb_url, None);

        let extended: DragAttachment = serde_json::from_str(
            r#"{"id":"a2","filename":"clip.mp4","contentUrl":"/c","kind":"video","thumbUrl":"/t","sizeBytes":31457280}"#,
        )
        .unwrap();
        assert_eq!(extended.kind.as_deref(), Some("video"));
        assert_eq!(extended.thumb_url.as_deref(), Some("/t"));
        assert_eq!(extended.size_bytes, Some(31_457_280));
        assert!(should_skip_eager_prewarm(&extended, true));
        assert!(!should_skip_eager_prewarm(&extended, false));
        assert!(!should_skip_eager_prewarm(&legacy, true));
    }

    async fn wait_for_preview_jobs(tracker: &OutboundDragTracker) {
        tokio::time::timeout(Duration::from_secs(5), async {
            while !tracker.0.lock().unwrap().preparing.is_empty() {
                tokio::time::sleep(Duration::from_millis(5)).await;
            }
        })
        .await
        .unwrap();
    }

    #[test]
    fn a_late_prewarm_cannot_restore_an_obsolete_drag_name() {
        let root = std::env::temp_dir().join(format!("wzyrm_drag_overlap_{}", std::process::id()));
        let tracker = OutboundDragTracker::new();
        let stage = |name: &str| {
            let file = DragAttachment {
                id: "take".into(),
                filename: name.into(),
                content_url: "/api/v1/attachments/take/content".into(),
                ..Default::default()
            };
            let path = file.cache_path(&root, "https://hub.test", None);
            let guard = tracker.reserve(vec![path.clone()]);
            std::fs::create_dir_all(path.parent().unwrap()).unwrap();
            std::fs::write(&path, "take").unwrap();
            (guard, (file, path))
        };
        let (slow, before) = stage("before.wav");
        let (fast, after) = stage("after.wav");
        fast.staged(std::slice::from_ref(&after));
        fast.finish_previews(&root, u64::MAX);
        drop(fast);
        assert!(before.1.exists());
        slow.staged(std::slice::from_ref(&before));
        slow.finish_previews(&root, u64::MAX);
        assert!(!before.1.exists());
        assert!(after.1.exists());
        drop(slow);
        assert!(tracker.0.lock().unwrap().revisions.is_empty());
        std::fs::remove_dir_all(root).unwrap();
    }

    #[tokio::test]
    async fn a_new_drag_name_retires_only_that_attachments_old_copy() {
        use tokio::io::AsyncReadExt;

        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let hub = format!("http://{}", listener.local_addr().unwrap());
        let server = tokio::spawn(async move {
            for _ in 0..4 {
                let (mut socket, _) = listener.accept().await.unwrap();
                let _ = socket.read(&mut [0; 2048]).await.unwrap();
                socket
                    .write_all(
                        b"HTTP/1.1 200 OK\r\nContent-Length: 4\r\nConnection: close\r\n\r\ntake",
                    )
                    .await
                    .unwrap();
            }
        });
        let root = std::env::temp_dir().join(format!("wzyrm_drag_rename_{}", std::process::id()));
        let tracker = OutboundDragTracker::new();
        let client = reqwest::Client::new();
        let prepare = async |file: DragAttachment| {
            let paths = prepare_drag_files_in_dir(
                &client,
                &root,
                &hub,
                Some("session"),
                vec![file],
                PrepareDragOptions {
                    eager: false,
                    tracker: tracker.clone(),
                    max_cache_bytes: DRAG_CACHE_MAX_BYTES,
                },
            )
            .await
            .unwrap();
            wait_for_preview_jobs(&tracker).await;
            PathBuf::from(&paths[0])
        };
        for linked in [false, true] {
            let mut file = DragAttachment {
                id: "take".into(),
                filename: "loop.wav".into(),
                content_url: "/api/v1/attachments/take/content".into(),
                library_id: Some(format!("library-{linked}")),
                size_bytes: Some(4),
                linked,
                ..Default::default()
            };
            let other = file.cache_path(&root, &hub, Some("other-session"));
            std::fs::create_dir_all(other.parent().unwrap()).unwrap();
            std::fs::write(&other, "private").unwrap();
            let old = prepare(file.clone()).await;
            assert_eq!(old.file_name().unwrap(), "loop.wav");
            assert_eq!(std::fs::read(&old).unwrap(), b"take");
            file.filename = format!("{}.wav", "é".repeat(118));
            let new = prepare(file.clone()).await;
            assert_eq!(new.file_name().unwrap().to_str().unwrap(), file.filename);
            assert_eq!(std::fs::read(&new).unwrap(), b"take");
            assert!(!old.exists());
            assert_eq!(std::fs::read(&other).unwrap(), b"private");
        }
        server.await.unwrap();
        std::fs::remove_dir_all(root).unwrap();
    }

    #[tokio::test]
    async fn a_stalled_thumbnail_cannot_hold_a_ready_original() {
        use tokio::io::AsyncReadExt;
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let hub = format!("http://{}", listener.local_addr().unwrap());
        let dir = std::env::temp_dir().join(format!("wzyrm_slow_thumb_{}", std::process::id()));
        let file = DragAttachment {
            id: "clip".into(),
            filename: "clip.mov".into(),
            content_url: "/api/v1/attachments/clip/content".into(),
            thumb_url: Some("/api/v1/attachments/clip/thumb".into()),
            size_bytes: Some(5),
            ..Default::default()
        };
        let path = file.cache_path(&dir, &hub, None);
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        std::fs::write(&path, b"video").unwrap();
        let server = tokio::spawn(async move {
            let (mut socket, _) = listener.accept().await.unwrap();
            socket.read_exact(&mut [0; 4]).await.unwrap();
            let _ = socket.read_to_end(&mut Vec::new()).await;
        });
        let tracker = OutboundDragTracker::new();
        let result = tokio::time::timeout(
            Duration::from_millis(750),
            prepare_drag_files_in_dir(
                &reqwest::Client::new(),
                &dir,
                &hub,
                None,
                vec![file],
                PrepareDragOptions {
                    eager: false,
                    tracker: tracker.clone(),
                    max_cache_bytes: DRAG_CACHE_MAX_BYTES,
                },
            ),
        )
        .await;
        server.abort();
        wait_for_preview_jobs(&tracker).await;
        let staged = result
            .expect("optional thumbnail blocked the drag")
            .unwrap();
        assert_eq!(std::fs::read(&staged[0]).unwrap(), b"video");
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[tokio::test]
    async fn prepare_drag_files_skips_oversized_on_eager_and_downloads_on_demand() {
        use std::sync::atomic::AtomicUsize;
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        let req_count = Arc::new(AtomicUsize::new(0));
        let req_count_srv = Arc::clone(&req_count);

        let server = tokio::spawn(async move {
            for size in [1024, EAGER_PREWARM_MAX_BYTES + 1] {
                let (mut sock, _) = listener.accept().await.unwrap();
                let mut buf = [0u8; 2048];
                let _ = sock.read(&mut buf).await;
                req_count_srv.fetch_add(1, Ordering::SeqCst);
                let resp = format!(
                    "HTTP/1.1 200 OK\r\nContent-Length: {size}\r\nConnection: close\r\n\r\n"
                );
                sock.write_all(resp.as_bytes()).await.unwrap();
                tokio::io::copy(&mut tokio::io::repeat(1).take(size), &mut sock)
                    .await
                    .unwrap();
            }
        });

        let dir = std::env::temp_dir().join(format!("wzyrm_eager_skip_test_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        let hub = format!("http://{addr}");
        let client = reqwest::Client::new();

        let small = DragAttachment {
            id: "small_1".into(),
            filename: "sample.wav".into(),
            content_url: "/api/v1/attachments/small_1/content".into(),
            kind: Some("audio".into()),
            size_bytes: Some(1024),
            ..Default::default()
        };
        let huge = DragAttachment {
            id: "huge_1".into(),
            filename: "studio_master.mov".into(),
            content_url: "/api/v1/attachments/huge_1/content".into(),
            kind: Some("video".into()),
            size_bytes: Some(EAGER_PREWARM_MAX_BYTES + 1),
            ..Default::default()
        };

        // Eager prewarm downloads `small` and skips `huge` (returning "" at index 1).
        let truncated = small.cache_path(&dir, &hub, None);
        std::fs::create_dir_all(truncated.parent().unwrap()).unwrap();
        std::fs::write(&truncated, b"stale").unwrap();
        let tracker = OutboundDragTracker::new();
        let eager_paths = prepare_drag_files_in_dir(
            &client,
            &dir,
            &hub,
            None,
            vec![small.clone(), huge.clone()],
            PrepareDragOptions {
                eager: true,
                tracker: tracker.clone(),
                max_cache_bytes: DRAG_CACHE_MAX_BYTES,
            },
        )
        .await
        .unwrap();
        assert_eq!(eager_paths.len(), 2);
        assert!(!eager_paths[0].is_empty());
        assert!(Path::new(&eager_paths[0]).is_file());
        assert_eq!(std::fs::metadata(&eager_paths[0]).unwrap().len(), 1024);
        assert!(eager_paths[1].is_empty());
        assert_eq!(req_count.load(Ordering::SeqCst), 1);

        // Non-eager (on-demand drag) downloads `huge` cleanly and reuses cached `small`.
        let demand_paths = prepare_drag_files_in_dir(
            &client,
            &dir,
            &hub,
            None,
            vec![small, huge],
            PrepareDragOptions {
                eager: false,
                tracker: tracker.clone(),
                max_cache_bytes: DRAG_CACHE_MAX_BYTES,
            },
        )
        .await
        .unwrap();
        assert_eq!(demand_paths.len(), 2);
        assert!(Path::new(&demand_paths[0]).is_file());
        assert_eq!(
            std::fs::metadata(&demand_paths[1]).unwrap().len(),
            EAGER_PREWARM_MAX_BYTES + 1
        );
        assert_eq!(req_count.load(Ordering::SeqCst), 2);

        server.await.unwrap();
        wait_for_preview_jobs(&tracker).await;
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn eviction_checks_preparations_and_drags_started_after_the_request() {
        let dir = std::env::temp_dir().join(format!("wzyrm_protected_{}", std::process::id()));
        let pending = dir.join("pending").join("recording.wav");
        let active = dir.join("active").join("cover.png");
        for path in [&pending, &active] {
            std::fs::create_dir_all(path.parent().unwrap()).unwrap();
            std::fs::write(path, b"data").unwrap();
        }
        let tracker = OutboundDragTracker::new();
        let first = tracker.reserve(vec![pending.clone()]);
        let second = tracker.reserve(vec![pending.clone()]);
        let generation = tracker.begin_with_paths(vec![active.clone()]);
        drop(first);
        assert_eq!(evict_drag_cache_lru(&dir, 0, &tracker), 0);
        drop(second);
        assert_eq!(evict_drag_cache_lru(&dir, 0, &tracker), 4);
        assert!(active.exists());
        assert!(!pending.exists());
        tracker.end(generation);
        assert_eq!(evict_drag_cache_lru(&dir, 0, &tracker), 4);
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn evict_drag_cache_lru_removes_oldest_and_respects_protected_paths() {
        let dir = std::env::temp_dir().join(format!("wzyrm_lru_evict_test_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let fallback = dir.join(FALLBACK_DRAG_ICON_FILENAME);
        std::fs::write(&fallback, FALLBACK_DRAG_ICON_PNG).unwrap();

        let make_entry = |id: &str, name: &str, size: usize, age_secs: u64| -> PathBuf {
            let sub = dir.join(id);
            std::fs::create_dir_all(&sub).unwrap();
            let f = sub.join(name);
            std::fs::write(&f, vec![0xABu8; size]).unwrap();
            let t = SystemTime::now() - Duration::from_secs(age_secs);
            let _ = std::fs::OpenOptions::new()
                .write(true)
                .open(&f)
                .and_then(|file| file.set_modified(t));
            f
        };

        let oldest_protected = make_entry("att_protected", "dragging.wav", 400, 300);
        let old_evictable = make_entry("att_old", "old.wav", 400, 200);
        let mid_evictable = make_entry("att_mid", "mid.wav", 400, 100);
        let newest = make_entry("att_new", "new.wav", 400, 10);

        // Total = 1600B across 4 entries; cap at 900B -> must evict `att_old` & `att_mid` (800B),
        // keeping `att_protected` (even though oldest!) and `att_new` + fallback icon.
        let tracker = OutboundDragTracker::new();
        tracker.begin_with_paths(vec![oldest_protected.clone()]);
        let reclaimed = evict_drag_cache_lru(&dir, 900, &tracker);
        assert_eq!(reclaimed, 800);
        assert!(oldest_protected.is_file());
        assert!(!old_evictable.exists());
        assert!(!mid_evictable.exists());
        assert!(newest.is_file());
        assert!(fallback.is_file());

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[tokio::test]
    async fn copy_checked_rejects_hash_mismatch_without_unlinking_modified_cache_file() {
        let dir = std::env::temp_dir().join(format!("wzyrm_copy_checked_test_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let source = dir.join("cached.wav");
        let dest = dir.join("dest.wav");
        std::fs::write(&source, b"modified").unwrap();
        let expected_hash = format!("{:x}", Sha256::digest(b"original"));

        let (pending, file) = PendingFile::create(dest.clone()).unwrap();
        let err = copy_checked(&source, file, Some(8), Some(&expected_hash))
            .await
            .unwrap_err();
        drop(pending);

        assert!(err.contains("does not match"), "{err}");
        assert!(!dest.exists(), "failed copy must not leave destination bytes");
        assert_eq!(
            std::fs::read(&source).unwrap(),
            b"modified",
            "modified cached working copy must never be silently unlinked"
        );
        std::fs::remove_dir_all(dir).unwrap();
    }
}
