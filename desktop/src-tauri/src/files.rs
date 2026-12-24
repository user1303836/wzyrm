use std::path::PathBuf;
use tauri::AppHandle;

const DEFAULT_PICKER_TITLE: &str = "Choose a folder";
const MAX_PICKER_TITLE_CHARS: usize = 120;

pub fn normalize_picker_title(title: Option<&str>) -> String {
    let cleaned: String = title
        .unwrap_or("")
        .chars()
        .filter(|c| !c.is_control())
        .collect();
    let trimmed = cleaned.trim();
    if trimmed.is_empty() {
        DEFAULT_PICKER_TITLE.to_string()
    } else {
        trimmed.chars().take(MAX_PICKER_TITLE_CHARS).collect()
    }
}

pub fn parse_picker_stdout(raw: &str) -> Option<String> {
    // Strip only a single process stdout line terminator; never trim folder whitespace.
    let stripped = raw
        .strip_suffix("\r\n")
        .or_else(|| raw.strip_suffix('\n'))
        .unwrap_or(raw);
    if stripped.is_empty() {
        None
    } else {
        Some(stripped.to_string())
    }
}

#[cfg(target_os = "macos")]
pub(crate) fn nsurl_to_path(url: &objc2_foundation::NSURL) -> Option<PathBuf> {
    use std::ffi::{CStr, OsStr};
    use std::os::unix::ffi::OsStrExt;

    if !url.isFileURL() {
        return None;
    }
    let ptr = url.fileSystemRepresentation();
    // Safety: NSURL.fileSystemRepresentation returns a NUL-terminated POSIX path valid for the autorelease pool.
    let bytes = unsafe { CStr::from_ptr(ptr.as_ptr()) }.to_bytes();
    if bytes.is_empty() {
        None
    } else {
        Some(PathBuf::from(OsStr::from_bytes(bytes)))
    }
}

pub async fn pick_folder_path(
    app: AppHandle,
    title: Option<String>,
) -> Result<Option<PathBuf>, String> {
    let safe_title = normalize_picker_title(title.as_deref());

    #[cfg(target_os = "macos")]
    {
        let (tx, rx) = tokio::sync::oneshot::channel::<Option<PathBuf>>();
        app.run_on_main_thread(move || {
            let selected = objc2::rc::autoreleasepool(|_| {
                // Safety: `run_on_main_thread` executes on AppKit's main thread.
                let mtm = unsafe { objc2::MainThreadMarker::new_unchecked() };
                let panel = objc2_app_kit::NSOpenPanel::openPanel(mtm);
                panel.setCanChooseFiles(false);
                panel.setCanChooseDirectories(true);
                panel.setCanCreateDirectories(true);
                panel.setAllowsMultipleSelection(false);
                let ns_title = objc2_foundation::NSString::from_str(&safe_title);
                panel.setTitle(Some(&ns_title));
                panel.setMessage(Some(&ns_title));
                let prompt = objc2_foundation::NSString::from_str("Choose");
                panel.setPrompt(Some(&prompt));

                if panel.runModal() == objc2_app_kit::NSModalResponseOK {
                    panel.URL().and_then(|url| nsurl_to_path(&url))
                } else {
                    None
                }
            });
            let _ = tx.send(selected);
        })
        .map_err(|e| format!("failed to open macOS folder picker: {e}"))?;

        rx.await
            .map_err(|_| "folder picker dispatch cancelled".to_string())
    }

    #[cfg(target_os = "windows")]
    {
        let _ = app;
        const PS_FOLDER_PICKER: &str = r#"
Add-Type -AssemblyName System.Windows.Forms
$d = New-Object System.Windows.Forms.FolderBrowserDialog
$d.Description = $env:WZYRM_PICKER_TITLE
$d.UseDescriptionForTitle = $true
$d.ShowNewFolderButton = $true
if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
    [Console]::OutputEncoding = [System.Text.Encoding]::UTF8
    [Console]::Write($d.SelectedPath)
}
"#;

        tokio::task::spawn_blocking(move || {
            use std::os::windows::process::CommandExt;
            use std::process::{Command, Stdio};

            const CREATE_NO_WINDOW: u32 = 0x0800_0000;
            let Ok(output) = Command::new("powershell")
                .args([
                    "-NoProfile",
                    "-NonInteractive",
                    "-STA",
                    "-Command",
                    PS_FOLDER_PICKER,
                ])
                .env("WZYRM_PICKER_TITLE", &safe_title)
                .creation_flags(CREATE_NO_WINDOW)
                .stdin(Stdio::null())
                .output()
            else {
                return Ok(None);
            };
            if !output.status.success() {
                return Ok(None);
            }
            let text = String::from_utf8_lossy(&output.stdout);
            Ok(parse_picker_stdout(&text).map(PathBuf::from))
        })
        .await
        .map_err(|e| format!("folder picker failed: {e}"))?
    }

    #[cfg(not(any(target_os = "macos", target_os = "windows")))]
    {
        let _ = app;
        tokio::task::spawn_blocking(move || {
            use std::process::{Command, Stdio};

            match Command::new("zenity")
                .args(["--file-selection", "--directory", "--title", &safe_title])
                .stdin(Stdio::null())
                .output()
            {
                Ok(out) => {
                    if out.status.success() {
                        return Ok(
                            parse_picker_stdout(&String::from_utf8_lossy(&out.stdout))
                                .map(PathBuf::from),
                        );
                    }
                    return Ok(None);
                }
                Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
                Err(_) => return Ok(None),
            }

            let home = std::env::var("HOME").unwrap_or_else(|_| "/".to_string());
            if let Ok(out) = Command::new("kdialog")
                .args(["--getexistingdirectory", &home, "--title", &safe_title])
                .stdin(Stdio::null())
                .output()
            {
                if out.status.success() {
                    return Ok(
                        parse_picker_stdout(&String::from_utf8_lossy(&out.stdout))
                            .map(PathBuf::from),
                    );
                }
            }

            Ok(None)
        })
        .await
        .map_err(|e| format!("folder picker failed: {e}"))?
    }
}

#[tauri::command]
pub async fn pick_folder(
    app: AppHandle,
    title: Option<String>,
) -> Result<Option<String>, String> {
    let Some(path) = pick_folder_path(app, title).await? else {
        return Ok(None);
    };
    path.into_os_string()
        .into_string()
        .map(Some)
        .map_err(|_| "Selected folder path is not valid UTF-8.".to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn normalize_picker_title_defaults_trims_and_strips_controls() {
        assert_eq!(normalize_picker_title(None), DEFAULT_PICKER_TITLE);
        assert_eq!(normalize_picker_title(Some("   ")), DEFAULT_PICKER_TITLE);
        assert_eq!(
            normalize_picker_title(Some("  Choose storage location\r\n\0 ")),
            "Choose storage location"
        );
        let huge = "a".repeat(200);
        assert_eq!(normalize_picker_title(Some(&huge)).len(), MAX_PICKER_TITLE_CHARS);
    }

    #[test]
    fn parse_picker_stdout_preserves_folder_whitespace_and_strips_single_newline() {
        assert_eq!(parse_picker_stdout(""), None);
        assert_eq!(parse_picker_stdout("\n"), None);
        assert_eq!(parse_picker_stdout("\r\n"), None);
        assert_eq!(
            parse_picker_stdout("/Volumes/Home NAS/wzyrm\n").as_deref(),
            Some("/Volumes/Home NAS/wzyrm")
        );
        let distinct = [
            "/tmp/Mix",
            "/tmp/Mix ",
            "/tmp/Mix\u{00A0}",
            "/tmp/Mix\u{3000}",
            "/tmp/Mix\t",
        ];
        let parsed: std::collections::HashSet<String> = distinct
            .iter()
            .map(|p| parse_picker_stdout(&format!("{p}\n")).unwrap())
            .collect();
        assert_eq!(parsed.len(), 5);
        for expected in distinct {
            assert!(parsed.contains(expected), "lost distinct path {expected:?}");
        }
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn nsurl_filesystem_representation_keeps_whitespace_distinct_folders() {
        let distinct = [
            "/tmp/Mix",
            "/tmp/Mix ",
            "/tmp/Mix\u{00A0}",
            "/tmp/Mix\u{3000}",
            "/tmp/Mix\t",
        ];
        let resolved: std::collections::HashSet<PathBuf> = distinct
            .iter()
            .map(|raw| {
                let url = objc2_foundation::NSURL::from_file_path(raw).unwrap();
                nsurl_to_path(&url).unwrap()
            })
            .collect();
        assert_eq!(resolved.len(), 5);
        for expected in distinct {
            assert!(resolved.contains(&PathBuf::from(expected)));
        }
    }
}
