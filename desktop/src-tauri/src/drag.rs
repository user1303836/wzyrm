use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Arc;

use futures_util::future::try_join_all;
use futures_util::StreamExt;
use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager, State, WebviewWindow};
use tokio::io::AsyncWriteExt;
use tokio::sync::{oneshot, Semaphore};
use url::Url;

use crate::AppState;

/// Bundled crisp 64x64 RGBA PNG used as a guaranteed-valid drag preview icon
/// whenever no explicit `icon_path` is provided (macOS `NSDraggingSession`
/// requires a valid drag image).
const FALLBACK_DRAG_ICON_PNG: &[u8] = include_bytes!("../icons/drag-badge.png");

/// Max concurrent downloads when preparing multi-file drag batches.
const MAX_CONCURRENT_DOWNLOADS: usize = 4;

static PART_COUNTER: AtomicU64 = AtomicU64::new(1);

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DragAttachment {
    pub id: String,
    pub filename: String,
    #[serde(alias = "contentUrl")]
    pub content_url: String,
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

/// Sanitize a filename while strictly preserving its original readable basename
/// and extension (e.g. `acid_loop_128bpm.wav`, `Hero Mockup (v2).png`) so target
/// apps like Figma, Ableton Live, REAPER, Finder, and Explorer see real names.
pub fn sanitize_filename(raw: &str) -> String {
    // Take only the final path segment if any slashes snuck in.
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

    // Remove leading/trailing spaces and trailing dots (invalid on Windows).
    let mut trimmed = out.trim().trim_end_matches('.').trim().to_string();

    // Prevent "." / ".." traversal names.
    if trimmed.is_empty() || trimmed == "." || trimmed == ".." {
        return "attachment".to_string();
    }

    // Avoid Windows reserved device names (CON, PRN, AUX, NUL, COM1..9, LPT1..9).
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

    // Cap overly long filenames while preserving extension.
    if trimmed.len() > 220 {
        let p = Path::new(&trimmed);
        let ext = p.extension().and_then(|e| e.to_str()).unwrap_or("");
        let stem = p.file_stem().and_then(|s| s.to_str()).unwrap_or("attachment");
        let max_stem = 200usize.saturating_sub(ext.len());
        let short_stem: String = stem.chars().take(max_stem).collect();
        if ext.is_empty() {
            trimmed = short_stem;
        } else {
            trimmed = format!("{short_stem}.{ext}");
        }
    }

    trimmed
}

/// Resolve an attachment's relative or absolute `content_url` against `hub_url`.
pub fn resolve_attachment_url(hub_url: &str, content_url: &str) -> Result<String, String> {
    let trimmed_content = content_url.trim();
    if trimmed_content.is_empty() {
        return Err("attachment content_url is empty".to_string());
    }
    if trimmed_content.starts_with("http://") || trimmed_content.starts_with("https://") {
        let parsed = Url::parse(trimmed_content)
            .map_err(|e| format!("invalid attachment URL '{trimmed_content}': {e}"))?;
        return Ok(parsed.to_string());
    }

    let trimmed_hub = hub_url.trim().trim_end_matches('/');
    if trimmed_hub.is_empty() {
        return Err("hub_url is empty".to_string());
    }
    let base_str = if trimmed_hub.contains("://") {
        format!("{trimmed_hub}/")
    } else {
        format!("http://{trimmed_hub}/")
    };
    let base = Url::parse(&base_str).map_err(|e| format!("invalid hub_url '{hub_url}': {e}"))?;
    let joined = base
        .join(trimmed_content)
        .map_err(|e| format!("failed to resolve '{trimmed_content}' against '{hub_url}': {e}"))?;
    Ok(joined.to_string())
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

fn drag_cache_root(app: &AppHandle) -> Result<PathBuf, String> {
    let cache_base = app
        .path()
        .app_cache_dir()
        .map_err(|e| format!("failed to locate app cache dir: {e}"))?;
    Ok(cache_base.join("drag-cache"))
}

fn fnv1a_hash8(content_url: &str, filename: &str) -> String {
    let mut hash: u64 = 0xcbf2_9ce4_8422_2325;
    for byte in content_url.as_bytes().iter().chain(&[0u8]).chain(filename.as_bytes()) {
        hash ^= *byte as u64;
        hash = hash.wrapping_mul(0x0000_0100_0000_01b3);
    }
    let folded = ((hash >> 32) ^ hash) as u32;
    format!("{folded:08x}")
}

fn cached_attachment_path(cache_root: &Path, att: &DragAttachment) -> PathBuf {
    let safe_id = sanitize_id(&att.id);
    // Include a content_url+filename hash when query params are present (e.g.
    // trimmed `/slice?start_ms=...&end_ms=...`) so distinct slices never collide.
    let dir_name = if att.content_url.contains('?') {
        format!("{safe_id}_{}", fnv1a_hash8(&att.content_url, &att.filename))
    } else {
        safe_id
    };
    cache_root
        .join(dir_name)
        .join(sanitize_filename(&att.filename))
}

fn ensure_fallback_drag_icon_file(app: &AppHandle) -> Result<PathBuf, String> {
    let cache_root = drag_cache_root(app)?;
    std::fs::create_dir_all(&cache_root)
        .map_err(|e| format!("failed to create drag-cache dir: {e}"))?;
    let icon_file = cache_root.join("_fallback_drag_badge.png");
    let needs_write = match std::fs::metadata(&icon_file) {
        Ok(meta) => meta.len() != FALLBACK_DRAG_ICON_PNG.len() as u64,
        Err(_) => true,
    };
    if needs_write {
        std::fs::write(&icon_file, FALLBACK_DRAG_ICON_PNG)
            .map_err(|e| format!("failed to materialize fallback drag icon: {e}"))?;
    }
    Ok(icon_file)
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

/// Generate a collision-free destination path inside `dir` (e.g. `clip.wav`,
/// `clip (1).wav`, `clip (2).wav`).
pub fn unique_download_path(dir: &Path, filename: &str) -> PathBuf {
    let safe_name = sanitize_filename(filename);
    let candidate = dir.join(&safe_name);
    if !candidate.exists() {
        return candidate;
    }

    let p = Path::new(&safe_name);
    let stem = p
        .file_stem()
        .and_then(|s| s.to_str())
        .unwrap_or(&safe_name);
    let ext = p.extension().and_then(|e| e.to_str());

    for n in 1..10_000u32 {
        let next_name = match ext {
            Some(e) if !e.is_empty() => format!("{stem} ({n}).{e}"),
            _ => format!("{stem} ({n})"),
        };
        let next = dir.join(next_name);
        if !next.exists() {
            return next;
        }
    }

    dir.join(format!(
        "{stem}_{}",
        PART_COUNTER.fetch_add(1, Ordering::Relaxed)
    ))
}

async fn download_to_path(
    client: &reqwest::Client,
    url: &str,
    token: Option<&str>,
    dest: &Path,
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

    let resp = req
        .send()
        .await
        .map_err(|e| format!("failed to fetch '{url}': {e}"))?;

    if !resp.status().is_success() {
        return Err(format!(
            "hub returned HTTP {} for '{}'",
            resp.status(),
            url
        ));
    }

    let nonce = PART_COUNTER.fetch_add(1, Ordering::Relaxed);
    let part_name = format!(
        ".{}.part.{}.{}",
        dest.file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("file"),
        std::process::id(),
        nonce
    );
    let part_path = dest.with_file_name(part_name);

    let write_res: Result<(), String> = async {
        let mut file = tokio::fs::File::create(&part_path)
            .await
            .map_err(|e| format!("failed to create temp file: {e}"))?;
        let mut stream = resp.bytes_stream();
        while let Some(chunk) = stream.next().await {
            let bytes = chunk.map_err(|e| format!("stream error downloading '{url}': {e}"))?;
            file.write_all(&bytes)
                .await
                .map_err(|e| format!("failed to write temp file: {e}"))?;
        }
        file.flush()
            .await
            .map_err(|e| format!("failed to flush temp file: {e}"))?;
        file.sync_data()
            .await
            .map_err(|e| format!("failed to sync temp file: {e}"))?;
        Ok(())
    }
    .await;

    if let Err(err) = write_res {
        let _ = tokio::fs::remove_file(&part_path).await;
        return Err(err);
    }

    #[cfg(target_os = "windows")]
    if dest.exists() {
        let _ = tokio::fs::remove_file(dest).await;
    }

    if let Err(e) = tokio::fs::rename(&part_path, dest).await {
        let _ = tokio::fs::remove_file(&part_path).await;
        return Err(format!(
            "failed to finalize downloaded file '{}': {e}",
            dest.display()
        ));
    }

    Ok(())
}

/// Download missing attachments (or reuse cached copies) into
/// `<app_cache>/drag-cache/<id>/<sanitized_filename>` preserving exact original
/// filenames for native OS drag-out into Figma, DAWs (Ableton/REAPER), Finder,
/// and Explorer.
#[tauri::command]
pub async fn prepare_drag_files(
    app: AppHandle,
    state: State<'_, AppState>,
    hub_url: String,
    token: Option<String>,
    items: Vec<DragAttachment>,
) -> Result<Vec<String>, String> {
    if items.is_empty() {
        return Err("no attachments provided for drag preparation".to_string());
    }

    let cache_root = drag_cache_root(&app)?;
    tokio::fs::create_dir_all(&cache_root)
        .await
        .map_err(|e| format!("failed to create drag-cache dir: {e}"))?;

    let semaphore = Arc::new(Semaphore::new(MAX_CONCURRENT_DOWNLOADS));
    let client = state.http_client.clone();

    let tasks = items.into_iter().map(|att| {
        let sem = Arc::clone(&semaphore);
        let client = client.clone();
        let hub_url = hub_url.clone();
        let token = token.clone();
        let cache_root = cache_root.clone();

        async move {
            let dest = cached_attachment_path(&cache_root, &att);
            let cached_ok = tokio::fs::metadata(&dest)
                .await
                .map(|m| m.is_file() && m.len() > 0)
                .unwrap_or(false);

            if !cached_ok {
                let _permit = sem
                    .acquire_owned()
                    .await
                    .map_err(|_| "download queue closed".to_string())?;
                // Re-check after acquiring permit in case concurrent caller populated it.
                let still_missing = !tokio::fs::metadata(&dest)
                    .await
                    .map(|m| m.is_file() && m.len() > 0)
                    .unwrap_or(false);
                if still_missing {
                    let full_url = resolve_attachment_url(&hub_url, &att.content_url)?;
                    download_to_path(&client, &full_url, token.as_deref(), &dest).await?;
                }
            }

            let canonical = tokio::fs::canonicalize(&dest).await.unwrap_or(dest);
            let normalized = normalize_os_path(canonical);
            Ok::<String, String>(normalized.to_string_lossy().into_owned())
        }
    });

    try_join_all(tasks).await
}

/// Start a native OS file drag-and-drop session (macOS `NSDraggingSession`,
/// Windows `DoDragDrop`, Linux GTK) for 1 or multiple cached files.
#[tauri::command]
pub async fn start_native_drag(
    app: AppHandle,
    window: WebviewWindow,
    paths: Vec<String>,
    icon_path: Option<String>,
) -> Result<(), String> {
    if paths.is_empty() {
        return Err("cannot start native drag with zero files".to_string());
    }

    let mut resolved_paths = Vec::with_capacity(paths.len());
    for raw in paths {
        let p = PathBuf::from(&raw);
        if !p.is_file() {
            return Err(format!("file does not exist on disk: {raw}"));
        }
        let canonical = std::fs::canonicalize(&p).unwrap_or(p);
        resolved_paths.push(normalize_os_path(canonical));
    }

    // Resolve preview icon: use caller-supplied image if valid, otherwise
    // fall back to our bundled 64x64 drag badge PNG on disk.
    let preview_icon_path = match icon_path
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(PathBuf::from)
    {
        Some(p) if is_supported_drag_icon_path(&p) => {
            normalize_os_path(std::fs::canonicalize(&p).unwrap_or(p))
        }
        _ => {
            let fallback = ensure_fallback_drag_icon_file(&app)?;
            normalize_os_path(std::fs::canonicalize(&fallback).unwrap_or(fallback))
        }
    };

    // Native drag sessions MUST be initiated on the main UI thread (AppKit on
    // macOS, OLE DoDragDrop on Windows). Construct `DragItem` inside the UI
    // closure because its `Data` variant is `!Send` while `Vec<PathBuf>` is `Send`.
    #[cfg(any(target_os = "macos", target_os = "windows"))]
    {
        let (tx, rx) = oneshot::channel::<Result<(), String>>();
        let win_for_ui = window.clone();

        window
            .run_on_main_thread(move || {
                let drag_item = drag::DragItem::Files(resolved_paths);
                let preview_icon = drag::Image::File(preview_icon_path);
                let result = drag::start_drag(
                    &win_for_ui,
                    drag_item,
                    preview_icon,
                    |_result, _cursor_pos| {},
                    drag::Options::default(),
                )
                .map_err(|e| format!("native drag failed: {e}"));
                let _ = tx.send(result);
            })
            .map_err(|e| format!("failed to dispatch native drag onto main thread: {e}"))?;

        rx.await
            .map_err(|_| "native drag dispatch cancelled".to_string())?
    }

    #[cfg(not(any(target_os = "macos", target_os = "windows")))]
    {
        let _ = (&window, &resolved_paths, &preview_icon_path);
        Err("native OS file drag-out is currently supported on macOS and Windows".to_string())
    }
}

/// Reveal a local file or directory in macOS Finder, Windows Explorer, or
/// Linux file manager.
#[tauri::command]
pub fn reveal_in_finder(path: String) -> Result<(), String> {
    let target = PathBuf::from(path.trim());
    if !target.exists() {
        return Err(format!("path does not exist: {}", target.display()));
    }

    #[cfg(target_os = "macos")]
    {
        Command::new("open")
            .arg("-R")
            .arg(&target)
            .spawn()
            .map_err(|e| format!("failed to launch Finder: {e}"))?;
    }

    #[cfg(target_os = "windows")]
    {
        let normalized = normalize_os_path(target);
        Command::new("explorer")
            .arg(format!("/select,{}", normalized.display()))
            .spawn()
            .map_err(|e| format!("failed to launch Explorer: {e}"))?;
    }

    #[cfg(all(unix, not(target_os = "macos")))]
    {
        let dir = if target.is_dir() {
            target.as_path()
        } else {
            target.parent().unwrap_or(Path::new("/"))
        };
        Command::new("xdg-open")
            .arg(dir)
            .spawn()
            .map_err(|e| format!("failed to open file manager: {e}"))?;
    }

    Ok(())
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

    let dest = unique_download_path(&downloads_dir, &att.filename);

    // Fast path: reuse drag-cache copy if already downloaded locally.
    if let Ok(cache_root) = drag_cache_root(&app) {
        let cached = cached_attachment_path(&cache_root, &att);
        let cached_ok = tokio::fs::metadata(&cached)
            .await
            .map(|m| m.is_file() && m.len() > 0)
            .unwrap_or(false);
        if cached_ok {
            tokio::fs::copy(&cached, &dest)
                .await
                .map_err(|e| format!("failed to copy cached file to Downloads: {e}"))?;
            let normalized = normalize_os_path(dest);
            return Ok(normalized.to_string_lossy().into_owned());
        }
    }

    let full_url = resolve_attachment_url(&hub_url, &att.content_url)?;
    download_to_path(&state.http_client, &full_url, token.as_deref(), &dest).await?;

    let normalized = normalize_os_path(dest);
    Ok(normalized.to_string_lossy().into_owned())
}

#[cfg(test)]
mod tests {
    use super::*;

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
    fn unique_download_path_deduplicates_cleanly() {
        let dir = std::env::temp_dir().join(format!(
            "wzyrm_drag_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();

        let p0 = unique_download_path(&dir, "acid_loop.wav");
        assert_eq!(p0.file_name().unwrap(), "acid_loop.wav");
        std::fs::write(&p0, b"a").unwrap();

        let p1 = unique_download_path(&dir, "acid_loop.wav");
        assert_eq!(p1.file_name().unwrap(), "acid_loop (1).wav");
        std::fs::write(&p1, b"b").unwrap();

        let p2 = unique_download_path(&dir, "acid_loop.wav");
        assert_eq!(p2.file_name().unwrap(), "acid_loop (2).wav");

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn fallback_drag_icon_is_valid_png_signature() {
        assert!(FALLBACK_DRAG_ICON_PNG.len() > 64);
        assert_eq!(&FALLBACK_DRAG_ICON_PNG[0..8], b"\x89PNG\r\n\x1a\n");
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
    async fn download_to_path_streams_atomically_with_bearer_token() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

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
            let body = b"RIFF_FAKE_WAV_DATA_128BPM";
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                body.len()
            );
            sock.write_all(resp.as_bytes()).await.unwrap();
            sock.write_all(body).await.unwrap();
        });

        let dir = std::env::temp_dir().join(format!(
            "wzyrm_drag_dl_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        let dest = cached_attachment_path(
            &dir,
            &DragAttachment {
                id: "att_01".to_string(),
                filename: "acid_loop_128bpm.wav".to_string(),
                content_url: "/api/v1/attachments/att_01/content".to_string(),
            },
        );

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
        assert_eq!(std::fs::read(&dest).unwrap(), b"RIFF_FAKE_WAV_DATA_128BPM");

        // Ensure no leftover .part files exist in the attachment cache directory.
        let entries: Vec<_> = std::fs::read_dir(dest.parent().unwrap())
            .unwrap()
            .filter_map(|e| e.ok())
            .collect();
        assert_eq!(entries.len(), 1);

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn cached_attachment_path_isolates_distinct_audio_slices() {
        let root = PathBuf::from("/tmp/wzyrm-cache-test");
        let base_att = DragAttachment {
            id: "att_42".to_string(),
            filename: "acid_loop.wav".to_string(),
            content_url: "/api/v1/attachments/att_42/content".to_string(),
        };
        assert_eq!(
            cached_attachment_path(&root, &base_att),
            root.join("att_42").join("acid_loop.wav")
        );

        let slice_a = DragAttachment {
            id: "att_42".to_string(),
            filename: "acid_loop_slice.wav".to_string(),
            content_url: "/api/v1/attachments/att_42/slice?start_ms=1000&end_ms=4000".to_string(),
        };
        let slice_b = DragAttachment {
            id: "att_42".to_string(),
            filename: "acid_loop_slice.wav".to_string(),
            content_url: "/api/v1/attachments/att_42/slice?start_ms=5000&end_ms=9000".to_string(),
        };
        let path_a = cached_attachment_path(&root, &slice_a);
        let path_b = cached_attachment_path(&root, &slice_b);

        assert_ne!(path_a, path_b);
        assert_eq!(path_a.file_name().unwrap(), "acid_loop_slice.wav");
        assert_eq!(path_b.file_name().unwrap(), "acid_loop_slice.wav");
        assert_eq!(path_a, cached_attachment_path(&root, &slice_a));
        let parent_name = path_a.parent().unwrap().file_name().unwrap().to_str().unwrap();
        assert!(parent_name.starts_with("att_42_"));
        assert_eq!(parent_name.len(), "att_42_".len() + 8);
    }
}
