use std::path::{Path, PathBuf};

use serde::Serialize;
use sha2::{Digest, Sha256};
use tauri::AppHandle;

const DEFAULT_PICKER_TITLE: &str = "Choose a folder";
const DEFAULT_FILE_PICKER_TITLE: &str = "Choose one file";
const MAX_PICKER_TITLE_CHARS: usize = 120;
pub const MAX_TAKE_FILE_BYTES: u64 = 32 * 1024 * 1024;
const FILE_TOO_LARGE_ERROR: &str = "FILE_TOO_LARGE: Choose a file up to 32 MB.";
const DRAG_CACHE_FORBIDDEN_ERROR: &str = "Cannot put files inside the temporary drag cache.";

#[derive(Serialize, Debug, Clone, PartialEq, Eq)]
pub struct LocalFileDigest {
    pub display_name: String,
    pub size_bytes: u64,
    pub sha256: String,
}

#[derive(Serialize, Debug, Clone, PartialEq, Eq)]
pub struct PickedFolder {
    pub path: String,
    pub display_name: String,
}

fn normalize_picker_title_with_default(title: Option<&str>, default_title: &str) -> String {
    let cleaned: String = title
        .unwrap_or("")
        .chars()
        .filter(|c| !c.is_control())
        .collect();
    let trimmed = cleaned.trim();
    if trimmed.is_empty() {
        default_title.to_string()
    } else {
        trimmed.chars().take(MAX_PICKER_TITLE_CHARS).collect()
    }
}

pub fn normalize_picker_title(title: Option<&str>) -> String {
    normalize_picker_title_with_default(title, DEFAULT_PICKER_TITLE)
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

pub async fn pick_file_path(
    app: AppHandle,
    title: Option<String>,
) -> Result<Option<PathBuf>, String> {
    let safe_title = normalize_picker_title_with_default(title.as_deref(), DEFAULT_FILE_PICKER_TITLE);

    #[cfg(target_os = "macos")]
    {
        let (tx, rx) = tokio::sync::oneshot::channel::<Option<PathBuf>>();
        app.run_on_main_thread(move || {
            let selected = objc2::rc::autoreleasepool(|_| {
                // Safety: `run_on_main_thread` executes on AppKit's main thread.
                let mtm = unsafe { objc2::MainThreadMarker::new_unchecked() };
                let panel = objc2_app_kit::NSOpenPanel::openPanel(mtm);
                panel.setCanChooseFiles(true);
                panel.setCanChooseDirectories(false);
                panel.setCanCreateDirectories(false);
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
        .map_err(|e| format!("failed to open macOS file picker: {e}"))?;

        rx.await
            .map_err(|_| "file picker dispatch cancelled".to_string())
    }

    #[cfg(target_os = "windows")]
    {
        let _ = app;
        const PS_FILE_PICKER: &str = r#"
Add-Type -AssemblyName System.Windows.Forms
$d = New-Object System.Windows.Forms.OpenFileDialog
$d.Title = $env:WZYRM_PICKER_TITLE
$d.Multiselect = $false
$d.CheckFileExists = $true
if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
    [Console]::OutputEncoding = [System.Text.Encoding]::UTF8
    [Console]::Write($d.FileName)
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
                    PS_FILE_PICKER,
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
        .map_err(|e| format!("file picker failed: {e}"))?
    }

    #[cfg(not(any(target_os = "macos", target_os = "windows")))]
    {
        let _ = app;
        tokio::task::spawn_blocking(move || {
            use std::process::{Command, Stdio};

            match Command::new("zenity")
                .args(["--file-selection", "--title", &safe_title])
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
                .args(["--getopenfilename", &home, "--title", &safe_title])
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
        .map_err(|e| format!("file picker failed: {e}"))?
    }
}

fn hash_reader_bounded<R: std::io::Read>(
    reader: &mut R,
    display_name: String,
    max_bytes: u64,
) -> Result<LocalFileDigest, String> {
    let mut hasher = Sha256::new();
    let mut buf = [0u8; 64 * 1024];
    let mut total_read: u64 = 0;

    loop {
        let remaining_plus_one = max_bytes.saturating_sub(total_read).saturating_add(1);
        let chunk_cap = remaining_plus_one.min(buf.len() as u64) as usize;
        let n = match reader.read(&mut buf[..chunk_cap]) {
            Ok(0) => break,
            Ok(n) => n,
            Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
            Err(e) => return Err(format!("Could not read the selected file: {e}")),
        };
        total_read = total_read.saturating_add(n as u64);
        if total_read > max_bytes {
            return Err(FILE_TOO_LARGE_ERROR.to_owned());
        }
        hasher.update(&buf[..n]);
    }

    Ok(LocalFileDigest {
        display_name,
        size_bytes: total_read,
        sha256: format!("{:x}", hasher.finalize()),
    })
}

pub fn hash_local_file_bounded(path: &Path, max_bytes: u64) -> Result<LocalFileDigest, String> {
    let display_name = path
        .file_name()
        .map(|n| n.to_string_lossy().into_owned())
        .filter(|s| !s.is_empty())
        .ok_or_else(|| "Choose a regular file.".to_owned())?;

    // Open directly without trimming the path; use O_NONBLOCK on Unix so FIFOs cannot stall.
    #[cfg(unix)]
    let mut file = {
        use std::os::unix::fs::OpenOptionsExt;
        match std::fs::OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_NONBLOCK | libc::O_CLOEXEC)
            .open(path)
        {
            Ok(f) => f,
            Err(e) => {
                if let Ok(meta) = std::fs::metadata(path) {
                    if !meta.is_file() {
                        return Err("Choose a regular file.".to_owned());
                    }
                }
                return Err(format!("Could not open the selected file: {e}"));
            }
        }
    };

    #[cfg(not(unix))]
    let mut file = match std::fs::File::open(path) {
        Ok(f) => f,
        Err(e) => {
            if let Ok(meta) = std::fs::metadata(path) {
                if !meta.is_file() {
                    return Err("Choose a regular file.".to_owned());
                }
            }
            return Err(format!("Could not open the selected file: {e}"));
        }
    };

    let meta = file
        .metadata()
        .map_err(|e| format!("Could not inspect the selected file: {e}"))?;
    if !meta.is_file() {
        return Err("Choose a regular file.".to_owned());
    }

    #[cfg(unix)]
    {
        use std::os::fd::AsRawFd;
        let flags = unsafe { libc::fcntl(file.as_raw_fd(), libc::F_GETFL) };
        if flags >= 0 && (flags & libc::O_NONBLOCK) != 0 {
            let _ = unsafe {
                libc::fcntl(file.as_raw_fd(), libc::F_SETFL, flags & !libc::O_NONBLOCK)
            };
        }
    }

    if meta.len() > max_bytes {
        return Err(FILE_TOO_LARGE_ERROR.to_owned());
    }

    hash_reader_bounded(&mut file, display_name, max_bytes)
}

pub fn validate_picked_take_folder(path: PathBuf, drag_cache: &Path) -> Result<PickedFolder, String> {
    if crate::export::is_inside_drag_cache(&path, drag_cache)? {
        return Err(DRAG_CACHE_FORBIDDEN_ERROR.to_owned());
    }
    crate::export::preflight_take_volume(&path)?;
    let path_str = path
        .as_os_str()
        .to_str()
        .ok_or_else(|| "Selected folder path is not valid UTF-8.".to_owned())?
        .to_owned();
    let display_name = path
        .file_name()
        .and_then(|n| n.to_str())
        .filter(|s| !s.is_empty())
        .map(str::to_owned)
        .unwrap_or_else(|| path_str.clone());
    Ok(PickedFolder {
        path: path_str,
        display_name,
    })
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

#[tauri::command]
pub async fn pick_local_file_digest(
    app: AppHandle,
    title: Option<String>,
) -> Result<Option<LocalFileDigest>, String> {
    let Some(path) = pick_file_path(app, title).await? else {
        return Ok(None);
    };
    let digest = tokio::task::spawn_blocking(move || {
        hash_local_file_bounded(&path, MAX_TAKE_FILE_BYTES)
    })
    .await
    .map_err(|e| format!("Failed to read selected file: {e}"))??;
    Ok(Some(digest))
}

#[tauri::command]
pub async fn pick_take_folder(
    app: AppHandle,
    title: Option<String>,
) -> Result<Option<PickedFolder>, String> {
    let drag_cache = crate::drag::drag_cache_root(&app)?;
    let Some(path) = pick_folder_path(app, title).await? else {
        return Ok(None);
    };
    let picked = tokio::task::spawn_blocking(move || validate_picked_take_folder(path, &drag_cache))
        .await
        .map_err(|e| format!("Failed to inspect selected folder: {e}"))??;
    Ok(Some(picked))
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

    fn take_test_dir(tag: &str) -> PathBuf {
        use std::sync::atomic::{AtomicU64, Ordering};
        static NEXT: AtomicU64 = AtomicU64::new(0);
        let nonce = NEXT.fetch_add(1, Ordering::Relaxed);
        let dir = std::env::temp_dir().join(format!(
            "wzyrm-files-{tag}-{}-{nonce}",
            std::process::id()
        ));
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn hash_local_file_bounded_hashes_regular_file_and_returns_basename_only() {
        assert_eq!(MAX_TAKE_FILE_BYTES, 33_554_432);
        let root = take_test_dir("hash-basic");
        let nested = root.join("Mix ");
        std::fs::create_dir(&nested).unwrap();
        let file_path = nested.join("lead take .wav");
        let payload = b"RIFF\x24\x00\x00\x00WAVEfmt test-payload";
        std::fs::write(&file_path, payload).unwrap();

        let digest = hash_local_file_bounded(&file_path, MAX_TAKE_FILE_BYTES).unwrap();
        let expected_hash = format!("{:x}", Sha256::digest(payload));
        assert_eq!(digest.display_name, "lead take .wav");
        assert!(!digest.display_name.contains('/'));
        assert!(!digest.display_name.contains("Mix"));
        assert_eq!(digest.size_bytes, payload.len() as u64);
        assert_eq!(digest.sha256, expected_hash);

        let serialized = serde_json::to_value(&digest).unwrap();
        assert_eq!(
            serialized,
            serde_json::json!({
                "display_name": "lead take .wav",
                "size_bytes": payload.len(),
                "sha256": expected_hash
            })
        );

        // Empty file hashes cleanly to the canonical SHA-256 of empty bytes.
        let empty_path = nested.join("empty.bin");
        std::fs::write(&empty_path, b"").unwrap();
        let empty_digest = hash_local_file_bounded(&empty_path, MAX_TAKE_FILE_BYTES).unwrap();
        assert_eq!(empty_digest.size_bytes, 0);
        assert_eq!(
            empty_digest.sha256,
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
        );

        #[cfg(unix)]
        {
            let link_path = root.join("alias.wav");
            std::os::unix::fs::symlink(&file_path, &link_path).unwrap();
            let link_digest = hash_local_file_bounded(&link_path, MAX_TAKE_FILE_BYTES).unwrap();
            assert_eq!(link_digest.display_name, "alias.wav");
            assert_eq!(link_digest.sha256, expected_hash);
        }

        std::fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn hash_local_file_bounded_enforces_exact_cap_before_and_during_stream() {
        let root = take_test_dir("hash-cap");
        let cap: u64 = 128 * 1024 + 17;

        let exact_path = root.join("exact.bin");
        let exact_bytes = vec![0x5Au8; cap as usize];
        std::fs::write(&exact_path, &exact_bytes).unwrap();
        let ok = hash_local_file_bounded(&exact_path, cap).unwrap();
        assert_eq!(ok.size_bytes, cap);
        assert_eq!(ok.sha256, format!("{:x}", Sha256::digest(&exact_bytes)));

        let over_path = root.join("over.bin");
        let over_bytes = vec![0x5Au8; (cap + 1) as usize];
        std::fs::write(&over_path, &over_bytes).unwrap();
        let err = hash_local_file_bounded(&over_path, cap).unwrap_err();
        assert_eq!(err, FILE_TOO_LARGE_ERROR);

        // Simulate a file growing past the cap mid-read: reader panics if consumed unboundedly.
        struct GrowingReader {
            read_so_far: u64,
            hard_panic_limit: u64,
        }
        impl std::io::Read for GrowingReader {
            fn read(&mut self, buf: &mut [u8]) -> std::io::Result<usize> {
                let n = buf.len().min(16 * 1024);
                self.read_so_far += n as u64;
                assert!(
                    self.read_so_far <= self.hard_panic_limit,
                    "reader was not bounded: read {} bytes",
                    self.read_so_far
                );
                buf[..n].fill(0xA5);
                Ok(n)
            }
        }

        let mut growing = GrowingReader {
            read_so_far: 0,
            hard_panic_limit: cap + 1,
        };
        let stream_err = hash_reader_bounded(&mut growing, "growing.wav".to_owned(), cap).unwrap_err();
        assert_eq!(stream_err, FILE_TOO_LARGE_ERROR);
        assert_eq!(growing.read_so_far, cap + 1);

        std::fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn hash_local_file_bounded_rejects_directories_fifos_devices_and_sockets() {
        let root = take_test_dir("hash-nonregular");
        let dir_err = hash_local_file_bounded(&root, MAX_TAKE_FILE_BYTES).unwrap_err();
        assert!(dir_err.contains("regular file"), "{dir_err}");

        #[cfg(unix)]
        {
            let dir_link = root.join("dir-link");
            std::os::unix::fs::symlink(&root, &dir_link).unwrap();
            let link_err = hash_local_file_bounded(&dir_link, MAX_TAKE_FILE_BYTES).unwrap_err();
            assert!(link_err.contains("regular file"), "{link_err}");

            // FIFO must fail immediately without blocking on open().
            let fifo_path = root.join("pipe.fifo");
            let c_fifo = std::ffi::CString::new(fifo_path.as_os_str().as_encoded_bytes()).unwrap();
            assert_eq!(unsafe { libc::mkfifo(c_fifo.as_ptr(), 0o600) }, 0);
            let fifo_err = hash_local_file_bounded(&fifo_path, MAX_TAKE_FILE_BYTES).unwrap_err();
            assert!(fifo_err.contains("regular file"), "{fifo_err}");

            // Character device (/dev/null) must be rejected.
            let dev_err = hash_local_file_bounded(Path::new("/dev/null"), MAX_TAKE_FILE_BYTES).unwrap_err();
            assert!(dev_err.contains("regular file"), "{dev_err}");

            // Unix domain socket must be rejected cleanly.
            let sock_path = root.join("sock.ipc");
            let _listener = std::os::unix::net::UnixListener::bind(&sock_path).unwrap();
            let sock_err = hash_local_file_bounded(&sock_path, MAX_TAKE_FILE_BYTES).unwrap_err();
            assert!(sock_err.contains("regular file"), "{sock_err}");
        }

        std::fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn validate_picked_take_folder_preserves_whitespace_and_rejects_drag_cache() {
        let root = take_test_dir("take-folder");
        let cache = root.join("drag-cache");
        let nested_cache = cache.join("nested");
        std::fs::create_dir_all(&nested_cache).unwrap();

        let distinct = ["Mix", "Mix ", "Mix\u{00A0}", "Mix\u{3000}", "Mix\t"];
        let mut seen_paths = std::collections::HashSet::new();
        let mut seen_names = std::collections::HashSet::new();
        for name in distinct {
            let folder = root.join(name);
            std::fs::create_dir(&folder).unwrap();
            let picked = validate_picked_take_folder(folder.clone(), &cache).unwrap();
            assert_eq!(picked.path, folder.to_str().unwrap());
            assert_eq!(picked.display_name, name);
            let val = serde_json::to_value(&picked).unwrap();
            assert_eq!(val["path"], folder.to_str().unwrap());
            assert_eq!(val["display_name"], name);
            seen_paths.insert(picked.path);
            seen_names.insert(picked.display_name);
        }
        assert_eq!(seen_paths.len(), 5);
        assert_eq!(seen_names.len(), 5);

        // Root directory falls back to its own path as display_name.
        #[cfg(unix)]
        {
            let root_picked = validate_picked_take_folder(PathBuf::from("/"), &cache).unwrap();
            assert_eq!(root_picked.path, "/");
            assert_eq!(root_picked.display_name, "/");
        }

        // Reject direct drag-cache, descendant, and symlink into drag-cache.
        #[cfg(unix)]
        {
            let link = root.join("cache-alias");
            std::os::unix::fs::symlink(&nested_cache, &link).unwrap();
            for bad in [&cache, &nested_cache, &link] {
                let err = validate_picked_take_folder(bad.clone(), &cache).unwrap_err();
                assert_eq!(err, DRAG_CACHE_FORBIDDEN_ERROR);
            }
        }

        // Also reject non-existent drag-cache path when selected directly.
        let uncreated_cache = root.join("not-created-yet");
        let direct_err =
            validate_picked_take_folder(uncreated_cache.clone(), &uncreated_cache).unwrap_err();
        assert_eq!(direct_err, DRAG_CACHE_FORBIDDEN_ERROR);

        // On macOS, non-APFS volumes (such as /dev devfs) fail preflight with actionable guidance.
        #[cfg(target_os = "macos")]
        {
            let non_apfs_err = validate_picked_take_folder(PathBuf::from("/dev"), &cache).unwrap_err();
            assert_eq!(non_apfs_err, crate::export::TAKE_LOCAL_APFS_ERROR);
        }

        std::fs::remove_dir_all(&root).unwrap();
    }
}
