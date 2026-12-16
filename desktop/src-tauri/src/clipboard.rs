use std::hash::{DefaultHasher, Hasher};
use std::sync::atomic::{AtomicI64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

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
#[cfg(any(target_os = "macos", target_os = "windows", test))]
const MAX_CLIPBOARD_IMAGE_BYTES: usize = 32 * 1024 * 1024;
#[cfg(any(target_os = "windows", test))]
const MAX_DIB_BYTES: usize = 64 * 1024 * 1024;

#[derive(Debug, Serialize)]
pub struct DoubleCopyCapabilities {
    pub supported: bool,
    pub supports_images: bool,
    pub reason: Option<String>,
}

fn capabilities_for(os: &str) -> DoubleCopyCapabilities {
    let reason = match os {
        "macos" | "windows" => None,
        "linux" => {
            Some("This app can’t detect repeated copies on Linux. Use Quick Capture instead.")
        }
        _ => Some("Double-Copy is unavailable on this platform. Use Quick Capture instead."),
    };
    DoubleCopyCapabilities {
        supported: reason.is_none(),
        supports_images: reason.is_none(),
        reason: reason.map(str::to_owned),
    }
}

#[tauri::command]
pub fn get_double_copy_capabilities() -> DoubleCopyCapabilities {
    capabilities_for(std::env::consts::OS)
}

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
    #[cfg(any(target_os = "windows", test))]
    ImageDib(Vec<u8>),
}

impl ClipboardPayload {
    fn fingerprint(&self) -> (u64, usize) {
        let (tag, bytes): (u8, &[u8]) = match self {
            Self::Text(s) => (1, s.as_bytes()),
            Self::ImagePng(b) => (2, b.as_slice()),
            #[cfg(any(target_os = "windows", test))]
            Self::ImageDib(b) => (3, b.as_slice()),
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
            .and_then(|prev| now_ms.checked_sub(prev))
            .is_some_and(|elapsed| elapsed <= DOUBLE_COPY_WINDOW_MS);
        let same_content = self.last_fingerprint == Some(fp);
        let past_cooldown = self
            .last_stash_ms
            .and_then(|prev| now_ms.checked_sub(prev))
            .is_none_or(|elapsed| elapsed >= STASH_COOLDOWN_MS);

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
        let enable = enable && get_double_copy_capabilities().supported;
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
        let started = Instant::now();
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
                    if read_clipboard_change_count() != Some(count) {
                        continue;
                    }
                    let fp = payload.as_ref().map(ClipboardPayload::fingerprint);
                    if detector.observe(count, fp, started.elapsed().as_millis() as u64) {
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

    let image_request = |bytes: Vec<u8>| -> Result<_, String> {
        let part = Part::bytes(bytes)
            .file_name(format!("clipboard-{}.png", now_ms()))
            .mime_str("image/png")
            .map_err(|e| format!("invalid image mime: {e}"))?;
        let form = Form::new()
            .text("source_device", device.to_owned())
            .part("files", part);
        Ok(client.post(&url).multipart(form))
    };
    let (mut req, kind) = match payload {
        ClipboardPayload::Text(body) => {
            let req = client.post(&url).json(&serde_json::json!({
                "body": body,
                "source_device": device,
            }));
            (req, "text")
        }
        ClipboardPayload::ImagePng(bytes) => (image_request(bytes)?, "image"),
        #[cfg(any(target_os = "windows", test))]
        ClipboardPayload::ImageDib(bytes) => {
            let png = tokio::task::spawn_blocking(move || dib_to_png(bytes))
                .await
                .map_err(|e| e.to_string())?
                .ok_or("This clipboard image is too large or uses an unsupported format.")?;
            (image_request(png)?, "image")
        }
    };
    if let Some(tok) = token.map(str::trim).filter(|t| !t.is_empty()) {
        req = req.bearer_auth(tok);
    }

    let resp = req
        .send()
        .await
        .map_err(|e| format!("failed to stash clipboard item: {e}"))?;
    if !resp.status().is_success() {
        return Err(format!(
            "hub returned HTTP {} for clipboard stash",
            resp.status()
        ));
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

async fn stash_clipboard_payload(app: &AppHandle, payload: ClipboardPayload) -> Result<(), String> {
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
        if pb
            .stringForType(unsafe { NSPasteboardTypeFileURL })
            .is_some()
        {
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

#[cfg(any(target_os = "windows", test))]
fn dib_to_png(mut bytes: Vec<u8>) -> Option<Vec<u8>> {
    use image::{codecs::bmp::BmpDecoder, DynamicImage, ImageDecoder, ImageFormat};
    use std::io::Cursor;

    if bytes.len() < 40 || bytes.len() > MAX_DIB_BYTES {
        return None;
    }
    let field = |i: usize| u32::from_le_bytes(bytes[i..i + 4].try_into().unwrap());
    let size = field(0);
    let depth = u16::from_le_bytes([bytes[14], bytes[15]]);
    let compression = field(16);
    if !matches!(size, 40 | 52 | 56 | 108 | 124) || !matches!(compression, 0 | 3) {
        return None;
    }
    let colors = match field(32) {
        0 if depth <= 8 => 1 << depth,
        n if n <= 256 => n,
        _ => return None,
    };
    // CF_DIB omits the BMP file header. Only the 40-byte header stores RGB masks externally.
    let masks = if size == 40 && compression == 3 {
        12
    } else {
        0
    };
    let offset = size + masks + colors * 4;
    if offset as usize >= bytes.len() {
        return None;
    }
    let mut header = [0u8; 14];
    header[..2].copy_from_slice(b"BM");
    header[2..6].copy_from_slice(&(14 + bytes.len() as u32).to_le_bytes());
    header[10..14].copy_from_slice(&(14 + offset).to_le_bytes());
    bytes.splice(..0, header);
    let decoder = BmpDecoder::new(Cursor::new(bytes)).ok()?;
    if decoder.total_bytes() > MAX_DIB_BYTES as u64 {
        return None;
    }
    let image = DynamicImage::from_decoder(decoder).ok()?;
    let mut out = Cursor::new(Vec::new());
    image.write_to(&mut out, ImageFormat::Png).ok()?;
    let png = out.into_inner();
    (png.len() <= MAX_CLIPBOARD_IMAGE_BYTES).then_some(png)
}

#[cfg(any(target_os = "windows", test))]
fn unicode_text(bytes: &[u8]) -> Option<ClipboardPayload> {
    let units = bytes
        .chunks_exact(2)
        .map(|b| u16::from_le_bytes([b[0], b[1]]));
    let text: String = char::decode_utf16(units.take_while(|&c| c != 0))
        .map(|ch| ch.unwrap_or(char::REPLACEMENT_CHARACTER))
        .collect();
    (!text.trim().is_empty()).then_some(ClipboardPayload::Text(text))
}

#[cfg(target_os = "windows")]
fn read_clipboard_payload() -> Option<ClipboardPayload> {
    use windows_sys::Win32::System::DataExchange::{
        CloseClipboard, GetClipboardData, IsClipboardFormatAvailable, OpenClipboard,
    };
    use windows_sys::Win32::System::Memory::{GlobalLock, GlobalSize, GlobalUnlock};

    const CF_DIB: u32 = 8;
    const CF_UNICODETEXT: u32 = 13;
    const CF_HDROP: u32 = 15;
    const CF_DIBV5: u32 = 17;

    unsafe {
        if OpenClipboard(std::ptr::null_mut()) == 0 {
            return None;
        }
        let read = |format, limit| {
            let handle = GetClipboardData(format);
            if handle.is_null() {
                return None;
            }
            let len = GlobalSize(handle);
            if len == 0 || len > limit {
                return None;
            }
            let ptr = GlobalLock(handle).cast::<u8>();
            if ptr.is_null() {
                return None;
            }
            let bytes = std::slice::from_raw_parts(ptr, len).to_vec();
            GlobalUnlock(handle);
            Some(bytes)
        };
        let payload = if IsClipboardFormatAvailable(CF_HDROP) != 0 {
            None
        } else {
            read(CF_DIBV5, MAX_DIB_BYTES)
                .or_else(|| read(CF_DIB, MAX_DIB_BYTES))
                .map(ClipboardPayload::ImageDib)
                .or_else(|| read(CF_UNICODETEXT, 8 * 1024 * 1024).and_then(|b| unicode_text(&b)))
        };
        CloseClipboard();
        payload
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
    if enabled {
        if let Some(reason) = get_double_copy_capabilities().reason {
            return Err(reason);
        }
    }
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
    Ok(get_double_copy_capabilities().supported
        && (state.clipboard.is_enabled() || load_hub_config(&app).double_copy_enabled))
}

#[tauri::command]
pub fn set_double_copy_enabled(app: AppHandle, enabled: bool) -> Result<bool, String> {
    apply_double_copy_setting(&app, enabled, false)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn double_copy_capabilities_match_native_readers() {
        for os in ["macos", "windows"] {
            let caps = capabilities_for(os);
            assert!(caps.supported && caps.supports_images);
            assert!(caps.reason.is_none());
        }
        for os in ["linux", "unknown"] {
            let caps = capabilities_for(os);
            assert!(!caps.supported && !caps.supports_images);
            assert!(caps.reason.unwrap().contains("Quick Capture"));
        }
        assert_eq!(
            get_double_copy_capabilities().supported,
            cfg!(any(target_os = "macos", target_os = "windows"))
        );
    }

    #[test]
    fn windows_dib_v5_round_trips_alpha_and_top_down_pixels() {
        let pixels =
            image::RgbaImage::from_raw(1, 2, vec![255, 0, 20, 80, 33, 77, 190, 255]).unwrap();
        let dib = crate::clipboard_write::dib_v5(pixels.clone());
        let png = dib_to_png(dib).unwrap();
        assert_eq!(image::load_from_memory(&png).unwrap().into_rgba8(), pixels);
    }

    #[test]
    fn windows_dib_preserves_row_padding_and_rejects_unsafe_sizes() {
        let mut dib = vec![0u8; 40];
        dib[0] = 40;
        dib[4] = 1;
        dib[8] = 2;
        dib[12] = 1;
        dib[14] = 24;
        dib.extend_from_slice(&[10, 30, 90, 0, 60, 40, 20, 0]);
        let png = dib_to_png(dib.clone()).unwrap();
        assert_eq!(
            image::load_from_memory(&png).unwrap().into_rgb8().as_raw(),
            &[20, 40, 60, 90, 30, 10]
        );
        assert!(dib_to_png(dib[..39].to_vec()).is_none());
        assert!(dib_to_png(dib[..44].to_vec()).is_none());
        dib[4..8].copy_from_slice(&60_000i32.to_le_bytes());
        dib[8..12].copy_from_slice(&60_000i32.to_le_bytes());
        assert!(dib_to_png(dib).is_none());
    }

    #[test]
    fn windows_text_read_is_bounded_by_the_clipboard_allocation() {
        assert_eq!(
            unicode_text(&[65, 0, 0, 0, 66, 0]),
            Some(ClipboardPayload::Text("A".into()))
        );
        assert_eq!(
            unicode_text(&[65, 0, 66]),
            Some(ClipboardPayload::Text("A".into()))
        );
        assert_eq!(unicode_text(&[32, 0, 0, 0]), None);
    }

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

    #[test]
    fn clock_rollback_cannot_trigger_or_disable_double_copy() {
        let mut detector = DoubleCopyDetector::default();
        let fp = Some(ClipboardPayload::Text("notes".into()).fingerprint());
        assert!(!detector.observe(1, fp, 10_000));
        assert!(!detector.observe(2, fp, 5_000));
        assert!(detector.observe(3, fp, 5_450));
        assert!(!detector.observe(4, fp, 1_000));
        assert!(detector.observe(5, fp, 1_200));
    }

    async fn scratchpad_request(payload: ClipboardPayload, kind: &str) -> Vec<u8> {
        use tokio::io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

        let server = tokio::spawn(async move {
            let (sock, _) = listener.accept().await.unwrap();
            let mut reader = BufReader::new(sock);
            let mut headers = String::new();
            while !headers.ends_with("\r\n\r\n") {
                assert_ne!(reader.read_line(&mut headers).await.unwrap(), 0);
            }
            let headers = headers.to_ascii_lowercase();
            assert!(headers.starts_with("post /api/v1/channels/_/items "));
            assert!(headers.contains("authorization: bearer test-token"));
            let length = headers
                .lines()
                .find_map(|line| line.strip_prefix("content-length: "))
                .unwrap();
            let mut request = vec![0; length.parse().unwrap()];
            reader.read_exact(&mut request).await.unwrap();

            let body = r#"{"id":"item_clip_1"}"#;
            let resp = format!(
                "HTTP/1.1 201 Created\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            reader.get_mut().write_all(resp.as_bytes()).await.unwrap();
            request
        });

        let client = reqwest::Client::new();
        let res = post_clipboard_to_hub(
            &client,
            &format!("http://{addr}"),
            Some("test-token"),
            "Studio",
            payload,
        )
        .await
        .unwrap();
        assert_eq!(res.channel, "_");
        assert_eq!(res.kind, kind);
        assert_eq!(res.source, "double-copy");
        assert_eq!(res.item_id.as_deref(), Some("item_clip_1"));
        server.await.unwrap()
    }

    #[tokio::test]
    async fn post_clipboard_text_sends_json_to_scratchpad() {
        let payload = ClipboardPayload::Text("https://example.com/clip".into());
        let request = scratchpad_request(payload, "text").await;
        let body: serde_json::Value = serde_json::from_slice(&request).unwrap();
        assert_eq!(body["source_device"], "Studio");
        assert_eq!(body["body"], "https://example.com/clip");
    }

    #[tokio::test]
    async fn post_windows_dib_sends_png_to_scratchpad() {
        let pixels = image::RgbaImage::from_pixel(2, 2, image::Rgba([31, 51, 81, 255]));
        let dib = crate::clipboard_write::dib_v5(pixels);
        let expected = dib_to_png(dib.clone()).unwrap();
        let request = scratchpad_request(ClipboardPayload::ImageDib(dib), "image").await;
        let multipart = String::from_utf8_lossy(&request);
        assert!(multipart.contains("name=\"source_device\"\r\n\r\nStudio"));
        assert!(multipart.contains("name=\"files\"; filename=\"clipboard-"));
        assert!(multipart.contains("Content-Type: image/png"));
        assert!(request
            .windows(expected.len())
            .any(|bytes| bytes == expected));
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
