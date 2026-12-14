use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Mutex;
use std::time::{SystemTime, UNIX_EPOCH};

use reqwest::multipart::{Form, Part};
use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Emitter, Manager, State, WebviewUrl, WebviewWindowBuilder, WindowEvent};
use tauri_plugin_global_shortcut::{GlobalShortcutExt, ShortcutState};
use url::Url;

use crate::drag::{sanitize_filename, DragAttachment};
use crate::hub::{load_hub_config, normalize_hub_url, update_hub_config};
use crate::links::attach_external_link_handlers;
use crate::tray::flash_tray_tooltip;
use crate::AppState;

pub const QUICK_CAPTURE_LABEL: &str = "quick-capture";
const MAX_FLOAT_ITEMS: usize = 8;
const BLUR_GRACE_MS: u64 = 250;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct FloatPayload {
    pub label: String,
    pub hub_url: String,
    pub token: Option<String>,
    pub items: Vec<DragAttachment>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct StashEventPayload {
    pub channel: String,
    pub count: usize,
    pub item_id: Option<String>,
    pub kind: String,
    pub source: String,
}

#[derive(Debug, Deserialize)]
struct CreatedItemResponse {
    id: Option<String>,
}

pub struct WindowManager {
    last_qc_shown_ms: AtomicU64,
    float_counter: AtomicU64,
    float_payloads: Mutex<HashMap<String, FloatPayload>>,
}

impl Default for WindowManager {
    fn default() -> Self {
        Self::new()
    }
}

impl WindowManager {
    pub fn new() -> Self {
        Self {
            last_qc_shown_ms: AtomicU64::new(0),
            float_counter: AtomicU64::new(1),
            float_payloads: Mutex::new(HashMap::new()),
        }
    }

    fn mark_qc_shown(&self) {
        self.last_qc_shown_ms.store(now_ms(), Ordering::SeqCst);
    }

    fn qc_within_blur_grace(&self) -> bool {
        let shown = self.last_qc_shown_ms.load(Ordering::SeqCst);
        now_ms().saturating_sub(shown) < BLUR_GRACE_MS
    }
}

fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

pub fn normalize_shortcut(raw: &str) -> String {
    raw.trim().to_string()
}

pub fn normalize_channel_slug(raw: Option<&str>) -> String {
    let cleaned = raw.unwrap_or("_").trim().trim_start_matches('#').trim();
    if cleaned.is_empty() {
        "_".to_string()
    } else {
        cleaned.to_string()
    }
}

pub fn cap_float_items(items: Vec<DragAttachment>) -> Result<Vec<DragAttachment>, String> {
    if items.is_empty() {
        return Err("at least one attachment is required to open a float window".to_string());
    }
    Ok(items.into_iter().take(MAX_FLOAT_ITEMS).collect())
}

pub fn validate_float_label(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim();
    if trimmed.starts_with("float-") && trimmed.len() > "float-".len() {
        Ok(trimmed.to_string())
    } else {
        Err(format!("invalid float window label '{raw}'"))
    }
}

pub fn build_channel_items_url(hub_url: &str, channel_slug: &str) -> Result<String, String> {
    let base = normalize_hub_url(hub_url);
    let mut url = Url::parse(&base).map_err(|e| format!("invalid hub URL '{hub_url}': {e}"))?;
    {
        let mut segs = url
            .path_segments_mut()
            .map_err(|_| format!("hub URL '{hub_url}' cannot be a base"))?;
        segs.pop_if_empty();
        segs.extend(["api", "v1", "channels", channel_slug, "items"]);
    }
    Ok(url.to_string())
}

fn ensure_quick_capture_window(app: &AppHandle) -> Result<tauri::WebviewWindow, String> {
    if let Some(existing) = app.get_webview_window(QUICK_CAPTURE_LABEL) {
        return Ok(existing);
    }

    let win = attach_external_link_handlers(
        WebviewWindowBuilder::new(
            app,
            QUICK_CAPTURE_LABEL,
            WebviewUrl::App("index.html?mode=quick-capture".into()),
        )
        .title("wzyrm Quick Capture")
        .inner_size(560.0, 210.0)
        .resizable(false)
        .decorations(false)
        .always_on_top(true)
        .center()
        .skip_taskbar(true)
        .disable_drag_drop_handler()
        .visible(false),
    )
    .build()
    .map_err(|e| format!("failed to build quick-capture window: {e}"))?;

    let app_handle = app.clone();
    let win_clone = win.clone();
    win.on_window_event(move |event| match event {
        WindowEvent::Focused(false) => {
            // Grace period prevents macOS activation focus bounce from hiding the popup immediately.
            let state = app_handle.state::<AppState>();
            if !state.windows.qc_within_blur_grace() {
                let _ = win_clone.hide();
            }
        }
        WindowEvent::CloseRequested { api, .. } => {
            api.prevent_close();
            let _ = win_clone.hide();
        }
        _ => {}
    });

    Ok(win)
}

pub fn show_quick_capture_window(app: &AppHandle) -> Result<(), String> {
    let win = ensure_quick_capture_window(app)?;
    app.state::<AppState>().windows.mark_qc_shown();
    let _ = win.center();
    win.show()
        .map_err(|e| format!("failed to show quick-capture window: {e}"))?;
    let _ = win.set_focus();
    let _ = win.emit("wzyrm://quick-capture-shown", ());
    Ok(())
}

pub fn hide_quick_capture_window(app: &AppHandle) -> Result<(), String> {
    if let Some(win) = app.get_webview_window(QUICK_CAPTURE_LABEL) {
        win.hide()
            .map_err(|e| format!("failed to hide quick-capture window: {e}"))?;
    }
    Ok(())
}

pub fn toggle_quick_capture_window(app: &AppHandle) {
    // Spawn off the shortcut/tray handler thread so WebviewWindowBuilder::build never deadlocks WebView2 on Windows.
    let handle = app.clone();
    tauri::async_runtime::spawn(async move {
        if let Some(win) = handle.get_webview_window(QUICK_CAPTURE_LABEL) {
            let visible = win.is_visible().unwrap_or(false);
            let focused = win.is_focused().unwrap_or(false);
            if visible && focused {
                let _ = hide_quick_capture_window(&handle);
                return;
            }
        }
        let _ = show_quick_capture_window(&handle);
    });
}

pub fn register_quick_capture_shortcut(app: &AppHandle, raw_shortcut: &str) -> Result<String, String> {
    let shortcut = normalize_shortcut(raw_shortcut);
    let gs = app.global_shortcut();
    let _ = gs.unregister_all();

    if shortcut.is_empty() {
        return Ok(String::new());
    }

    gs.on_shortcut(shortcut.as_str(), |app_handle, _shortcut, event| {
        if event.state == ShortcutState::Pressed {
            toggle_quick_capture_window(app_handle);
        }
    })
    .map_err(|e| format!("failed to register shortcut '{shortcut}': {e}"))?;

    Ok(shortcut)
}

#[tauri::command]
pub async fn show_quick_capture(app: AppHandle) -> Result<(), String> {
    show_quick_capture_window(&app)
}

#[tauri::command]
pub fn hide_quick_capture(app: AppHandle) -> Result<(), String> {
    hide_quick_capture_window(&app)
}

#[tauri::command]
pub fn get_quick_capture_shortcut(app: AppHandle) -> Result<String, String> {
    Ok(load_hub_config(&app).quick_capture_shortcut)
}

#[tauri::command]
pub fn set_quick_capture_shortcut(app: AppHandle, shortcut: String) -> Result<String, String> {
    let previous = load_hub_config(&app).quick_capture_shortcut;
    let normalized = match register_quick_capture_shortcut(&app, &shortcut) {
        Ok(s) => s,
        Err(err) => {
            if !previous.is_empty() {
                let _ = register_quick_capture_shortcut(&app, &previous);
            }
            return Err(err);
        }
    };

    update_hub_config(&app, |cfg| {
        cfg.quick_capture_shortcut = normalized.clone();
    })?;

    Ok(normalized)
}

#[tauri::command]
pub async fn open_float_window(
    app: AppHandle,
    state: State<'_, AppState>,
    hub_url: String,
    token: Option<String>,
    items: Vec<DragAttachment>,
) -> Result<String, String> {
    let capped = cap_float_items(items)?;
    let id = state.windows.float_counter.fetch_add(1, Ordering::Relaxed);
    let label = format!("float-{id}");

    let payload = FloatPayload {
        label: label.clone(),
        hub_url: normalize_hub_url(&hub_url),
        token: token.map(|t| t.trim().to_string()).filter(|t| !t.is_empty()),
        items: capped,
    };

    {
        let mut map = state
            .windows
            .float_payloads
            .lock()
            .map_err(|_| "float payload store poisoned".to_string())?;
        map.insert(label.clone(), payload);
    }

    let url = WebviewUrl::App(format!("index.html?mode=float&label={label}").into());
    let win = match attach_external_link_handlers(
        WebviewWindowBuilder::new(&app, &label, url)
            .title("wzyrm Float")
            .inner_size(460.0, 360.0)
            .min_inner_size(240.0, 180.0)
            .resizable(true)
            .decorations(false)
            .always_on_top(true)
            .center(),
    )
    .build()
    {
        Ok(w) => w,
        Err(e) => {
            if let Ok(mut map) = state.windows.float_payloads.lock() {
                map.remove(&label);
            }
            return Err(format!("failed to open float window: {e}"));
        }
    };

    let app_handle = app.clone();
    let label_for_cleanup = label.clone();
    win.on_window_event(move |event| {
        if let WindowEvent::Destroyed = event {
            if let Ok(mut map) = app_handle.state::<AppState>().windows.float_payloads.lock() {
                map.remove(&label_for_cleanup);
            }
        }
    });

    Ok(label)
}

#[tauri::command]
pub fn get_float_payload(
    state: State<'_, AppState>,
    label: String,
) -> Result<FloatPayload, String> {
    let valid_label = validate_float_label(&label)?;
    let map = state
        .windows
        .float_payloads
        .lock()
        .map_err(|_| "float payload store poisoned".to_string())?;
    map.get(&valid_label)
        .cloned()
        .ok_or_else(|| format!("float window payload not found for '{valid_label}'"))
}

#[tauri::command]
pub async fn close_float_window(
    app: AppHandle,
    state: State<'_, AppState>,
    label: String,
) -> Result<(), String> {
    let valid_label = validate_float_label(&label)?;
    if let Ok(mut map) = state.windows.float_payloads.lock() {
        map.remove(&valid_label);
    }
    if let Some(win) = app.get_webview_window(&valid_label) {
        win.close()
            .map_err(|e| format!("failed to close float window '{valid_label}': {e}"))?;
    }
    Ok(())
}

pub async fn post_files_multipart(
    client: &reqwest::Client,
    hub_url: &str,
    token: Option<&str>,
    channel_slug: &str,
    paths: &[PathBuf],
    source_device: &str,
) -> Result<StashEventPayload, String> {
    if paths.is_empty() {
        return Err("no files provided to stash".to_string());
    }

    let mut form = Form::new().text("source_device", source_device.to_string());
    let mut attached = 0usize;

    for path in paths {
        let meta = tokio::fs::metadata(path)
            .await
            .map_err(|e| format!("cannot read '{}': {e}", path.display()))?;
        if !meta.is_file() {
            continue;
        }
        let bytes = tokio::fs::read(path)
            .await
            .map_err(|e| format!("failed to read '{}': {e}", path.display()))?;
        let fname = path
            .file_name()
            .and_then(|n| n.to_str())
            .map(sanitize_filename)
            .unwrap_or_else(|| "attachment".to_string());
        let part = Part::bytes(bytes).file_name(fname);
        form = form.part("files", part);
        attached += 1;
    }

    if attached == 0 {
        return Err("no regular files found to stash".to_string());
    }

    let url = build_channel_items_url(hub_url, channel_slug)?;
    let mut req = client
        .post(&url)
        .header("X-Device-Name", source_device)
        .multipart(form);
    if let Some(tok) = token.map(str::trim).filter(|t| !t.is_empty()) {
        req = req.bearer_auth(tok);
    }

    let resp = req
        .send()
        .await
        .map_err(|e| format!("failed to upload to hub '{url}': {e}"))?;
    if !resp.status().is_success() {
        return Err(format!("hub returned HTTP {} while stashing files", resp.status()));
    }

    let created = resp.json::<CreatedItemResponse>().await.ok();
    Ok(StashEventPayload {
        channel: channel_slug.to_string(),
        count: attached,
        item_id: created.and_then(|c| c.id),
        kind: "files".to_string(),
        source: source_device.to_string(),
    })
}

pub async fn upload_files_to_hub(
    app: &AppHandle,
    paths: Vec<PathBuf>,
    channel_slug: Option<String>,
    source: &str,
) -> Result<StashEventPayload, String> {
    let cfg = load_hub_config(app);
    let channel = normalize_channel_slug(channel_slug.as_deref());
    let state = app.state::<AppState>();
    let payload = post_files_multipart(
        &state.http_client,
        &cfg.url,
        cfg.token.as_deref(),
        &channel,
        &paths,
        source,
    )
    .await?;

    let _ = app.emit("wzyrm://stashed", &payload);
    flash_tray_tooltip(
        app,
        format!("wzyrm — Stashed {} file(s) to #{channel}", payload.count),
    );
    Ok(payload)
}

#[tauri::command]
pub async fn stash_files_to_hub(
    app: AppHandle,
    paths: Vec<String>,
    channel_slug: Option<String>,
) -> Result<StashEventPayload, String> {
    let file_paths: Vec<PathBuf> = paths
        .into_iter()
        .map(|s| PathBuf::from(s.trim()))
        .filter(|p| !p.as_os_str().is_empty())
        .collect();
    upload_files_to_hub(&app, file_paths, channel_slug, "desktop-drop").await
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn normalize_channel_slug_defaults_and_strips_hash() {
        assert_eq!(normalize_channel_slug(None), "_");
        assert_eq!(normalize_channel_slug(Some("")), "_");
        assert_eq!(normalize_channel_slug(Some("#_")), "_");
        assert_eq!(normalize_channel_slug(Some("#audio")), "audio");
        assert_eq!(normalize_channel_slug(Some("  inspo  ")), "inspo");
    }

    #[test]
    fn cap_float_items_enforces_non_empty_and_upper_bound() {
        assert!(cap_float_items(vec![]).is_err());

        let many: Vec<DragAttachment> = (0..12)
            .map(|i| DragAttachment {
                id: format!("att_{i}"),
                filename: format!("img_{i}.png"),
                content_url: format!("/api/v1/attachments/att_{i}/content"),
                kind: None,
                thumb_url: None,
                size_bytes: None,
            })
            .collect();
        let capped = cap_float_items(many).unwrap();
        assert_eq!(capped.len(), MAX_FLOAT_ITEMS);
        assert_eq!(capped[0].id, "att_0");
        assert_eq!(capped[7].id, "att_7");
    }

    #[tokio::test]
    async fn post_files_multipart_uploads_with_filename_and_token() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

        let server = tokio::spawn(async move {
            let (mut sock, _) = listener.accept().await.unwrap();
            let mut buf = Vec::new();
            let mut chunk = [0u8; 4096];
            loop {
                let n = sock.read(&mut chunk).await.unwrap();
                if n == 0 {
                    break;
                }
                buf.extend_from_slice(&chunk[..n]);
                if let Some(pos) = buf.windows(4).position(|w| w == b"\r\n\r\n") {
                    let headers = String::from_utf8_lossy(&buf[..pos]);
                    let content_len = headers
                        .lines()
                        .find_map(|l| {
                            let (k, v) = l.split_once(':')?;
                            if k.eq_ignore_ascii_case("content-length") {
                                v.trim().parse::<usize>().ok()
                            } else {
                                None
                            }
                        })
                        .unwrap_or(0);
                    if buf.len() >= pos + 4 + content_len {
                        break;
                    }
                }
            }
            let req_text = String::from_utf8_lossy(&buf);
            assert!(req_text.contains("POST /api/v1/channels/_/items"));
            assert!(
                req_text.contains("authorization: Bearer drop-tok")
                    || req_text.contains("Authorization: Bearer drop-tok")
            );
            assert!(req_text.contains("filename=\"synth_riff.wav\""));
            assert!(req_text.contains("FAKE_AUDIO_BYTES"));

            let body = r#"{"id":"item_drop_1"}"#;
            let resp = format!(
                "HTTP/1.1 201 Created\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            sock.write_all(resp.as_bytes()).await.unwrap();
        });

        let dir = std::env::temp_dir().join(format!("wzyrm_stash_test_{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let sample = dir.join("synth_riff.wav");
        std::fs::write(&sample, b"FAKE_AUDIO_BYTES").unwrap();

        let client = reqwest::Client::new();
        let res = post_files_multipart(
            &client,
            &format!("http://{addr}"),
            Some("drop-tok"),
            "_",
            &[sample],
            "desktop-drop",
        )
        .await
        .unwrap();
        server.await.unwrap();

        assert_eq!(res.channel, "_");
        assert_eq!(res.count, 1);
        assert_eq!(res.item_id.as_deref(), Some("item_drop_1"));
        assert_eq!(res.source, "desktop-drop");

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn validate_float_label_rejects_non_float_windows() {
        assert_eq!(validate_float_label("float-1").unwrap(), "float-1");
        assert!(validate_float_label("main").is_err());
        assert!(validate_float_label("quick-capture").is_err());
        assert!(validate_float_label("float-").is_err());
        assert!(validate_float_label("").is_err());
    }

    #[test]
    fn build_channel_items_url_percent_encodes_slug() {
        assert_eq!(
            build_channel_items_url("http://127.0.0.1:7433", "_").unwrap(),
            "http://127.0.0.1:7433/api/v1/channels/_/items"
        );
        assert_eq!(
            build_channel_items_url("http://127.0.0.1:7433/", "my mix?a#b/c").unwrap(),
            "http://127.0.0.1:7433/api/v1/channels/my%20mix%3Fa%23b%2Fc/items"
        );
    }
}
