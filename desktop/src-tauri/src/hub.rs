use std::fs::OpenOptions;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager, State};
use url::Url;

use crate::updater::parse_version;
use crate::AppState;

#[cfg(any(target_os = "macos", target_os = "linux"))]
mod sidecar;

pub const DEFAULT_HUB_URL: &str = "http://127.0.0.1:7433";
pub const DEFAULT_QUICK_CAPTURE_SHORTCUT: &str = "CommandOrControl+Shift+Space";
pub const DEFAULT_QUICK_FIND_SHORTCUT: &str = "CommandOrControl+Shift+K";
pub const DEFAULT_UI_ZOOM: f64 = 1.0;
pub const MIN_UI_ZOOM: f64 = 0.70;
pub const MAX_UI_ZOOM: f64 = 1.50;

// Keep local TCP connect timeout strictly below HEALTH_REQUEST_TIMEOUT so a closed
// loopback port on Windows (where Winsock retries SYN for ~2s before WSAECONNREFUSED)
// fails inside the connector (error.is_connect() == true) rather than as an outer
// request timeout. Also leave margin above hyper-util's 300ms Happy Eyeballs delay
// for localhost IPv6 -> IPv4 fallback.
const LOCAL_CONNECT_TIMEOUT: Duration = Duration::from_millis(600);
const HEALTH_REQUEST_TIMEOUT: Duration = Duration::from_millis(2500);
// Patient startup window covers first-run Windows Defender scans of an unsigned sidecar
// while still failing fast immediately if wzyrmd exits early.
const LOCAL_START_TIMEOUT: Duration = Duration::from_secs(25);
const STARTUP_LOG_SNIPPET_LIMIT: usize = 8192;

fn default_device_name() -> String {
    static NAME: std::sync::OnceLock<String> = std::sync::OnceLock::new();
    NAME.get_or_init(|| {
        #[cfg(unix)]
        let name = Command::new("/bin/hostname")
            .output()
            .ok()
            .filter(|output| output.status.success())
            .and_then(|output| String::from_utf8(output.stdout).ok());
        #[cfg(not(unix))]
        let name = std::env::var("COMPUTERNAME").ok();
        let name = name
            .as_deref()
            .unwrap_or_default()
            .trim()
            .trim_end_matches(".local");
        if name.is_empty() {
            std::env::consts::OS.to_owned()
        } else {
            name.to_owned()
        }
    })
    .clone()
}

fn default_accept_handoffs() -> bool {
    true
}

fn default_autostart() -> bool {
    true
}

fn default_quick_capture_shortcut() -> String {
    DEFAULT_QUICK_CAPTURE_SHORTCUT.to_string()
}

fn default_quick_find_shortcut() -> String {
    DEFAULT_QUICK_FIND_SHORTCUT.to_string()
}

fn default_ui_zoom() -> f64 {
    DEFAULT_UI_ZOOM
}

pub fn clamp_ui_zoom(zoom: f64) -> f64 {
    if !zoom.is_finite() {
        return DEFAULT_UI_ZOOM;
    }
    let clamped = zoom.clamp(MIN_UI_ZOOM, MAX_UI_ZOOM);
    (clamped * 100.0).round() / 100.0
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct HubConfig {
    pub url: String,
    pub token: Option<String>,
    #[serde(default = "default_autostart", alias = "autostartLocal")]
    pub autostart_local: bool,
    #[serde(default = "default_quick_capture_shortcut", alias = "quickCaptureShortcut")]
    pub quick_capture_shortcut: String,
    #[serde(default = "default_quick_find_shortcut", alias = "quickFindShortcut")]
    pub quick_find_shortcut: String,
    #[serde(default, alias = "doubleCopyEnabled")]
    pub double_copy_enabled: bool,
    #[serde(default = "default_device_name", alias = "deviceName")]
    pub device_name: String,
    #[serde(default = "default_accept_handoffs", alias = "acceptClipboardHandoffs")]
    pub accept_clipboard_handoffs: bool,
    #[serde(default = "default_ui_zoom", alias = "uiZoom")]
    pub ui_zoom: f64,
    #[serde(default, alias = "libraryId")]
    pub library_id: Option<String>,
    #[serde(default, alias = "libraryName")]
    pub library_name: Option<String>,
    #[serde(default, alias = "keepRunningInBackground")]
    pub keep_running_in_background: bool,
    #[serde(default, alias = "launchAtLogin")]
    pub launch_at_login: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct HostSettings {
    pub keep_running_in_background: bool,
    pub launch_at_login: bool,
}

impl Default for HubConfig {
    fn default() -> Self {
        Self {
            url: DEFAULT_HUB_URL.to_string(),
            token: None,
            autostart_local: true,
            quick_capture_shortcut: default_quick_capture_shortcut(),
            quick_find_shortcut: default_quick_find_shortcut(),
            double_copy_enabled: false,
            device_name: default_device_name(),
            accept_clipboard_handoffs: true,
            ui_zoom: DEFAULT_UI_ZOOM,
            library_id: None,
            library_name: None,
            keep_running_in_background: false,
            launch_at_login: false,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct LocalHubStatus {
    pub reachable: bool,
    pub running_managed: bool,
    pub url: String,
    pub binary_path: Option<String>,
    pub log_path: Option<String>,
    pub version: Option<String>,
    pub server_role: Option<String>,
    pub library_id: Option<String>,
    pub warning: Option<String>,
    pub error: Option<String>,
}

#[derive(Debug, Default, Deserialize, PartialEq, Eq)]
struct HealthResponse {
    ok: bool,
    version: Option<String>,
    server_role: Option<String>,
    library_id: Option<String>,
    relocated_to: Option<String>,
}

impl HealthResponse {
    fn older_than(&self, version: &str) -> bool {
        let Some(current) = self.version.as_deref().and_then(|v| parse_version(v).ok()) else {
            return false;
        };
        parse_version(version).is_ok_and(|next| current.cmp_precedence(&next).is_lt())
    }

    #[cfg(any(target_os = "macos", target_os = "linux", test))]
    fn upgrade_candidate(&self, url: &str, expected: Option<&str>, bundled: &str) -> bool {
        url == DEFAULT_HUB_URL
            && self.ok
            && self.server_role.as_deref() == Some("desktop")
            && self.relocated_to.is_none()
            && self
                .library_id
                .as_deref()
                .is_some_and(|id| !id.trim().is_empty() && expected.is_none_or(|saved| id == saved))
            && self.older_than(bundled)
    }
}

impl LocalHubStatus {
    fn from_probe(
        url: &str,
        binary: Option<&Path>,
        log_path: Option<&Path>,
        running_managed: bool,
        result: Result<Option<HealthResponse>, String>,
    ) -> Self {
        let loopback = is_loopback_url(url);
        let (health, error) = match result {
            Ok(Some(health)) => (health, None),
            Ok(None) => (
                HealthResponse::default(),
                Some(if loopback {
                    "Couldn’t reach the local hub.".into()
                } else {
                    "Couldn’t reach the hub.".into()
                }),
            ),
            Err(error) => (HealthResponse::default(), Some(error)),
        };
        let warning = (loopback && health.older_than(env!("CARGO_PKG_VERSION")))
            .then(|| "This computer is running an older hub. Update and restart the hub service (wzyrmd) to enable newer features.".to_owned());
        Self {
            reachable: health.ok,
            running_managed,
            url: url.to_owned(),
            binary_path: binary.map(|path| path.to_string_lossy().into_owned()),
            log_path: log_path.map(|path| path.to_string_lossy().into_owned()),
            version: health.version,
            server_role: health.server_role,
            library_id: health.library_id,
            warning,
            error,
        }
    }
}

struct ManagedChild {
    child: Child,
    target: String,
    log_path: Option<PathBuf>,
    log_offset: u64,
}

enum ManagedPoll {
    Running(String),
    Exited {
        status: std::process::ExitStatus,
        log_path: Option<PathBuf>,
        log_offset: u64,
    },
    None,
}

/// Manages an optional desktop-spawned local `wzyrmd` child process so users
/// running in "This computer is my hub" mode get 1-click startup and clean
/// shutdown when the desktop app exits.
pub struct HubManager {
    child: Mutex<Option<ManagedChild>>,
    local_client: reqwest::Client,
    pub(crate) start_lock: std::sync::Arc<tokio::sync::Mutex<()>>,
}

impl Default for HubManager {
    fn default() -> Self {
        Self::new()
    }
}

impl HubManager {
    pub fn new() -> Self {
        Self {
            child: Mutex::new(None),
            local_client: reqwest::Client::builder()
                .no_proxy()
                .connect_timeout(LOCAL_CONNECT_TIMEOUT)
                .redirect(reqwest::redirect::Policy::none())
                .build()
                .expect("failed to construct local hub client"),
            start_lock: Default::default(),
        }
    }

    pub fn is_running_managed(&self) -> bool {
        let mut guard = match self.child.lock() {
            Ok(g) => g,
            Err(_) => return false,
        };
        if let Some(managed) = guard.as_mut() {
            match managed.child.try_wait() {
                Ok(None) | Err(_) => return true,
                Ok(Some(_)) => {
                    *guard = None;
                    return false;
                }
            }
        }
        false
    }

    fn poll_managed(&self) -> ManagedPoll {
        let mut guard = match self.child.lock() {
            Ok(g) => g,
            Err(_) => return ManagedPoll::None,
        };
        let Some(managed) = guard.as_mut() else {
            return ManagedPoll::None;
        };
        match managed.child.try_wait() {
            Ok(None) | Err(_) => ManagedPoll::Running(managed.target.clone()),
            Ok(Some(status)) => {
                let Some(exited) = guard.take() else {
                    return ManagedPoll::None;
                };
                ManagedPoll::Exited {
                    status,
                    log_path: exited.log_path,
                    log_offset: exited.log_offset,
                }
            }
        }
    }

    fn spawn_managed(
        &self,
        cmd: &mut Command,
        target: String,
        log_path: Option<PathBuf>,
        log_offset: u64,
    ) -> std::io::Result<()> {
        let mut guard = self
            .child
            .lock()
            .map_err(|_| std::io::Error::other("hub lock poisoned"))?;
        if let Some(managed) = guard.as_mut() {
            if managed.child.try_wait()?.is_none() {
                return Err(std::io::Error::new(
                    std::io::ErrorKind::AlreadyExists,
                    "local hub still running",
                ));
            }
        }
        *guard = Some(ManagedChild {
            child: cmd.spawn()?,
            target,
            log_path,
            log_offset,
        });
        Ok(())
    }

    pub fn stop_managed(&self) {
        let _ = self.try_stop_managed();
    }

    // Keep ownership until the child has been reaped, including during concurrent quit requests.
    pub(crate) fn try_stop_managed(&self) -> std::io::Result<bool> {
        let mut guard = self
            .child
            .lock()
            .map_err(|_| std::io::Error::other("hub lock poisoned"))?;
        let Some(managed) = guard.as_mut() else {
            return Ok(false);
        };
        let child = &mut managed.child;
        if child.try_wait()?.is_some() {
            *guard = None;
            return Ok(false);
        }

        #[cfg(unix)]
        // This is our unreaped Child, so its PID cannot have been recycled.
        if unsafe { libc::kill(child.id() as libc::pid_t, libc::SIGTERM) } != 0 {
            return Err(std::io::Error::last_os_error());
        }
        #[cfg(not(unix))]
        drop(child.stdin.take());

        // The daemon allows ten seconds to drain HTTP requests. Never install over a live child.
        let deadline = Instant::now() + Duration::from_secs(12);
        while Instant::now() < deadline {
            if child.try_wait()?.is_some() {
                *guard = None;
                return Ok(true);
            }
            std::thread::sleep(Duration::from_millis(50));
        }
        Err(std::io::Error::new(
            std::io::ErrorKind::TimedOut,
            "local hub is still stopping",
        ))
    }
}

impl Drop for HubManager {
    fn drop(&mut self) {
        self.stop_managed();
    }
}

/// Normalize a user-supplied hub URL (trims whitespace & trailing slash, adds
/// `https://` for bare `*.ts.net` hostnames or `http://` for local addresses).
pub fn normalize_hub_url(raw: &str) -> String {
    let trimmed = raw
        .split(['?', '#'])
        .next()
        .unwrap_or_default()
        .trim()
        .trim_end_matches('/');
    if trimmed.is_empty() {
        return DEFAULT_HUB_URL.to_string();
    }
    if trimmed.contains("://") {
        return trimmed.to_string();
    }
    let host_only = trimmed.split('/').next().unwrap_or(trimmed);
    let host_no_port = host_only.split(':').next().unwrap_or(host_only);
    if host_no_port
        .trim_end_matches('.')
        .to_ascii_lowercase()
        .ends_with(".ts.net")
    {
        format!("https://{trimmed}")
    } else {
        format!("http://{trimmed}")
    }
}

/// Return true if `hub_url` targets the local machine (loopback).
pub fn is_loopback_url(hub_url: &str) -> bool {
    let normalized = normalize_hub_url(hub_url);
    let Ok(parsed) = Url::parse(&normalized) else {
        return false;
    };
    matches!(
        parsed.host_str(),
        Some("127.0.0.1" | "localhost" | "::1" | "[::1]")
    )
}

fn local_hub_url(configured: &str) -> String {
    if is_loopback_url(configured) {
        normalize_hub_url(configured)
    } else {
        DEFAULT_HUB_URL.to_owned()
    }
}

// Only wzyrmd manages the optional LAN socket, including restoring it on restart.
pub fn extract_listen_addr(hub_url: &str) -> Option<String> {
    let normalized = normalize_hub_url(hub_url);
    let parsed = Url::parse(&normalized).ok()?;
    let host = parsed.host_str()?;
    let port = parsed.port_or_known_default()?;
    match host {
        "localhost" | "127.0.0.1" => Some(format!("127.0.0.1:{port}")),
        "::1" | "[::1]" => Some(format!("[::1]:{port}")),
        _ => None,
    }
}

fn config_file_path(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = app
        .path()
        .app_config_dir()
        .map_err(|e| format!("failed to locate app config dir: {e}"))?;
    Ok(dir.join("hub.json"))
}

fn clean_opt_str(val: Option<String>) -> Option<String> {
    val.map(|s| s.trim().to_string()).filter(|s| !s.is_empty())
}

fn normalize_hub_config(cfg: &mut HubConfig) {
    cfg.device_name = cfg
        .device_name
        .trim()
        .chars()
        .filter(|c| !c.is_control())
        .take(80)
        .collect();
    if cfg.device_name.is_empty() {
        cfg.device_name = default_device_name();
    }
    cfg.url = normalize_hub_url(&cfg.url);
    cfg.token = clean_opt_str(cfg.token.take());
    cfg.ui_zoom = clamp_ui_zoom(cfg.ui_zoom);
    cfg.library_id = clean_opt_str(cfg.library_id.take());
    cfg.library_name = clean_opt_str(cfg.library_name.take());
}

pub fn load_hub_config_from_path(path: &Path) -> HubConfig {
    let Ok(raw) = std::fs::read_to_string(path) else {
        return HubConfig::default();
    };
    match serde_json::from_str::<HubConfig>(&raw) {
        Ok(mut cfg) => {
            normalize_hub_config(&mut cfg);
            cfg
        }
        Err(_) => HubConfig::default(),
    }
}

pub fn save_hub_config_to_path(path: &Path, cfg: &HubConfig) -> Result<(), String> {
    use std::io::Write;
    use std::sync::atomic::{AtomicU64, Ordering};
    static NEXT: AtomicU64 = AtomicU64::new(0);

    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent)
            .map_err(|e| format!("failed to create config dir: {e}"))?;
    }
    let json = serde_json::to_string_pretty(cfg)
        .map_err(|e| format!("failed to serialize hub config: {e}"))?;
    let mut options = OpenOptions::new();
    options.create_new(true).write(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o600);
    }
    let (tmp, mut file) = loop {
        let nonce = NEXT.fetch_add(1, Ordering::Relaxed);
        let tmp = path.with_extension(format!("tmp.{}.{nonce}", std::process::id()));
        match options.open(&tmp) {
            Ok(file) => break (tmp, file),
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(e) => return Err(format!("failed to create hub config: {e}")),
        }
    };
    let written = file.write_all(json.as_bytes()).and_then(|_| file.sync_all());
    drop(file);
    if let Err(err) = written.and_then(|_| std::fs::rename(&tmp, path)) {
        let _ = std::fs::remove_file(&tmp);
        return Err(format!("failed to write hub config: {err}"));
    }
    Ok(())
}

pub fn load_hub_config(app: &AppHandle) -> HubConfig {
    match config_file_path(app) {
        Ok(path) => load_hub_config_from_path(&path),
        Err(_) => HubConfig::default(),
    }
}

pub fn update_hub_config<F>(app: &AppHandle, mutate: F) -> Result<HubConfig, String>
where
    F: FnOnce(&mut HubConfig),
{
    static UPDATES: Mutex<()> = Mutex::new(());
    let path = config_file_path(app)?;
    let _guard = UPDATES.lock().map_err(|_| "Hub settings unavailable")?;
    let mut cfg = load_hub_config_from_path(&path);
    mutate(&mut cfg);
    normalize_hub_config(&mut cfg);
    save_hub_config_to_path(&path, &cfg)?;
    Ok(cfg)
}

fn is_executable_file(path: &Path) -> bool {
    let Ok(meta) = std::fs::metadata(path) else {
        return false;
    };
    if !meta.is_file() {
        return false;
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        meta.permissions().mode() & 0o111 != 0
    }
    #[cfg(not(unix))]
    {
        true
    }
}

pub fn wzyrmd_search_candidates(
    explicit_env: Option<&str>,
    exe_path: Option<&Path>,
    appdir: Option<&Path>,
    cwd: Option<&Path>,
    home: Option<&Path>,
    path_var: Option<&std::ffi::OsStr>,
    bin_name: &str,
) -> Vec<PathBuf> {
    let mut candidates: Vec<PathBuf> = Vec::new();

    if let Some(explicit) = explicit_env.map(str::trim).filter(|s| !s.is_empty()) {
        candidates.push(PathBuf::from(explicit));
    }

    // Bundled sidecar locations take strict priority over dev/PATH binaries across all OSes:
    // macOS (`Contents/MacOS/wzyrmd`), Windows (`<install>/wzyrmd.exe`), Linux (`.deb`/`$APPDIR/usr/bin/wzyrmd`).
    if let Some(exe_dir) = exe_path.and_then(Path::parent) {
        candidates.push(exe_dir.join(bin_name));
        candidates.push(exe_dir.join("../Resources").join(bin_name));
    }
    if let Some(dir) = appdir {
        candidates.push(dir.join("usr/bin").join(bin_name));
    }

    if let Some(exe_dir) = exe_path.and_then(Path::parent) {
        candidates.push(exe_dir.join("../bin").join(bin_name));
        candidates.push(exe_dir.join("../../bin").join(bin_name));
        candidates.push(exe_dir.join("../../../bin").join(bin_name));
        candidates.push(exe_dir.join("../../../../bin").join(bin_name));
        candidates.push(exe_dir.join("../../../../../bin").join(bin_name));
    }

    if let Some(dir) = cwd {
        candidates.push(dir.join("bin").join(bin_name));
        candidates.push(dir.join("../bin").join(bin_name));
        candidates.push(dir.join("../../bin").join(bin_name));
    }

    if let Some(home_dir) = home {
        candidates.push(home_dir.join(".local/bin").join(bin_name));
        candidates.push(home_dir.join("go/bin").join(bin_name));
    }
    #[cfg(unix)]
    {
        candidates.push(PathBuf::from("/opt/homebrew/bin").join(bin_name));
        candidates.push(PathBuf::from("/usr/local/bin").join(bin_name));
    }

    if let Some(pv) = path_var {
        for dir in std::env::split_paths(pv) {
            candidates.push(dir.join(bin_name));
        }
    }

    candidates
}

#[cfg(any(target_os = "windows", test))]
fn strip_windows_verbatim_prefix(path: &Path) -> PathBuf {
    if let Some(raw) = path.to_str() {
        if let Some(stripped) = raw.strip_prefix(r"\\?\") {
            if !stripped.starts_with(r"UNC\") {
                return PathBuf::from(stripped);
            }
        }
    }
    path.to_path_buf()
}

pub fn find_wzyrmd_binary() -> Option<PathBuf> {
    #[cfg(target_os = "windows")]
    let bin_name = "wzyrmd.exe";
    #[cfg(not(target_os = "windows"))]
    let bin_name = "wzyrmd";

    let explicit = std::env::var("WZYRM_DAEMON_BIN").ok();
    let exe = std::env::current_exe().ok();
    let appdir = std::env::var_os("APPDIR").map(PathBuf::from);
    let cwd = std::env::current_dir().ok();
    let home = std::env::var_os("HOME")
        .or_else(|| std::env::var_os("USERPROFILE"))
        .map(PathBuf::from);
    let path_var = std::env::var_os("PATH");

    let candidates = wzyrmd_search_candidates(
        explicit.as_deref(),
        exe.as_deref(),
        appdir.as_deref(),
        cwd.as_deref(),
        home.as_deref(),
        path_var.as_deref(),
        bin_name,
    );

    for candidate in candidates {
        if is_executable_file(&candidate) {
            let resolved = std::fs::canonicalize(&candidate).unwrap_or(candidate);
            #[cfg(target_os = "windows")]
            let resolved = strip_windows_verbatim_prefix(&resolved);
            return Some(resolved);
        }
    }

    None
}

#[cfg(any(target_os = "macos", all(unix, test)))]
pub fn enriched_unix_path(
    current_path: Option<&std::ffi::OsStr>,
    home_dir: Option<&Path>,
) -> std::ffi::OsString {
    let mut dirs: Vec<PathBuf> = current_path
        .map(|p| std::env::split_paths(p).collect())
        .unwrap_or_default();

    let mut extras = vec![
        PathBuf::from("/opt/homebrew/bin"),
        PathBuf::from("/opt/homebrew/sbin"),
        PathBuf::from("/usr/local/bin"),
    ];
    if let Some(home) = home_dir {
        extras.push(home.join(".local/bin"));
    }

    for extra in extras {
        if !dirs.iter().any(|existing| existing == &extra) {
            dirs.push(extra);
        }
    }

    std::env::join_paths(dirs).unwrap_or_else(|_| {
        std::ffi::OsString::from("/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin")
    })
}

fn format_probe_error(error: &reqwest::Error, loopback: bool) -> String {
    if error.is_timeout() {
        if loopback {
            "The local hub accepted a connection but did not respond in time.".into()
        } else {
            "The hub did not respond in time.".into()
        }
    } else if error.is_redirect() {
        "The hub redirected the health check unexpectedly.".into()
    } else if error.is_builder() {
        "The hub address is invalid.".into()
    } else if loopback {
        "The local hub closed the connection unexpectedly.".into()
    } else {
        "Couldn’t reach the hub.".into()
    }
}

// Only a connection failure (refused or connector timeout before TCP handshake completes)
// permits a fresh launch. A listener that accepts TCP but returns invalid health or stalls
// stays untouched.
async fn probe_hub_health(
    client: &reqwest::Client,
    hub_url: &str,
) -> Result<Option<HealthResponse>, String> {
    probe_hub_health_with_timeout(client, hub_url, HEALTH_REQUEST_TIMEOUT).await
}

async fn probe_hub_health_with_timeout(
    client: &reqwest::Client,
    hub_url: &str,
    request_timeout: Duration,
) -> Result<Option<HealthResponse>, String> {
    let normalized = normalize_hub_url(hub_url);
    let loopback = is_loopback_url(&normalized);
    let url = format!("{normalized}/api/v1/health");
    let response = match client.get(url).timeout(request_timeout).send().await {
        Ok(response) if response.status().is_success() => response,
        Ok(_) => return Err("The hub did not return a successful health check.".into()),
        Err(error) if error.is_connect() => return Ok(None),
        Err(error) => return Err(format_probe_error(&error, loopback)),
    };
    let health = response
        .json::<HealthResponse>()
        .await
        .map_err(|_| "The hub returned an invalid health response.".to_owned())?;
    if !health.ok {
        return Err("The hub is not ready.".into());
    }
    Ok(Some(health))
}

#[tauri::command]
pub async fn get_hub_config(app: AppHandle) -> Result<HubConfig, String> {
    // Bootstrap must not connect to a stale listener while autostart is replacing it.
    let state = app.state::<AppState>();
    let _ready = state.hub.start_lock.lock().await;
    Ok(load_hub_config(&app))
}

#[tauri::command]
pub fn set_device_preferences(
    app: AppHandle,
    device_name: Option<String>,
    accept_clipboard_handoffs: Option<bool>,
) -> Result<(), String> {
    update_hub_config(&app, |cfg| {
        if let Some(name) = device_name {
            cfg.device_name = name;
        }
        if let Some(accept) = accept_clipboard_handoffs {
            cfg.accept_clipboard_handoffs = accept;
        }
    })?;
    Ok(())
}

pub fn apply_hub_config_update(
    cfg: &mut HubConfig,
    url: String,
    token: Option<String>,
    autostart_local: bool,
    library_id: Option<String>,
    library_name: Option<String>,
) {
    let next_url = normalize_hub_url(&url);
    let url_changed = next_url != cfg.url;
    cfg.url = next_url;
    cfg.token = token;
    cfg.autostart_local = autostart_local;
    if let Some(id) = library_id {
        cfg.library_id = Some(id);
    } else if url_changed {
        cfg.library_id = None;
    }
    if let Some(name) = library_name {
        cfg.library_name = Some(name);
    } else if url_changed {
        cfg.library_name = None;
    }
    normalize_hub_config(cfg);
}

#[tauri::command]
pub fn set_hub_config(
    app: AppHandle,
    url: String,
    token: Option<String>,
    autostart_local: bool,
    library_id: Option<String>,
    library_name: Option<String>,
) -> Result<HubConfig, String> {
    update_hub_config(&app, |cfg| {
        apply_hub_config_update(cfg, url, token, autostart_local, library_id, library_name);
    })
}

fn app_daemon_log_path(app: &AppHandle) -> Option<PathBuf> {
    app.path()
        .app_log_dir()
        .ok()
        .map(|dir| dir.join("wzyrmd.log"))
}

fn strip_go_log_timestamp(line: &str) -> String {
    let bytes = line.as_bytes();
    if bytes.len() > 20
        && bytes[4] == b'/'
        && bytes[7] == b'/'
        && bytes[10] == b' '
        && bytes[13] == b':'
        && bytes[16] == b':'
        && bytes[19] == b' '
        && bytes[..4].iter().all(u8::is_ascii_digit)
    {
        line[20..].trim().to_owned()
    } else {
        line.trim().to_owned()
    }
}

fn read_log_tail_since(log_path: &Path, offset: u64) -> Option<String> {
    use std::io::{Read, Seek, SeekFrom};
    let mut file = std::fs::File::open(log_path).ok()?;
    let len = file.metadata().ok()?.len();
    let start = if offset <= len { offset } else { 0 };
    let available = len.saturating_sub(start);
    if available == 0 {
        return None;
    }
    let read_from = if available > STARTUP_LOG_SNIPPET_LIMIT as u64 {
        len - STARTUP_LOG_SNIPPET_LIMIT as u64
    } else {
        start
    };
    file.seek(SeekFrom::Start(read_from)).ok()?;
    let mut buf = Vec::with_capacity((len - read_from) as usize);
    file.take(STARTUP_LOG_SNIPPET_LIMIT as u64)
        .read_to_end(&mut buf)
        .ok()?;
    let text = String::from_utf8_lossy(&buf);
    text.lines()
        .rev()
        .map(str::trim)
        .find(|line| !line.is_empty())
        .map(strip_go_log_timestamp)
        .filter(|line| !line.is_empty())
}

fn truncate_chars(text: &str, max_chars: usize) -> String {
    let mut out: String = text.chars().take(max_chars).collect();
    if text.chars().count() > max_chars {
        out.push('…');
    }
    out
}

fn format_startup_exit_error(
    status: std::process::ExitStatus,
    log_path: Option<&Path>,
    log_offset: u64,
    target: &str,
) -> String {
    let detail = log_path.and_then(|path| read_log_tail_since(path, log_offset));
    if let Some(ref line) = detail {
        let lower = line.to_ascii_lowercase();
        if lower.contains("address already in use")
            || lower.contains("only one usage of each socket address")
            || lower.contains("wsaeaddrinuse")
        {
            let addr = extract_listen_addr(target).unwrap_or_else(|| target.to_owned());
            return format!(
                "Another app is already using {addr}. Stop it or choose a different local hub port."
            );
        }
    }

    let exit_desc = if let Some(code) = status.code() {
        format!("exit code {code}")
    } else {
        #[cfg(unix)]
        {
            use std::os::unix::process::ExitStatusExt;
            if let Some(sig) = status.signal() {
                format!("signal {sig}")
            } else {
                "unexpected exit".to_owned()
            }
        }
        #[cfg(not(unix))]
        {
            "unexpected exit".to_owned()
        }
    };

    if let Some(line) = detail {
        format!(
            "The local hub exited during startup ({exit_desc}): {}",
            truncate_chars(&line, 180)
        )
    } else {
        format!(
            "The local hub exited during startup ({exit_desc}). Check the app logs for details."
        )
    }
}

/// Probe whether the configured hub is reachable, whether a desktop-managed
/// `wzyrmd` process is currently running, and whether a local `wzyrmd` binary
/// was found on disk.
#[tauri::command]
pub async fn check_local_hub(
    app: AppHandle,
    state: State<'_, AppState>,
) -> Result<LocalHubStatus, String> {
    let cfg = load_hub_config(&app);
    let client = if is_loopback_url(&cfg.url) {
        &state.hub.local_client
    } else {
        &state.http_client
    };
    let probe = probe_hub_health(client, &cfg.url).await;
    Ok(LocalHubStatus::from_probe(
        &cfg.url,
        find_wzyrmd_binary().as_deref(),
        app_daemon_log_path(&app).as_deref(),
        state.hub.is_running_managed(),
        probe,
    ))
}

pub(crate) fn autostart_local_hub(app: &AppHandle) {
    let lock = app.state::<AppState>().hub.start_lock.clone();
    let Ok(guard) = lock.try_lock_owned() else {
        return;
    };
    let handle = app.clone();
    tauri::async_runtime::spawn(async move {
        let _guard = guard;
        let _ = start_locked(&handle).await;
    });
}

pub async fn ensure_local_hub_running(app: &AppHandle) -> Result<LocalHubStatus, String> {
    let state = app.state::<AppState>();
    let _guard = state.hub.start_lock.lock().await;
    start_locked(app).await
}

async fn start_locked(app: &AppHandle) -> Result<LocalHubStatus, String> {
    let state = app.state::<AppState>();
    connect_or_start(
        &state.hub,
        &load_hub_config(app),
        find_wzyrmd_binary(),
        app_daemon_log_path(app),
    )
    .await
}

async fn connect_or_start(
    hub: &HubManager,
    cfg: &HubConfig,
    binary: Option<PathBuf>,
    log_path: Option<PathBuf>,
) -> Result<LocalHubStatus, String> {
    connect_or_start_with_timeout(hub, cfg, binary, log_path, LOCAL_START_TIMEOUT).await
}

async fn connect_or_start_with_timeout(
    hub: &HubManager,
    cfg: &HubConfig,
    binary: Option<PathBuf>,
    log_path: Option<PathBuf>,
    start_timeout: Duration,
) -> Result<LocalHubStatus, String> {
    let target = local_hub_url(&cfg.url);
    let status = |result| {
        LocalHubStatus::from_probe(
            &target,
            binary.as_deref(),
            log_path.as_deref(),
            hub.is_running_managed(),
            result,
        )
    };

    let mut already_managed_for_target = false;
    let previous_library = match probe_hub_health(&hub.local_client, &target).await {
        Ok(Some(health)) => {
            #[cfg(any(target_os = "macos", target_os = "linux"))]
            let replaced = !hub.is_running_managed()
                && sidecar::stop_stale_orphan(
                    &hub.local_client,
                    &target,
                    cfg,
                    &health,
                    binary.as_deref(),
                    log_path.as_deref(),
                )
                .await?;
            #[cfg(not(any(target_os = "macos", target_os = "linux")))]
            let replaced = false;
            if !replaced {
                return Ok(status(Ok(Some(health))));
            }
            health.library_id
        }
        probe_result => match hub.poll_managed() {
            ManagedPoll::Running(managed_target) if managed_target == target => {
                already_managed_for_target = true;
                None
            }
            ManagedPoll::Running(_) => {
                return Ok(status(Err(
                    "A local hub is already running on a different address.".into(),
                )));
            }
            ManagedPoll::Exited { .. } | ManagedPoll::None => match probe_result {
                Ok(None) => None,
                other => return Ok(status(other)),
            },
        },
    };

    if !already_managed_for_target {
        let Some(bin_path) = binary.as_deref() else {
            return Ok(status(Err(
                "Could not find wzyrmd next to the app or on PATH.".into(),
            )));
        };

        let mut cmd = Command::new(bin_path);
        let listen = extract_listen_addr(&target).ok_or("Invalid local hub address")?;
        cmd.arg("--listen").arg(listen);
        cmd.env("WZYRM_DESKTOP_PIPE", "1").stdin(Stdio::piped());

        // macOS GUI launches inherit a stripped PATH lacking Homebrew/user bins needed by yt-dlp/ffmpeg.
        #[cfg(target_os = "macos")]
        {
            let current = std::env::var_os("PATH");
            let home = std::env::var_os("HOME").map(PathBuf::from);
            cmd.env("PATH", enriched_unix_path(current.as_deref(), home.as_deref()));
        }

        // Redirect daemon output to a log file so stdout/stderr pipes never block.
        let mut log_offset = 0u64;
        let log_stdio = log_path.as_deref().and_then(|path| {
            std::fs::create_dir_all(path.parent()?).ok()?;
            let file = OpenOptions::new().create(true).append(true).open(path).ok()?;
            log_offset = file.metadata().map(|m| m.len()).unwrap_or(0);
            Some(file)
        });
        if let Some(log_file) = log_stdio {
            if let Ok(err_file) = log_file.try_clone() {
                cmd.stdout(Stdio::from(log_file));
                cmd.stderr(Stdio::from(err_file));
            } else {
                cmd.stdout(Stdio::null());
                cmd.stderr(Stdio::null());
            }
        } else {
            cmd.stdout(Stdio::null());
            cmd.stderr(Stdio::null());
        }

        #[cfg(target_os = "windows")]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x0800_0000;
            cmd.creation_flags(CREATE_NO_WINDOW);
        }

        if let Err(err) =
            hub.spawn_managed(&mut cmd, target.clone(), log_path.clone(), log_offset)
        {
            return Ok(status(Err(format!(
                "Could not start the local hub at '{}': {err}",
                bin_path.display()
            ))));
        }
    }

    let deadline = Instant::now() + start_timeout;
    let mut delay = Duration::from_millis(50);
    // Brief initial settle avoids an immediate closed-port probe right after spawn.
    if !already_managed_for_target {
        tokio::time::sleep(delay.min(start_timeout)).await;
    }
    loop {
        match hub.poll_managed() {
            ManagedPoll::Running(_) => {}
            ManagedPoll::Exited {
                status: exit_status,
                log_path: child_log,
                log_offset,
            } => {
                return Ok(status(Err(format_startup_exit_error(
                    exit_status,
                    child_log.as_deref().or(log_path.as_deref()),
                    log_offset,
                    &target,
                ))));
            }
            ManagedPoll::None => {
                return Ok(status(Err(
                    "The local hub exited during startup. Check the app logs for details.".into(),
                )));
            }
        }

        let result = probe_hub_health(&hub.local_client, &target).await;
        if let Ok(Some(health)) = &result {
            if previous_library.is_some()
                && (previous_library != health.library_id
                    || health.version.as_deref() != Some(env!("CARGO_PKG_VERSION"))
                    || health.server_role.as_deref() != Some("desktop"))
            {
                hub.stop_managed();
                return Ok(status(Err(
                    "Couldn’t verify the updated local hub and library. Check the hub settings."
                        .into(),
                )));
            }
            return Ok(status(result));
        }

        // Re-check immediately in case the child exited while the health probe was in flight.
        if let ManagedPoll::Exited {
            status: exit_status,
            log_path: child_log,
            log_offset,
        } = hub.poll_managed()
        {
            return Ok(status(Err(format_startup_exit_error(
                exit_status,
                child_log.as_deref().or(log_path.as_deref()),
                log_offset,
                &target,
            ))));
        }

        if Instant::now() >= deadline {
            let timeout_err = match result {
                Ok(None) => {
                    "The local hub is taking longer than expected to start. Try again in a moment."
                        .into()
                }
                Err(err) if err.contains("did not respond in time") => {
                    "The local hub is taking longer than expected to start. Try again in a moment."
                        .into()
                }
                Err(err) => err,
                Ok(Some(_)) => unreachable!(),
            };
            return Ok(status(Err(timeout_err)));
        }
        delay = (delay + delay / 2).min(Duration::from_millis(250));
        let remaining = deadline.saturating_duration_since(Instant::now());
        tokio::time::sleep(delay.min(remaining)).await;
    }
}

/// Start the local `wzyrmd` hub daemon if not already running.
#[tauri::command]
pub async fn start_local_hub(app: AppHandle) -> Result<LocalHubStatus, String> {
    ensure_local_hub_running(&app).await
}

/// Gracefully stop the desktop-managed `wzyrmd` daemon if running.
#[tauri::command]
pub async fn stop_local_hub(app: AppHandle) -> Result<(), String> {
    let lock = app.state::<AppState>().hub.start_lock.clone();
    let _guard = lock.lock().await;
    tauri::async_runtime::spawn_blocking(move || app.state::<AppState>().hub.try_stop_managed())
        .await
        .map_err(|e| e.to_string())?
        .map(|_| ())
        .map_err(|e| e.to_string())
}

#[tauri::command]
pub fn get_ui_zoom(app: AppHandle) -> f64 {
    let zoom = clamp_ui_zoom(load_hub_config(&app).ui_zoom);
    if (zoom - DEFAULT_UI_ZOOM).abs() > f64::EPSILON {
        if let Some(main_win) = app.get_webview_window("main") {
            let _ = main_win.set_zoom(zoom);
        }
    }
    zoom
}

#[tauri::command]
pub fn set_ui_zoom(app: AppHandle, zoom: f64) -> Result<f64, String> {
    let clamped = clamp_ui_zoom(zoom);
    if let Some(main_win) = app.get_webview_window("main") {
        main_win
            .set_zoom(clamped)
            .map_err(|e| format!("failed to set window zoom: {e}"))?;
    }
    update_hub_config(&app, |cfg| {
        cfg.ui_zoom = clamped;
    })?;
    Ok(clamped)
}

#[tauri::command]
pub fn get_host_settings(app: AppHandle) -> HostSettings {
    let cfg = load_hub_config(&app);
    let launch_at_login =
        crate::autostart::is_launch_at_login_enabled().unwrap_or(cfg.launch_at_login);
    HostSettings {
        keep_running_in_background: cfg.keep_running_in_background,
        launch_at_login,
    }
}

#[tauri::command]
pub fn set_host_settings(
    app: AppHandle,
    keep_running_in_background: bool,
    launch_at_login: bool,
) -> Result<HostSettings, String> {
    crate::autostart::set_launch_at_login(launch_at_login)?;
    let cfg = update_hub_config(&app, |cfg| {
        cfg.keep_running_in_background = keep_running_in_background;
        cfg.launch_at_login = launch_at_login;
    })?;
    Ok(HostSettings {
        keep_running_in_background: cfg.keep_running_in_background,
        launch_at_login: cfg.launch_at_login,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(unix)]
    #[test]
    fn shutdown_waits_for_the_managed_child_to_flush_and_is_idempotent() {
        use std::io::Read;
        let hub = HubManager::new();
        assert!(!hub.try_stop_managed().unwrap());
        hub.spawn_managed(
            Command::new("/bin/sh")
                .args([
                    "-c",
                    "trap 'printf flushed; exit 0' TERM; printf ready; read -r wait",
                ])
                .stdin(Stdio::piped())
                .stdout(Stdio::piped()),
            DEFAULT_HUB_URL.into(),
            None,
            0,
        )
        .unwrap();
        let mut output = hub
            .child
            .lock()
            .unwrap()
            .as_mut()
            .unwrap()
            .child
            .stdout
            .take()
            .unwrap();
        assert_eq!(
            hub.spawn_managed(
                &mut Command::new("/usr/bin/true"),
                DEFAULT_HUB_URL.into(),
                None,
                0,
            )
                .unwrap_err()
                .kind(),
            std::io::ErrorKind::AlreadyExists
        );
        let mut ready = [0; 5];
        output.read_exact(&mut ready).unwrap();
        assert_eq!(&ready, b"ready");
        assert!(hub.try_stop_managed().unwrap());
        let mut flushed = String::new();
        output.read_to_string(&mut flushed).unwrap();
        assert_eq!(flushed, "flushed");
        assert!(!hub.is_running_managed());
        assert!(!hub.try_stop_managed().unwrap());
    }

    #[test]
    fn normalize_hub_url_handles_local_and_tailscale() {
        assert_eq!(normalize_hub_url(""), DEFAULT_HUB_URL);
        assert_eq!(normalize_hub_url("  "), DEFAULT_HUB_URL);
        assert_eq!(
            normalize_hub_url("Mac.TAILABC.TS.NET:8443/path/"),
            "https://Mac.TAILABC.TS.NET:8443/path"
        );
        assert_eq!(
            normalize_hub_url("mini.taila.ts.net."),
            "https://mini.taila.ts.net."
        );
        assert_eq!(
            normalize_hub_url("http://127.0.0.1:7433/"),
            "http://127.0.0.1:7433"
        );
        assert_eq!(
            normalize_hub_url("127.0.0.1:7433"),
            "http://127.0.0.1:7433"
        );
        assert_eq!(
            normalize_hub_url("mac-mini.tail1234.ts.net"),
            "https://mac-mini.tail1234.ts.net"
        );
        assert_eq!(
            normalize_hub_url("https://mac-mini.tail1234.ts.net/"),
            "https://mac-mini.tail1234.ts.net"
        );
    }

    #[test]
    fn pasted_hub_page_keeps_base_path_without_query_or_fragment() {
        for (raw, expected) in [
            ("https://studio.test/root/?t=123#channel/inbox", "https://studio.test/root"),
            ("studio.tailnet.ts.net#channel/general", "https://studio.tailnet.ts.net"),
            ("localhost:9020/?q=https://other.test", "http://localhost:9020"),
        ] {
            assert_eq!(normalize_hub_url(raw), expected);
        }
    }

    #[test]
    fn loopback_detection_works() {
        assert!(is_loopback_url("http://127.0.0.1:7433"));
        assert!(is_loopback_url("http://localhost:7433"));
        assert!(is_loopback_url("http://[::1]:7433"));
        assert!(!is_loopback_url("https://mac-mini.tail1234.ts.net"));
        assert!(!is_loopback_url("http://100.64.0.10:7433"));
    }

    #[test]
    fn extract_listen_addr_resolves_host_and_port() {
        assert_eq!(
            extract_listen_addr("http://127.0.0.1:7433").as_deref(),
            Some("127.0.0.1:7433")
        );
        assert_eq!(
            extract_listen_addr("http://localhost:8444").as_deref(),
            Some("127.0.0.1:8444")
        );
        assert_eq!(
            extract_listen_addr(&local_hub_url("http://[::1]:8123")).as_deref(),
            Some("[::1]:8123")
        );
    }

    #[test]
    fn local_start_stays_on_loopback_after_pairing_with_another_hub() {
        let mut cfg = HubConfig::default();
        for url in [
            "http://192.168.1.10:7433",
            "https://studio.example.ts.net",
            "http://0.0.0.0:7433",
            "http://[::]:7433",
        ] {
            apply_hub_config_update(
                &mut cfg,
                url.into(),
                Some("session".into()),
                false,
                Some("lib_paired".into()),
                None,
            );
            assert_eq!(cfg.url, url);
            assert!(!cfg.autostart_local);
            assert_eq!(cfg.token.as_deref(), Some("session"));
            assert_eq!(cfg.library_id.as_deref(), Some("lib_paired"));
            assert_eq!(extract_listen_addr(&cfg.url), None);
            assert_eq!(
                extract_listen_addr(&local_hub_url(&cfg.url)).as_deref(),
                Some("127.0.0.1:7433")
            );
        }
    }

    #[test]
    fn hub_config_reader_sees_one_complete_session_during_switch() {
        use std::io::Read;
        let dir = std::env::temp_dir().join(format!("wzyrm-switch-{}", std::process::id()));
        let path = dir.join("hub.json");
        let mut cfg = HubConfig {
            url: "https://first.test".into(),
            token: Some("session-A".into()),
            ..HubConfig::default()
        };
        save_hub_config_to_path(&path, &cfg).unwrap();
        let mut reader = std::fs::File::open(&path).unwrap();
        let prefix = std::fs::read_to_string(&path).unwrap();
        let mut snapshot = vec![0; prefix.find("session-A").unwrap()];
        reader.read_exact(&mut snapshot).unwrap();
        cfg.url = "https://other.test".into();
        cfg.token = Some("session-B".into());
        save_hub_config_to_path(&path, &cfg).unwrap();
        reader.read_to_end(&mut snapshot).unwrap();
        let old: HubConfig = serde_json::from_slice(&snapshot).unwrap();
        assert_eq!(old.url, "https://first.test");
        assert_eq!(old.token.as_deref(), Some("session-A"));
        assert_eq!(load_hub_config_from_path(&path), cfg);
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 1);
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn hub_config_round_trip_persistence() {
        let dir = std::env::temp_dir().join(format!(
            "wzyrm_hub_cfg_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);
        let path = dir.join("hub.json");

        // Missing file returns sensible default.
        assert_eq!(load_hub_config_from_path(&path), HubConfig::default());

        let custom = HubConfig {
            url: "https://mac-mini.tail1234.ts.net".to_string(),
            token: Some("wz_test_token".to_string()),
            autostart_local: false,
            quick_capture_shortcut: "CommandOrControl+Alt+Space".to_string(),
            quick_find_shortcut: "CommandOrControl+Alt+K".to_string(),
            double_copy_enabled: true,
            device_name: "Mix room".to_owned(),
            accept_clipboard_handoffs: false,
            ui_zoom: 1.2,
            library_id: Some("01JXYZLIBRARYID".to_string()),
            library_name: Some("Home Studio".to_string()),
            keep_running_in_background: true,
            launch_at_login: true,
        };
        save_hub_config_to_path(&path, &custom).unwrap();
        assert_eq!(load_hub_config_from_path(&path), custom);

        // Legacy hub.json without newer fields must deserialize cleanly with defaults.
        std::fs::write(
            &path,
            r#"{"url":"http://127.0.0.1:7433","token":null,"autostart_local":true}"#,
        )
        .unwrap();
        let legacy = load_hub_config_from_path(&path);
        assert_eq!(legacy.quick_capture_shortcut, DEFAULT_QUICK_CAPTURE_SHORTCUT);
        assert_eq!(legacy.quick_find_shortcut, DEFAULT_QUICK_FIND_SHORTCUT);
        assert!(!legacy.double_copy_enabled);
        assert!(legacy.accept_clipboard_handoffs);
        assert!(!legacy.device_name.is_empty());
        assert_eq!(legacy.ui_zoom, DEFAULT_UI_ZOOM);
        assert_eq!(legacy.library_id, None);
        assert_eq!(legacy.library_name, None);
        assert!(!legacy.keep_running_in_background);
        assert!(!legacy.launch_at_login);

        // Alias + out-of-range zoom values clamp cleanly on load.
        std::fs::write(
            &path,
            r#"{"url":"http://127.0.0.1:7433","uiZoom":2.5,"libraryId":" lib_abc ","libraryName":" Studio ","keepRunningInBackground":true,"launchAtLogin":true}"#,
        )
        .unwrap();
        let aliased = load_hub_config_from_path(&path);
        assert_eq!(aliased.ui_zoom, MAX_UI_ZOOM);
        assert_eq!(aliased.library_id.as_deref(), Some("lib_abc"));
        assert_eq!(aliased.library_name.as_deref(), Some("Studio"));
        assert!(aliased.keep_running_in_background);
        assert!(aliased.launch_at_login);

        // Preserves library identity on same URL when omitted, clears stale identity on URL switch.
        let mut updated = aliased;
        apply_hub_config_update(
            &mut updated,
            "http://127.0.0.1:7433".into(),
            Some("tok".into()),
            true,
            None,
            None,
        );
        assert_eq!(updated.library_id.as_deref(), Some("lib_abc"));
        assert_eq!(updated.library_name.as_deref(), Some("Studio"));

        apply_hub_config_update(
            &mut updated,
            "https://other.ts.net".into(),
            Some("tok2".into()),
            false,
            None,
            None,
        );
        assert_eq!(updated.library_id, None);
        assert_eq!(updated.library_name, None);

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn clamp_ui_zoom_bounds_rounds_and_handles_non_finite() {
        assert_eq!(clamp_ui_zoom(0.1), MIN_UI_ZOOM);
        assert_eq!(clamp_ui_zoom(0.70), 0.70);
        assert_eq!(clamp_ui_zoom(1.0), 1.0);
        assert_eq!(clamp_ui_zoom(1.1 + 0.1), 1.2);
        assert_eq!(clamp_ui_zoom(1.156), 1.16);
        assert_eq!(clamp_ui_zoom(2.5), MAX_UI_ZOOM);
        assert_eq!(clamp_ui_zoom(f64::NAN), DEFAULT_UI_ZOOM);
        assert_eq!(clamp_ui_zoom(f64::INFINITY), DEFAULT_UI_ZOOM);
        assert_eq!(clamp_ui_zoom(f64::NEG_INFINITY), DEFAULT_UI_ZOOM);
    }

    async fn probe_response(
        code: u16,
        body: &'static str,
    ) -> Result<Option<HealthResponse>, String> {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

        let server = tokio::spawn(async move {
            let (mut sock, _) = listener.accept().await.unwrap();
            let mut req_buf = [0u8; 1024];
            let _ = sock.read(&mut req_buf).await;
            let resp = format!(
                "HTTP/1.1 {code} Status\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            sock.write_all(resp.as_bytes()).await.unwrap();
        });

        let client = &HubManager::new().local_client;
        let health = probe_hub_health(client, &format!("http://{addr}")).await;
        server.await.unwrap();
        health
    }

    #[tokio::test]
    async fn probe_hub_health_parses_identity_from_live_endpoint() {
        let body = r#"{"ok":true,"version":"0.2.0","server_role":"desktop","library_id":"lib"}"#;
        let health = probe_response(200, body).await.unwrap().unwrap();

        assert_eq!(health.version.as_deref(), Some("0.2.0"));
        assert_eq!(health.server_role.as_deref(), Some("desktop"));
        assert_eq!(health.library_id.as_deref(), Some("lib"));
    }

    #[tokio::test]
    async fn failed_health_does_not_mean_a_free_port() {
        for (status, body) in [
            (200, "not JSON"),
            (200, r#"{"version":"0.2.0"}"#),
            (200, r#"{"ok":false}"#),
            (302, r#"{"ok":true}"#),
            (503, r#"{"ok":true}"#),
        ] {
            assert!(probe_response(status, body).await.is_err());
        }
        let address = std::net::TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap();
        assert_eq!(
            probe_hub_health(
                &HubManager::new().local_client,
                &format!("http://{address}")
            )
            .await,
            Ok(None)
        );
    }

    #[test]
    fn only_an_older_desktop_hub_at_the_local_library_is_an_upgrade_candidate() {
        let mut health = HealthResponse {
            ok: true,
            version: Some("v0.2.0".into()),
            server_role: Some("desktop".into()),
            library_id: Some("lib".into()),
            relocated_to: None,
        };
        let eligible = |health: &HealthResponse| {
            health.upgrade_candidate(DEFAULT_HUB_URL, Some("lib"), "0.4.4")
        };
        assert!(eligible(&health));
        for url in [
            "http://192.168.1.2:7433",
            "http://127.0.0.1:8743",
            "http://127.0.0.1:7433/proxy",
        ] {
            assert!(!health.upgrade_candidate(url, None, "0.4.4"));
        }
        assert!(!health.upgrade_candidate(DEFAULT_HUB_URL, Some("another"), "0.4.4"));
        assert!(!health.upgrade_candidate(DEFAULT_HUB_URL, None, "dev"));
        for version in ["0.4.4+other", "0.10.0", "0.4.10", "dev", "0.2", "0.2.0-01"] {
            health.version = Some(version.into());
            assert!(!eligible(&health), "{version}");
        }
        health.version = Some("0.4.4-rc.1".into());
        assert!(eligible(&health));
        health.relocated_to = Some("https://new-hub".into());
        assert!(!eligible(&health));
        health.relocated_to = None;
        health.library_id = None;
        assert!(!eligible(&health));
        health.library_id = Some("lib".into());
        for role in [
            None,
            Some("nas"),
            Some("standalone"),
            Some("docker"),
            Some(""),
        ] {
            health.server_role = role.map(str::to_owned);
            assert!(!eligible(&health));
        }
        let status =
            LocalHubStatus::from_probe(DEFAULT_HUB_URL, None, None, false, Ok(Some(health)));
        assert!(status.reachable && !status.running_managed && status.error.is_none());
        assert!(status.warning.unwrap().contains("wzyrmd"));
    }

    #[tokio::test]
    async fn stalled_or_reset_listener_is_not_treated_as_free_port_and_hides_raw_reqwest_errors() {
        use tokio::net::TcpListener;

        let hub = HubManager::new();

        // 1. Listener accepts TCP and never replies: request timeout fires AFTER connect,
        // so it must NOT be mistaken for a free port and must NOT leak reqwest internals.
        let stalled = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let stalled_addr = stalled.local_addr().unwrap();
        let stalled_task = tokio::spawn(async move {
            let (_sock, _) = stalled.accept().await.unwrap();
            tokio::time::sleep(Duration::from_secs(2)).await;
        });
        let err = probe_hub_health_with_timeout(
            &hub.local_client,
            &format!("http://{stalled_addr}"),
            Duration::from_millis(750),
        )
        .await
        .unwrap_err();
        stalled_task.abort();
        assert!(
            err.contains("did not respond in time"),
            "unexpected stalled error: {err}"
        );
        assert!(
            !err.contains("error sending request"),
            "leaked raw reqwest error: {err}"
        );

        // 2. Listener accepts TCP and immediately closes without sending HTTP headers.
        let reset = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let reset_addr = reset.local_addr().unwrap();
        let reset_task = tokio::spawn(async move {
            let (sock, _) = reset.accept().await.unwrap();
            drop(sock);
        });
        let err = probe_hub_health(&hub.local_client, &format!("http://{reset_addr}"))
            .await
            .unwrap_err();
        reset_task.await.unwrap();
        assert!(
            err.contains("closed the connection"),
            "unexpected reset error: {err}"
        );
        assert!(
            !err.contains("error sending request"),
            "leaked raw reqwest error: {err}"
        );
    }

    #[tokio::test]
    async fn connect_timeout_reports_unreachable_without_leaking_reqwest_error() {
        // Connect timeout strictly below request timeout guarantees connector timeouts
        // (such as Windows' ~2s loopback SYN retries before WSAECONNREFUSED) classify
        // as is_connect() -> Ok(None) rather than a raw request timeout error.
        let client = reqwest::Client::builder()
            .no_proxy()
            .connect_timeout(Duration::from_millis(40))
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .unwrap();
        let started = Instant::now();
        let res = probe_hub_health_with_timeout(
            &client,
            "http://192.0.2.1:7433",
            Duration::from_millis(1500),
        )
        .await;
        assert_eq!(res, Ok(None));
        assert!(
            started.elapsed() < Duration::from_millis(1000),
            "connect timeout should abort well before request timeout"
        );
    }

    #[cfg(unix)]
    fn write_test_script(dir: &Path, name: &str, body: &str) -> PathBuf {
        use std::os::unix::fs::PermissionsExt;
        std::fs::create_dir_all(dir).unwrap();
        let path = dir.join(name);
        std::fs::write(&path, format!("#!/bin/sh\n{body}\n")).unwrap();
        let mut perms = std::fs::metadata(&path).unwrap().permissions();
        perms.set_mode(0o755);
        std::fs::set_permissions(&path, perms).unwrap();
        path
    }

    #[cfg(unix)]
    #[tokio::test]
    async fn connect_or_start_waits_for_slow_cold_start_and_reuses_managed_child() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let dir = std::env::temp_dir().join(format!(
            "wzyrm-slow-start-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        let script = write_test_script(
            &dir,
            "fake-wzyrmd",
            "trap 'exit 0' TERM\nwhile sleep 1; do :; done",
        );
        let log_path = dir.join("wzyrmd.log");

        // Reserve an ephemeral free port, then release it so pre-launch probe sees closed port.
        let addr = std::net::TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap();
        let url = format!("http://{addr}");
        let cfg = HubConfig {
            url: url.clone(),
            ..HubConfig::default()
        };

        let hub = HubManager::new();

        // First call: very short timeout expires while child is still booting -> stays managed,
        // reports calm startup-timeout copy (never raw reqwest text).
        let first = connect_or_start_with_timeout(
            &hub,
            &cfg,
            Some(script.clone()),
            Some(log_path.clone()),
            Duration::from_millis(120),
        )
        .await
        .unwrap();
        assert!(!first.reachable);
        assert!(first.running_managed);
        assert_eq!(first.log_path.as_deref(), log_path.to_str());
        let first_err = first.error.as_deref().unwrap_or_default();
        assert!(
            first_err.contains("taking longer than expected"),
            "unexpected timeout message: {first_err}"
        );
        assert!(!first_err.contains("error sending request"));

        let first_pid = hub.child.lock().unwrap().as_ref().unwrap().child.id();

        // Simulate delayed daemon bind (e.g. after Windows Defender scan finishes).
        let server = tokio::spawn(async move {
            tokio::time::sleep(Duration::from_millis(120)).await;
            let listener = TcpListener::bind(addr).await.unwrap();
            let (mut sock, _) = listener.accept().await.unwrap();
            let mut req_buf = [0u8; 1024];
            let _ = sock.read(&mut req_buf).await;
            let body = r#"{"ok":true,"version":"0.4.8","server_role":"desktop","library_id":"lib_cold"}"#;
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            sock.write_all(resp.as_bytes()).await.unwrap();
        });

        // Second call while child is already running must wait for the existing child without
        // spawning a duplicate process, and return reachable once health responds.
        let second = connect_or_start_with_timeout(
            &hub,
            &cfg,
            Some(script),
            Some(log_path),
            Duration::from_secs(3),
        )
        .await
        .unwrap();
        server.await.unwrap();
        assert!(second.reachable, "expected reachable: {second:?}");
        assert!(second.running_managed);
        assert_eq!(second.library_id.as_deref(), Some("lib_cold"));
        assert_eq!(second.error, None);
        assert_eq!(
            hub.child.lock().unwrap().as_ref().unwrap().child.id(),
            first_pid
        );

        let _ = hub.try_stop_managed();
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[cfg(unix)]
    #[tokio::test]
    async fn connect_or_start_fails_fast_with_fresh_log_diagnostics_on_early_exit() {
        let dir = std::env::temp_dir().join(format!(
            "wzyrm-early-exit-{}-{}",
            std::process::id(),
            std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        std::fs::create_dir_all(&dir).unwrap();
        let log_path = dir.join("wzyrmd.log");
        std::fs::write(&log_path, "2026/12/17 00:00:00 stale error from yesterday\n").unwrap();

        let addr = std::net::TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap();
        let cfg = HubConfig {
            url: format!("http://{addr}"),
            ..HubConfig::default()
        };
        let hub = HubManager::new();

        // 1. Windows-style port conflict stderr translates to plain English.
        let busy_script = write_test_script(
            &dir,
            "busy-wzyrmd",
            "echo '2026/12/18 14:19:11 listen 127.0.0.1:7433: bind: Only one usage of each socket address' >&2\nexit 1",
        );
        let started = Instant::now();
        let status = connect_or_start_with_timeout(
            &hub,
            &cfg,
            Some(busy_script),
            Some(log_path.clone()),
            Duration::from_secs(10),
        )
        .await
        .unwrap();
        assert!(started.elapsed() < Duration::from_secs(2));
        assert!(!status.reachable && !status.running_managed);
        let err = status.error.as_deref().unwrap_or_default();
        assert!(
            err.contains("Another app is already using"),
            "unexpected busy error: {err}"
        );
        assert!(!err.contains("stale error"));

        // 2. Generic startup error reports exit code + stripped stderr detail.
        let fail_script = write_test_script(
            &dir,
            "fail-wzyrmd",
            "echo '2026/12/18 14:19:12 open db: disk I/O error' >&2\nexit 2",
        );
        let status = connect_or_start_with_timeout(
            &hub,
            &cfg,
            Some(fail_script),
            Some(log_path.clone()),
            Duration::from_secs(10),
        )
        .await
        .unwrap();
        assert!(!status.reachable && !status.running_managed);
        let err = status.error.as_deref().unwrap_or_default();
        assert!(err.contains("exit code 2"), "missing exit code: {err}");
        assert!(
            err.contains("open db: disk I/O error"),
            "missing stderr detail: {err}"
        );
        assert!(!err.contains("2026/12/18"));

        // 3. Silent crash does not leak previous launch logs.
        let silent_script = write_test_script(&dir, "silent-wzyrmd", "exit 3");
        let status = connect_or_start_with_timeout(
            &hub,
            &cfg,
            Some(silent_script),
            Some(log_path),
            Duration::from_secs(10),
        )
        .await
        .unwrap();
        let err = status.error.as_deref().unwrap_or_default();
        assert!(err.contains("exit code 3"), "missing exit code: {err}");
        assert!(!err.contains("disk I/O error"));
        assert!(!err.contains("stale error"));

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn windows_verbatim_prefix_and_go_log_timestamps_are_cleaned() {
        assert_eq!(
            strip_windows_verbatim_prefix(Path::new(r"\\?\C:\Program Files\wzyrm\wzyrmd.exe")),
            PathBuf::from(r"C:\Program Files\wzyrm\wzyrmd.exe")
        );
        assert_eq!(
            strip_windows_verbatim_prefix(Path::new(r"\\?\UNC\server\share\wzyrmd.exe")),
            PathBuf::from(r"\\?\UNC\server\share\wzyrmd.exe")
        );
        assert_eq!(
            strip_windows_verbatim_prefix(Path::new("/Applications/wzyrm.app/Contents/MacOS/wzyrmd")),
            PathBuf::from("/Applications/wzyrm.app/Contents/MacOS/wzyrmd")
        );
        assert_eq!(
            strip_go_log_timestamp("2026/12/18 14:19:11 open db: permission denied"),
            "open db: permission denied"
        );
        assert_eq!(strip_go_log_timestamp("plain error"), "plain error");
    }

    #[cfg(unix)]
    #[test]
    fn enriched_unix_path_appends_homebrew_and_deduplicates() {
        let minimal = std::ffi::OsStr::new("/usr/bin:/bin:/usr/sbin:/sbin");
        let enriched = enriched_unix_path(Some(minimal), Some(Path::new("/Users/tester")));
        let parts: Vec<PathBuf> = std::env::split_paths(&enriched).collect();
        assert_eq!(parts[0], PathBuf::from("/usr/bin"));
        assert!(parts.contains(&PathBuf::from("/opt/homebrew/bin")));
        assert!(parts.contains(&PathBuf::from("/usr/local/bin")));
        assert!(parts.contains(&PathBuf::from("/Users/tester/.local/bin")));

        let already = std::ffi::OsStr::new("/opt/homebrew/bin:/usr/bin:/usr/local/bin");
        let deduped = enriched_unix_path(Some(already), None);
        let deduped_parts: Vec<PathBuf> = std::env::split_paths(&deduped).collect();
        assert_eq!(
            deduped_parts
                .iter()
                .filter(|p| *p == &PathBuf::from("/opt/homebrew/bin"))
                .count(),
            1
        );
        assert_eq!(
            deduped_parts
                .iter()
                .filter(|p| *p == &PathBuf::from("/usr/local/bin"))
                .count(),
            1
        );
    }

    #[test]
    fn wzyrmd_search_prioritizes_bundled_sidecar_over_dev_and_path() {
        let mac_exe = Path::new("/Applications/wzyrm.app/Contents/MacOS/wzyrm");
        let path_env = std::ffi::OsStr::new("/usr/local/bin:/usr/bin");
        let mac_list = wzyrmd_search_candidates(
            None,
            Some(mac_exe),
            None,
            Some(Path::new("/Users/tester/wzyrm")),
            Some(Path::new("/Users/tester")),
            Some(path_env),
            "wzyrmd",
        );
        assert_eq!(
            mac_list[0],
            PathBuf::from("/Applications/wzyrm.app/Contents/MacOS/wzyrmd")
        );
        assert_eq!(
            mac_list[1],
            PathBuf::from("/Applications/wzyrm.app/Contents/MacOS/../Resources/wzyrmd")
        );

        let appimage_list = wzyrmd_search_candidates(
            None,
            Some(Path::new("/tmp/.mount_wzyrm/usr/bin/wzyrm")),
            Some(Path::new("/tmp/.mount_wzyrm")),
            Some(Path::new("/home/tester")),
            Some(Path::new("/home/tester")),
            Some(path_env),
            "wzyrmd",
        );
        let bundled_idx = appimage_list
            .iter()
            .position(|p| p == Path::new("/tmp/.mount_wzyrm/usr/bin/wzyrmd"))
            .unwrap();
        let path_idx = appimage_list
            .iter()
            .position(|p| p == Path::new("/usr/bin/wzyrmd"))
            .unwrap();
        assert!(bundled_idx < path_idx);

        let win_list = wzyrmd_search_candidates(
            None,
            Some(Path::new("C:/Program Files/wzyrm/wzyrm.exe")),
            None,
            None,
            None,
            Some(std::ffi::OsStr::new("C:/Windows/System32")),
            "wzyrmd.exe",
        );
        assert_eq!(
            win_list[0],
            PathBuf::from("C:/Program Files/wzyrm/wzyrmd.exe")
        );

        let override_list = wzyrmd_search_candidates(
            Some("/custom/wzyrmd"),
            Some(mac_exe),
            None,
            None,
            None,
            None,
            "wzyrmd",
        );
        assert_eq!(override_list[0], PathBuf::from("/custom/wzyrmd"));
    }
}
