use std::env::consts::{ARCH, OS};
use std::path::Path;
use std::time::{Duration, Instant};

use semver::Version;
use serde::{Deserialize, Serialize};
use tauri::utils::{config::BundleType, platform};
use tauri::{AppHandle, Emitter, Manager, State, WebviewWindow};
use tauri_plugin_updater::{Update, UpdaterExt};

use crate::{hub, AppState};

const CURRENT: &str = env!("CARGO_PKG_VERSION");
const RELEASES: &str = "https://github.com/user1303836/wzyrm/releases";
const LATEST: &str = "https://api.github.com/repos/user1303836/wzyrm/releases/latest";
const CHECK_TIMEOUT: Duration = Duration::from_secs(10);
const CHECK_ERROR: &str = "Couldn’t check GitHub for updates. Try again later.";
const INSTALL_ERROR: &str = "Couldn’t install the update. Try again or download the release.";
const BUSY: &str = "An update is already in progress.";

#[derive(Default)]
pub struct PendingUpdate {
    id: u32,
    update: Option<Update>,
}

#[derive(Serialize)]
pub struct UpdaterInfo {
    current_version: &'static str,
    platform: &'static str,
    arch: &'static str,
    can_install: bool,
    reason: Option<&'static str>,
}

fn install_reason(
    os: &str,
    arch: &str,
    exe: &Path,
    bundle: Option<BundleType>,
    appimage: bool,
    debug: bool,
) -> Option<&'static str> {
    let dev =
        Some("Development builds can check for updates. Install a release to update in the app.");
    if debug || exe.as_os_str().is_empty() {
        return dev;
    }
    match (os, arch) {
        ("macos", "aarch64" | "x86_64") => {
            let Some(dir) = exe.parent() else { return dev };
            if !dir.ends_with("Contents/MacOS")
                || dir.ancestors().nth(2).and_then(Path::extension).is_none_or(|ext| ext != "app")
            {
                return dev;
            }
            if exe.starts_with("/Volumes") || exe.components().any(|part| part.as_os_str() == "AppTranslocation") {
                return Some("Move wzyrm to Applications and reopen it to install updates.");
            }
            None
        }
        ("windows", "x86_64") if matches!(bundle, Some(BundleType::Nsis | BundleType::Msi)) => None,
        ("windows", "x86_64") => dev,
        ("linux", "x86_64") if appimage && bundle == Some(BundleType::AppImage) => None,
        ("linux", "x86_64") => Some("Use your package manager or download the new release. Only AppImage supports in-app updates."),
        _ => Some("Download the release for your platform to update."),
    }
}

#[tauri::command]
pub fn get_updater_info() -> UpdaterInfo {
    let exe = platform::current_exe().unwrap_or_default();
    let appimage = std::env::var_os("APPIMAGE").is_some_and(|path| Path::new(&path).is_file());
    let reason = install_reason(
        OS,
        ARCH,
        &exe,
        platform::bundle_type(),
        appimage,
        cfg!(debug_assertions),
    );
    UpdaterInfo {
        current_version: CURRENT,
        platform: OS,
        arch: ARCH,
        can_install: reason.is_none(),
        reason,
    }
}

#[derive(Serialize, Debug)]
#[serde(tag = "status", rename_all = "snake_case")]
pub enum UpdateStatus {
    UpToDate {
        current_version: &'static str,
    },
    Available {
        current_version: &'static str,
        version: String,
        pub_date: Option<String>,
        notes: Option<String>,
        release_url: String,
        can_install: bool,
        download_url: Option<String>,
        update_id: Option<u32>,
    },
}

#[derive(Deserialize)]
struct GithubRelease {
    tag_name: String,
    published_at: Option<String>,
    body: Option<String>,
}

pub(crate) fn parse_version(raw: &str) -> Result<Version, &'static str> {
    let raw = raw.trim();
    Version::parse(raw.strip_prefix('v').unwrap_or(raw)).map_err(|_| CHECK_ERROR)
}

fn release_status(
    release: GithubRelease,
    current: &'static str,
) -> Result<UpdateStatus, &'static str> {
    let version = parse_version(&release.tag_name)?;
    if !version.cmp_precedence(&parse_version(current)?).is_gt() {
        return Ok(UpdateStatus::UpToDate {
            current_version: current,
        });
    }
    Ok(UpdateStatus::Available {
        current_version: current,
        version: version.to_string(),
        pub_date: release.published_at,
        notes: release.body,
        release_url: format!("{RELEASES}/tag/{}", release.tag_name.trim()),
        can_install: false,
        download_url: None,
        update_id: None,
    })
}

async fn check_manifest(app: &AppHandle) -> tauri_plugin_updater::Result<Option<Update>> {
    let builder = app
        .updater_builder()
        .timeout(CHECK_TIMEOUT)
        .configure_client(|client| {
            client
                .https_only(true)
                .connect_timeout(CHECK_TIMEOUT)
                .read_timeout(Duration::from_secs(60))
        })
        .version_comparator(|current, release| release.version.cmp_precedence(&current).is_gt());
    #[cfg(windows)]
    let builder = {
        let app = app.clone();
        builder.on_before_exit(move || {
            // The Windows installer relaunches the app. install() exits the process.
            emit(&app, Progress::Restarting);
            app.cleanup_before_exit();
        })
    };
    builder.build()?.check().await
}

fn matches_asset(target: &str, version: &str, url: &str) -> bool {
    let suffix = match target {
        "darwin-aarch64" => "aarch64.app.tar.gz",
        "darwin-x86_64" => "x64.app.tar.gz",
        "windows-x86_64" => "x64-setup.exe",
        "windows-x86_64-msi" => "x64_en-US.msi",
        "linux-x86_64" => "amd64.AppImage",
        _ => return false,
    };
    url == format!("{RELEASES}/download/v{version}/wzyrm_{version}_{suffix}")
}

#[tauri::command]
pub async fn check_for_update(
    window: WebviewWindow,
    state: State<'_, AppState>,
) -> Result<UpdateStatus, &'static str> {
    if window.label() != "main" {
        return Err("Open Settings in the main window to check for updates.");
    }
    let mut pending = state.updater.try_lock().map_err(|_| BUSY)?;
    pending.update = None;
    if get_updater_info().can_install {
        let mut target = tauri_plugin_updater::target().unwrap_or_default();
        if platform::bundle_type() == Some(BundleType::Msi) {
            target.push_str("-msi");
        }
        match check_manifest(window.app_handle()).await {
            Ok(None) => {
                return Ok(UpdateStatus::UpToDate {
                    current_version: CURRENT,
                })
            }
            Ok(Some(update))
                if !update.signature.trim().is_empty()
                    && matches_asset(&target, &update.version, update.download_url.as_str()) =>
            {
                pending.id = pending.id.wrapping_add(1);
                let status = UpdateStatus::Available {
                    current_version: CURRENT,
                    version: update.version.clone(),
                    pub_date: update.raw_json["pub_date"].as_str().map(str::to_owned),
                    notes: update.body.clone(),
                    release_url: format!("{RELEASES}/tag/v{}", update.version),
                    can_install: true,
                    download_url: Some(update.download_url.to_string()),
                    update_id: Some(pending.id),
                };
                pending.update = Some(update);
                return Ok(status);
            }
            _ => {}
        }
    }
    let release = state
        .http_client
        .get(LATEST)
        .timeout(CHECK_TIMEOUT)
        .send()
        .await
        .and_then(reqwest::Response::error_for_status)
        .map_err(|_| CHECK_ERROR)?
        .json::<GithubRelease>()
        .await
        .map_err(|_| CHECK_ERROR)?;
    release_status(release, CURRENT)
}

#[derive(Clone, Serialize)]
#[serde(tag = "stage", rename_all = "snake_case")]
enum Progress {
    Downloading {
        downloaded_bytes: u64,
        total_bytes: Option<u64>,
        percent: Option<u8>,
    },
    Verifying,
    Installing,
    Restarting,
    Error {
        message: &'static str,
    },
}

fn progress(downloaded_bytes: u64, total: Option<u64>) -> Progress {
    let total_bytes = total.filter(|&size| size > 0);
    let percent =
        total_bytes.map(|size| ((downloaded_bytes as u128 * 100 / size as u128).min(100)) as u8);
    Progress::Downloading {
        downloaded_bytes,
        total_bytes,
        percent,
    }
}

fn emit(app: &AppHandle, progress: Progress) {
    let _ = app.emit_to("main", "wzyrm://update-progress", progress);
}

#[cfg(target_os = "macos")]
fn in_use(path: &Path) -> std::io::Result<bool> {
    use std::ffi::{c_char, c_int, c_void, CString};

    #[link(name = "proc")]
    unsafe extern "C" {
        fn proc_listpidspath(
            kind: u32,
            info: u32,
            path: *const c_char,
            flags: u32,
            buf: *mut c_void,
            size: c_int,
        ) -> c_int;
    }
    const PROC_ALL_PIDS: u32 = 1;
    const EXCLUDE_EVTONLY: u32 = 2;
    let path = CString::new(path.as_os_str().as_encoded_bytes())?;
    let mut pid = 0_i32;
    // One matching reference is enough. Never signal a process discovered by path.
    let count = unsafe {
        proc_listpidspath(
            PROC_ALL_PIDS,
            0,
            path.as_ptr(),
            EXCLUDE_EVTONLY,
            (&mut pid as *mut i32).cast(),
            size_of_val(&pid) as c_int,
        )
    };
    if count < 0 {
        Err(std::io::Error::last_os_error())
    } else {
        Ok(count > 0)
    }
}

#[cfg(target_os = "macos")]
fn check_bundled_hub() -> Result<(), &'static str> {
    let exe = platform::current_exe().map_err(|_| INSTALL_ERROR)?;
    let dir = exe.parent().ok_or(INSTALL_ERROR)?;
    for path in [dir.join("wzyrmd"), dir.join("../Resources/wzyrmd")] {
        if path.is_file() && in_use(&path).map_err(|_| INSTALL_ERROR)? {
            return Err(
                "Another process is using the hub inside this app. Close it and try again.",
            );
        }
    }
    Ok(())
}

async fn apply_update(app: &AppHandle, update: Update) -> Result<(), &'static str> {
    emit(app, progress(0, None));
    let mut downloaded = 0u64;
    let mut last = Instant::now();
    let bytes = update
        .download(
            |size, total| {
                downloaded += size as u64;
                if last.elapsed() >= Duration::from_millis(100) || Some(downloaded) == total {
                    emit(app, progress(downloaded, total));
                    last = Instant::now();
                }
            },
            || emit(app, Progress::Verifying),
        )
        .await
        .map_err(|error| match error {
            tauri_plugin_updater::Error::Network(_) | tauri_plugin_updater::Error::Reqwest(_) => {
                "Couldn’t download the update. Check your connection and try again."
            }
            _ => "Couldn’t verify the update. Nothing was installed.",
        })?;

    // download() verifies both the bytes and signed version. Block hub starts until relaunch.
    let state = app.state::<AppState>();
    let guard = state.hub.start_lock.lock().await;
    emit(app, Progress::Installing);
    let handle = app.clone();
    let stopped = tauri::async_runtime::spawn_blocking(move || {
        handle.state::<AppState>().hub.try_stop_managed()
    })
    .await
    .map_err(|_| INSTALL_ERROR)?
    .map_err(|_| "Couldn’t stop the local hub. Close wzyrm and try again.")?;
    let result = tauri::async_runtime::spawn_blocking(move || {
        #[cfg(target_os = "macos")]
        check_bundled_hub()?;
        update.install(bytes).map_err(|_| INSTALL_ERROR)
    })
    .await
    .unwrap_or(Err(INSTALL_ERROR));
    if let Err(error) = result {
        drop(guard);
        if stopped {
            let _ = hub::ensure_local_hub_running(app).await;
        }
        return Err(error);
    }
    emit(app, Progress::Restarting);
    app.restart()
}

#[tauri::command]
pub async fn install_update(
    window: WebviewWindow,
    state: State<'_, AppState>,
    update_id: u32,
) -> Result<(), &'static str> {
    if window.label() != "main" {
        return Err("Open Settings in the main window to install updates.");
    }
    let app = window.app_handle();
    let pending = state.updater.try_lock().map_err(|_| BUSY)?;
    let result = match &pending.update {
        Some(update) if pending.id == update_id && get_updater_info().can_install => {
            apply_update(app, update.clone()).await
        }
        _ => Err("Check for updates again before installing."),
    };
    if let Err(message) = result {
        emit(app, Progress::Error { message });
    }
    result
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::{json, to_value};

    #[test]
    fn semantic_precedence_ignores_build_metadata_and_compares_numeric_identifiers() {
        for (lower, higher) in [
            ("v0.3.1", "0.3.2"),
            ("0.3.9", "0.3.10"),
            ("1.0.0-rc.2", "1.0.0-rc.11"),
            ("1.0.0-rc.11", "v1.0.0"),
        ] {
            assert!(parse_version(higher)
                .unwrap()
                .cmp_precedence(&parse_version(lower).unwrap())
                .is_gt());
        }
        assert!(parse_version("v1.0.0+2")
            .unwrap()
            .cmp_precedence(&parse_version("1.0.0+1").unwrap())
            .is_eq());
        for invalid in [
            "dev",
            "v1.0",
            "vv1.0.0",
            "v01.2.3",
            "v1.0.0-02",
            "1.2.3/other",
        ] {
            assert!(parse_version(invalid).is_err());
        }
    }

    #[test]
    fn mac_install_requires_the_packaged_app_on_disk() {
        for arch in ["aarch64", "x86_64"] {
            let reason = |exe: &str, debug| {
                install_reason(
                    "macos",
                    arch,
                    Path::new(exe),
                    Some(BundleType::App),
                    false,
                    debug,
                )
            };
            let app = "/Applications/wzyrm.app/Contents/MacOS/wzyrm-desktop";
            assert!(reason(app, false).is_none());
            assert!(reason(app, true).is_some());
            for exe in [
                "",
                "/work/target/release/wzyrm",
                "/work/Contents/MacOS/wzyrm",
                "/work/wzyrm.app/Contents/Resources/wzyrm",
                "/Volumes/wzyrm/wzyrm.app/Contents/MacOS/wzyrm",
                "/tmp/AppTranslocation/abc/wzyrm.app/Contents/MacOS/wzyrm",
            ] {
                assert!(reason(exe, false).is_some(), "{exe}");
            }
        }
    }

    #[test]
    fn only_an_appimage_can_replace_itself_on_linux() {
        let reason = |kind, appimage| {
            install_reason(
                "linux",
                "x86_64",
                Path::new("/usr/bin/wzyrm"),
                kind,
                appimage,
                false,
            )
        };
        assert!(reason(Some(BundleType::AppImage), true).is_none());
        assert!(reason(Some(BundleType::AppImage), false).is_some());
        assert!(reason(Some(BundleType::Deb), true).is_some());
        assert!(reason(Some(BundleType::Deb), false).is_some());
        assert!(reason(None, true).is_some());
    }

    #[test]
    fn windows_requires_an_installer_build() {
        let reason = |kind, debug| {
            install_reason(
                "windows",
                "x86_64",
                Path::new("C:/wzyrm/wzyrm.exe"),
                kind,
                false,
                debug,
            )
        };
        assert!(reason(Some(BundleType::Nsis), false).is_none());
        assert!(reason(Some(BundleType::Msi), false).is_none());
        assert!(reason(Some(BundleType::Nsis), true).is_some());
        assert!(reason(None, false).is_some());
    }

    #[test]
    fn progress_handles_missing_zero_and_inaccurate_content_length() {
        assert_eq!(
            to_value(progress(24, Some(50))).unwrap(),
            json!({
                "stage": "downloading", "downloaded_bytes": 24, "total_bytes": 50, "percent": 48
            })
        );
        for total in [Some(0), None] {
            let event = to_value(progress(130, total)).unwrap();
            assert!(event["percent"].is_null());
            assert!(event["total_bytes"].is_null());
        }
        assert_eq!(
            to_value(progress(u64::MAX, Some(9))).unwrap()["percent"],
            100
        );
        assert_eq!(to_value(Progress::Verifying).unwrap()["stage"], "verifying");
    }

    #[test]
    fn github_fallback_is_informational_and_does_not_trust_supplied_links() {
        let release = serde_json::from_value(json!({
            "tag_name": "v0.3.2", "body": "New version", "published_at": "2026-12-15T18:00:00Z",
            "html_url": "https://example.com/", "assets": [{"browser_download_url": "https://example.com/installer"}]
        })).unwrap();
        assert_eq!(
            to_value(release_status(release, "0.3.1").unwrap()).unwrap(),
            json!({
                "status": "available", "version": "0.3.2", "current_version": "0.3.1",
                "pub_date": "2026-12-15T18:00:00Z", "notes": "New version",
                "release_url": "https://github.com/user1303836/wzyrm/releases/tag/v0.3.2",
                "can_install": false, "download_url": null, "update_id": null
            })
        );
        for tag in ["v0.3.1", "0.3.2-rc.1", "v0.3.2+build"] {
            let release = serde_json::from_value(json!({"tag_name":tag, "body":null})).unwrap();
            assert!(matches!(
                release_status(release, "0.3.2"),
                Ok(UpdateStatus::UpToDate { .. })
            ));
        }
        let malformed = serde_json::from_value(json!({"tag_name":"latest"})).unwrap();
        assert!(release_status(malformed, "0.3.2").is_err());
        assert!(serde_json::from_str::<GithubRelease>("{}").is_err());
    }

    #[test]
    fn download_is_bound_to_the_official_release_and_architecture() {
        for (target, suffix) in [
            ("darwin-aarch64", "aarch64.app.tar.gz"),
            ("darwin-x86_64", "x64.app.tar.gz"),
            ("linux-x86_64", "amd64.AppImage"),
            ("windows-x86_64", "x64-setup.exe"),
            ("windows-x86_64-msi", "x64_en-US.msi"),
        ] {
            let url = format!("{RELEASES}/download/v1.0.0/wzyrm_1.0.0_{suffix}");
            assert!(matches_asset(target, "1.0.0", &url));
            assert!(!matches_asset(target, "1.0.1", &url));
            assert!(!matches_asset(
                target,
                "1.0.0",
                &url.replace("github.com", "example.com")
            ));
            assert!(!matches_asset(target, "1.0.0", &format!("{url}.sig")));
        }
    }

    #[test]
    fn tauri_parses_the_config_and_release_manifest() {
        let config: serde_json::Value =
            serde_json::from_str(include_str!("../tauri.conf.json")).unwrap();
        let updater: tauri_plugin_updater::Config =
            serde_json::from_value(config["plugins"]["updater"].clone()).unwrap();
        assert!(updater.require_signed_version);
        assert!(!updater.allow_downgrades);
        assert_eq!(
            updater.endpoints[0].as_str(),
            format!("{RELEASES}/latest/download/latest.json")
        );
        let release: tauri_plugin_updater::RemoteRelease = serde_json::from_value(json!({
            "version": "0.3.2", "notes": "Update", "pub_date": "2026-12-15T18:00:00Z",
            "platforms": {"darwin-aarch64": {
                "signature": "fixture", "url": format!("{RELEASES}/download/v0.3.2/wzyrm_0.3.2_aarch64.app.tar.gz")
            }}
        })).unwrap();
        let target = "darwin-aarch64";
        assert!(matches_asset(
            target,
            "0.3.2",
            release.download_url(target).unwrap().as_str()
        ));
        assert!(release.download_url("darwin-x86_64").is_err());
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn bundle_guard_detects_a_running_executable_without_signalling_it() {
        assert!(in_use(&std::env::current_exe().unwrap()).unwrap());
        let path = std::env::temp_dir().join(format!("wzyrm-update-{}", std::process::id()));
        drop(std::fs::File::create_new(&path).unwrap());
        let used = in_use(&path).unwrap();
        std::fs::remove_file(path).unwrap();
        assert!(!used);
    }
}
