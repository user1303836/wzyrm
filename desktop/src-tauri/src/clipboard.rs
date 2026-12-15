use std::hash::{DefaultHasher, Hasher};
use std::sync::atomic::{AtomicI64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use reqwest::multipart::{Form, Part};
use serde::{Deserialize, Serialize};
use tauri::async_runtime::JoinHandle;
use tauri::{AppHandle, Emitter, Manager, State};
use tokio::sync::Notify;

use crate::hub::{load_hub_config, normalize_hub_url, update_hub_config};
use crate::tray::{flash_tray_tooltip, sync_double_copy_menu};
use crate::windows::{report_stash_error, StashEventPayload};
use crate::AppState;

const POLL_INTERVAL_MS: u64 = 150;
const DOUBLE_COPY_WINDOW_MS: u64 = 450;
const STASH_COOLDOWN_MS: u64 = 1500;
#[cfg(target_os = "macos")]
const MAX_CLIPBOARD_IMAGE_BYTES: usize = 32 * 1024 * 1024;

static LAST_APP_WRITE: AtomicI64 = AtomicI64::new(-1);

pub(crate) fn record_app_write() {
    if let Some(count) = read_clipboard_change_count() {
        LAST_APP_WRITE.store(count, Ordering::Relaxed);
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum ClipboardPayload {
    Text(String),
    ImagePng(Vec<u8>),
}

impl ClipboardPayload {
    fn fingerprint(&self) -> (u64, usize) {
        let (tag, bytes): (u8, &[u8]) = match self {
            Self::Text(s) => (1, s.as_bytes()),
            Self::ImagePng(b) => (2, b.as_slice()),
        };
        let mut hasher = DefaultHasher::new();
        hasher.write_u8(tag);
        hasher.write(bytes);
        (hasher.finish(), bytes.len())
    }
}

#[derive(Debug, Clone, Serialize)]
pub struct DoubleCopyChangedPayload {
    pub enabled: bool,
}

#[derive(Debug, Deserialize)]
struct CreatedItemResponse {
    id: Option<String>,
}

/// Pure double-copy detector: triggers when two consecutive clipboard change
/// counts occur within 450ms with identical content, subject to a 1.5s cooldown.
#[derive(Debug, Default)]
pub struct DoubleCopyDetector {
    last_change_count: Option<i64>,
    last_copy_ms: Option<u64>,
    last_fingerprint: Option<(u64, usize)>,
    last_stash_ms: Option<u64>,
}

impl DoubleCopyDetector {
    pub fn seed(&mut self, change_count: i64) {
        self.last_change_count = Some(change_count);
        self.last_copy_ms = None;
        self.last_fingerprint = None;
    }

    pub fn has_changed(&self, change_count: i64) -> bool {
        self.last_change_count != Some(change_count)
    }

    pub fn observe(
        &mut self,
        change_count: i64,
        fingerprint: Option<(u64, usize)>,
        now_ms: u64,
    ) -> bool {
        if self.last_change_count == Some(change_count) {
            return false;
        }
        self.last_change_count = Some(change_count);

        let Some(fp) = fingerprint else {
            self.last_copy_ms = None;
            self.last_fingerprint = None;
            return false;
        };

        let within_window = self
            .last_copy_ms
            .map(|prev| now_ms.saturating_sub(prev) <= DOUBLE_COPY_WINDOW_MS)
            .unwrap_or(false);
        let same_content = self.last_fingerprint == Some(fp);
        let past_cooldown = self
            .last_stash_ms
            .map(|prev| now_ms.saturating_sub(prev) >= STASH_COOLDOWN_MS)
            .unwrap_or(true);

        if within_window && same_content && past_cooldown {
            self.last_stash_ms = Some(now_ms);
            self.last_copy_ms = None;
            self.last_fingerprint = None;
            return true;
        }

        self.last_copy_ms = Some(now_ms);
        self.last_fingerprint = Some(fp);
        false
    }
}

#[derive(Default)]
struct WatcherLifecycle {
    enabled: bool,
    generation: u64,
    task: Option<JoinHandle<()>>,
}

impl WatcherLifecycle {
    fn toggle(&mut self, enable: bool) -> Option<u64> {
        if enable {
            if self.enabled && self.task.is_some() {
                return None;
            }
            self.enabled = true;
            self.generation = self.generation.wrapping_add(1);
            if let Some(prev) = self.task.take() {
                prev.abort();
            }
            Some(self.generation)
        } else {
            self.enabled = false;
            self.generation = self.generation.wrapping_add(1);
            if let Some(prev) = self.task.take() {
                prev.abort();
            }
            None
        }
    }

    fn is_current(&self, gen: u64) -> bool {
        self.enabled && self.generation == gen
    }
}

pub struct ClipboardWatcher {
    state: Arc<Mutex<WatcherLifecycle>>,
    stop_notify: Arc<Notify>,
}

impl Default for ClipboardWatcher {
    fn default() -> Self {
        Self::new()
    }
}

impl ClipboardWatcher {
    pub fn new() -> Self {
        Self {
            state: Arc::new(Mutex::new(WatcherLifecycle::default())),
            stop_notify: Arc::new(Notify::new()),
        }
    }

    pub fn is_enabled(&self) -> bool {
        self.state.lock().map(|g| g.enabled).unwrap_or(false)
    }

    pub fn set_enabled(&self, app: &AppHandle, enable: bool) {
        let mut guard = match self.state.lock() {
            Ok(g) => g,
            Err(_) => return,
        };
        if let Some(gen) = guard.toggle(enable) {
            let handle = spawn_watcher_loop(
                app.clone(),
                Arc::clone(&self.state),
                Arc::clone(&self.stop_notify),
                gen,
            );
            guard.task = Some(handle);
        } else if !enable {
            self.stop_notify.notify_waiters();
        }
    }

    pub fn stop(&self) {
        if let Ok(mut guard) = self.state.lock() {
            guard.toggle(false);
        }
        self.stop_notify.notify_waiters();
    }
}

fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

fn spawn_watcher_loop(
    app: AppHandle,
    state: Arc<Mutex<WatcherLifecycle>>,
    stop_notify: Arc<Notify>,
    generation: u64,
) -> JoinHandle<()> {
    tauri::async_runtime::spawn(async move {
        let mut detector = DoubleCopyDetector::default();
        if let Some(count) = read_clipboard_change_count() {
            detector.seed(count);
        }

        let mut interval = tokio::time::interval(Duration::from_millis(POLL_INTERVAL_MS));
        interval.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);

        loop {
            tokio::select! {
                _ = stop_notify.notified() => {
                    if !state.lock().map(|g| g.is_current(generation)).unwrap_or(false) {
                        break;
                    }
                }
                _ = interval.tick() => {
                    if !state.lock().map(|g| g.is_current(generation)).unwrap_or(false) {
                        break;
                    }
                    let Some(count) = read_clipboard_change_count() else {
                        continue;
                    };
                    if !detector.has_changed(count) {
                        continue;
                    }
                    if count == LAST_APP_WRITE.load(Ordering::Relaxed) {
                        detector.seed(count);
                        continue;
                    }
                    let payload = read_clipboard_payload();
                    let fp = payload.as_ref().map(ClipboardPayload::fingerprint);
                    if detector.observe(count, fp, now_ms()) {
                        if let Some(item) = payload {
                            let app_clone = app.clone();
                            tauri::async_runtime::spawn(async move {
                                if let Err(err) = stash_clipboard_payload(&app_clone, item).await {
                                    report_stash_error(&app_clone, format!("Scratchpad save failed. {err}"));
                                }
                            });
                        }
                    }
                }
            }
        }
    })
}

async fn post_clipboard_to_hub(
    client: &reqwest::Client,
    hub_url: &str,
    token: Option<&str>,
    device: &str,
    payload: ClipboardPayload,
) -> Result<StashEventPayload, String> {
    let base = normalize_hub_url(hub_url);
    let url = format!("{base}/api/v1/channels/_/items");

    let (req, kind) = match payload {
        ClipboardPayload::Text(body) => {
            let mut req = client
                .post(&url)
                .json(&serde_json::json!({
                    "body": body,
                    "source_device": device,
                }));
            if let Some(tok) = token.map(str::trim).filter(|t| !t.is_empty()) {
                req = req.bearer_auth(tok);
            }
            (req, "text")
        }
        ClipboardPayload::ImagePng(bytes) => {
            let filename = format!("clipboard-{}.png", now_ms());
            let part = Part::bytes(bytes)
                .file_name(filename)
                .mime_str("image/png")
                .map_err(|e| format!("invalid image mime: {e}"))?;
            let form = Form::new()
                .text("source_device", device.to_owned())
                .part("files", part);
            let mut req = client
                .post(&url)
                .multipart(form);
            if let Some(tok) = token.map(str::trim).filter(|t| !t.is_empty()) {
                req = req.bearer_auth(tok);
            }
            (req, "image")
        }
    };

    let resp = req
        .send()
        .await
        .map_err(|e| format!("failed to stash clipboard item: {e}"))?;
    if !resp.status().is_success() {
        return Err(format!("hub returned HTTP {} for clipboard stash", resp.status()));
    }

    let created = resp.json::<CreatedItemResponse>().await.ok();
    Ok(StashEventPayload {
        channel: "_".to_string(),
        count: 1,
        item_id: created.and_then(|c| c.id),
        kind: kind.to_string(),
        source: "double-copy".to_string(),
    })
}

async fn stash_clipboard_payload(
    app: &AppHandle,
    payload: ClipboardPayload,
) -> Result<(), String> {
    let cfg = load_hub_config(app);
    let state = app.state::<AppState>();
    let stashed = post_clipboard_to_hub(
        &state.http_client,
        &cfg.url,
        cfg.token.as_deref(),
        &cfg.device_name,
        payload,
    )
    .await?;

    let _ = app.emit("wzyrm://stashed", &stashed);
    flash_tray_tooltip(app, "wzyrm — Stashed to #_".to_string());
    Ok(())
}

#[cfg(target_os = "macos")]
fn read_clipboard_change_count() -> Option<i64> {
    objc2::rc::autoreleasepool(|_| {
        let pb = objc2_app_kit::NSPasteboard::generalPasteboard();
        Some(pb.changeCount() as i64)
    })
}

#[cfg(target_os = "macos")]
fn read_clipboard_payload() -> Option<ClipboardPayload> {
    use objc2_app_kit::{
        NSBitmapImageFileType, NSBitmapImageRep, NSPasteboard, NSPasteboardTypeFileURL,
        NSPasteboardTypePNG, NSPasteboardTypeString, NSPasteboardTypeTIFF,
    };
    use objc2_foundation::NSDictionary;

    objc2::rc::autoreleasepool(|_| {
        let pb = NSPasteboard::generalPasteboard();

        // Finder file copies populate FileURL + icon TIFF + bare filename text; never stash as text/icon.
        if pb.stringForType(unsafe { NSPasteboardTypeFileURL }).is_some() {
            return None;
        }

        if let Some(png_data) = pb.dataForType(unsafe { NSPasteboardTypePNG }) {
            if !png_data.is_empty() && png_data.len() <= MAX_CLIPBOARD_IMAGE_BYTES {
                return Some(ClipboardPayload::ImagePng(png_data.to_vec()));
            }
        }

        if let Some(tiff_data) = pb.dataForType(unsafe { NSPasteboardTypeTIFF }) {
            if let Some(rep) = NSBitmapImageRep::imageRepWithData(&tiff_data) {
                let props = NSDictionary::new();
                if let Some(png_data) = unsafe {
                    rep.representationUsingType_properties(NSBitmapImageFileType::PNG, &props)
                } {
                    if !png_data.is_empty() && png_data.len() <= MAX_CLIPBOARD_IMAGE_BYTES {
                        return Some(ClipboardPayload::ImagePng(png_data.to_vec()));
                    }
                }
            }
        }

        if let Some(text) = pb.stringForType(unsafe { NSPasteboardTypeString }) {
            let s = text.to_string();
            if !s.trim().is_empty() {
                return Some(ClipboardPayload::Text(s));
            }
        }

        None
    })
}

#[cfg(target_os = "windows")]
fn read_clipboard_change_count() -> Option<i64> {
    unsafe { Some(windows_sys::Win32::System::DataExchange::GetClipboardSequenceNumber() as i64) }
}

#[cfg(target_os = "windows")]
fn read_clipboard_payload() -> Option<ClipboardPayload> {
    use windows_sys::Win32::System::DataExchange::{
        CloseClipboard, GetClipboardData, OpenClipboard,
    };
    use windows_sys::Win32::System::Memory::{GlobalLock, GlobalUnlock};

    const CF_UNICODETEXT: u32 = 13;

    unsafe {
        if OpenClipboard(std::ptr::null_mut()) == 0 {
            return None;
        }
        let result = (|| {
            let handle = GetClipboardData(CF_UNICODETEXT);
            if handle.is_null() {
                return None;
            }
            let ptr = GlobalLock(handle) as *const u16;
            if ptr.is_null() {
                return None;
            }
            let mut len = 0usize;
            while *ptr.add(len) != 0 {
                len += 1;
            }
            let slice = std::slice::from_raw_parts(ptr, len);
            let text = String::from_utf16_lossy(slice);
            GlobalUnlock(handle);
            if text.trim().is_empty() {
                None
            } else {
                Some(ClipboardPayload::Text(text))
            }
        })();
        CloseClipboard();
        result
    }
}

#[cfg(not(any(target_os = "macos", target_os = "windows")))]
fn read_clipboard_change_count() -> Option<i64> {
    None
}

#[cfg(not(any(target_os = "macos", target_os = "windows")))]
fn read_clipboard_payload() -> Option<ClipboardPayload> {
    None
}

pub fn apply_double_copy_setting(
    app: &AppHandle,
    enabled: bool,
    emit_event: bool,
) -> Result<bool, String> {
    update_hub_config(app, |cfg| {
        cfg.double_copy_enabled = enabled;
    })?;

    let state = app.state::<AppState>();
    state.clipboard.set_enabled(app, enabled);
    sync_double_copy_menu(app, enabled);

    if emit_event {
        let _ = app.emit(
            "wzyrm://double-copy-changed",
            DoubleCopyChangedPayload { enabled },
        );
    }

    Ok(enabled)
}

#[tauri::command]
pub fn get_double_copy_enabled(app: AppHandle, state: State<'_, AppState>) -> Result<bool, String> {
    Ok(state.clipboard.is_enabled() || load_hub_config(&app).double_copy_enabled)
}

#[tauri::command]
pub fn set_double_copy_enabled(app: AppHandle, enabled: bool) -> Result<bool, String> {
    apply_double_copy_setting(&app, enabled, false)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn fingerprint_distinguishes_payload_type_and_content() {
        let a = ClipboardPayload::Text("ABC".into());
        assert_eq!(a.fingerprint(), a.clone().fingerprint());
        assert_ne!(
            a.fingerprint(),
            ClipboardPayload::Text("ABD".into()).fingerprint()
        );
        assert_ne!(
            a.fingerprint(),
            ClipboardPayload::ImagePng(b"ABC".to_vec()).fingerprint()
        );
    }

    #[test]
    fn app_writes_reset_the_double_copy_sequence() {
        let mut detector = DoubleCopyDetector::default();
        let fingerprint = Some(ClipboardPayload::Text("snippet".into()).fingerprint());
        assert!(!detector.observe(10, fingerprint, 1000));
        detector.seed(11);
        assert!(!detector.observe(12, fingerprint, 1200));
        assert!(detector.observe(13, fingerprint, 1300));
    }

    #[test]
    fn detector_triggers_only_on_rapid_identical_double_copy_with_cooldown() {
        let mut d = DoubleCopyDetector::default();
        d.seed(10);

        let fp_a = ClipboardPayload::Text("https://wzyrm.dev".into()).fingerprint();
        let fp_b = ClipboardPayload::Text("something else".into()).fingerprint();

        // Unchanged count never triggers.
        assert!(!d.observe(10, Some(fp_a), 1000));

        // First copy records state, does not stash.
        assert!(!d.observe(11, Some(fp_a), 1000));

        // Second identical copy within 450ms triggers stash!
        assert!(d.observe(12, Some(fp_a), 1300));

        // Rapid 3rd copy inside 1500ms cooldown must NOT re-trigger.
        assert!(!d.observe(13, Some(fp_a), 1500));
        assert!(!d.observe(14, Some(fp_a), 1700));

        // Different content within 450ms does not trigger.
        assert!(!d.observe(15, Some(fp_a), 5000));
        assert!(!d.observe(16, Some(fp_b), 5200));

        // Identical content after > 450ms does not trigger.
        assert!(!d.observe(17, Some(fp_b), 5800));

        // Rapid identical copy after cooldown triggers again.
        assert!(d.observe(18, Some(fp_b), 6000));
    }

    #[tokio::test]
    async fn post_clipboard_text_sends_json_to_scratchpad() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

        let server = tokio::spawn(async move {
            let (mut sock, _) = listener.accept().await.unwrap();
            let mut buf = [0u8; 4096];
            let n = sock.read(&mut buf).await.unwrap();
            let req = String::from_utf8_lossy(&buf[..n]);
            assert!(req.contains("POST /api/v1/channels/_/items"));
            assert!(req.contains("\"source_device\":\"Studio\""));
            assert!(req.contains("https://example.com/clip"));

            let body = r#"{"id":"item_clip_1"}"#;
            let resp = format!(
                "HTTP/1.1 201 Created\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            sock.write_all(resp.as_bytes()).await.unwrap();
        });

        let client = reqwest::Client::new();
        let res = post_clipboard_to_hub(
            &client,
            &format!("http://{addr}"),
            None,
            "Studio",
            ClipboardPayload::Text("https://example.com/clip".into()),
        )
        .await
        .unwrap();
        server.await.unwrap();

        assert_eq!(res.channel, "_");
        assert_eq!(res.kind, "text");
        assert_eq!(res.source, "double-copy");
        assert_eq!(res.item_id.as_deref(), Some("item_clip_1"));
    }

    #[test]
    fn watcher_lifecycle_handles_rapid_toggles_without_losing_active_generation() {
        let mut lc = WatcherLifecycle::default();
        let g1 = lc.toggle(true).expect("first enable spawns");
        assert!(lc.is_current(g1));

        // Disable invalidates g1 immediately even before the old task finishes exiting.
        assert!(lc.toggle(false).is_none());
        assert!(!lc.is_current(g1));

        // Rapid re-enable immediately spawns a fresh distinct generation g2.
        let g2 = lc.toggle(true).expect("rapid re-enable must spawn");
        assert_ne!(g1, g2);
        assert!(!lc.is_current(g1));
        assert!(lc.is_current(g2));
    }
}
