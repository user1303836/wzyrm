use std::fs::OpenOptions;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Manager, State};
use url::Url;

use crate::AppState;

pub const DEFAULT_HUB_URL: &str = "http://127.0.0.1:7433";
pub const DEFAULT_QUICK_CAPTURE_SHORTCUT: &str = "CommandOrControl+Shift+Space";
pub const DEFAULT_QUICK_FIND_SHORTCUT: &str = "CommandOrControl+Shift+K";
pub const DEFAULT_UI_ZOOM: f64 = 1.0;
pub const MIN_UI_ZOOM: f64 = 0.70;
pub const MAX_UI_ZOOM: f64 = 1.50;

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
    pub version: Option<String>,
    pub error: Option<String>,
}

#[derive(Debug, Deserialize)]
struct HealthResponse {
    ok: Option<bool>,
    version: Option<String>,
}

/// Manages an optional desktop-spawned local `wzyrmd` child process so users
/// running in "This computer is my hub" mode get 1-click startup and clean
/// shutdown when the desktop app exits.
pub struct HubManager {
    child: Mutex<Option<Child>>,
    pub(crate) start_lock: tokio::sync::Mutex<()>,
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
            start_lock: tokio::sync::Mutex::new(()),
        }
    }

    pub fn is_running_managed(&self) -> bool {
        let mut guard = match self.child.lock() {
            Ok(g) => g,
            Err(_) => return false,
        };
        if let Some(child) = guard.as_mut() {
            match child.try_wait() {
                Ok(None) | Err(_) => return true,
                Ok(Some(_)) => {
                    *guard = None;
                    return false;
                }
            }
        }
        false
    }

    pub fn set_child(&self, new_child: Child) {
        self.stop_managed();
        if let Ok(mut guard) = self.child.lock() {
            *guard = Some(new_child);
        }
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
        let Some(child) = guard.as_mut() else {
            return Ok(false);
        };
        if child.try_wait()?.is_some() {
            *guard = None;
            return Ok(false);
        }

        #[cfg(unix)]
        {
            let _ = Command::new("/bin/kill")
                .args(["-TERM", &child.id().to_string()])
                .stdin(Stdio::null())
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status();

            let deadline = Instant::now() + Duration::from_secs(3);
            while Instant::now() < deadline {
                if child.try_wait()?.is_some() {
                    *guard = None;
                    return Ok(true);
                }
                std::thread::sleep(Duration::from_millis(50));
            }
        }

        child.kill()?;
        child.wait()?;
        *guard = None;
        Ok(true)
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

pub fn find_wzyrmd_binary() -> Option<PathBuf> {
    #[cfg(target_os = "windows")]
    let bin_name = "wzyrmd.exe";
    #[cfg(not(target_os = "windows"))]
    let bin_name = "wzyrmd";

    let explicit = std::env::var("WZYRM_DAEMON_BIN").ok();
    let exe = std::env::current_exe().ok();
    let appdir = std::env::var_os("APPDIR").map(PathBuf::from);
    let cwd = std::env::current_dir().ok();
    let home = std::env::var_os("HOME").map(PathBuf::from);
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
            return Some(std::fs::canonicalize(&candidate).unwrap_or(candidate));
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

async fn probe_hub_health(
    client: &reqwest::Client,
    hub_url: &str,
) -> (bool, Option<String>, Option<String>) {
    let base = normalize_hub_url(hub_url);
    let health_url = format!("{base}/api/v1/health");
    let res = client
        .get(&health_url)
        .timeout(Duration::from_millis(1500))
        .send()
        .await;

    match res {
        Ok(resp) if resp.status().is_success() => {
            let parsed = resp.json::<HealthResponse>().await.ok();
            let ok = parsed.as_ref().and_then(|p| p.ok).unwrap_or(true);
            let version = parsed.and_then(|p| p.version);
            if ok {
                (true, version, None)
            } else {
                (false, version, Some("hub health check returned ok=false".to_string()))
            }
        }
        Ok(resp) => (
            false,
            None,
            Some(format!("hub returned HTTP {}", resp.status())),
        ),
        Err(e) => (false, None, Some(e.to_string())),
    }
}

/// Return the persisted desktop hub configuration (`url`, `token`, `autostart_local`).
#[tauri::command]
pub fn get_hub_config(app: AppHandle) -> Result<HubConfig, String> {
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

/// Probe whether the configured hub is reachable, whether a desktop-managed
/// `wzyrmd` process is currently running, and whether a local `wzyrmd` binary
/// was found on disk.
#[tauri::command]
pub async fn check_local_hub(
    app: AppHandle,
    state: State<'_, AppState>,
) -> Result<LocalHubStatus, String> {
    let cfg = load_hub_config(&app);
    let (reachable, version, error) = probe_hub_health(&state.http_client, &cfg.url).await;
    let binary_path = find_wzyrmd_binary().map(|p| p.to_string_lossy().into_owned());
    let running_managed = state.hub.is_running_managed();

    Ok(LocalHubStatus {
        reachable,
        running_managed,
        url: cfg.url,
        binary_path,
        version,
        error: if reachable { None } else { error },
    })
}

/// Start a local `wzyrmd` process if not already reachable. Safely avoids
/// spawning duplicates when an external or already-running hub answers on
/// `/api/v1/health`.
pub async fn ensure_local_hub_running(app: &AppHandle) -> Result<LocalHubStatus, String> {
    let state = app.state::<AppState>();
    // Serialize concurrent autostart + manual start calls so two daemons never race on port bind.
    let _start_guard = state.hub.start_lock.lock().await;
    let cfg = load_hub_config(app);
    let target_url = local_hub_url(&cfg.url);

    let binary = find_wzyrmd_binary();
    let binary_str = binary.as_ref().map(|p| p.to_string_lossy().into_owned());

    // Already reachable? Do not spawn a duplicate daemon.
    let (already_up, version, _) = probe_hub_health(&state.http_client, &target_url).await;
    if already_up {
        return Ok(LocalHubStatus {
            reachable: true,
            running_managed: state.hub.is_running_managed(),
            url: target_url,
            binary_path: binary_str,
            version,
            error: None,
        });
    }

    let Some(bin_path) = binary else {
        return Ok(LocalHubStatus {
            reachable: false,
            running_managed: false,
            url: target_url,
            binary_path: None,
            version: None,
            error: Some(
                "Could not find the wzyrmd binary next to the app, in ../bin/wzyrmd, or on PATH."
                    .to_string(),
            ),
        });
    };

    let mut cmd = Command::new(&bin_path);
    let listen = extract_listen_addr(&target_url).ok_or("Invalid local hub address")?;
    cmd.arg("--listen").arg(listen);

    // macOS GUI launches inherit a stripped PATH lacking Homebrew/user bins needed by yt-dlp/ffmpeg.
    #[cfg(target_os = "macos")]
    {
        let current = std::env::var_os("PATH");
        let home = std::env::var_os("HOME").map(PathBuf::from);
        cmd.env("PATH", enriched_unix_path(current.as_deref(), home.as_deref()));
    }

    // Redirect daemon output to a log file so stdout/stderr pipes never block.
    let log_stdio = app
        .path()
        .app_log_dir()
        .ok()
        .and_then(|dir| {
            std::fs::create_dir_all(&dir).ok()?;
            OpenOptions::new()
                .create(true)
                .append(true)
                .open(dir.join("wzyrmd.log"))
                .ok()
        });

    cmd.stdin(Stdio::null());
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

    let child = cmd
        .spawn()
        .map_err(|e| format!("failed to spawn wzyrmd at '{}': {e}", bin_path.display()))?;
    state.hub.set_child(child);

    // Poll /api/v1/health up to ~6 seconds until wzyrmd is ready.
    let deadline = Instant::now() + Duration::from_secs(6);
    let mut delay = Duration::from_millis(10);
    let mut last_err = None;
    while Instant::now() < deadline {
        if !state.hub.is_running_managed() {
            return Ok(LocalHubStatus {
                reachable: false,
                running_managed: false,
                url: target_url,
                binary_path: binary_str,
                version: None,
                error: Some("wzyrmd exited unexpectedly during startup; check app logs.".to_string()),
            });
        }

        let (ok, ver, err) = probe_hub_health(&state.http_client, &target_url).await;
        if ok {
            return Ok(LocalHubStatus {
                reachable: true,
                running_managed: state.hub.is_running_managed(),
                url: target_url,
                binary_path: binary_str,
                version: ver,
                error: None,
            });
        }
        last_err = err;
        tokio::time::sleep(delay).await;
        delay = (delay + delay / 2).min(Duration::from_millis(150));
    }

    Ok(LocalHubStatus {
        reachable: false,
        running_managed: state.hub.is_running_managed(),
        url: target_url,
        binary_path: binary_str,
        version: None,
        error: Some(
            last_err.unwrap_or_else(|| "timed out waiting for local wzyrmd to start".to_string()),
        ),
    })
}

/// Start the local `wzyrmd` hub daemon if not already running.
#[tauri::command]
pub async fn start_local_hub(app: AppHandle) -> Result<LocalHubStatus, String> {
    ensure_local_hub_running(&app).await
}

/// Gracefully stop the desktop-managed `wzyrmd` daemon if running.
#[tauri::command]
pub fn stop_local_hub(state: State<'_, AppState>) -> Result<(), String> {
    state.hub.stop_managed();
    Ok(())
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
        let mut child = Command::new("/bin/sh")
            .args(["-c", "trap 'printf flushed; exit 0' TERM; printf ready; read -r wait"])
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .unwrap();
        let mut output = child.stdout.take().unwrap();
        hub.set_child(child);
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

    #[tokio::test]
    async fn probe_hub_health_parses_version_from_live_endpoint() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        use tokio::net::TcpListener;

        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();

        let server = tokio::spawn(async move {
            let (mut sock, _) = listener.accept().await.unwrap();
            let mut req_buf = [0u8; 1024];
            let _ = sock.read(&mut req_buf).await;
            let body = r#"{"ok":true,"version":"0.1.0"}"#;
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            sock.write_all(resp.as_bytes()).await.unwrap();
        });

        let client = reqwest::Client::new();
        let (reachable, version, err) = probe_hub_health(&client, &format!("http://{addr}")).await;
        server.await.unwrap();

        assert!(reachable);
        assert_eq!(version.as_deref(), Some("0.1.0"));
        assert!(err.is_none());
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
