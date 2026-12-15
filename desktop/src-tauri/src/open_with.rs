use std::path::Path;

use serde::Serialize;
use tauri::{AppHandle, State};

use crate::drag::{drag_cache_root, OriginalAttachment};
use crate::hub::load_hub_config;
use crate::AppState;

#[derive(Debug, Serialize)]
pub struct InstalledApp {
    name: String,
    path: String,
    bundle_id: Option<String>,
    is_default: bool,
}

#[cfg(target_os = "macos")]
fn handlers(filename: &str, mime: Option<&str>, local: Option<&Path>) -> Vec<InstalledApp> {
    use objc2_app_kit::NSWorkspace;
    use objc2_foundation::{NSBundle, NSFileManager, NSString, NSURL};
    use objc2_uniform_type_identifiers::UTType;

    objc2::rc::autoreleasepool(|_| {
        let workspace = NSWorkspace::sharedWorkspace();
        let extension = Path::new(filename).extension().and_then(|s| s.to_str());
        let content_type = extension
            .and_then(|ext| UTType::typeWithFilenameExtension(&NSString::from_str(ext)))
            .filter(|ty| !ty.isDynamic())
            .or_else(|| mime.and_then(|m| UTType::typeWithMIMEType(&NSString::from_str(m))));
        let local = local.filter(|p| p.is_absolute() && p.is_file());
        let (default, urls) = if let Some(path) = local.and_then(Path::to_str) {
            let url = NSURL::fileURLWithPath(&NSString::from_str(path));
            (
                workspace.URLForApplicationToOpenURL(&url),
                workspace.URLsForApplicationsToOpenURL(&url),
            )
        } else if let Some(ty) = content_type {
            (
                workspace.URLForApplicationToOpenContentType(&ty),
                workspace.URLsForApplicationsToOpenContentType(&ty),
            )
        } else {
            return Vec::new();
        };
        let files = NSFileManager::defaultManager();
        let mut apps = Vec::new();
        let mut seen = std::collections::HashSet::new();
        for (url, is_default) in default
            .into_iter()
            .map(|u| (u, true))
            .chain(urls.iter().map(|u| (u, false)))
        {
            let Some(path) = url.path() else { continue };
            let Some(bundle) = NSBundle::bundleWithURL(&url) else {
                continue;
            };
            let Some(executable) = bundle.executablePath() else {
                continue;
            };
            let path_str = path.to_string();
            if !path_str.ends_with(".app")
                || !Path::new(&path_str).is_absolute()
                || !files.isExecutableFileAtPath(&executable)
            {
                continue;
            }
            let bundle_id = bundle.bundleIdentifier().map(|id| id.to_string());
            if !seen.insert(bundle_id.clone().unwrap_or_else(|| path_str.clone())) {
                continue;
            }
            apps.push(InstalledApp {
                name: files
                    .displayNameAtPath(&path)
                    .to_string()
                    .trim_end_matches(".app")
                    .to_owned(),
                path: path_str,
                bundle_id,
                is_default,
            });
        }
        apps
    })
}

#[cfg(target_os = "linux")]
fn handlers(_filename: &str, mime: Option<&str>, _local: Option<&Path>) -> Vec<InstalledApp> {
    use std::env;
    use std::path::PathBuf;
    use std::process::Command;

    let Some(mime) = mime.filter(|m| m.contains('/') && !m.starts_with('-') && m.len() < 256)
    else {
        return Vec::new();
    };
    let Ok(output) = Command::new("gio")
        .env("LC_ALL", "C")
        .args(["mime", mime])
        .output()
    else {
        return Vec::new();
    };
    if !output.status.success() {
        return Vec::new();
    }
    let home = env::var_os("XDG_DATA_HOME")
        .map(PathBuf::from)
        .or_else(|| env::var_os("HOME").map(|p| PathBuf::from(p).join(".local/share")));
    let dirs = env::var_os("XDG_DATA_DIRS").unwrap_or_else(|| "/usr/local/share:/usr/share".into());
    let roots: Vec<_> = home
        .into_iter()
        .chain(env::split_paths(&dirs))
        .filter(|p| p.is_absolute())
        .map(|p| p.join("applications"))
        .collect();
    desktop_handlers(&String::from_utf8_lossy(&output.stdout), &roots)
}

#[cfg(any(target_os = "linux", test))]
fn desktop_handlers(output: &str, roots: &[std::path::PathBuf]) -> Vec<InstalledApp> {
    let mut seen = std::collections::HashSet::new();
    output
        .lines()
        .filter_map(|line| {
            let is_default = line.starts_with("Default application");
            let id = if is_default {
                line.rsplit_once(": ")?.1
            } else {
                line.trim()
            };
            if !id.ends_with(".desktop")
                || id.contains(['/', '\\'])
                || id.chars().any(char::is_control)
                || !seen.insert(id)
            {
                return None;
            }
            let path = roots
                .iter()
                .map(|root| root.join(id))
                .find(|p| p.is_file())?;
            let entry = std::fs::read_to_string(&path).ok()?;
            let name = entry
                .lines()
                .skip_while(|l| l.trim() != "[Desktop Entry]")
                .skip(1)
                .take_while(|l| !l.starts_with('['))
                .find_map(|l| l.strip_prefix("Name="))?
                .trim();
            if name.is_empty() {
                return None;
            }
            Some(InstalledApp {
                name: name.to_owned(),
                path: path.to_str()?.to_owned(),
                bundle_id: Some(id.to_owned()),
                is_default,
            })
        })
        .collect()
}

#[cfg(not(any(target_os = "linux", target_os = "macos")))]
fn handlers(_: &str, _: Option<&str>, _: Option<&Path>) -> Vec<InstalledApp> {
    Vec::new()
}

#[tauri::command]
pub async fn list_open_with_apps(
    filename: String,
    mime_type: Option<String>,
    local_path: Option<String>,
) -> Result<Vec<InstalledApp>, String> {
    let query = tokio::task::spawn_blocking(move || {
        let mut apps = handlers(
            &filename,
            mime_type.as_deref(),
            local_path.as_deref().map(Path::new),
        );
        apps.sort_by_cached_key(|a| (!a.is_default, a.name.to_lowercase()));
        if apps.is_empty() {
            apps.push(InstalledApp {
                name: "System Default".into(),
                path: String::new(),
                bundle_id: None,
                is_default: true,
            });
        }
        apps
    });
    tokio::time::timeout(std::time::Duration::from_secs(4), query)
        .await
        .map_err(|_| "Application search timed out.".to_string())?
        .map_err(|e| e.to_string())
}

fn validate_app(path: &str, apps: &[InstalledApp]) -> Result<(), String> {
    let file = Path::new(path);
    if file.is_absolute()
        && !path.chars().any(char::is_control)
        && apps.iter().any(|app| app.path == path)
        && ((cfg!(target_os = "macos") && path.ends_with(".app") && file.is_dir())
            || (cfg!(target_os = "linux") && path.ends_with(".desktop") && file.is_file()))
    {
        Ok(())
    } else {
        Err("Choose an installed app for this file type.".into())
    }
}

#[cfg(target_os = "windows")]
fn launch(path: &Path, _: Option<&str>) -> Result<(), String> {
    crate::links::shell_open(path.as_os_str())
}

#[cfg(not(target_os = "windows"))]
fn launch(path: &Path, app: Option<&str>) -> Result<(), String> {
    use std::process::Command;
    #[cfg(target_os = "macos")]
    let mut command = {
        let mut cmd = Command::new("open");
        if let Some(app) = app {
            cmd.arg("-a").arg(app);
        }
        cmd.arg("--");
        cmd
    };
    #[cfg(not(target_os = "macos"))]
    let mut command = if let Some(app) = app {
        let mut cmd = Command::new("gio");
        cmd.arg("launch").arg(app);
        cmd
    } else {
        Command::new("xdg-open")
    };
    let status = command.arg(path).status().map_err(|e| e.to_string())?;
    if !status.success() {
        return Err("The app could not open this file.".into());
    }
    Ok(())
}

#[tauri::command]
pub async fn open_attachment_with(
    app: AppHandle,
    state: State<'_, AppState>,
    attachment: OriginalAttachment,
    app_path: Option<String>,
    open_original: Option<bool>,
) -> Result<(), String> {
    let hub = load_hub_config(&app);
    let original = attachment.storage_mode == "linked" && crate::hub::is_loopback_url(&hub.url);
    if open_original.is_some_and(|expected| expected != original) {
        return Err("The hub changed. Reopen the file menu and try again.".into());
    }
    let file = attachment
        .materialize(&state.http_client, &hub, &drag_cache_root(&app)?, None)
        .await?;
    if let Some(path) = app_path.as_deref() {
        let local = if original {
            file.to_str().map(String::from)
        } else {
            None
        };
        let apps =
            list_open_with_apps(attachment.file.filename, attachment.mime_type, local).await?;
        validate_app(path, &apps)?;
    }
    tokio::task::spawn_blocking(move || launch(&file, app_path.as_deref()))
        .await
        .map_err(|e| e.to_string())?
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rejects_unregistered_apps_and_unsafe_attachments() {
        let path = std::env::current_exe().unwrap();
        for raw in [
            "../Preview.app",
            "-a",
            "open; echo unsafe",
            "/missing.app",
            path.to_str().unwrap(),
        ] {
            assert!(validate_app(raw, &[]).is_err());
        }
        for (id, url) in [
            ("..", "/api/v1/attachments/../content"),
            ("abc", "//other.test/abc"),
            ("abc", "/api/v1/attachments/xyz/content"),
        ] {
            let attachment: OriginalAttachment = serde_json::from_value(serde_json::json!({
                "filename": "frame.png", "id": id, "storage_mode":"managed", "content_url":url
            }))
            .unwrap();
            assert!(attachment.validate().is_err());
        }
    }

    #[test]
    fn gio_handlers_resolve_only_installed_entries_and_keep_the_default_once() {
        let root = std::env::temp_dir().join(format!("wzyrm-apps-{}", std::process::id()));
        std::fs::create_dir(&root).unwrap();
        let app = root.join("drawing.desktop");
        std::fs::write(&app, "[Desktop Entry]\nType=Application\nName=Drawing App\n[Desktop Action New]\nName=New Document").unwrap();
        let apps = desktop_handlers(
            "Default application for “image/png”: drawing.desktop\nRegistered applications:\n  drawing.desktop\n  missing.desktop\n  ../../drawing.desktop\n",
            std::slice::from_ref(&root));
        assert_eq!(apps.len(), 1);
        assert_eq!(apps[0].name, "Drawing App");
        assert_eq!(Path::new(&apps[0].path), app);
        assert!(apps[0].is_default);
        assert_eq!(apps[0].bundle_id.as_deref(), Some("drawing.desktop"));
        std::fs::remove_dir_all(root).unwrap();
    }

    #[cfg(target_os = "macos")]
    #[tokio::test]
    async fn launch_services_discovers_installed_editors_default_first() {
        let text = std::env::temp_dir().join(format!("wzyrm-local-{}.txt", std::process::id()));
        std::fs::write(&text, "Test file").unwrap();
        for (filename, mime, local) in [
            ("frame.png", None, None),
            ("notes.txt", None, None),
            ("untitled", Some("image/png".into()), None),
            ("notes.txt", None, Some(text.to_str().unwrap().to_owned())),
        ] {
            let apps = list_open_with_apps(filename.into(), mime, local)
                .await
                .unwrap();
            let mut seen = std::collections::HashSet::new();
            assert!(apps[0].is_default);
            for app in &apps {
                assert!(
                    app.path.ends_with(".app") && Path::new(&app.path).is_dir(),
                    "{app:?}"
                );
                assert!(seen.insert(app.bundle_id.as_ref().unwrap_or(&app.path)));
                validate_app(&app.path, &apps).unwrap();
            }
            assert_eq!(apps.iter().filter(|app| app.is_default).count(), 1);
        }
        std::fs::remove_file(text).unwrap();
    }
}
