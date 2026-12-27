use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Mutex;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use reqwest::multipart::{Form, Part};
use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Emitter, Manager, State, WebviewUrl, WebviewWindowBuilder, WindowEvent};
use tauri_plugin_global_shortcut::{GlobalShortcutExt, Shortcut, ShortcutState};
use url::Url;

use crate::drag::{sanitize_filename, DragAttachment};
use crate::hub::{load_hub_config, normalize_hub_url, update_hub_config, HubConfig};
use crate::links::attach_external_link_handlers;
use crate::tray::flash_tray_tooltip;
use crate::AppState;

pub const QUICK_FIND_LABEL: &str = "quick-find";
const MAX_FLOAT_ITEMS: usize = 8;
const BLUR_GRACE_MS: u64 = 250;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct FloatImage {
    #[serde(flatten)]
    pub file: DragAttachment,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub preview_url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub width: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub height: Option<u32>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct FloatPayload {
    pub label: String,
    pub hub_url: String,
    pub token: Option<String>,
    pub items: Vec<FloatImage>,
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
    channel_slug: Option<String>,
}

#[derive(Debug, Deserialize)]
struct StashChannel {
    id: String,
    slug: String,
    kind: String,
    default_ttl_sec: Option<i64>,
}

pub struct WindowManager {
    last_shown: [AtomicU64; 2],
    shortcuts: Mutex<[Option<Shortcut>; 2]>,
    #[cfg(any(target_os = "macos", target_os = "windows"))]
    previous_focus: AtomicU64,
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
            last_shown: Default::default(),
            shortcuts: Default::default(),
            #[cfg(any(target_os = "macos", target_os = "windows"))]
            previous_focus: AtomicU64::new(0),
            float_counter: AtomicU64::new(1),
            float_payloads: Mutex::new(HashMap::new()),
        }
    }

    fn remember_focus(&self) {
        #[cfg(target_os = "macos")]
        let previous = objc2::rc::autoreleasepool(|_| {
            objc2_app_kit::NSWorkspace::sharedWorkspace()
                .frontmostApplication()
                .map(|app| app.processIdentifier())
                .filter(|&pid| pid > 0 && pid as u32 != std::process::id())
                .unwrap_or_default() as u64
        });
        #[cfg(target_os = "windows")]
        let previous =
            unsafe { windows_sys::Win32::UI::WindowsAndMessaging::GetForegroundWindow() as u64 };
        #[cfg(any(target_os = "macos", target_os = "windows"))]
        self.previous_focus.store(previous, Ordering::SeqCst);
    }

    fn return_focus(&self, _handle: &AppHandle) {
        #[cfg(any(target_os = "macos", target_os = "windows"))]
        let previous = self.previous_focus.swap(0, Ordering::SeqCst);
        #[cfg(target_os = "macos")]
        if previous != 0 {
            use objc2_app_kit::{
                NSApplication, NSApplicationActivationOptions, NSRunningApplication,
            };
            let _ = _handle.run_on_main_thread(move || {
                let Some(target) =
                    NSRunningApplication::runningApplicationWithProcessIdentifier(previous as i32)
                else {
                    return;
                };
                let options = NSApplicationActivationOptions::empty();
                if objc2::available!(macos = 14.0) {
                    let current = NSRunningApplication::currentApplication();
                    if current.isActive() {
                        let mtm = objc2::MainThreadMarker::new().expect("Tauri main thread");
                        NSApplication::sharedApplication(mtm).yieldActivationToApplication(&target);
                        target.activateFromApplication_options(&current, options);
                    }
                } else {
                    target.activateWithOptions(options);
                }
            });
        }
        #[cfg(target_os = "windows")]
        if previous != 0 {
            unsafe {
                windows_sys::Win32::UI::WindowsAndMessaging::SetForegroundWindow(previous as _);
            }
        }
        // On Wayland and X11, unmapping the popup returns focus through the window manager.
    }
}

fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

fn normalize_channel_slug(raw: Option<&str>) -> Option<&str> {
    let cleaned = raw?.trim().trim_start_matches('#').trim();
    (!cleaned.is_empty()).then_some(cleaned)
}

async fn default_stash_channel(
    client: &reqwest::Client,
    hub_url: &str,
    token: Option<&str>,
) -> Result<StashChannel, String> {
    let mut req = client.get(format!("{}/api/v1/channels", normalize_hub_url(hub_url)));
    if let Some(token) = token {
        req = req.bearer_auth(token);
    }
    let channels = req
        .timeout(Duration::from_secs(10))
        .send()
        .await
        .and_then(|response| response.error_for_status())
        .map_err(|_| "Could not load channels. Check your hub connection and access.")?
        .json::<Vec<StashChannel>>()
        .await
        .map_err(|_| "Could not read channels from the hub.")?;
    permanent_destination(channels)
        .ok_or_else(|| "Choose a channel in wzyrm or create a permanent channel.".to_string())
}

fn permanent_destination(channels: Vec<StashChannel>) -> Option<StashChannel> {
    channels
        .into_iter()
        .filter(|ch| {
            ch.kind != "scratchpad" && ch.slug != "_" && ch.default_ttl_sec.unwrap_or(0) == 0
        })
        .min_by_key(|ch| ch.slug != "general")
}

pub fn cap_float_items(items: Vec<FloatImage>) -> Result<Vec<FloatImage>, String> {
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

#[derive(Clone, Copy, PartialEq, Eq)]
pub enum QuickWindow {
    Capture,
    Find,
}

impl QuickWindow {
    fn label(self) -> &'static str {
        match self {
            Self::Capture => "quick-capture",
            Self::Find => QUICK_FIND_LABEL,
        }
    }

    fn ensure(self, app: &AppHandle) -> Result<tauri::WebviewWindow, String> {
        let label = self.label();
        if let Some(existing) = app.get_webview_window(label) {
            return Ok(existing);
        }

        let (title, width, height) = match self {
            Self::Capture => ("wzyrm Quick Capture", 560.0, 210.0),
            Self::Find => ("wzyrm Quick Find", 920.0, 580.0),
        };
        let url = WebviewUrl::App(format!("index.html?mode={label}").into());
        let win = attach_external_link_handlers(
            WebviewWindowBuilder::new(app, label, url)
                .title(title)
                .inner_size(width, height)
                .resizable(false)
                .decorations(false)
                .always_on_top(true)
                .center()
                .skip_taskbar(true)
                .visible_on_all_workspaces(self == Self::Find)
                .accept_first_mouse(self == Self::Find)
                .disable_drag_drop_handler()
                .focused(false)
                .visible(false),
        )
        .build()
        .map_err(|e| format!("Failed to open {title}: {e}"))?;

        let handle = app.clone();
        win.on_window_event(move |event| match event {
            WindowEvent::Focused(false) => {
                // macOS can briefly lose key status while the application activates.
                let state = handle.state::<AppState>();
                let shown = state.windows.last_shown[self as usize].load(Ordering::SeqCst);
                if shown == 0 {
                    return;
                }
                let delay = BLUR_GRACE_MS.saturating_sub(now_ms().saturating_sub(shown));
                let handle = handle.clone();
                tauri::async_runtime::spawn(async move {
                    tokio::time::sleep(std::time::Duration::from_millis(delay)).await;
                    let current = &handle.state::<AppState>().windows.last_shown[self as usize];
                    if current.load(Ordering::SeqCst) == shown
                        && handle
                            .get_webview_window(label)
                            .is_some_and(|win| !win.is_focused().unwrap_or(true))
                    {
                        let _ = self.hide(&handle, false);
                    }
                });
            }
            WindowEvent::CloseRequested { api, .. } => {
                api.prevent_close();
                let _ = self.hide(&handle, true);
            }
            _ => {}
        });
        Ok(win)
    }

    fn show(self, app: &AppHandle) -> Result<(), String> {
        let state = app.state::<AppState>();
        if self == Self::Find {
            state.windows.remember_focus();
        }
        let win = self.ensure(app)?;
        state.windows.last_shown[self as usize].store(now_ms(), Ordering::SeqCst);
        let _ = win.center();
        win.show().map_err(|e| e.to_string())?;
        win.set_focus().map_err(|e| e.to_string())?;
        let _ = win.emit(&format!("wzyrm://{}-shown", self.label()), ());
        Ok(())
    }

    pub fn hide(self, app: &AppHandle, restore: bool) -> Result<(), String> {
        if let Some(win) = app.get_webview_window(self.label()) {
            if win.is_visible().unwrap_or(false) {
                let focused = restore && win.is_focused().unwrap_or(false);
                app.state::<AppState>().windows.last_shown[self as usize]
                    .store(0, Ordering::SeqCst);
                win.hide().map_err(|e| e.to_string())?;
                if self == Self::Find {
                    let _ = win.emit("wzyrm://quick-find-hidden", ());
                    if focused {
                        app.state::<AppState>().windows.return_focus(app);
                    }
                }
            }
        }
        Ok(())
    }

    pub fn toggle(self, app: &AppHandle) {
        // Building on the shortcut/tray thread can deadlock WebView2.
        let app = app.clone();
        tauri::async_runtime::spawn(async move {
            let focused = app.get_webview_window(self.label()).is_some_and(|win| {
                win.is_visible().unwrap_or(false) && win.is_focused().unwrap_or(false)
            });
            if focused {
                let _ = self.hide(&app, true);
            } else if let Err(err) = self.show(&app) {
                flash_tray_tooltip(&app, err);
            }
        });
    }

    fn bind(self, app: &AppHandle, raw: &str, persist: bool) -> Result<String, String> {
        let raw = raw.trim();
        let state = app.state::<AppState>();
        let mut bindings = state
            .windows
            .shortcuts
            .lock()
            .map_err(|_| "Shortcut settings unavailable")?;
        let index = self as usize;
        let next = parse_shortcut(raw, bindings[1 - index])?;
        let previous = bindings[index];
        let gs = app.global_shortcut();

        // Reserve the new binding before retiring the working one.
        if let Some(key) = next.filter(|_| previous != next) {
            gs.on_shortcut(key, move |handle, _, event| {
                if event.state == ShortcutState::Pressed {
                    self.toggle(handle);
                }
            })
            .map_err(|e| format!("Could not register {raw}: {e}"))?;
        }
        if persist {
            if let Err(err) = update_hub_config(app, |cfg| match self {
                Self::Capture => cfg.quick_capture_shortcut = raw.to_owned(),
                Self::Find => cfg.quick_find_shortcut = raw.to_owned(),
            }) {
                if let Some(key) = next.filter(|_| previous != next) {
                    let _ = gs.unregister(key);
                }
                return Err(err);
            }
        }
        if let Some(key) = previous.filter(|_| previous != next) {
            let _ = gs.unregister(key);
        }
        bindings[index] = next;
        Ok(raw.to_owned())
    }
}

fn parse_shortcut(raw: &str, other: Option<Shortcut>) -> Result<Option<Shortcut>, String> {
    if raw.is_empty() {
        return Ok(None);
    }
    let key = raw.parse::<Shortcut>().map_err(|err| err.to_string())?;
    if Some(key) == other {
        return Err("Quick Find and Quick Capture need different shortcuts.".into());
    }
    Ok(Some(key))
}

pub fn register_shortcuts(app: &AppHandle, cfg: &HubConfig) {
    for (window, value) in [
        (QuickWindow::Capture, &cfg.quick_capture_shortcut),
        (QuickWindow::Find, &cfg.quick_find_shortcut),
    ] {
        if let Err(err) = window.bind(app, value, false) {
            eprintln!("wzyrm-desktop: {} shortcut: {err}", window.label());
        }
    }
}

#[tauri::command]
pub async fn show_quick_capture(app: AppHandle) -> Result<(), String> {
    QuickWindow::Capture.show(&app)
}

#[tauri::command]
pub fn hide_quick_capture(app: AppHandle) -> Result<(), String> {
    QuickWindow::Capture.hide(&app, false)
}

#[tauri::command]
pub fn get_quick_capture_shortcut(app: AppHandle) -> String {
    load_hub_config(&app).quick_capture_shortcut
}

#[tauri::command]
pub fn set_quick_capture_shortcut(app: AppHandle, shortcut: String) -> Result<String, String> {
    QuickWindow::Capture.bind(&app, &shortcut, true)
}

#[tauri::command]
pub async fn show_quick_find(app: AppHandle) -> Result<(), String> {
    QuickWindow::Find.show(&app)
}

#[tauri::command]
pub fn hide_quick_find(app: AppHandle) -> Result<(), String> {
    QuickWindow::Find.hide(&app, true)
}

#[derive(Serialize)]
pub struct ShortcutStatus {
    shortcut: String,
    registered: bool,
}

impl WindowManager {
    fn find_binding(&self, configured: &str) -> Option<Shortcut> {
        let key = configured.trim().parse::<Shortcut>().ok()?;
        self.shortcuts.lock().ok()?[QuickWindow::Find as usize].filter(|bound| *bound == key)
    }
}

#[tauri::command]
pub fn get_quick_find_shortcut(app: AppHandle) -> ShortcutStatus {
    let shortcut = load_hub_config(&app).quick_find_shortcut;
    let registered = app
        .state::<AppState>()
        .windows
        .find_binding(&shortcut)
        .is_some_and(|key| app.global_shortcut().is_registered(key));
    ShortcutStatus {
        shortcut,
        registered,
    }
}

#[tauri::command]
pub fn set_quick_find_shortcut(app: AppHandle, shortcut: String) -> Result<String, String> {
    QuickWindow::Find.bind(&app, &shortcut, true)
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize, Serialize)]
pub struct QuickFindTarget {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub child_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub attachment_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub link_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub source: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub field: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub timestamp_ms: Option<i64>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize, Serialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum QuickFindResult {
    Item {
        id: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        operation_id: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        library_id: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        target: Option<QuickFindTarget>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        expects_match: Option<bool>,
    },
    Channel {
        slug: String,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        operation_id: Option<String>,
        #[serde(default, skip_serializing_if = "Option::is_none")]
        library_id: Option<String>,
    },
}

#[tauri::command]
pub fn open_quick_find_result(app: AppHandle, result: QuickFindResult) -> Result<(), String> {
    let main = app
        .get_webview_window("main")
        .ok_or("Workspace is closed")?;
    main.emit_to("main", "wzyrm://quick-find-result", result)
        .map_err(|e| e.to_string())?;
    QuickWindow::Find.hide(&app, false)?;
    crate::tray::show_main_window(&app);
    Ok(())
}

#[tauri::command]
pub async fn open_shelf_window(app: AppHandle) -> Result<(), String> {
    if let Some(win) = app.get_webview_window("shelf") {
        win.unminimize().map_err(|e| e.to_string())?;
        win.show().map_err(|e| e.to_string())?;
        return win.set_focus().map_err(|e| e.to_string());
    }
    let url = WebviewUrl::App("index.html?mode=shelf".into());
    attach_external_link_handlers(
        WebviewWindowBuilder::new(&app, "shelf", url)
            .title("wzyrm Shelf")
            .inner_size(510.0, 214.0)
            .min_inner_size(360.0, 186.0)
            .resizable(true)
            .decorations(false)
            .always_on_top(true)
            .visible_on_all_workspaces(true)
            .accept_first_mouse(true)
            .disable_drag_drop_handler()
            .center(),
    )
    .build()
    .map_err(|e| format!("Failed to open Shelf: {e}"))?;
    Ok(())
}

#[tauri::command]
pub async fn close_shelf_window(app: AppHandle) -> Result<(), String> {
    if let Some(win) = app.get_webview_window("shelf") {
        win.close().map_err(|e| e.to_string())?;
    }
    Ok(())
}

#[tauri::command]
pub async fn open_float_window(
    app: AppHandle,
    state: State<'_, AppState>,
    hub_url: String,
    token: Option<String>,
    items: Vec<FloatImage>,
) -> Result<String, String> {
    let capped = cap_float_items(items)?;
    let id = state.windows.float_counter.fetch_add(1, Ordering::Relaxed);
    let label = format!("float-{id}");

    let payload = FloatPayload {
        label: label.clone(),
        hub_url: normalize_hub_url(&hub_url),
        token: token
            .map(|t| t.trim().to_string())
            .filter(|t| !t.is_empty()),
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
    channel_slug: Option<&str>,
    paths: &[PathBuf],
    source_device: &str,
) -> Result<StashEventPayload, String> {
    if paths.is_empty() {
        return Err("no files provided to stash".to_string());
    }

    let token = token.map(str::trim).filter(|t| !t.is_empty());
    let (target, slug) = match normalize_channel_slug(channel_slug) {
        Some(slug) => (slug.to_owned(), slug.to_owned()),
        None => {
            let ch = default_stash_channel(client, hub_url, token).await?;
            (ch.id, ch.slug)
        }
    };
    let mut form = Form::new().text("source_device", source_device.to_string());
    let mut attached = 0usize;

    for path in paths {
        let meta = tokio::fs::metadata(path)
            .await
            .map_err(|e| format!("cannot read '{}': {e}", path.display()))?;
        if !meta.is_file() {
            continue;
        }
        let fname = path
            .file_name()
            .and_then(|n| n.to_str())
            .map(sanitize_filename)
            .unwrap_or_else(|| "attachment".to_string());
        let part = Part::file(path)
            .await
            .map_err(|e| format!("failed to read '{}': {e}", path.display()))?
            .file_name(fname);
        form = form.part("files", part);
        attached += 1;
    }

    if attached == 0 {
        return Err("no regular files found to stash".to_string());
    }

    let url = build_channel_items_url(hub_url, &target)?;
    let mut req = client.post(&url).multipart(form);
    if let Some(tok) = token {
        req = req.bearer_auth(tok);
    }

    let resp = req
        .send()
        .await
        .map_err(|_| "Could not reach the hub. Check your connection and try again.")?;
    if resp.status() == reqwest::StatusCode::NOT_FOUND {
        return Err("Channel unavailable. Choose a channel in wzyrm and try again.".into());
    }
    if !resp.status().is_success() {
        return Err(format!(
            "hub returned HTTP {} while stashing files",
            resp.status()
        ));
    }

    let created = resp.json::<CreatedItemResponse>().await.ok();
    Ok(StashEventPayload {
        channel: created
            .as_ref()
            .and_then(|c| c.channel_slug.clone())
            .unwrap_or(slug),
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
    let state = app.state::<AppState>();
    let mut payload = post_files_multipart(
        &state.http_client,
        &cfg.url,
        cfg.token.as_deref(),
        channel_slug.as_deref(),
        &paths,
        &cfg.device_name,
    )
    .await?;
    payload.source = source.to_owned();

    let _ = app.emit("wzyrm://stashed", &payload);
    flash_tray_tooltip(
        app,
        format!(
            "wzyrm — Stashed {} file(s) to #{}",
            payload.count, payload.channel
        ),
    );
    Ok(payload)
}

pub fn report_stash_error(app: &AppHandle, message: String) {
    let _ = app.emit("wzyrm://stash-error", &message);
    flash_tray_tooltip(app, format!("wzyrm — {message}"));
}

pub fn stash_desktop_drop(app: &AppHandle, paths: Vec<PathBuf>) {
    if paths.is_empty() {
        return;
    }
    let handle = app.clone();
    tauri::async_runtime::spawn(async move {
        if let Err(err) = upload_files_to_hub(&handle, paths, None, "desktop-drop").await {
            report_stash_error(&handle, format!("Files not saved. {err}"));
        }
    });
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
    fn find_status_requires_its_own_successful_binding() {
        let windows = WindowManager::new();
        let shortcut = "CommandOrControl+Shift+K";
        let key = shortcut.parse::<Shortcut>().unwrap();
        assert_eq!(windows.find_binding(shortcut), None);
        windows.shortcuts.lock().unwrap()[QuickWindow::Capture as usize] = Some(key);
        assert_eq!(windows.find_binding(shortcut), None);
        windows.shortcuts.lock().unwrap()[QuickWindow::Find as usize] = Some(key);
        assert_eq!(windows.find_binding("Shift+CmdOrCtrl+K"), Some(key));
        assert_eq!(windows.find_binding("Alt+Y"), None);
        assert_eq!(windows.find_binding(""), None);
        assert_eq!(windows.find_binding("Shift++"), None);
    }

    #[test]
    fn global_shortcuts_are_independent_and_compare_equivalent_bindings() {
        let cfg = HubConfig::default();
        let capture = parse_shortcut(&cfg.quick_capture_shortcut, None).unwrap();
        let find = parse_shortcut(&cfg.quick_find_shortcut, capture).unwrap();
        assert_ne!(capture, find);
        assert!(parse_shortcut("Shift+CmdOrCtrl+Space", capture).is_err());
        assert!(parse_shortcut("CmdOrCtrl+Shift+K", find).is_err());
        assert!(parse_shortcut("Shift++", capture).is_err());
        assert_eq!(parse_shortcut("", capture).unwrap(), None);
    }

    #[test]
    fn normalize_channel_slug_keeps_omitted_channel_distinct_from_explicit_general() {
        assert_eq!(normalize_channel_slug(None), None);
        assert_eq!(normalize_channel_slug(Some("")), None);
        assert_eq!(normalize_channel_slug(Some("#general")), Some("general"));
        assert_eq!(normalize_channel_slug(Some("#_")), Some("_"));
        assert_eq!(normalize_channel_slug(Some("  inspo  ")), Some("inspo"));
    }

    #[test]
    fn cap_float_items_enforces_non_empty_and_upper_bound() {
        assert!(cap_float_items(vec![]).is_err());

        let many: Vec<FloatImage> = (0..12)
            .map(|i| FloatImage {
                file: DragAttachment {
                    id: format!("att_{i}"),
                    filename: format!("img_{i}.png"),
                    content_url: format!("/api/v1/attachments/att_{i}/content"),
                    ..Default::default()
                },
                preview_url: Some(format!("/api/v1/attachments/att_{i}/preview")),
                width: Some(214),
                height: Some(480),
            })
            .collect();
        let capped = cap_float_items(many).unwrap();
        assert_eq!(capped.len(), MAX_FLOAT_ITEMS);
        assert_eq!(capped[0].file.id, "att_0");
        assert_eq!(capped[7].file.id, "att_7");
    }

    #[test]
    fn float_preview_preserves_the_original_and_accepts_legacy_items() {
        let mut input =
            serde_json::json!({"id":"a","filename":"image.png","content_url":"/content"});
        let old: FloatImage = serde_json::from_value(input.clone()).unwrap();
        assert!(old.preview_url.is_none());
        assert!(old.width.is_none());
        assert!(old.height.is_none());
        input["preview_url"] = "/preview".into();
        input["width"] = 214.into();
        input["height"] = 480.into();
        let item: FloatImage = serde_json::from_value(input).unwrap();
        let output = serde_json::to_value(item).unwrap();
        assert_eq!(output["preview_url"], "/preview");
        assert_eq!(output["content_url"], "/content");
        assert_eq!(output["width"], 214);
        assert_eq!(output["height"], 480);
    }

    #[test]
    fn implicit_stash_prefers_general_and_never_uses_a_temporary_channel() {
        let channel = |slug: &str, ttl| StashChannel {
            id: slug.to_string(),
            slug: slug.to_string(),
            kind: "stream".to_string(),
            default_ttl_sec: ttl,
        };
        assert!(
            permanent_destination(vec![channel("_", None), channel("general", Some(60))]).is_none()
        );
        let channels = vec![channel("audio", None), channel("general", None)];
        assert_eq!(permanent_destination(channels).unwrap().slug, "general");
    }

    #[tokio::test]
    async fn post_files_multipart_uploads_with_filename_and_token() {
        check_file_destination(Some("_"), "_", "_").await;
        check_file_destination(None, "ch_1", "albums").await;
    }

    async fn check_file_destination(
        target: Option<&str>,
        expected_path: &'static str,
        expected_slug: &'static str,
    ) {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

        let implicit = target.is_none();
        let server = tokio::spawn(async move {
            if implicit {
                let (mut sock, _) = listener.accept().await.unwrap();
                let mut request = String::new();
                let mut reader = tokio::io::BufReader::new(&mut sock);
                while !request.ends_with("\r\n\r\n") {
                    use tokio::io::AsyncBufReadExt;
                    assert_ne!(reader.read_line(&mut request).await.unwrap(), 0);
                }
                assert!(request.starts_with("GET /api/v1/channels HTTP"));
                assert!(request
                    .to_lowercase()
                    .contains("authorization: bearer drop-tok"));
                let body = r#"[{"id":"s","slug":"_","kind":"scratchpad"},{"id":"t","slug":"temp","kind":"stream","default_ttl_sec":60},{"id":"ch_1","slug":"kpop","kind":"stream"}]"#;
                let response = format!(
                    "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                    body.len(), body
                );
                sock.write_all(response.as_bytes()).await.unwrap();
            }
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
            assert!(req_text.contains(&format!("POST /api/v1/channels/{expected_path}/items")));
            assert!(
                req_text.contains("authorization: Bearer drop-tok")
                    || req_text.contains("Authorization: Bearer drop-tok")
            );
            assert!(req_text.contains("filename=\"synth_riff.wav\""));
            assert!(req_text.contains("FAKE_AUDIO_BYTES"));
            assert!(req_text.contains("name=\"source_device\"\r\n\r\nMix room"));

            let body = if implicit {
                r#"{"id":"item_drop_1","channel_slug":"albums"}"#
            } else {
                r#"{"id":"item_drop_1"}"#
            };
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
            target,
            &[sample],
            "Mix room",
        )
        .await
        .unwrap();
        server.await.unwrap();

        assert_eq!(res.channel, expected_slug);
        assert_eq!(res.count, 1);
        assert_eq!(res.item_id.as_deref(), Some("item_drop_1"));
        assert_eq!(res.source, "Mix room");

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

    #[test]
    fn quick_find_result_preserves_correlation_fields_and_legacy_payloads() {
        let correlated: QuickFindResult = serde_json::from_str(
            r#"{
                "kind":"item",
                "id":"item_1",
                "operation_id":"op-42",
                "library_id":"lib-7",
                "expects_match":true,
                "target":{
                    "child_id":"att_b",
                    "attachment_id":"att_b",
                    "source":"filename",
                    "field":"filename",
                    "version":"v2",
                    "timestamp_ms":1250
                }
            }"#,
        )
        .unwrap();
        let encoded = serde_json::to_value(&correlated).unwrap();
        assert_eq!(encoded["operation_id"], "op-42");
        assert_eq!(encoded["library_id"], "lib-7");
        assert_eq!(encoded["expects_match"], true);
        assert_eq!(encoded["target"]["child_id"], "att_b");
        assert_eq!(encoded["target"]["timestamp_ms"], 1250);

        let legacy: QuickFindResult =
            serde_json::from_str(r#"{"kind":"item","id":"item_legacy"}"#).unwrap();
        assert_eq!(
            legacy,
            QuickFindResult::Item {
                id: "item_legacy".into(),
                operation_id: None,
                library_id: None,
                target: None,
                expects_match: None,
            }
        );
    }
}
