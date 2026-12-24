use std::collections::{HashMap, HashSet, VecDeque};
use std::fmt::Write;
use std::future::Future;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, AtomicU8, Ordering};
use std::sync::{Arc, Mutex, OnceLock};
use std::time::{Duration, Instant};

use futures_util::StreamExt;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use tauri::{AppHandle, State};
use tokio::fs;
use tokio::io::AsyncWriteExt;
use url::Url;

use crate::drag::{
    drag_cache_root, normalize_os_path, sanitize_filename, sanitize_id, OriginalAttachment,
};
use crate::hub::{load_hub_config, HubConfig};
use crate::AppState;

static STRICT_STAGE_COUNTER: AtomicU64 = AtomicU64::new(1);
static TAKE_OP_GENERATION: AtomicU64 = AtomicU64::new(1);
const TAKE_MAX_ENTRIES: usize = 64;
const TAKE_MAX_FILENAME_BYTES: usize = 240;
const TAKE_MAX_EXT_BYTES: usize = 32;
const TAKE_HTTP_IDLE: Duration = Duration::from_secs(30);
const TAKE_VERIFY_MAX_BODY_BYTES: usize = 64 * 1024;
const TAKE_PRE_CANCEL_TTL: Duration = Duration::from_secs(60);
const TAKE_COMPLETED_OP_TTL: Duration = Duration::from_secs(300);
const TAKE_SEED_REMOVED_ERROR: &str = "This file is no longer saved alongside the original.";
const TAKE_DRAG_CACHE_ERROR: &str = "Cannot put files inside the temporary drag cache.";
pub const TAKE_LOCAL_APFS_ERROR: &str =
    "Choose a folder on this Mac, then copy the files to your drive.";
pub const TAKE_CANCELLED_ERROR: &str = "CANCELLED: Export cancelled.";
const TAKE_INVALID_HUB_URL_ERROR: &str =
    "Could not reach the hub because its address is invalid.";
const TAKE_CANCELLED_SENTINEL: &str = "__TAKE_CANCELLED__";

pub(crate) enum BatchPublishOutcome {
    Committed {
        written_paths: Vec<PathBuf>,
        written_names: Vec<String>,
    },
    Cancelled,
    Partial {
        written_paths: Vec<PathBuf>,
        written_names: Vec<String>,
        failed_name: Option<String>,
        message: String,
    },
}

#[derive(Deserialize)]
pub struct WorkspaceEntry {
    title: String,
    channel_slug: String,
    created_at: String,
    tags: Vec<String>,
    urls: Vec<String>,
    body: String,
    attachments: Vec<OriginalAttachment>,
}

#[derive(Serialize, Debug)]
pub struct ExportResult {
    folder_path: String,
    file_count: usize,
    skipped_count: usize,
}

fn slug(title: &str) -> String {
    let mut slug = String::new();
    let mut dash = false;
    for ch in title.to_lowercase().chars() {
        if !ch.is_alphanumeric() {
            dash = !slug.is_empty();
            continue;
        }
        if slug.len() + usize::from(dash) + ch.len_utf8() > 80 {
            break;
        }
        if dash {
            slug.push('-');
            dash = false;
        }
        slug.push(ch);
    }
    if slug.is_empty() {
        "wzyrm-shelf".to_owned()
    } else {
        slug
    }
}

async fn create_folder(parent: &Path, name: &str) -> Result<PathBuf, String> {
    for n in 1..=10000 {
        let dir = if n == 1 {
            parent.join(name)
        } else {
            parent.join(format!("{name}-{n}"))
        };
        match fs::create_dir(&dir).await {
            Ok(()) => return Ok(dir),
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(e) => return Err(format!("Could not create export folder: {e}")),
        }
    }
    Err("Choose another folder for this export.".to_owned())
}

async fn next_name(dir: &Path, used: &HashSet<String>, raw: &str) -> Result<String, String> {
    let name = sanitize_filename(raw);
    let stem = Path::new(&name)
        .file_stem()
        .and_then(|s| s.to_str())
        .unwrap_or(&name);
    let ext = &name[stem.len()..];
    let mut candidate = name.clone();
    let mut n = 2;
    loop {
        if !used.contains(&candidate.to_lowercase())
            && !fs::try_exists(dir.join(&candidate))
                .await
                .map_err(|e| e.to_string())?
        {
            return Ok(candidate);
        }
        candidate = format!("{stem}-{n}{ext}");
        n += 1;
    }
}

fn label(value: &str) -> String {
    value
        .replace('\\', "\\\\")
        .replace('[', "\\[")
        .replace(']', "\\]")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
}

fn link_path(value: &str) -> String {
    let mut path = String::new();
    for b in value.bytes() {
        if b.is_ascii_alphanumeric() || b"-._~:@&+$=".contains(&b) {
            path.push(b as char);
        } else {
            write!(path, "%{b:02X}").unwrap();
        }
    }
    path
}

fn entry_header(body: &mut String, entry: &WorkspaceEntry) {
    let mut title = entry.title.split_whitespace().collect::<Vec<_>>().join(" ");
    if title.is_empty() {
        title = entry
            .attachments
            .first()
            .map(|a| sanitize_filename(&a.file.filename))
            .or_else(|| entry.body.trim().lines().next().map(String::from))
            .unwrap_or_else(|| "Note".to_owned());
    }
    if let Some((end, _)) = title.char_indices().nth(100) {
        title.truncate(end);
        title.push('…');
    }
    write!(
        body,
        "\n## {}\n\n#{} · Saved {}",
        label(&title),
        entry.channel_slug,
        entry.created_at
    )
    .unwrap();
    for tag in &entry.tags {
        write!(body, " · #{}", label(tag)).unwrap();
    }
    body.push('\n');
    let mut rendered = HashSet::new();
    for url in &entry.urls {
        if !url.contains(['<', '>', '\n', '\r']) && crate::links::validate_http_url(url).is_ok() {
            writeln!(body, "\n<{url}>").unwrap();
            rendered.insert(url.as_str());
        }
    }
    let note = entry
        .body
        .lines()
        .filter(|line| !rendered.contains(line.trim()))
        .collect::<Vec<_>>()
        .join("\n");
    let mut note = note.trim();
    if note.lines().next().map(str::trim) == Some(&title) {
        note = note.split_once('\n').map_or("", |(_, rest)| rest.trim());
    }
    if !note.is_empty() {
        writeln!(body, "\n{note}").unwrap();
    }
}

async fn export_to(
    parent: &Path,
    title: &str,
    entries: &[WorkspaceEntry],
    client: &reqwest::Client,
    hub: &HubConfig,
    cache: &Path,
) -> Result<ExportResult, String> {
    if entries.is_empty() || !parent.is_absolute() {
        return Err("Choose files or notes to export.".to_owned());
    }
    for file in entries.iter().flat_map(|entry| &entry.attachments) {
        file.validate()?;
    }
    let title = title.split_whitespace().collect::<Vec<_>>().join(" ");
    let title = if title.is_empty() {
        "wzyrm Shelf"
    } else {
        &title
    };
    let date = time::OffsetDateTime::now_utc().date();
    let folder = create_folder(parent, &format!("{}-{date}", slug(title))).await?;
    let files = folder.join("files");
    fs::create_dir(&files).await.map_err(|e| e.to_string())?;
    let mut body = String::new();
    let mut used = HashSet::new();
    let mut skipped_count = 0;
    for entry in entries {
        entry_header(&mut body, entry);
        for attachment in &entry.attachments {
            let file = &attachment.file;
            let name = next_name(&files, &used, &file.filename).await?;
            if attachment
                .materialize(client, hub, cache, Some(&files.join(&name)))
                .await
                .is_err()
            {
                skipped_count += 1;
                writeln!(
                    body,
                    "\nUnavailable: {}",
                    label(&sanitize_filename(&file.filename))
                )
                .unwrap();
                continue;
            }
            used.insert(name.to_lowercase());
            let marker = if file.kind.as_deref() == Some("image") {
                "!"
            } else {
                ""
            };
            writeln!(
                body,
                "\n{marker}[{}](./files/{})",
                label(&name),
                link_path(&name)
            )
            .unwrap();
        }
    }
    let file_count = used.len();
    let item_count = entries.len();
    let items = if item_count == 1 { "item" } else { "items" };
    let files = if file_count == 1 { "file" } else { "files" };
    let mut index = format!(
        "# {}\n\nExported {date} · {item_count} {items} · {file_count} {files}",
        label(title)
    );
    if skipped_count > 0 {
        write!(index, " · {skipped_count} skipped").unwrap();
    }
    index.push('\n');
    index.push_str(&body);
    fs::write(folder.join("INDEX.md"), index)
        .await
        .map_err(|e| format!("Could not write INDEX.md: {e}"))?;
    Ok(ExportResult {
        folder_path: normalize_os_path(folder).to_string_lossy().into_owned(),
        file_count,
        skipped_count,
    })
}

#[derive(Serialize, Debug, PartialEq, Eq)]
pub struct StrictExportResult {
    pub folder_path: String,
    pub files: Vec<String>,
}

fn validate_strict_folder_name(raw: &str) -> Result<String, String> {
    if raw.is_empty()
        || raw == "."
        || raw == ".."
        || raw.contains(['/', '\\', '\0'])
        || raw.chars().any(|c| c.is_control())
    {
        return Err("Invalid export folder name.".to_owned());
    }
    Ok(raw.to_owned())
}

fn canonicalize_best_effort(path: &Path) -> Option<PathBuf> {
    if let Ok(canon) = std::fs::canonicalize(path) {
        return Some(canon);
    }
    let mut suffix = Vec::new();
    let mut cursor = path;
    while let Some(parent) = cursor.parent() {
        if let Some(name) = cursor.file_name() {
            suffix.push(name.to_os_string());
        }
        if let Ok(mut canon) = std::fs::canonicalize(parent) {
            for comp in suffix.into_iter().rev() {
                canon.push(comp);
            }
            return Some(canon);
        }
        cursor = parent;
    }
    None
}

pub(crate) fn is_inside_drag_cache(target: &Path, cache: &Path) -> Result<bool, String> {
    if target == cache || target.starts_with(cache) {
        return Ok(true);
    }
    let canon_target = std::fs::canonicalize(target)
        .map_err(|e| format!("Could not resolve destination folder: {e}"))?;
    if let Some(canon_cache) = canonicalize_best_effort(cache) {
        if canon_target == canon_cache || canon_target.starts_with(&canon_cache) {
            return Ok(true);
        }
        #[cfg(unix)]
        {
            use std::os::unix::fs::MetadataExt;
            if let Ok(cache_meta) = std::fs::metadata(&canon_cache) {
                let cache_id = (cache_meta.dev(), cache_meta.ino());
                let mut cursor = Some(canon_target.as_path());
                while let Some(dir) = cursor {
                    if let Ok(meta) = std::fs::metadata(dir) {
                        if (meta.dev(), meta.ino()) == cache_id {
                            return Ok(true);
                        }
                    }
                    cursor = dir.parent();
                }
            }
        }
    }
    Ok(false)
}

#[cfg(target_os = "macos")]
mod apfs_publish {
    use std::ffi::{CStr, CString};
    use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
    use std::os::unix::ffi::OsStrExt;
    use std::os::unix::fs::{DirBuilderExt, MetadataExt};
    use std::path::{Path, PathBuf};

    use super::STRICT_STAGE_COUNTER;

    pub(super) struct NativeDirHandle {
        pub(super) path: PathBuf,
        pub(super) fd: OwnedFd,
        pub(super) dev: u64,
        pub(super) ino: u64,
    }

    pub(super) struct StrictStagingDir {
        parent_fd: OwnedFd,
        stage_name: CString,
        pub(super) stage_path: PathBuf,
        published: bool,
    }

    impl Drop for StrictStagingDir {
        fn drop(&mut self) {
            if !self.published {
                let _ = std::fs::remove_dir_all(&self.stage_path);
            }
        }
    }

    pub(super) struct TakeStagingDir {
        parent_fd: OwnedFd,
        parent_dev: u64,
        parent_ino: u64,
        stage_name: CString,
        pub(super) stage_fd: OwnedFd,
        stage_dev: u64,
        stage_ino: u64,
        pub(super) stage_path: PathBuf,
        owned_entries: Vec<(CString, u64, u64)>,
        cleaned: bool,
    }

    #[derive(Debug, Clone)]
    pub(super) struct VerifiedStagedFile {
        pub(super) final_name: String,
        pub(super) c_name: CString,
        pub(super) dev: u64,
        pub(super) ino: u64,
        pub(super) size: u64,
        pub(super) sha256: String,
    }

    impl TakeStagingDir {
        pub(super) fn verify_still_bound(&self) -> Result<(), String> {
            let parent_st = fstat_fd(&self.parent_fd)?;
            if parent_st.st_nlink == 0
                || (parent_st.st_dev as u64, parent_st.st_ino as u64)
                    != (self.parent_dev, self.parent_ino)
            {
                return Err("Private staging parent folder changed before publication.".to_owned());
            }
            let stage_st = fstat_fd(&self.stage_fd)?;
            if stage_st.st_nlink == 0
                || (stage_st.st_dev as u64, stage_st.st_ino as u64)
                    != (self.stage_dev, self.stage_ino)
            {
                return Err("Private staging folder was removed or changed before publication.".to_owned());
            }
            let mut at_st = std::mem::MaybeUninit::<libc::stat>::zeroed();
            let rc = unsafe {
                libc::fstatat(
                    self.parent_fd.as_raw_fd(),
                    self.stage_name.as_ptr(),
                    at_st.as_mut_ptr(),
                    libc::AT_SYMLINK_NOFOLLOW,
                )
            };
            if rc != 0 {
                return Err("Private staging folder was moved before publication.".to_owned());
            }
            let at_st = unsafe { at_st.assume_init() };
            if (at_st.st_dev as u64, at_st.st_ino as u64) != (self.stage_dev, self.stage_ino) {
                return Err("Private staging folder was replaced before publication.".to_owned());
            }
            let path_meta = std::fs::symlink_metadata(&self.stage_path).map_err(|_| {
                "Private staging folder is no longer reachable at its original path.".to_owned()
            })?;
            if (path_meta.dev(), path_meta.ino()) != (self.stage_dev, self.stage_ino) {
                return Err("Private staging folder was replaced at its original path.".to_owned());
            }
            Ok(())
        }

        pub(super) fn create_staged_file(
            &mut self,
            name: &str,
        ) -> Result<(std::fs::File, u64, u64), String> {
            self.verify_still_bound()?;
            let c_name = CString::new(name.as_bytes())
                .map_err(|_| "Invalid staged file name.".to_owned())?;
            let fd = unsafe {
                libc::openat(
                    self.stage_fd.as_raw_fd(),
                    c_name.as_ptr(),
                    libc::O_WRONLY | libc::O_CREAT | libc::O_EXCL | libc::O_NOFOLLOW | libc::O_CLOEXEC,
                    0o600 as libc::c_uint,
                )
            };
            if fd < 0 {
                return Err(format!(
                    "Could not create staged file: {}",
                    std::io::Error::last_os_error()
                ));
            }
            // Safety: `openat` returned a newly owned file descriptor.
            let owned = unsafe { OwnedFd::from_raw_fd(fd) };
            // Enforce private 0600 permissions regardless of umask.
            let _ = unsafe { libc::fchmod(owned.as_raw_fd(), 0o600) };
            let st = fstat_fd(&owned)?;
            if (st.st_mode & libc::S_IFMT) != libc::S_IFREG
                || st.st_nlink != 1
                || st.st_dev as u64 != self.stage_dev
            {
                return Err("Created staged file did not match expected identity.".to_owned());
            }
            let dev = st.st_dev as u64;
            let ino = st.st_ino as u64;
            self.owned_entries.push((c_name, dev, ino));
            Ok((std::fs::File::from(owned), dev, ino))
        }

        pub(super) fn verify_staged_entry_fd(
            &self,
            final_name: &str,
            c_name: &CString,
            expected_id: Option<(u64, u64)>,
            expected_size: u64,
            expected_hash: &str,
            cancel: Option<&super::TakeCancellationToken>,
        ) -> Result<VerifiedStagedFile, String> {
            if cancel.is_some_and(super::TakeCancellationToken::is_cancelled) {
                return Err(super::TAKE_CANCELLED_SENTINEL.to_owned());
            }
            self.verify_still_bound()?;
            let (dev, ino) = verify_openat_regular_file(
                &self.stage_fd,
                c_name,
                expected_id,
                Some(self.stage_dev),
                expected_size,
                expected_hash,
                cancel,
            )?;
            Ok(VerifiedStagedFile {
                final_name: final_name.to_owned(),
                c_name: c_name.clone(),
                dev,
                ino,
                size: expected_size,
                sha256: expected_hash.to_owned(),
            })
        }

        pub(super) fn sync_stage_dir(&self) {
            let _ = unsafe { libc::fsync(self.stage_fd.as_raw_fd()) };
        }

        fn cleanup_inner(&mut self) -> Result<(), String> {
            if self.cleaned {
                return Ok(());
            }
            self.cleaned = true;
            let mut problems: Vec<String> = Vec::new();

            // 1. Remove only our own verified regular files strictly relative to the pinned stage_fd.
            for (c_name, expected_dev, expected_ino) in &self.owned_entries {
                let fd = unsafe {
                    libc::openat(
                        self.stage_fd.as_raw_fd(),
                        c_name.as_ptr(),
                        libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_NONBLOCK | libc::O_CLOEXEC,
                    )
                };
                if fd < 0 {
                    let err = std::io::Error::last_os_error();
                    if err.raw_os_error() == Some(libc::ENOENT) {
                        continue;
                    }
                    problems.push(format!(
                        "could not inspect staged entry '{}': {err}",
                        c_name.to_string_lossy()
                    ));
                    continue;
                }
                let owned = unsafe { OwnedFd::from_raw_fd(fd) };
                match fstat_fd(&owned) {
                    Ok(st)
                        if (st.st_mode & libc::S_IFMT) == libc::S_IFREG
                            && (st.st_dev as u64, st.st_ino as u64)
                                == (*expected_dev, *expected_ino) =>
                    {
                        drop(owned);
                        let rc = unsafe {
                            libc::unlinkat(self.stage_fd.as_raw_fd(), c_name.as_ptr(), 0)
                        };
                        if rc != 0 {
                            let err = std::io::Error::last_os_error();
                            if err.raw_os_error() != Some(libc::ENOENT) {
                                problems.push(format!(
                                    "could not remove staged file '{}': {err}",
                                    c_name.to_string_lossy()
                                ));
                            }
                        }
                    }
                    Ok(_) => {
                        problems.push(format!(
                            "preserved unexpected entry '{}' in staging folder",
                            c_name.to_string_lossy()
                        ));
                    }
                    Err(e) => problems.push(e),
                }
            }

            // 2. Verify parent_fd + stage_name STILL refer to our exact (stage_dev, stage_ino) before rmdir.
            let parent_ok = fstat_fd(&self.parent_fd).ok().is_some_and(|st| {
                st.st_nlink > 0
                    && (st.st_dev as u64, st.st_ino as u64) == (self.parent_dev, self.parent_ino)
            });
            if !parent_ok {
                problems.push("staging parent directory changed; preserved replacement".to_owned());
            } else {
                let mut at_st = std::mem::MaybeUninit::<libc::stat>::zeroed();
                let rc = unsafe {
                    libc::fstatat(
                        self.parent_fd.as_raw_fd(),
                        self.stage_name.as_ptr(),
                        at_st.as_mut_ptr(),
                        libc::AT_SYMLINK_NOFOLLOW,
                    )
                };
                if rc == 0 {
                    let at_st = unsafe { at_st.assume_init() };
                    if (at_st.st_mode & libc::S_IFMT) == libc::S_IFDIR
                        && (at_st.st_dev as u64, at_st.st_ino as u64)
                            == (self.stage_dev, self.stage_ino)
                    {
                        let rm_rc = unsafe {
                            libc::unlinkat(
                                self.parent_fd.as_raw_fd(),
                                self.stage_name.as_ptr(),
                                libc::AT_REMOVEDIR,
                            )
                        };
                        if rm_rc != 0 {
                            let err = std::io::Error::last_os_error();
                            if err.raw_os_error() != Some(libc::ENOENT) {
                                problems.push(format!(
                                    "could not remove private staging directory: {err}"
                                ));
                            }
                        }
                    } else {
                        problems.push(
                            "private staging directory was moved or replaced; unrelated folder preserved"
                                .to_owned(),
                        );
                    }
                } else {
                    let err = std::io::Error::last_os_error();
                    if err.raw_os_error() != Some(libc::ENOENT) {
                        problems.push(format!("could not verify private staging directory: {err}"));
                    } else {
                        problems.push(
                            "private staging directory was moved before cleanup".to_owned(),
                        );
                    }
                }
            }

            if problems.is_empty() {
                Ok(())
            } else {
                Err(problems.join("; "))
            }
        }

        pub(super) fn cleanup(mut self) -> Result<(), String> {
            self.cleanup_inner()
        }
    }

    impl Drop for TakeStagingDir {
        fn drop(&mut self) {
            let _ = self.cleanup_inner();
        }
    }

    #[allow(clippy::too_many_arguments)]
    pub(super) fn verify_openat_regular_file(
        dir_fd: &OwnedFd,
        c_name: &CString,
        expected_id: Option<(u64, u64)>,
        expected_dev_only: Option<u64>,
        expected_size: u64,
        expected_hash: &str,
        cancel: Option<&super::TakeCancellationToken>,
    ) -> Result<(u64, u64), String> {
        use std::io::Read;
        use sha2::{Digest, Sha256};

        if cancel.is_some_and(super::TakeCancellationToken::is_cancelled) {
            return Err(super::TAKE_CANCELLED_SENTINEL.to_owned());
        }
        let fd = unsafe {
            libc::openat(
                dir_fd.as_raw_fd(),
                c_name.as_ptr(),
                libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_NONBLOCK | libc::O_CLOEXEC,
            )
        };
        if fd < 0 {
            let err = std::io::Error::last_os_error();
            return Err(format!("Could not reopen staged file for verification: {err}"));
        }
        // Safety: `openat` returned a valid owned file descriptor.
        let owned = unsafe { OwnedFd::from_raw_fd(fd) };
        let st = fstat_fd(&owned)?;
        if (st.st_mode & libc::S_IFMT) != libc::S_IFREG {
            return Err("Staged export entry is not a regular file.".to_owned());
        }
        if st.st_nlink != 1 {
            return Err("Staged export file is not an independent copy.".to_owned());
        }
        let dev = st.st_dev as u64;
        let ino = st.st_ino as u64;
        if let Some(exp_dev) = expected_dev_only {
            if dev != exp_dev {
                return Err("Staged export file is not on the destination volume.".to_owned());
            }
        }
        if let Some((exp_dev, exp_ino)) = expected_id {
            if (dev, ino) != (exp_dev, exp_ino) {
                return Err("Staged export file was replaced before publication.".to_owned());
            }
        }
        if st.st_size < 0 || (st.st_size as u64) != expected_size {
            return Err("Destination file length does not match the original.".to_owned());
        }

        // Regular file confirmed; clear O_NONBLOCK before streaming reads.
        let flags = unsafe { libc::fcntl(owned.as_raw_fd(), libc::F_GETFL) };
        if flags >= 0 && (flags & libc::O_NONBLOCK) != 0 {
            let _ = unsafe {
                libc::fcntl(owned.as_raw_fd(), libc::F_SETFL, flags & !libc::O_NONBLOCK)
            };
        }

        let mut file = std::fs::File::from(owned);
        let mut digest = Sha256::new();
        let mut buf = [0u8; 128 * 1024];
        let mut read_total: u64 = 0;
        loop {
            if cancel.is_some_and(super::TakeCancellationToken::is_cancelled) {
                return Err(super::TAKE_CANCELLED_SENTINEL.to_owned());
            }
            let n = match file.read(&mut buf) {
                Ok(0) => break,
                Ok(n) => n,
                Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
                Err(e) => return Err(format!("Could not read staged file for verification: {e}")),
            };
            digest.update(&buf[..n]);
            read_total = read_total.saturating_add(n as u64);
            if read_total > expected_size {
                return Err("Destination file changed while verifying.".to_owned());
            }
        }
        if read_total != expected_size {
            return Err("Destination file changed while verifying.".to_owned());
        }
        let actual_hash = format!("{:x}", digest.finalize());
        if !expected_hash.eq_ignore_ascii_case(&actual_hash) {
            return Err("Destination file checksum does not match the original.".to_owned());
        }
        let post_meta = file
            .metadata()
            .map_err(|e| format!("Could not re-stat staged file: {e}"))?;
        if !post_meta.is_file()
            || post_meta.nlink() != 1
            || post_meta.len() != expected_size
            || (post_meta.dev(), post_meta.ino()) != (dev, ino)
        {
            return Err("Staged export file changed during verification.".to_owned());
        }
        Ok((dev, ino))
    }

    fn path_to_cstring(path: &Path) -> Result<CString, String> {
        CString::new(path.as_os_str().as_bytes())
            .map_err(|_| "Destination path contains an invalid NUL byte.".to_owned())
    }

    fn open_dir_fd(path: &Path) -> Result<OwnedFd, String> {
        let c_path = path_to_cstring(path)?;
        let fd = unsafe {
            libc::open(
                c_path.as_ptr(),
                libc::O_RDONLY | libc::O_DIRECTORY | libc::O_CLOEXEC,
            )
        };
        if fd < 0 {
            return Err(format!(
                "Could not open destination folder: {}",
                std::io::Error::last_os_error()
            ));
        }
        // Safety: `open` returned a valid owned file descriptor.
        Ok(unsafe { OwnedFd::from_raw_fd(fd) })
    }

    fn fstat_fd(fd: &OwnedFd) -> Result<libc::stat, String> {
        let mut st = std::mem::MaybeUninit::<libc::stat>::zeroed();
        let rc = unsafe { libc::fstat(fd.as_raw_fd(), st.as_mut_ptr()) };
        if rc != 0 {
            return Err(format!(
                "Could not inspect destination folder: {}",
                std::io::Error::last_os_error()
            ));
        }
        Ok(unsafe { st.assume_init() })
    }

    fn resolve_fd_path(fd: &OwnedFd) -> Option<PathBuf> {
        let mut buf = [0u8; libc::PATH_MAX as usize];
        let rc = unsafe { libc::fcntl(fd.as_raw_fd(), libc::F_GETPATH, buf.as_mut_ptr()) };
        if rc == -1 {
            return None;
        }
        let nul = buf.iter().position(|&b| b == 0)?;
        if nul == 0 {
            return None;
        }
        Some(PathBuf::from(std::ffi::OsStr::from_bytes(&buf[..nul])))
    }

    fn verify_apfs_exclusive_rename_with_err(
        fd: &OwnedFd,
        non_apfs_msg: &str,
    ) -> Result<(), String> {
        let mut sfs = std::mem::MaybeUninit::<libc::statfs>::zeroed();
        if unsafe { libc::fstatfs(fd.as_raw_fd(), sfs.as_mut_ptr()) } != 0 {
            return Err(format!(
                "Could not inspect destination volume: {}",
                std::io::Error::last_os_error()
            ));
        }
        let sfs = unsafe { sfs.assume_init() };
        let fstype = unsafe { CStr::from_ptr(sfs.f_fstypename.as_ptr()) }
            .to_str()
            .unwrap_or("");
        if fstype != "apfs" || (sfs.f_flags & (libc::MNT_LOCAL as u32)) == 0 {
            return Err(non_apfs_msg.to_owned());
        }

        #[repr(C)]
        struct VolCapBuf {
            length: u32,
            caps: libc::vol_capabilities_attr_t,
        }
        let mut attr_list: libc::attrlist = unsafe { std::mem::zeroed() };
        attr_list.bitmapcount = libc::ATTR_BIT_MAP_COUNT;
        attr_list.volattr = libc::ATTR_VOL_INFO | libc::ATTR_VOL_CAPABILITIES;

        let mut buf = std::mem::MaybeUninit::<VolCapBuf>::zeroed();
        let rc = unsafe {
            libc::getattrlist(
                sfs.f_mntonname.as_ptr(),
                (&mut attr_list as *mut libc::attrlist).cast(),
                buf.as_mut_ptr().cast(),
                std::mem::size_of::<VolCapBuf>(),
                0,
            )
        };
        if rc != 0 {
            return Err(format!(
                "Could not query volume capabilities: {}",
                std::io::Error::last_os_error()
            ));
        }
        let buf = unsafe { buf.assume_init() };
        let valid = buf.caps.valid[libc::VOL_CAPABILITIES_INTERFACES];
        let supported = buf.caps.capabilities[libc::VOL_CAPABILITIES_INTERFACES];
        if (valid & libc::VOL_CAP_INT_RENAME_EXCL) == 0
            || (supported & libc::VOL_CAP_INT_RENAME_EXCL) == 0
        {
            return Err(non_apfs_msg.to_owned());
        }
        Ok(())
    }

    pub(super) fn verify_apfs_exclusive_rename_support(fd: &OwnedFd) -> Result<(), String> {
        verify_apfs_exclusive_rename_with_err(
            fd,
            "Strict exclusive export requires a local APFS volume.",
        )
    }

    pub(super) fn preflight_take_apfs_volume(path: &Path) -> Result<(), String> {
        if !path.is_absolute() {
            return Err("Destination folder must be an absolute path.".to_owned());
        }
        let fd = open_dir_fd(path)?;
        verify_apfs_exclusive_rename_with_err(&fd, super::TAKE_LOCAL_APFS_ERROR)
    }

    impl NativeDirHandle {
        pub(super) fn open(path: &Path) -> Result<Self, String> {
            if !path.is_absolute() {
                return Err("Destination folder must be an absolute path.".to_owned());
            }
            let fd = open_dir_fd(path)?;
            verify_apfs_exclusive_rename_support(&fd)?;
            let st = fstat_fd(&fd)?;
            if (st.st_mode & libc::S_IFMT) != libc::S_IFDIR || st.st_nlink == 0 {
                return Err("Destination path is not an active directory.".to_owned());
            }
            Ok(Self {
                path: path.to_path_buf(),
                fd,
                dev: st.st_dev as u64,
                ino: st.st_ino as u64,
            })
        }

        pub(super) fn open_for_take(path: &Path) -> Result<Self, String> {
            if !path.is_absolute() {
                return Err("TARGET_INVALID: Destination folder must be an absolute path.".to_owned());
            }
            let fd = open_dir_fd(path).map_err(|e| format!("TARGET_INVALID: {e}"))?;
            verify_apfs_exclusive_rename_with_err(
                &fd,
                &format!("NON_LOCAL_VOLUME: {}", super::TAKE_LOCAL_APFS_ERROR),
            )?;
            let st = fstat_fd(&fd).map_err(|e| format!("TARGET_INVALID: {e}"))?;
            if (st.st_mode & libc::S_IFMT) != libc::S_IFDIR || st.st_nlink == 0 {
                return Err("TARGET_INVALID: Destination path is not an active directory.".to_owned());
            }
            Ok(Self {
                path: path.to_path_buf(),
                fd,
                dev: st.st_dev as u64,
                ino: st.st_ino as u64,
            })
        }

        pub(super) fn verify_still_bound(&self) -> Result<(), String> {
            let fd_st = fstat_fd(&self.fd)?;
            if fd_st.st_nlink == 0 || (fd_st.st_dev as u64, fd_st.st_ino as u64) != (self.dev, self.ino) {
                return Err("Destination folder was removed or changed before publication.".to_owned());
            }
            let current = std::fs::metadata(&self.path).map_err(|_| {
                "Destination folder is no longer reachable at its original path.".to_owned()
            })?;
            if (current.dev(), current.ino()) != (self.dev, self.ino) {
                return Err("Destination folder changed or was replaced before publication.".to_owned());
            }
            Ok(())
        }

        pub(super) fn create_private_staging(&self) -> Result<StrictStagingDir, String> {
            // Prefer staging alongside the target folder on the same volume so watched project folders stay untouched until publish.
            let mut candidates: Vec<PathBuf> = Vec::with_capacity(2);
            if let Some(parent) = self.path.parent() {
                if let Ok(meta) = std::fs::metadata(parent) {
                    if meta.dev() == self.dev {
                        candidates.push(parent.to_path_buf());
                    }
                }
            }
            candidates.push(self.path.clone());

            let pid = std::process::id();
            let mut last_err = String::from("Could not create private staging directory.");
            for stage_parent in candidates {
                let Ok(parent_fd) = open_dir_fd(&stage_parent) else {
                    continue;
                };
                let Ok(pst) = fstat_fd(&parent_fd) else {
                    continue;
                };
                if pst.st_dev as u64 != self.dev {
                    continue;
                }
                for _ in 0..32 {
                    let nonce = STRICT_STAGE_COUNTER.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
                    let name = format!(".wzyrm-stage-{pid}-{nonce}");
                    let stage_path = stage_parent.join(&name);
                    let mut builder = std::fs::DirBuilder::new();
                    builder.mode(0o700);
                    match builder.create(&stage_path) {
                        Ok(()) => {
                            let stage_name = CString::new(name.as_bytes())
                                .map_err(|_| "Invalid staging name.".to_owned())?;
                            return Ok(StrictStagingDir {
                                parent_fd,
                                stage_name,
                                stage_path,
                                published: false,
                            });
                        }
                        Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
                        Err(e) => {
                            last_err = format!("Could not create private staging directory: {e}");
                            break;
                        }
                    }
                }
            }
            Err(last_err)
        }

        pub(super) fn publish_exclusive(
            &self,
            staging: &mut StrictStagingDir,
            final_name: &str,
        ) -> Result<PathBuf, String> {
            self.verify_still_bound()?;
            let final_cstr = CString::new(final_name.as_bytes())
                .map_err(|_| "Invalid destination folder name.".to_owned())?;
            let rc = unsafe {
                libc::renameatx_np(
                    staging.parent_fd.as_raw_fd(),
                    staging.stage_name.as_ptr(),
                    self.fd.as_raw_fd(),
                    final_cstr.as_ptr(),
                    libc::RENAME_EXCL,
                )
            };
            if rc != 0 {
                let err = std::io::Error::last_os_error();
                return match err.raw_os_error() {
                    Some(libc::EEXIST) => {
                        Err("Destination folder already exists; refusing to overwrite.".to_owned())
                    }
                    Some(libc::ENOTSUP) | Some(libc::EINVAL) => Err(
                        "Destination volume does not support exclusive atomic publication."
                            .to_owned(),
                    ),
                    _ => Err(format!("Could not publish export folder: {err}")),
                };
            }
            staging.published = true;
            let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
            Ok(self.path.join(final_name))
        }

        pub(super) fn create_take_staging(&self) -> Result<TakeStagingDir, String> {
            // Stage in a hidden sibling directory on the same local APFS volume so `target_dir`
            // remains untouched until atomic publication. Fall back to inside `target_dir` only
            // when the parent is unwritable or on another volume.
            let mut candidates: Vec<PathBuf> = Vec::with_capacity(2);
            if let Some(parent) = self.path.parent() {
                if let Ok(meta) = std::fs::metadata(parent) {
                    if meta.dev() == self.dev {
                        candidates.push(parent.to_path_buf());
                    }
                }
            }
            candidates.push(self.path.clone());

            let pid = std::process::id();
            let mut last_err = String::from("Could not create private staging directory.");
            for stage_parent in candidates {
                let Ok(parent_fd) = open_dir_fd(&stage_parent) else {
                    continue;
                };
                let Ok(pst) = fstat_fd(&parent_fd) else {
                    continue;
                };
                if pst.st_dev as u64 != self.dev {
                    continue;
                }
                let parent_dev = pst.st_dev as u64;
                let parent_ino = pst.st_ino as u64;

                for _ in 0..32 {
                    let nonce =
                        STRICT_STAGE_COUNTER.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
                    let name = format!(".wzyrm-take-{pid}-{nonce}");
                    let stage_name = CString::new(name.as_bytes())
                        .map_err(|_| "Invalid staging directory name.".to_owned())?;
                    let rc = unsafe {
                        libc::mkdirat(parent_fd.as_raw_fd(), stage_name.as_ptr(), 0o700)
                    };
                    if rc != 0 {
                        let err = std::io::Error::last_os_error();
                        if err.raw_os_error() == Some(libc::EEXIST) {
                            continue;
                        }
                        last_err = format!("Could not create private staging directory: {err}");
                        break;
                    }
                    let stage_fd_raw = unsafe {
                        libc::openat(
                            parent_fd.as_raw_fd(),
                            stage_name.as_ptr(),
                            libc::O_RDONLY | libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC,
                        )
                    };
                    if stage_fd_raw < 0 {
                        let err = std::io::Error::last_os_error();
                        unsafe {
                            libc::unlinkat(
                                parent_fd.as_raw_fd(),
                                stage_name.as_ptr(),
                                libc::AT_REMOVEDIR,
                            );
                        }
                        last_err = format!("Could not open private staging directory: {err}");
                        break;
                    }
                    // Safety: `openat` returned a valid owned directory descriptor.
                    let stage_fd = unsafe { OwnedFd::from_raw_fd(stage_fd_raw) };
                    let _ = unsafe { libc::fchmod(stage_fd.as_raw_fd(), 0o700) };
                    let sst = match fstat_fd(&stage_fd) {
                        Ok(st) => st,
                        Err(e) => {
                            unsafe {
                                libc::unlinkat(
                                    parent_fd.as_raw_fd(),
                                    stage_name.as_ptr(),
                                    libc::AT_REMOVEDIR,
                                );
                            }
                            last_err = e;
                            break;
                        }
                    };
                    if sst.st_dev as u64 != self.dev {
                        unsafe {
                            libc::unlinkat(
                                parent_fd.as_raw_fd(),
                                stage_name.as_ptr(),
                                libc::AT_REMOVEDIR,
                            );
                        }
                        last_err =
                            "Staging directory is not on the destination volume.".to_owned();
                        break;
                    }
                    return Ok(TakeStagingDir {
                        parent_fd,
                        parent_dev,
                        parent_ino,
                        stage_name,
                        stage_fd,
                        stage_dev: sst.st_dev as u64,
                        stage_ino: sst.st_ino as u64,
                        stage_path: stage_parent.join(&name),
                        owned_entries: Vec::new(),
                        cleaned: false,
                    });
                }
            }
            Err(last_err)
        }

        pub(super) fn entry_exists_at(&self, name: &str) -> Result<bool, String> {
            let c_name = CString::new(name.as_bytes())
                .map_err(|_| "Invalid destination file name.".to_owned())?;
            let mut st = std::mem::MaybeUninit::<libc::stat>::zeroed();
            let rc = unsafe {
                libc::fstatat(
                    self.fd.as_raw_fd(),
                    c_name.as_ptr(),
                    st.as_mut_ptr(),
                    libc::AT_SYMLINK_NOFOLLOW,
                )
            };
            if rc == 0 {
                return Ok(true);
            }
            let err = std::io::Error::last_os_error();
            if err.raw_os_error() == Some(libc::ENOENT) {
                Ok(false)
            } else {
                Err(format!(
                    "Could not inspect destination folder for '{name}': {err}"
                ))
            }
        }

        fn resolve_verified_dir_path(&self) -> Option<(PathBuf, OwnedFd)> {
            let fd_st = fstat_fd(&self.fd).ok()?;
            if fd_st.st_nlink == 0
                || (fd_st.st_mode & libc::S_IFMT) != libc::S_IFDIR
                || (fd_st.st_dev as u64, fd_st.st_ino as u64) != (self.dev, self.ino)
            {
                return None;
            }
            // Fast path: original destination path still resolves to our pinned (dev, ino)
            // (this also handles an unchanged symlink pointing to the original folder).
            if let Ok(dir_fd) = open_dir_fd(&self.path) {
                if let Ok(st) = fstat_fd(&dir_fd) {
                    if st.st_nlink > 0
                        && (st.st_mode & libc::S_IFMT) == libc::S_IFDIR
                        && (st.st_dev as u64, st.st_ino as u64) == (self.dev, self.ino)
                    {
                        return Some((self.path.clone(), dir_fd));
                    }
                }
            }
            // Original path moved/swapped or symlink retargeted: ask macOS for pinned target_fd's live path.
            let resolved = resolve_fd_path(&self.fd)?;
            let link_meta = std::fs::symlink_metadata(&resolved).ok()?;
            if link_meta.file_type().is_symlink()
                || !link_meta.is_dir()
                || (link_meta.dev(), link_meta.ino()) != (self.dev, self.ino)
            {
                return None;
            }
            let dir_fd = open_dir_fd(&resolved).ok()?;
            let st = fstat_fd(&dir_fd).ok()?;
            if st.st_nlink == 0
                || (st.st_mode & libc::S_IFMT) != libc::S_IFDIR
                || (st.st_dev as u64, st.st_ino as u64) != (self.dev, self.ino)
            {
                return None;
            }
            Some((resolved, dir_fd))
        }

        fn verify_entry_at_dir(
            &self,
            candidate_dir: &Path,
            candidate_dir_fd: &OwnedFd,
            entry: &VerifiedStagedFile,
        ) -> Option<PathBuf> {
            let mut pinned_st = std::mem::MaybeUninit::<libc::stat>::zeroed();
            let rc_pinned = unsafe {
                libc::fstatat(
                    self.fd.as_raw_fd(),
                    entry.c_name.as_ptr(),
                    pinned_st.as_mut_ptr(),
                    libc::AT_SYMLINK_NOFOLLOW,
                )
            };
            if rc_pinned != 0 {
                return None;
            }
            let pinned_st = unsafe { pinned_st.assume_init() };
            if (pinned_st.st_mode & libc::S_IFMT) != libc::S_IFREG
                || (pinned_st.st_dev as u64, pinned_st.st_ino as u64) != (entry.dev, entry.ino)
            {
                return None;
            }
            let open_fd = unsafe {
                libc::openat(
                    candidate_dir_fd.as_raw_fd(),
                    entry.c_name.as_ptr(),
                    libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_NONBLOCK | libc::O_CLOEXEC,
                )
            };
            if open_fd < 0 {
                return None;
            }
            let owned = unsafe { OwnedFd::from_raw_fd(open_fd) };
            let open_st = fstat_fd(&owned).ok()?;
            if (open_st.st_mode & libc::S_IFMT) != libc::S_IFREG
                || (open_st.st_dev as u64, open_st.st_ino as u64) != (entry.dev, entry.ino)
            {
                return None;
            }
            let candidate_path = candidate_dir.join(&entry.final_name);
            let path_meta = std::fs::symlink_metadata(&candidate_path).ok()?;
            if path_meta.file_type().is_symlink()
                || !path_meta.is_file()
                || (path_meta.dev(), path_meta.ino()) != (entry.dev, entry.ino)
            {
                return None;
            }
            Some(candidate_path)
        }

        fn resolve_verified_written_paths(&self, published: &[VerifiedStagedFile]) -> Vec<PathBuf> {
            if published.is_empty() {
                return Vec::new();
            }
            let Some((candidate_dir, candidate_dir_fd)) = self.resolve_verified_dir_path() else {
                return Vec::new();
            };
            let mut paths = Vec::with_capacity(published.len());
            for entry in published {
                if let Some(verified) =
                    self.verify_entry_at_dir(&candidate_dir, &candidate_dir_fd, entry)
                {
                    paths.push(verified);
                }
            }
            paths
        }

        pub(super) fn publish_take_files_exclusive<H, A>(
            &self,
            staging: &TakeStagingDir,
            verified_files: &[VerifiedStagedFile],
            cancel: &super::TakeCancellationToken,
            mut on_before_each: H,
            on_after_commit: A,
        ) -> Result<super::BatchPublishOutcome, String>
        where
            H: FnMut(usize, &str),
            A: FnOnce(),
        {
            if cancel.is_cancelled() {
                return Ok(super::BatchPublishOutcome::Cancelled);
            }
            self.verify_still_bound()
                .map_err(|e| format!("TARGET_INVALID: {e}"))?;
            staging.verify_still_bound()?;

            // Check every destination name is absent before publishing file 0.
            for entry in verified_files {
                if self.entry_exists_at(&entry.final_name)? {
                    return Err(format!(
                        "CONFLICT: '{}' already exists in this folder; refusing to overwrite.",
                        entry.final_name
                    ));
                }
            }

            let mut published: Vec<VerifiedStagedFile> = Vec::with_capacity(verified_files.len());
            let mut published_names: Vec<String> = Vec::with_capacity(verified_files.len());

            for (idx, entry) in verified_files.iter().enumerate() {
                if let Err(err) = self.verify_still_bound() {
                    if published.is_empty() {
                        return Err(format!("TARGET_INVALID: {err}"));
                    }
                    let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                    let verified_paths = self.resolve_verified_written_paths(&published);
                    let message = if verified_paths.is_empty() {
                        format!(
                            "The chosen folder moved or was replaced while saving, so its new location could not be confirmed. Preserved {} already-saved file(s) in the original folder.",
                            published.len()
                        )
                    } else {
                        format!(
                            "The chosen folder moved or was replaced while saving. Preserved {} already-saved file(s) in the moved folder.",
                            published.len()
                        )
                    };
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: verified_paths,
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message,
                    });
                }

                on_before_each(idx, &entry.final_name);

                // Re-verify destination binding AND staged file identity + contents right before rename.
                if let Err(err) = self.verify_still_bound() {
                    if published.is_empty() {
                        return Err(format!("TARGET_INVALID: {err}"));
                    }
                    let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                    let verified_paths = self.resolve_verified_written_paths(&published);
                    let message = if verified_paths.is_empty() {
                        format!(
                            "The chosen folder moved or was replaced while saving, so its new location could not be confirmed. Preserved {} already-saved file(s) in the original folder.",
                            published.len()
                        )
                    } else {
                        format!(
                            "The chosen folder moved or was replaced while saving. Preserved {} already-saved file(s) in the moved folder.",
                            published.len()
                        )
                    };
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: verified_paths,
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message,
                    });
                }

                let stage_check = staging.verify_staged_entry_fd(
                    &entry.final_name,
                    &entry.c_name,
                    Some((entry.dev, entry.ino)),
                    entry.size,
                    &entry.sha256,
                    if idx == 0 { Some(cancel) } else { None },
                );
                if let Err(err) = stage_check {
                    if err == super::TAKE_CANCELLED_SENTINEL && published.is_empty() {
                        return Ok(super::BatchPublishOutcome::Cancelled);
                    }
                    if published.is_empty() {
                        return Err(err);
                    }
                    let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: self.resolve_verified_written_paths(&published),
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message: format!(
                            "{err} Preserved {} already-saved file(s).",
                            published.len()
                        ),
                    });
                }

                // ONE atomic transition from Cancellable -> Committing immediately before file 0's rename.
                if idx == 0 && cancel.try_begin_commit().is_err() {
                    return Ok(super::BatchPublishOutcome::Cancelled);
                }

                let rc = unsafe {
                    libc::renameatx_np(
                        staging.stage_fd.as_raw_fd(),
                        entry.c_name.as_ptr(),
                        self.fd.as_raw_fd(),
                        entry.c_name.as_ptr(),
                        libc::RENAME_EXCL,
                    )
                };
                if rc != 0 {
                    let os_err = std::io::Error::last_os_error();
                    if published.is_empty() {
                        return match os_err.raw_os_error() {
                            Some(libc::EEXIST) => Err(format!(
                                "CONFLICT: '{}' already exists in this folder; refusing to overwrite.",
                                entry.final_name
                            )),
                            Some(libc::ENOTSUP) | Some(libc::EINVAL) => Err(format!(
                                "NON_LOCAL_VOLUME: {}",
                                super::TAKE_LOCAL_APFS_ERROR
                            )),
                            _ => Err(format!("Could not publish '{}': {os_err}", entry.final_name)),
                        };
                    }
                    // Never unlink already-published public files; preserve 0..idx and report partial outcome.
                    let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                    let reason = match os_err.raw_os_error() {
                        Some(libc::EEXIST) => format!(
                            "'{}' already exists in this folder; refusing to overwrite.",
                            entry.final_name
                        ),
                        Some(libc::ENOTSUP) | Some(libc::EINVAL) => {
                            super::TAKE_LOCAL_APFS_ERROR.to_owned()
                        }
                        _ => format!("Could not publish '{}': {os_err}", entry.final_name),
                    };
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: self.resolve_verified_written_paths(&published),
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message: format!(
                            "{reason} Preserved {} already-saved file(s).",
                            published.len()
                        ),
                    });
                }

                published.push(entry.clone());
                published_names.push(entry.final_name.clone());

                // Verify the committed entry via openat on target_fd. Never unlink if another writer touched it!
                if let Err(err) = verify_openat_regular_file(
                    &self.fd,
                    &entry.c_name,
                    Some((entry.dev, entry.ino)),
                    Some(self.dev),
                    entry.size,
                    &entry.sha256,
                    None,
                ) {
                    let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: self.resolve_verified_written_paths(&published),
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message: format!(
                            "Saved '{}' could not be confirmed unchanged ({err}); preserved already-saved file(s).",
                            entry.final_name
                        ),
                    });
                }
            }

            on_after_commit();
            let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };

            // Final post-commit verification: target_dir path STILL resolves to target_fd (dev, ino),
            // and every reported path still points to our exact verified (dev, ino, size) regular file.
            if self.verify_still_bound().is_err() {
                let verified_paths = self.resolve_verified_written_paths(&published);
                let message = if verified_paths.is_empty() {
                    format!(
                        "The chosen folder moved or was replaced while saving, so its new location could not be confirmed. {} file(s) were written to the original folder before it moved; preserved untouched.",
                        published.len()
                    )
                } else {
                    format!(
                        "The chosen folder moved or was replaced while saving. {} file(s) were written to the moved folder; preserved untouched.",
                        published.len()
                    )
                };
                return Ok(super::BatchPublishOutcome::Partial {
                    written_paths: verified_paths,
                    written_names: published_names,
                    failed_name: None,
                    message,
                });
            }
            for entry in &published {
                let dest_path = self.path.join(&entry.final_name);
                let path_ok = std::fs::symlink_metadata(&dest_path).ok().is_some_and(|m| {
                    !m.file_type().is_symlink()
                        && m.is_file()
                        && m.nlink() == 1
                        && m.len() == entry.size
                        && (m.dev(), m.ino()) == (entry.dev, entry.ino)
                });
                if !path_ok
                    || verify_openat_regular_file(
                        &self.fd,
                        &entry.c_name,
                        Some((entry.dev, entry.ino)),
                        Some(self.dev),
                        entry.size,
                        &entry.sha256,
                        None,
                    )
                    .is_err()
                {
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: self.resolve_verified_written_paths(&published),
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message: format!(
                            "Published file '{}' changed or moved before confirmation; preserved already-saved file(s).",
                            entry.final_name
                        ),
                    });
                }
            }

            let verified_paths = self.resolve_verified_written_paths(&published);
            if verified_paths.len() != published.len() {
                return Ok(super::BatchPublishOutcome::Partial {
                    written_paths: verified_paths,
                    written_names: published_names,
                    failed_name: None,
                    message: format!(
                        "The chosen folder or a saved file moved before confirmation. Preserved {} already-saved file(s).",
                        published.len()
                    ),
                });
            }

            Ok(super::BatchPublishOutcome::Committed {
                written_paths: verified_paths,
                written_names: published_names,
            })
        }
    }
}

#[cfg(any(not(target_os = "macos"), test))]
mod fallback_take_publish {
    use std::path::{Path, PathBuf};

    use super::STRICT_STAGE_COUNTER;

    #[cfg(unix)]
    use std::ffi::CString;
    #[cfg(unix)]
    use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
    #[cfg(unix)]
    use std::os::unix::ffi::OsStrExt;
    #[cfg(unix)]
    use std::os::unix::fs::MetadataExt;

    #[derive(Debug, Clone)]
    pub(super) struct VerifiedStagedFile {
        pub(super) final_name: String,
        #[cfg(unix)]
        pub(super) c_name: CString,
        pub(super) dev: u64,
        pub(super) ino: u64,
        pub(super) size: u64,
        pub(super) sha256: String,
    }

    #[cfg(unix)]
    fn fstat_fd(fd: &OwnedFd) -> Result<libc::stat, String> {
        let mut st = std::mem::MaybeUninit::<libc::stat>::zeroed();
        if unsafe { libc::fstat(fd.as_raw_fd(), st.as_mut_ptr()) } != 0 {
            return Err(format!(
                "Could not inspect directory or file handle: {}",
                std::io::Error::last_os_error()
            ));
        }
        Ok(unsafe { st.assume_init() })
    }

    #[cfg(unix)]
    #[allow(clippy::too_many_arguments)]
    fn verify_openat_regular_file(
        dir_fd: &OwnedFd,
        c_name: &CString,
        expected_id: Option<(u64, u64)>,
        expected_dev_only: Option<u64>,
        expected_size: u64,
        expected_hash: &str,
        cancel: Option<&super::TakeCancellationToken>,
    ) -> Result<(u64, u64), String> {
        use std::io::Read;
        use sha2::{Digest, Sha256};

        if cancel.is_some_and(super::TakeCancellationToken::is_cancelled) {
            return Err(super::TAKE_CANCELLED_SENTINEL.to_owned());
        }
        let fd = unsafe {
            libc::openat(
                dir_fd.as_raw_fd(),
                c_name.as_ptr(),
                libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_NONBLOCK | libc::O_CLOEXEC,
            )
        };
        if fd < 0 {
            return Err(format!(
                "Could not reopen staged file for verification: {}",
                std::io::Error::last_os_error()
            ));
        }
        let owned = unsafe { OwnedFd::from_raw_fd(fd) };
        let st = fstat_fd(&owned)?;
        if (st.st_mode & libc::S_IFMT) != libc::S_IFREG {
            return Err("Staged export entry is not a regular file.".to_owned());
        }
        if st.st_nlink != 1 {
            return Err("Staged export file is not an independent copy.".to_owned());
        }
        let dev = st.st_dev as u64;
        let ino = st.st_ino as u64;
        if let Some(exp_dev) = expected_dev_only {
            if dev != exp_dev {
                return Err("Staged export file is not on the destination volume.".to_owned());
            }
        }
        if let Some((exp_dev, exp_ino)) = expected_id {
            if (dev, ino) != (exp_dev, exp_ino) {
                return Err("Staged export file was replaced before publication.".to_owned());
            }
        }
        if st.st_size < 0 || (st.st_size as u64) != expected_size {
            return Err("Destination file length does not match the original.".to_owned());
        }
        let flags = unsafe { libc::fcntl(owned.as_raw_fd(), libc::F_GETFL) };
        if flags >= 0 && (flags & libc::O_NONBLOCK) != 0 {
            let _ = unsafe {
                libc::fcntl(owned.as_raw_fd(), libc::F_SETFL, flags & !libc::O_NONBLOCK)
            };
        }

        let mut file = std::fs::File::from(owned);
        let mut digest = Sha256::new();
        let mut buf = [0u8; 128 * 1024];
        let mut read_total: u64 = 0;
        loop {
            if cancel.is_some_and(super::TakeCancellationToken::is_cancelled) {
                return Err(super::TAKE_CANCELLED_SENTINEL.to_owned());
            }
            let n = match file.read(&mut buf) {
                Ok(0) => break,
                Ok(n) => n,
                Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
                Err(e) => return Err(format!("Could not read staged file for verification: {e}")),
            };
            digest.update(&buf[..n]);
            read_total = read_total.saturating_add(n as u64);
            if read_total > expected_size {
                return Err("Destination file changed while verifying.".to_owned());
            }
        }
        if read_total != expected_size {
            return Err("Destination file changed while verifying.".to_owned());
        }
        let actual_hash = format!("{:x}", digest.finalize());
        if !expected_hash.eq_ignore_ascii_case(&actual_hash) {
            return Err("Destination file checksum does not match the original.".to_owned());
        }
        let post_meta = file
            .metadata()
            .map_err(|e| format!("Could not re-stat staged file: {e}"))?;
        if !post_meta.is_file()
            || post_meta.nlink() != 1
            || post_meta.len() != expected_size
            || (post_meta.dev(), post_meta.ino()) != (dev, ino)
        {
            return Err("Staged export file changed during verification.".to_owned());
        }
        Ok((dev, ino))
    }

    #[cfg(windows)]
    mod win_identity {
        use std::os::windows::fs::OpenOptionsExt;
        use std::os::windows::io::AsRawHandle;
        use std::path::Path;

        use windows_sys::Win32::Foundation::HANDLE;
        use windows_sys::Win32::Storage::FileSystem::{
            FileDispositionInfo, GetFileInformationByHandle, SetFileInformationByHandle,
            BY_HANDLE_FILE_INFORMATION, DELETE, FILE_ATTRIBUTE_DIRECTORY,
            FILE_ATTRIBUTE_REPARSE_POINT, FILE_DISPOSITION_INFO, FILE_FLAG_BACKUP_SEMANTICS,
            FILE_FLAG_OPEN_REPARSE_POINT, FILE_READ_ATTRIBUTES, FILE_SHARE_DELETE,
            FILE_SHARE_READ, FILE_SHARE_WRITE,
        };

        pub(super) fn file_handle_id(file: &std::fs::File) -> Result<(u64, u64, u32, u32), String> {
            let mut info: BY_HANDLE_FILE_INFORMATION = unsafe { std::mem::zeroed() };
            let ok = unsafe {
                GetFileInformationByHandle(file.as_raw_handle() as HANDLE, &mut info)
            };
            if ok == 0 {
                return Err(format!(
                    "Could not inspect Windows file identity: {}",
                    std::io::Error::last_os_error()
                ));
            }
            let vol = info.dwVolumeSerialNumber as u64;
            let idx = ((info.nFileIndexHigh as u64) << 32) | (info.nFileIndexLow as u64);
            Ok((vol, idx, info.dwFileAttributes, info.nNumberOfLinks))
        }

        pub(super) fn path_identity_no_follow(path: &Path) -> Result<(u64, u64, u32, u32), String> {
            let file = std::fs::OpenOptions::new()
                .access_mode(FILE_READ_ATTRIBUTES)
                .share_mode(FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE)
                .custom_flags(FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT)
                .open(path)
                .map_err(|e| format!("Could not inspect path identity: {e}"))?;
            file_handle_id(&file)
        }

        pub(super) fn delete_if_identity_matches(
            path: &Path,
            expected_vol: u64,
            expected_idx: u64,
            expect_dir: bool,
            expected_nlink: Option<u32>,
        ) -> Result<bool, String> {
            let file = match std::fs::OpenOptions::new()
                .access_mode(DELETE | FILE_READ_ATTRIBUTES)
                .share_mode(FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE)
                .custom_flags(FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT)
                .open(path)
            {
                Ok(f) => f,
                Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(false),
                Err(e) => return Err(format!("could not open handle for cleanup: {e}")),
            };
            let (vol, idx, attrs, nlink) = file_handle_id(&file)?;
            let is_reparse = (attrs & FILE_ATTRIBUTE_REPARSE_POINT) != 0;
            let is_dir = (attrs & FILE_ATTRIBUTE_DIRECTORY) != 0;
            let nlink_ok = expected_nlink.map_or(true, |expected| nlink == expected);
            let matches = !is_reparse
                && is_dir == expect_dir
                && (vol, idx) == (expected_vol, expected_idx)
                && nlink_ok;
            if !matches {
                return Err("entry was replaced or modified; preserved".to_owned());
            }
            let disp = FILE_DISPOSITION_INFO { DeleteFile: 1 };
            let set_ok = unsafe {
                SetFileInformationByHandle(
                    file.as_raw_handle() as HANDLE,
                    FileDispositionInfo,
                    (&disp as *const FILE_DISPOSITION_INFO).cast(),
                    std::mem::size_of::<FILE_DISPOSITION_INFO>() as u32,
                )
            };
            if set_ok == 0 {
                return Err(format!(
                    "could not remove verified entry: {}",
                    std::io::Error::last_os_error()
                ));
            }
            Ok(true)
        }
    }

    #[cfg(windows)]
    pub(super) fn preflight_take_windows_dir(path: &Path) -> Result<(), String> {
        if !path.is_absolute() {
            return Err("Destination folder must be an absolute path.".to_owned());
        }
        let (_, _, attrs, _) = win_identity::path_identity_no_follow(path)?;
        if (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
            return Err("Choose a regular local folder on this device.".to_owned());
        }
        if (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY) == 0 {
            return Err("Destination path is not an active directory.".to_owned());
        }
        Ok(())
    }

    #[cfg(not(unix))]
    fn verify_path_regular_file(
        path: &Path,
        expected_id: Option<(u64, u64)>,
        expected_size: u64,
        expected_hash: &str,
        cancel: Option<&super::TakeCancellationToken>,
    ) -> Result<(u64, u64), String> {
        use std::io::Read;
        use sha2::{Digest, Sha256};

        if cancel.is_some_and(super::TakeCancellationToken::is_cancelled) {
            return Err(super::TAKE_CANCELLED_SENTINEL.to_owned());
        }
        let link_meta = std::fs::symlink_metadata(path)
            .map_err(|e| format!("Could not stat staged file: {e}"))?;
        if link_meta.file_type().is_symlink() || !link_meta.is_file() {
            return Err("Staged export entry is not a regular file.".to_owned());
        }
        #[cfg(windows)]
        let mut file = {
            use std::os::windows::fs::OpenOptionsExt;
            std::fs::OpenOptions::new()
                .read(true)
                .custom_flags(
                    windows_sys::Win32::Storage::FileSystem::FILE_FLAG_OPEN_REPARSE_POINT,
                )
                .open(path)
                .map_err(|e| format!("Could not reopen staged file for verification: {e}"))?
        };
        #[cfg(not(windows))]
        let mut file = std::fs::File::open(path)
            .map_err(|e| format!("Could not reopen staged file for verification: {e}"))?;
        let meta = file
            .metadata()
            .map_err(|e| format!("Could not stat staged file: {e}"))?;
        if !meta.is_file() {
            return Err("Staged export entry is not a regular file.".to_owned());
        }
        #[cfg(windows)]
        let (dev, ino) = {
            let (vol, idx, attrs, nlink) = win_identity::file_handle_id(&file)?;
            if (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT) != 0
                || (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY) != 0
            {
                return Err("Staged export entry is not a regular file.".to_owned());
            }
            if nlink != 1 {
                return Err("Staged export file is not an independent copy.".to_owned());
            }
            if let Some((exp_dev, exp_ino)) = expected_id {
                if (vol, idx) != (exp_dev, exp_ino) {
                    return Err("Staged export file was replaced before publication.".to_owned());
                }
            }
            (vol, idx)
        };
        #[cfg(not(windows))]
        let (dev, ino) = {
            let _ = expected_id;
            (0u64, 0u64)
        };

        if meta.len() != expected_size {
            return Err("Destination file length does not match the original.".to_owned());
        }
        let mut digest = Sha256::new();
        let mut buf = [0u8; 128 * 1024];
        let mut read_total: u64 = 0;
        loop {
            if cancel.is_some_and(super::TakeCancellationToken::is_cancelled) {
                return Err(super::TAKE_CANCELLED_SENTINEL.to_owned());
            }
            let n = match file.read(&mut buf) {
                Ok(0) => break,
                Ok(n) => n,
                Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
                Err(e) => return Err(format!("Could not read staged file for verification: {e}")),
            };
            digest.update(&buf[..n]);
            read_total = read_total.saturating_add(n as u64);
            if read_total > expected_size {
                return Err("Destination file changed while verifying.".to_owned());
            }
        }
        if read_total != expected_size {
            return Err("Destination file changed while verifying.".to_owned());
        }
        let actual_hash = format!("{:x}", digest.finalize());
        if !expected_hash.eq_ignore_ascii_case(&actual_hash) {
            return Err("Destination file checksum does not match the original.".to_owned());
        }
        // Keep verification strictly read-only (no sync_data / FlushFileBuffers on a GENERIC_READ
        // handle on Windows; the writable download handle already flushed and synced before drop).
        #[cfg(windows)]
        {
            let (post_vol, post_idx, post_attrs, post_nlink) = win_identity::file_handle_id(&file)?;
            let post_meta = file
                .metadata()
                .map_err(|e| format!("Could not re-stat staged file: {e}"))?;
            if (post_attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT)
                != 0
                || (post_attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY)
                    != 0
                || post_nlink != 1
                || post_meta.len() != expected_size
                || (post_vol, post_idx) != (dev, ino)
            {
                return Err("Staged export file changed during verification.".to_owned());
            }
        }
        Ok((dev, ino))
    }

    pub(super) struct TakeStagingDir {
        #[cfg(unix)]
        parent_fd: OwnedFd,
        #[cfg(unix)]
        parent_dev: u64,
        #[cfg(unix)]
        parent_ino: u64,
        #[cfg(unix)]
        stage_name: CString,
        #[cfg(unix)]
        stage_fd: OwnedFd,
        stage_dev: u64,
        stage_ino: u64,
        pub(super) stage_path: PathBuf,
        #[cfg(unix)]
        owned_entries: Vec<(CString, u64, u64)>,
        #[cfg(not(unix))]
        owned_entries: Vec<(String, u64, u64)>,
        cleaned: bool,
    }

    impl TakeStagingDir {
        pub(super) fn verify_still_bound(&self) -> Result<(), String> {
            #[cfg(unix)]
            {
                let parent_st = fstat_fd(&self.parent_fd)?;
                if parent_st.st_nlink == 0
                    || (parent_st.st_dev as u64, parent_st.st_ino as u64)
                        != (self.parent_dev, self.parent_ino)
                {
                    return Err("Private staging parent folder changed before publication.".to_owned());
                }
                let stage_st = fstat_fd(&self.stage_fd)?;
                if stage_st.st_nlink == 0
                    || (stage_st.st_dev as u64, stage_st.st_ino as u64)
                        != (self.stage_dev, self.stage_ino)
                {
                    return Err("Private staging folder was removed or changed before publication.".to_owned());
                }
                let mut at_st = std::mem::MaybeUninit::<libc::stat>::zeroed();
                let rc = unsafe {
                    libc::fstatat(
                        self.parent_fd.as_raw_fd(),
                        self.stage_name.as_ptr(),
                        at_st.as_mut_ptr(),
                        libc::AT_SYMLINK_NOFOLLOW,
                    )
                };
                if rc != 0 {
                    return Err("Private staging folder was moved before publication.".to_owned());
                }
                let at_st = unsafe { at_st.assume_init() };
                if (at_st.st_dev as u64, at_st.st_ino as u64) != (self.stage_dev, self.stage_ino) {
                    return Err("Private staging folder was replaced before publication.".to_owned());
                }
                let meta = std::fs::symlink_metadata(&self.stage_path).map_err(|_| {
                    "Private staging folder is no longer reachable at its original path.".to_owned()
                })?;
                if meta.file_type().is_symlink()
                    || !meta.is_dir()
                    || (meta.dev(), meta.ino()) != (self.stage_dev, self.stage_ino)
                {
                    return Err("Private staging folder was replaced before publication.".to_owned());
                }
                Ok(())
            }
            #[cfg(windows)]
            {
                let (vol, idx, attrs, _) = win_identity::path_identity_no_follow(&self.stage_path)?;
                let is_reparse = (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT) != 0;
                let is_dir = (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY) != 0;
                if is_reparse || !is_dir || (vol, idx) != (self.stage_dev, self.stage_ino) {
                    return Err("Private staging folder was replaced before publication.".to_owned());
                }
                Ok(())
            }
            #[cfg(all(not(unix), not(windows)))]
            {
                let meta = std::fs::symlink_metadata(&self.stage_path).map_err(|_| {
                    "Private staging folder is no longer reachable at its original path.".to_owned()
                })?;
                if meta.file_type().is_symlink() || !meta.is_dir() {
                    return Err("Private staging folder was replaced before publication.".to_owned());
                }
                Ok(())
            }
        }

        pub(super) fn create_staged_file(
            &mut self,
            name: &str,
        ) -> Result<(std::fs::File, u64, u64), String> {
            self.verify_still_bound()?;
            #[cfg(unix)]
            {
                let c_name = CString::new(name.as_bytes())
                    .map_err(|_| "Invalid staged file name.".to_owned())?;
                let fd = unsafe {
                    libc::openat(
                        self.stage_fd.as_raw_fd(),
                        c_name.as_ptr(),
                        libc::O_WRONLY
                            | libc::O_CREAT
                            | libc::O_EXCL
                            | libc::O_NOFOLLOW
                            | libc::O_CLOEXEC,
                        0o600 as libc::c_uint,
                    )
                };
                if fd < 0 {
                    return Err(format!(
                        "Could not create staged file: {}",
                        std::io::Error::last_os_error()
                    ));
                }
                let owned = unsafe { OwnedFd::from_raw_fd(fd) };
                let _ = unsafe { libc::fchmod(owned.as_raw_fd(), 0o600) };
                let st = fstat_fd(&owned)?;
                if (st.st_mode & libc::S_IFMT) != libc::S_IFREG
                    || st.st_nlink != 1
                    || st.st_dev as u64 != self.stage_dev
                {
                    return Err("Created staged file did not match expected identity.".to_owned());
                }
                let dev = st.st_dev as u64;
                let ino = st.st_ino as u64;
                self.owned_entries.push((c_name, dev, ino));
                Ok((std::fs::File::from(owned), dev, ino))
            }
            #[cfg(not(unix))]
            {
                let path = self.stage_path.join(name);
                let file = std::fs::File::create_new(&path)
                    .map_err(|e| format!("Could not create staged file: {e}"))?;
                #[cfg(windows)]
                let (dev, ino) = {
                    let (vol, idx, attrs, nlink) = win_identity::file_handle_id(&file)?;
                    if (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT)
                        != 0
                        || (attrs
                            & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY)
                            != 0
                        || nlink != 1
                        || vol != self.stage_dev
                    {
                        return Err("Created staged file did not match expected identity.".to_owned());
                    }
                    (vol, idx)
                };
                #[cfg(not(windows))]
                let (dev, ino) = (0u64, 0u64);
                self.owned_entries.push((name.to_owned(), dev, ino));
                Ok((file, dev, ino))
            }
        }

        #[allow(clippy::too_many_arguments)]
        pub(super) fn verify_staged_entry(
            &self,
            final_name: &str,
            expected_id: Option<(u64, u64)>,
            expected_size: u64,
            expected_hash: &str,
            cancel: Option<&super::TakeCancellationToken>,
        ) -> Result<VerifiedStagedFile, String> {
            if cancel.is_some_and(super::TakeCancellationToken::is_cancelled) {
                return Err(super::TAKE_CANCELLED_SENTINEL.to_owned());
            }
            self.verify_still_bound()?;
            #[cfg(unix)]
            {
                let c_name = CString::new(final_name.as_bytes())
                    .map_err(|_| "Invalid staged file name.".to_owned())?;
                let (dev, ino) = verify_openat_regular_file(
                    &self.stage_fd,
                    &c_name,
                    expected_id,
                    Some(self.stage_dev),
                    expected_size,
                    expected_hash,
                    cancel,
                )?;
                Ok(VerifiedStagedFile {
                    final_name: final_name.to_owned(),
                    c_name,
                    dev,
                    ino,
                    size: expected_size,
                    sha256: expected_hash.to_owned(),
                })
            }
            #[cfg(not(unix))]
            {
                let (dev, ino) = verify_path_regular_file(
                    &self.stage_path.join(final_name),
                    expected_id,
                    expected_size,
                    expected_hash,
                    cancel,
                )?;
                Ok(VerifiedStagedFile {
                    final_name: final_name.to_owned(),
                    dev,
                    ino,
                    size: expected_size,
                    sha256: expected_hash.to_owned(),
                })
            }
        }

        fn cleanup_inner(&mut self) -> Result<(), String> {
            if self.cleaned {
                return Ok(());
            }
            self.cleaned = true;
            let mut problems = Vec::new();

            #[cfg(unix)]
            {
                for (c_name, exp_dev, exp_ino) in &self.owned_entries {
                    let fd = unsafe {
                        libc::openat(
                            self.stage_fd.as_raw_fd(),
                            c_name.as_ptr(),
                            libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_NONBLOCK | libc::O_CLOEXEC,
                        )
                    };
                    if fd < 0 {
                        let err = std::io::Error::last_os_error();
                        if err.raw_os_error() == Some(libc::ENOENT) {
                            continue;
                        }
                        problems.push(format!(
                            "could not inspect staged entry '{}': {err}",
                            c_name.to_string_lossy()
                        ));
                        continue;
                    }
                    let owned = unsafe { OwnedFd::from_raw_fd(fd) };
                    match fstat_fd(&owned) {
                        Ok(st)
                            if (st.st_mode & libc::S_IFMT) == libc::S_IFREG
                                && (st.st_dev as u64, st.st_ino as u64)
                                    == (*exp_dev, *exp_ino) =>
                        {
                            drop(owned);
                            let rc = unsafe {
                                libc::unlinkat(self.stage_fd.as_raw_fd(), c_name.as_ptr(), 0)
                            };
                            if rc != 0 {
                                let err = std::io::Error::last_os_error();
                                if err.raw_os_error() != Some(libc::ENOENT) {
                                    problems.push(format!(
                                        "could not remove staged file '{}': {err}",
                                        c_name.to_string_lossy()
                                    ));
                                }
                            }
                        }
                        Ok(_) => problems.push(format!(
                            "preserved unexpected entry '{}' in staging folder",
                            c_name.to_string_lossy()
                        )),
                        Err(e) => problems.push(e),
                    }
                }

                let parent_ok = fstat_fd(&self.parent_fd).ok().is_some_and(|st| {
                    st.st_nlink > 0
                        && (st.st_dev as u64, st.st_ino as u64)
                            == (self.parent_dev, self.parent_ino)
                });
                if !parent_ok {
                    problems.push("staging parent directory changed; preserved replacement".to_owned());
                } else {
                    let mut at_st = std::mem::MaybeUninit::<libc::stat>::zeroed();
                    let rc = unsafe {
                        libc::fstatat(
                            self.parent_fd.as_raw_fd(),
                            self.stage_name.as_ptr(),
                            at_st.as_mut_ptr(),
                            libc::AT_SYMLINK_NOFOLLOW,
                        )
                    };
                    if rc == 0 {
                        let at_st = unsafe { at_st.assume_init() };
                        if (at_st.st_mode & libc::S_IFMT) == libc::S_IFDIR
                            && (at_st.st_dev as u64, at_st.st_ino as u64)
                                == (self.stage_dev, self.stage_ino)
                        {
                            let rm_rc = unsafe {
                                libc::unlinkat(
                                    self.parent_fd.as_raw_fd(),
                                    self.stage_name.as_ptr(),
                                    libc::AT_REMOVEDIR,
                                )
                            };
                            if rm_rc != 0 {
                                let err = std::io::Error::last_os_error();
                                if err.raw_os_error() != Some(libc::ENOENT) {
                                    problems.push(format!(
                                        "could not remove private staging directory: {err}"
                                    ));
                                }
                            }
                        } else {
                            problems.push(
                                "private staging directory was moved or replaced; unrelated folder preserved"
                                    .to_owned(),
                            );
                        }
                    } else {
                        let err = std::io::Error::last_os_error();
                        if err.raw_os_error() != Some(libc::ENOENT) {
                            problems.push(format!("could not verify private staging directory: {err}"));
                        } else {
                            problems.push(
                                "private staging directory was moved before cleanup".to_owned(),
                            );
                        }
                    }
                }
            }

            #[cfg(windows)]
            {
                if let Err(e) = self.verify_still_bound() {
                    return Err(format!("{e}; unrelated folder preserved"));
                }
                for (name, exp_vol, exp_idx) in &self.owned_entries {
                    let p = self.stage_path.join(name);
                    if let Err(e) = win_identity::delete_if_identity_matches(
                        &p,
                        *exp_vol,
                        *exp_idx,
                        false,
                        Some(1),
                    ) {
                        problems.push(format!("staged entry '{name}': {e}"));
                    }
                }
                if let Err(e) = win_identity::delete_if_identity_matches(
                    &self.stage_path,
                    self.stage_dev,
                    self.stage_ino,
                    true,
                    None,
                ) {
                    problems.push(format!("private staging directory: {e}"));
                }
            }

            #[cfg(all(not(unix), not(windows)))]
            {
                // Fail closed when platform file-identity handles are unavailable: never blindly remove by path.
                let _ = (self.stage_dev, self.stage_ino);
                problems.push(format!(
                    "could not verify handle identity for staging directory '{}'; preserved",
                    self.stage_path.display()
                ));
            }

            if problems.is_empty() {
                Ok(())
            } else {
                Err(problems.join("; "))
            }
        }

        pub(super) fn cleanup(mut self) -> Result<(), String> {
            self.cleanup_inner()
        }
    }

    impl Drop for TakeStagingDir {
        fn drop(&mut self) {
            let _ = self.cleanup_inner();
        }
    }

    pub(super) struct FallbackDirHandle {
        pub(super) path: PathBuf,
        #[cfg(unix)]
        fd: OwnedFd,
        dev: u64,
        ino: u64,
    }

    impl FallbackDirHandle {
        pub(super) fn open_for_take(path: &Path) -> Result<Self, String> {
            if !path.is_absolute() {
                return Err("TARGET_INVALID: Destination folder must be an absolute path.".to_owned());
            }
            #[cfg(unix)]
            {
                let c_path = CString::new(path.as_os_str().as_bytes())
                    .map_err(|_| "TARGET_INVALID: Destination path contains an invalid NUL byte.".to_owned())?;
                let raw_fd = unsafe {
                    libc::open(
                        c_path.as_ptr(),
                        libc::O_RDONLY | libc::O_DIRECTORY | libc::O_CLOEXEC,
                    )
                };
                if raw_fd < 0 {
                    return Err(format!(
                        "TARGET_INVALID: Could not open destination folder: {}",
                        std::io::Error::last_os_error()
                    ));
                }
                let fd = unsafe { OwnedFd::from_raw_fd(raw_fd) };
                let st = fstat_fd(&fd).map_err(|e| format!("TARGET_INVALID: {e}"))?;
                if (st.st_mode & libc::S_IFMT) != libc::S_IFDIR || st.st_nlink == 0 {
                    return Err("TARGET_INVALID: Destination path is not an active directory.".to_owned());
                }
                Ok(Self {
                    path: path.to_path_buf(),
                    fd,
                    dev: st.st_dev as u64,
                    ino: st.st_ino as u64,
                })
            }
            #[cfg(windows)]
            {
                let (vol, idx, attrs, _) = win_identity::path_identity_no_follow(path)
                    .map_err(|e| format!("TARGET_INVALID: {e}"))?;
                if (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT)
                    != 0
                {
                    return Err(
                        "TARGET_INVALID: Choose a regular local folder on this device.".to_owned(),
                    );
                }
                if (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY) == 0 {
                    return Err("TARGET_INVALID: Destination path is not an active directory.".to_owned());
                }
                Ok(Self {
                    path: path.to_path_buf(),
                    dev: vol,
                    ino: idx,
                })
            }
            #[cfg(all(not(unix), not(windows)))]
            {
                let meta = std::fs::metadata(path)
                    .map_err(|e| format!("TARGET_INVALID: Could not open destination folder: {e}"))?;
                if !meta.is_dir() {
                    return Err("TARGET_INVALID: Destination path is not an active directory.".to_owned());
                }
                Ok(Self {
                    path: path.to_path_buf(),
                    dev: 0,
                    ino: 0,
                })
            }
        }

        pub(super) fn verify_still_bound(&self) -> Result<(), String> {
            #[cfg(unix)]
            {
                let fd_st = fstat_fd(&self.fd)?;
                if fd_st.st_nlink == 0
                    || (fd_st.st_dev as u64, fd_st.st_ino as u64) != (self.dev, self.ino)
                {
                    return Err("Destination folder was removed or changed before publication.".to_owned());
                }
                let meta = std::fs::metadata(&self.path).map_err(|_| {
                    "Destination folder is no longer reachable at its original path.".to_owned()
                })?;
                if !meta.is_dir() || (meta.dev(), meta.ino()) != (self.dev, self.ino) {
                    return Err(
                        "Destination folder changed or was replaced before publication.".to_owned(),
                    );
                }
                Ok(())
            }
            #[cfg(windows)]
            {
                let (vol, idx, attrs, _) = win_identity::path_identity_no_follow(&self.path)?;
                if (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT)
                    != 0
                    || (attrs & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY)
                        == 0
                    || (vol, idx) != (self.dev, self.ino)
                {
                    return Err(
                        "Destination folder changed or was replaced before publication.".to_owned(),
                    );
                }
                Ok(())
            }
            #[cfg(all(not(unix), not(windows)))]
            {
                let meta = std::fs::metadata(&self.path).map_err(|_| {
                    "Destination folder is no longer reachable at its original path.".to_owned()
                })?;
                if !meta.is_dir() {
                    return Err("Destination path is not an active directory.".to_owned());
                }
                Ok(())
            }
        }

        pub(super) fn create_take_staging(&self) -> Result<TakeStagingDir, String> {
            // Create private staging inside `target_dir` so staging and destination are guaranteed same-volume.
            let pid = std::process::id();
            let mut last_err = String::from("Could not create private staging directory.");
            #[cfg(unix)]
            {
                for _ in 0..32 {
                    let nonce =
                        STRICT_STAGE_COUNTER.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
                    let name = format!(".wzyrm-take-{pid}-{nonce}");
                    let stage_name = CString::new(name.as_bytes())
                        .map_err(|_| "Invalid staging directory name.".to_owned())?;
                    let rc = unsafe {
                        libc::mkdirat(self.fd.as_raw_fd(), stage_name.as_ptr(), 0o700)
                    };
                    if rc != 0 {
                        let err = std::io::Error::last_os_error();
                        if err.raw_os_error() == Some(libc::EEXIST) {
                            continue;
                        }
                        last_err = format!("Could not create private staging directory: {err}");
                        break;
                    }
                    let stage_fd_raw = unsafe {
                        libc::openat(
                            self.fd.as_raw_fd(),
                            stage_name.as_ptr(),
                            libc::O_RDONLY | libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC,
                        )
                    };
                    if stage_fd_raw < 0 {
                        let err = std::io::Error::last_os_error();
                        unsafe {
                            libc::unlinkat(
                                self.fd.as_raw_fd(),
                                stage_name.as_ptr(),
                                libc::AT_REMOVEDIR,
                            );
                        }
                        last_err = format!("Could not open private staging directory: {err}");
                        break;
                    }
                    let stage_fd = unsafe { OwnedFd::from_raw_fd(stage_fd_raw) };
                    let _ = unsafe { libc::fchmod(stage_fd.as_raw_fd(), 0o700) };
                    let sst = match fstat_fd(&stage_fd) {
                        Ok(st) => st,
                        Err(e) => {
                            unsafe {
                                libc::unlinkat(
                                    self.fd.as_raw_fd(),
                                    stage_name.as_ptr(),
                                    libc::AT_REMOVEDIR,
                                );
                            }
                            last_err = e;
                            break;
                        }
                    };
                    if sst.st_dev as u64 != self.dev {
                        unsafe {
                            libc::unlinkat(
                                self.fd.as_raw_fd(),
                                stage_name.as_ptr(),
                                libc::AT_REMOVEDIR,
                            );
                        }
                        last_err =
                            "Staging directory is not on the destination volume.".to_owned();
                        break;
                    }
                    let dup_raw = unsafe { libc::fcntl(self.fd.as_raw_fd(), libc::F_DUPFD_CLOEXEC, 0) };
                    if dup_raw < 0 {
                        let err = std::io::Error::last_os_error();
                        unsafe {
                            libc::unlinkat(
                                self.fd.as_raw_fd(),
                                stage_name.as_ptr(),
                                libc::AT_REMOVEDIR,
                            );
                        }
                        last_err = format!("Could not pin staging parent handle: {err}");
                        break;
                    }
                    let parent_fd = unsafe { OwnedFd::from_raw_fd(dup_raw) };
                    return Ok(TakeStagingDir {
                        parent_fd,
                        parent_dev: self.dev,
                        parent_ino: self.ino,
                        stage_name,
                        stage_fd,
                        stage_dev: sst.st_dev as u64,
                        stage_ino: sst.st_ino as u64,
                        stage_path: self.path.join(&name),
                        owned_entries: Vec::new(),
                        cleaned: false,
                    });
                }
                Err(last_err)
            }
            #[cfg(not(unix))]
            {
                for _ in 0..32 {
                    let nonce =
                        STRICT_STAGE_COUNTER.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
                    let stage_path = self.path.join(format!(".wzyrm-take-{pid}-{nonce}"));
                    match std::fs::create_dir(&stage_path) {
                        Ok(()) => {
                            #[cfg(windows)]
                            let (stage_dev, stage_ino) = {
                                let (vol, idx, attrs, _) =
                                    win_identity::path_identity_no_follow(&stage_path)?;
                                if (attrs
                                    & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT)
                                    != 0
                                    || (attrs
                                        & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY)
                                        == 0
                                    || vol != self.dev
                                {
                                    return Err(
                                        "Staging directory is not on the destination volume."
                                            .to_owned(),
                                    );
                                }
                                (vol, idx)
                            };
                            #[cfg(not(windows))]
                            let (stage_dev, stage_ino) = (0u64, 0u64);
                            return Ok(TakeStagingDir {
                                stage_dev,
                                stage_ino,
                                stage_path,
                                owned_entries: Vec::new(),
                                cleaned: false,
                            });
                        }
                        Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
                        Err(e) => {
                            last_err = format!("Could not create private staging directory: {e}");
                            break;
                        }
                    }
                }
                Err(last_err)
            }
        }

        fn resolve_verified_written_paths(&self, published: &[VerifiedStagedFile]) -> Vec<PathBuf> {
            if published.is_empty() || self.verify_still_bound().is_err() {
                return Vec::new();
            }
            #[cfg(unix)]
            {
                let Ok(c_path) = CString::new(self.path.as_os_str().as_bytes()) else {
                    return Vec::new();
                };
                let raw_fd = unsafe {
                    libc::open(
                        c_path.as_ptr(),
                        libc::O_RDONLY | libc::O_DIRECTORY | libc::O_CLOEXEC,
                    )
                };
                if raw_fd < 0 {
                    return Vec::new();
                }
                let dir_fd = unsafe { OwnedFd::from_raw_fd(raw_fd) };
                let Ok(dir_st) = fstat_fd(&dir_fd) else {
                    return Vec::new();
                };
                if dir_st.st_nlink == 0
                    || (dir_st.st_mode & libc::S_IFMT) != libc::S_IFDIR
                    || (dir_st.st_dev as u64, dir_st.st_ino as u64) != (self.dev, self.ino)
                {
                    return Vec::new();
                }
                let mut paths = Vec::with_capacity(published.len());
                for entry in published {
                    let mut pinned_st = std::mem::MaybeUninit::<libc::stat>::zeroed();
                    let rc_pinned = unsafe {
                        libc::fstatat(
                            self.fd.as_raw_fd(),
                            entry.c_name.as_ptr(),
                            pinned_st.as_mut_ptr(),
                            libc::AT_SYMLINK_NOFOLLOW,
                        )
                    };
                    if rc_pinned != 0 {
                        continue;
                    }
                    let pinned_st = unsafe { pinned_st.assume_init() };
                    if (pinned_st.st_mode & libc::S_IFMT) != libc::S_IFREG
                        || (pinned_st.st_dev as u64, pinned_st.st_ino as u64)
                            != (entry.dev, entry.ino)
                    {
                        continue;
                    }
                    let open_fd = unsafe {
                        libc::openat(
                            dir_fd.as_raw_fd(),
                            entry.c_name.as_ptr(),
                            libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_NONBLOCK | libc::O_CLOEXEC,
                        )
                    };
                    if open_fd < 0 {
                        continue;
                    }
                    let owned = unsafe { OwnedFd::from_raw_fd(open_fd) };
                    let Ok(open_st) = fstat_fd(&owned) else {
                        continue;
                    };
                    if (open_st.st_mode & libc::S_IFMT) != libc::S_IFREG
                        || (open_st.st_dev as u64, open_st.st_ino as u64)
                            != (entry.dev, entry.ino)
                    {
                        continue;
                    }
                    let candidate = self.path.join(&entry.final_name);
                    let Ok(meta) = std::fs::symlink_metadata(&candidate) else {
                        continue;
                    };
                    if meta.file_type().is_symlink()
                        || !meta.is_file()
                        || (meta.dev(), meta.ino()) != (entry.dev, entry.ino)
                    {
                        continue;
                    }
                    paths.push(candidate);
                }
                paths
            }
            #[cfg(windows)]
            {
                let mut paths = Vec::with_capacity(published.len());
                for entry in published {
                    let candidate = self.path.join(&entry.final_name);
                    let Ok((vol, idx, attrs, _)) = win_identity::path_identity_no_follow(&candidate)
                    else {
                        continue;
                    };
                    let is_reparse = (attrs
                        & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_REPARSE_POINT)
                        != 0;
                    let is_dir = (attrs
                        & windows_sys::Win32::Storage::FileSystem::FILE_ATTRIBUTE_DIRECTORY)
                        != 0;
                    if !is_reparse && !is_dir && (vol, idx) == (entry.dev, entry.ino) {
                        paths.push(candidate);
                    }
                }
                paths
            }
            #[cfg(all(not(unix), not(windows)))]
            {
                let mut paths = Vec::with_capacity(published.len());
                for entry in published {
                    let candidate = self.path.join(&entry.final_name);
                    if let Ok(meta) = std::fs::symlink_metadata(&candidate) {
                        if !meta.file_type().is_symlink() && meta.is_file() {
                            paths.push(candidate);
                        }
                    }
                }
                paths
            }
        }

        pub(super) fn publish_take_files_exclusive<H, A>(
            &self,
            staging: &TakeStagingDir,
            verified_files: &[VerifiedStagedFile],
            cancel: &super::TakeCancellationToken,
            mut on_before_each: H,
            on_after_commit: A,
        ) -> Result<super::BatchPublishOutcome, String>
        where
            H: FnMut(usize, &str),
            A: FnOnce(),
        {
            if cancel.is_cancelled() {
                return Ok(super::BatchPublishOutcome::Cancelled);
            }
            self.verify_still_bound()
                .map_err(|e| format!("TARGET_INVALID: {e}"))?;
            staging.verify_still_bound()?;

            for entry in verified_files {
                #[cfg(unix)]
                {
                    let mut st = std::mem::MaybeUninit::<libc::stat>::zeroed();
                    let rc = unsafe {
                        libc::fstatat(
                            self.fd.as_raw_fd(),
                            entry.c_name.as_ptr(),
                            st.as_mut_ptr(),
                            libc::AT_SYMLINK_NOFOLLOW,
                        )
                    };
                    if rc == 0 {
                        return Err(format!(
                            "CONFLICT: '{}' already exists in this folder; refusing to overwrite.",
                            entry.final_name
                        ));
                    }
                    let err = std::io::Error::last_os_error();
                    if err.raw_os_error() != Some(libc::ENOENT) {
                        return Err(format!(
                            "Could not inspect destination folder for '{}': {err}",
                            entry.final_name
                        ));
                    }
                }
                #[cfg(not(unix))]
                {
                    let target = self.path.join(&entry.final_name);
                    match std::fs::symlink_metadata(&target) {
                        Ok(_) => {
                            return Err(format!(
                                "CONFLICT: '{}' already exists in this folder; refusing to overwrite.",
                                entry.final_name
                            ));
                        }
                        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
                        Err(e) => {
                            return Err(format!(
                                "Could not inspect destination folder for '{}': {e}",
                                entry.final_name
                            ));
                        }
                    }
                }
            }

            let mut published: Vec<VerifiedStagedFile> = Vec::with_capacity(verified_files.len());
            let mut published_names: Vec<String> = Vec::with_capacity(verified_files.len());

            for (idx, entry) in verified_files.iter().enumerate() {
                if let Err(err) = self.verify_still_bound() {
                    if published.is_empty() {
                        return Err(format!("TARGET_INVALID: {err}"));
                    }
                    #[cfg(unix)]
                    let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                    let verified_paths = self.resolve_verified_written_paths(&published);
                    let message = format!(
                        "The chosen folder moved or was replaced while saving, so its new location could not be confirmed. Preserved {} already-saved file(s) in the original folder.",
                        published.len()
                    );
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: verified_paths,
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message,
                    });
                }

                on_before_each(idx, &entry.final_name);

                if let Err(err) = self.verify_still_bound() {
                    if published.is_empty() {
                        return Err(format!("TARGET_INVALID: {err}"));
                    }
                    #[cfg(unix)]
                    let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                    let verified_paths = self.resolve_verified_written_paths(&published);
                    let message = format!(
                        "The chosen folder moved or was replaced while saving, so its new location could not be confirmed. Preserved {} already-saved file(s) in the original folder.",
                        published.len()
                    );
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: verified_paths,
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message,
                    });
                }

                let stage_check = staging.verify_staged_entry(
                    &entry.final_name,
                    Some((entry.dev, entry.ino)),
                    entry.size,
                    &entry.sha256,
                    if idx == 0 { Some(cancel) } else { None },
                );
                if let Err(err) = stage_check {
                    if err == super::TAKE_CANCELLED_SENTINEL && published.is_empty() {
                        return Ok(super::BatchPublishOutcome::Cancelled);
                    }
                    if published.is_empty() {
                        return Err(err);
                    }
                    #[cfg(unix)]
                    let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: self.resolve_verified_written_paths(&published),
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message: format!(
                            "{err} Preserved {} already-saved file(s).",
                            published.len()
                        ),
                    });
                }

                // ONE atomic transition from Cancellable -> Committing immediately before file 0's commit.
                if idx == 0 && cancel.try_begin_commit().is_err() {
                    return Ok(super::BatchPublishOutcome::Cancelled);
                }

                #[cfg(unix)]
                {
                    let rc = unsafe {
                        libc::linkat(
                            staging.stage_fd.as_raw_fd(),
                            entry.c_name.as_ptr(),
                            self.fd.as_raw_fd(),
                            entry.c_name.as_ptr(),
                            0,
                        )
                    };
                    if rc != 0 {
                        let os_err = std::io::Error::last_os_error();
                        if published.is_empty() {
                            return match os_err.raw_os_error() {
                                Some(libc::EEXIST) => Err(format!(
                                    "CONFLICT: '{}' already exists in this folder; refusing to overwrite.",
                                    entry.final_name
                                )),
                                _ => Err(format!("Could not publish '{}': {os_err}", entry.final_name)),
                            };
                        }
                        let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                        let reason = match os_err.raw_os_error() {
                            Some(libc::EEXIST) => format!(
                                "'{}' already exists in this folder; refusing to overwrite.",
                                entry.final_name
                            ),
                            _ => format!("Could not publish '{}': {os_err}", entry.final_name),
                        };
                        return Ok(super::BatchPublishOutcome::Partial {
                            written_paths: self.resolve_verified_written_paths(&published),
                            written_names: published_names,
                            failed_name: Some(entry.final_name.clone()),
                            message: format!(
                                "{reason} Preserved {} already-saved file(s).",
                                published.len()
                            ),
                        });
                    }
                    // Unlink staged alias via pinned stage_fd so published file returns to nlink == 1.
                    let _ = unsafe {
                        libc::unlinkat(staging.stage_fd.as_raw_fd(), entry.c_name.as_ptr(), 0)
                    };
                    published.push(entry.clone());
                    published_names.push(entry.final_name.clone());

                    if let Err(err) = verify_openat_regular_file(
                        &self.fd,
                        &entry.c_name,
                        Some((entry.dev, entry.ino)),
                        Some(self.dev),
                        entry.size,
                        &entry.sha256,
                        None,
                    ) {
                        let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };
                        return Ok(super::BatchPublishOutcome::Partial {
                            written_paths: self.resolve_verified_written_paths(&published),
                            written_names: published_names,
                            failed_name: Some(entry.final_name.clone()),
                            message: format!(
                                "Saved '{}' could not be confirmed unchanged ({err}); preserved already-saved file(s).",
                                entry.final_name
                            ),
                        });
                    }
                }
                #[cfg(not(unix))]
                {
                    let src = staging.stage_path.join(&entry.final_name);
                    let dst = self.path.join(&entry.final_name);
                    match std::fs::hard_link(&src, &dst) {
                        Ok(()) => {
                            published.push(entry.clone());
                            published_names.push(entry.final_name.clone());
                            #[cfg(windows)]
                            if let Err(err) = win_identity::delete_if_identity_matches(
                                &src,
                                entry.dev,
                                entry.ino,
                                false,
                                Some(2),
                            ) {
                                return Ok(super::BatchPublishOutcome::Partial {
                                    written_paths: self.resolve_verified_written_paths(&published),
                                    written_names: published_names,
                                    failed_name: Some(entry.final_name.clone()),
                                    message: format!(
                                        "Saved '{}' could not detach its private staging link ({err}); preserved already-saved file(s).",
                                        entry.final_name
                                    ),
                                });
                            }
                            #[cfg(not(windows))]
                            let _ = std::fs::remove_file(&src);
                            if let Err(err) = verify_path_regular_file(
                                &dst,
                                Some((entry.dev, entry.ino)),
                                entry.size,
                                &entry.sha256,
                                None,
                            ) {
                                return Ok(super::BatchPublishOutcome::Partial {
                                    written_paths: self.resolve_verified_written_paths(&published),
                                    written_names: published_names,
                                    failed_name: Some(entry.final_name.clone()),
                                    message: format!(
                                        "Saved '{}' could not be confirmed unchanged ({err}); preserved already-saved file(s).",
                                        entry.final_name
                                    ),
                                });
                            }
                        }
                        Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => {
                            if published.is_empty() {
                                return Err(format!(
                                    "CONFLICT: '{}' already exists in this folder; refusing to overwrite.",
                                    entry.final_name
                                ));
                            }
                            return Ok(super::BatchPublishOutcome::Partial {
                                written_paths: self.resolve_verified_written_paths(&published),
                                written_names: published_names,
                                failed_name: Some(entry.final_name.clone()),
                                message: format!(
                                    "'{}' already exists in this folder; refusing to overwrite. Preserved {} already-saved file(s).",
                                    entry.final_name,
                                    published.len()
                                ),
                            });
                        }
                        Err(e) => {
                            if published.is_empty() {
                                return Err(format!("Could not publish '{}': {e}", entry.final_name));
                            }
                            return Ok(super::BatchPublishOutcome::Partial {
                                written_paths: self.resolve_verified_written_paths(&published),
                                written_names: published_names,
                                failed_name: Some(entry.final_name.clone()),
                                message: format!(
                                    "Could not publish '{}': {e}. Preserved {} already-saved file(s).",
                                    entry.final_name,
                                    published.len()
                                ),
                            });
                        }
                    }
                }
            }

            on_after_commit();
            #[cfg(unix)]
            let _ = unsafe { libc::fsync(self.fd.as_raw_fd()) };

            if self.verify_still_bound().is_err() {
                let verified_paths = self.resolve_verified_written_paths(&published);
                return Ok(super::BatchPublishOutcome::Partial {
                    written_paths: verified_paths,
                    written_names: published_names,
                    failed_name: None,
                    message: format!(
                        "The chosen folder moved or was replaced while saving, so its new location could not be confirmed. {} file(s) were written to the original folder before it moved; preserved untouched.",
                        published.len()
                    ),
                });
            }
            for entry in &published {
                let dst = self.path.join(&entry.final_name);
                #[cfg(unix)]
                let ok = std::fs::symlink_metadata(&dst).ok().is_some_and(|m| {
                    !m.file_type().is_symlink()
                        && m.is_file()
                        && m.nlink() == 1
                        && m.len() == entry.size
                        && (m.dev(), m.ino()) == (entry.dev, entry.ino)
                }) && verify_openat_regular_file(
                    &self.fd,
                    &entry.c_name,
                    Some((entry.dev, entry.ino)),
                    Some(self.dev),
                    entry.size,
                    &entry.sha256,
                    None,
                )
                .is_ok();
                #[cfg(not(unix))]
                let ok = verify_path_regular_file(
                    &dst,
                    Some((entry.dev, entry.ino)),
                    entry.size,
                    &entry.sha256,
                    None,
                )
                .is_ok();
                if !ok {
                    return Ok(super::BatchPublishOutcome::Partial {
                        written_paths: self.resolve_verified_written_paths(&published),
                        written_names: published_names,
                        failed_name: Some(entry.final_name.clone()),
                        message: format!(
                            "Published file '{}' changed or moved before confirmation; preserved already-saved file(s).",
                            entry.final_name
                        ),
                    });
                }
            }

            let verified_paths = self.resolve_verified_written_paths(&published);
            if verified_paths.len() != published.len() {
                return Ok(super::BatchPublishOutcome::Partial {
                    written_paths: verified_paths,
                    written_names: published_names,
                    failed_name: None,
                    message: format!(
                        "The chosen folder or a saved file moved before confirmation. Preserved {} already-saved file(s).",
                        published.len()
                    ),
                });
            }

            Ok(super::BatchPublishOutcome::Committed {
                written_paths: verified_paths,
                written_names: published_names,
            })
        }
    }
}

#[cfg(unix)]
fn reopen_and_verify_destination(
    path: &Path,
    expected_size: Option<u64>,
    expected_hash: &str,
    cache_source: Option<&Path>,
) -> Result<(), String> {
    use std::io::Read;
    use std::os::unix::fs::{MetadataExt, OpenOptionsExt};

    let mut file = std::fs::OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_NOFOLLOW | libc::O_CLOEXEC)
        .open(path)
        .map_err(|e| format!("Could not reopen staged file for verification: {e}"))?;
    let meta = file
        .metadata()
        .map_err(|e| format!("Could not stat staged file: {e}"))?;
    if !meta.is_file() {
        return Err("Staged export entry is not a regular file.".to_owned());
    }
    if meta.nlink() != 1 {
        return Err("Staged export file is not an independent copy.".to_owned());
    }
    if let Some(cache_path) = cache_source {
        if let Ok(cache_meta) = std::fs::symlink_metadata(cache_path) {
            if (meta.dev(), meta.ino()) == (cache_meta.dev(), cache_meta.ino()) {
                return Err("Staged export file aliases the drag cache.".to_owned());
            }
        }
    }
    if expected_size.is_some_and(|size| size != meta.len()) {
        return Err("Destination file length does not match the original.".to_owned());
    }

    let mut digest = Sha256::new();
    let mut buf = [0u8; 128 * 1024];
    let mut read_total = 0u64;
    loop {
        let n = file
            .read(&mut buf)
            .map_err(|e| format!("Could not read staged file for verification: {e}"))?;
        if n == 0 {
            break;
        }
        digest.update(&buf[..n]);
        read_total += n as u64;
    }
    if read_total != meta.len() || expected_size.is_some_and(|size| size != read_total) {
        return Err("Destination file changed while verifying.".to_owned());
    }
    let actual_hash = format!("{:x}", digest.finalize());
    if !expected_hash.eq_ignore_ascii_case(&actual_hash) {
        return Err("Destination file checksum does not match the original.".to_owned());
    }
    file.sync_data()
        .map_err(|e| format!("Could not flush staged file: {e}"))?;
    Ok(())
}

pub async fn export_strict_files_to<F, Fut>(
    parent: &Path,
    folder_name: &str,
    attachments: &[OriginalAttachment],
    client: &reqwest::Client,
    hub: &HubConfig,
    cache: &Path,
    before_publish: F,
) -> Result<StrictExportResult, String>
where
    F: FnOnce(&Path) -> Fut,
    Fut: Future<Output = Result<(), String>>,
{
    #[cfg(not(target_os = "macos"))]
    {
        let _ = (parent, folder_name, attachments, client, hub, cache, before_publish);
        Err("Strict exclusive folder publication is currently verified on local macOS APFS volumes only.".to_owned())
    }

    #[cfg(target_os = "macos")]
    {
        if attachments.is_empty() {
            return Err("Choose at least one managed file to export.".to_owned());
        }
        let final_name = validate_strict_folder_name(folder_name)?;
        if is_inside_drag_cache(parent, cache)? {
            return Err("Cannot export into the temporary drag cache.".to_owned());
        }

        let mut expected_digests = Vec::with_capacity(attachments.len());
        for att in attachments {
            att.validate()?;
            if att.source_offline {
                return Err(format!("'{}' is offline.", att.file.filename));
            }
            if att.storage_mode == "linked" {
                return Err(format!(
                    "'{}' is a linked file; strict export requires managed originals.",
                    att.file.filename
                ));
            }
            let hash = att
                .file
                .blob_hash
                .as_deref()
                .filter(|h| h.len() == 64 && h.bytes().all(|c| c.is_ascii_hexdigit()))
                .ok_or_else(|| format!("'{}' is missing a verified SHA-256 digest.", att.file.filename))?;
            expected_digests.push(hash.to_owned());
        }

        let dest_dir = apfs_publish::NativeDirHandle::open(parent)?;
        let mut staging = dest_dir.create_private_staging()?;

        let width = attachments.len().to_string().len().max(2);
        let mut ordered_names = Vec::with_capacity(attachments.len());
        let mut verify_queue = Vec::with_capacity(attachments.len());

        for (idx, (att, expected_hash)) in attachments.iter().zip(&expected_digests).enumerate() {
            let name = format!("{:0width$}-{}", idx + 1, sanitize_filename(&att.file.filename));
            let staged_dest = staging.stage_path.join(&name);
            att.materialize(client, hub, cache, Some(&staged_dest))
                .await?;
            let cache_source = att.file.cache_path(cache, &hub.url, hub.token.as_deref());
            ordered_names.push(name);
            verify_queue.push((staged_dest, att.file.size_bytes, expected_hash.clone(), cache_source));
        }

        // Allow callers/tests to recheck live hub authority before final verification and publication.
        before_publish(&staging.stage_path).await?;

        // Reopen every staged destination file from disk and verify independent bytes + SHA-256.
        let stage_verify_path = staging.stage_path.clone();
        tokio::task::spawn_blocking(move || -> Result<(), String> {
            for (path, size, hash, cache_source) in &verify_queue {
                reopen_and_verify_destination(path, *size, hash, Some(cache_source))?;
            }
            if let Ok(dir) = std::fs::File::open(&stage_verify_path) {
                let _ = dir.sync_all();
            }
            Ok(())
        })
        .await
        .map_err(|e| format!("Verification task failed: {e}"))??;

        let published_path = dest_dir.publish_exclusive(&mut staging, &final_name)?;
        Ok(StrictExportResult {
            folder_path: normalize_os_path(published_path).to_string_lossy().into_owned(),
            files: ordered_names,
        })
    }
}

#[derive(Debug, Clone, Deserialize, Serialize)]
pub struct TakePublishEntry {
    pub item_id: String,
    pub attachment_id: String,
    pub channel_id: String,
    pub filename: String,
    pub sha256: String,
    pub size: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct TakePublishResult {
    pub status: String,
    pub target_dir: String,
    pub written_paths: Vec<String>,
    pub written_names: Vec<String>,
    pub count: usize,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub warning: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub failed_name: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
}

pub(crate) fn preflight_take_volume(path: &Path) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    {
        apfs_publish::preflight_take_apfs_volume(path)
    }
    #[cfg(target_os = "windows")]
    {
        fallback_take_publish::preflight_take_windows_dir(path)
    }
    #[cfg(not(any(target_os = "macos", target_os = "windows")))]
    {
        if !path.is_absolute() {
            return Err("Destination folder must be an absolute path.".to_owned());
        }
        let meta = std::fs::metadata(path)
            .map_err(|e| format!("Could not open destination folder: {e}"))?;
        if !meta.is_dir() {
            return Err("Destination path is not an active directory.".to_owned());
        }
        Ok(())
    }
}

fn take_http_client() -> &'static reqwest::Client {
    static CLIENT: OnceLock<reqwest::Client> = OnceLock::new();
    CLIENT.get_or_init(|| {
        reqwest::Client::builder()
            .user_agent(concat!("wzyrm-desktop/", env!("CARGO_PKG_VERSION")))
            .connect_timeout(Duration::from_secs(5))
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .expect("failed to construct zero-redirect Take HTTP client")
    })
}

const TAKE_STATE_CANCELLABLE: u8 = 0;
const TAKE_STATE_CANCELLED: u8 = 1;
const TAKE_STATE_COMMITTING: u8 = 2;
const TAKE_STATE_DONE: u8 = 3;

#[derive(Clone)]
pub struct TakeCancellationToken {
    state: Arc<AtomicU8>,
    notify: Arc<tokio::sync::Notify>,
}

impl Default for TakeCancellationToken {
    fn default() -> Self {
        Self::new()
    }
}

impl TakeCancellationToken {
    pub fn new() -> Self {
        Self {
            state: Arc::new(AtomicU8::new(TAKE_STATE_CANCELLABLE)),
            notify: Arc::new(tokio::sync::Notify::new()),
        }
    }

    /// Atomically transitions `Cancellable -> Cancelled`.
    /// Returns `true` ONLY while still pre-commit (`Cancellable` or already `Cancelled`),
    /// and `false` once commit has started (`Committing`) or finished (`Done`).
    pub fn try_cancel(&self) -> bool {
        match self.state.compare_exchange(
            TAKE_STATE_CANCELLABLE,
            TAKE_STATE_CANCELLED,
            Ordering::SeqCst,
            Ordering::SeqCst,
        ) {
            Ok(_) => {
                self.notify.notify_waiters();
                true
            }
            Err(TAKE_STATE_CANCELLED) => true,
            Err(_) => false,
        }
    }

    /// Atomically transitions `Cancellable -> Committing` immediately before publishing file 0.
    /// Once this returns `Ok(())`, no subsequent `try_cancel()` can succeed.
    pub fn try_begin_commit(&self) -> Result<(), ()> {
        match self.state.compare_exchange(
            TAKE_STATE_CANCELLABLE,
            TAKE_STATE_COMMITTING,
            Ordering::SeqCst,
            Ordering::SeqCst,
        ) {
            Ok(_) => Ok(()),
            Err(_) => Err(()),
        }
    }

    pub fn mark_done(&self) {
        let _ = self.state.compare_exchange(
            TAKE_STATE_COMMITTING,
            TAKE_STATE_DONE,
            Ordering::SeqCst,
            Ordering::SeqCst,
        );
        let _ = self.state.compare_exchange(
            TAKE_STATE_CANCELLABLE,
            TAKE_STATE_DONE,
            Ordering::SeqCst,
            Ordering::SeqCst,
        );
    }

    pub fn is_cancelled(&self) -> bool {
        self.state.load(Ordering::SeqCst) == TAKE_STATE_CANCELLED
    }

    pub async fn cancelled(&self) {
        loop {
            let notified = self.notify.notified();
            if self.is_cancelled() {
                return;
            }
            notified.await;
            if self.is_cancelled() {
                return;
            }
        }
    }
}

struct ActiveTakeOperation {
    generation: u64,
    token: TakeCancellationToken,
}

#[derive(Default)]
struct TakePublishRegistry {
    active: HashMap<String, ActiveTakeOperation>,
    pre_cancelled: VecDeque<(String, Instant)>,
    completed: VecDeque<(String, Instant)>,
}

impl TakePublishRegistry {
    fn prune_at(&mut self, now: Instant) {
        while let Some((_, ts)) = self.pre_cancelled.front() {
            if now.saturating_duration_since(*ts) >= TAKE_PRE_CANCEL_TTL {
                self.pre_cancelled.pop_front();
            } else {
                break;
            }
        }
        while let Some((_, ts)) = self.completed.front() {
            if now.saturating_duration_since(*ts) >= TAKE_COMPLETED_OP_TTL {
                self.completed.pop_front();
            } else {
                break;
            }
        }
    }

    fn record_completed(&mut self, op_id: String, now: Instant) {
        self.completed.retain(|(id, _)| id != &op_id);
        if self.completed.len() >= 256 {
            self.completed.pop_front();
        }
        self.completed.push_back((op_id, now));
    }
}

fn take_publish_registry() -> &'static Mutex<TakePublishRegistry> {
    static REG: OnceLock<Mutex<TakePublishRegistry>> = OnceLock::new();
    REG.get_or_init(|| Mutex::new(TakePublishRegistry::default()))
}

struct TakeOperationGuard {
    operation_id: Option<String>,
    generation: u64,
    token: TakeCancellationToken,
}

impl Drop for TakeOperationGuard {
    fn drop(&mut self) {
        self.token.mark_done();
        if let Some(op_id) = self.operation_id.take() {
            if let Ok(mut reg) = take_publish_registry().lock() {
                let now = Instant::now();
                reg.prune_at(now);
                let matches_gen = reg
                    .active
                    .get(&op_id)
                    .is_some_and(|entry| entry.generation == self.generation);
                if matches_gen {
                    reg.active.remove(&op_id);
                    reg.record_completed(op_id, now);
                }
            }
        }
    }
}

fn register_take_operation_at(
    operation_id: Option<&str>,
    now: Instant,
) -> Result<(TakeCancellationToken, TakeOperationGuard), String> {
    let Some(op_id) = operation_id.map(str::trim).filter(|s| !s.is_empty()) else {
        let token = TakeCancellationToken::new();
        return Ok((
            token.clone(),
            TakeOperationGuard {
                operation_id: None,
                generation: 0,
                token,
            },
        ));
    };
    let mut reg = take_publish_registry().lock().unwrap();
    reg.prune_at(now);
    if reg.active.contains_key(op_id) {
        return Err(
            "DUPLICATE_OPERATION: Another export with this operation ID is already running."
                .to_owned(),
        );
    }
    // Clear any stale completed marker when a fresh operation intentionally reuses an ID after completion.
    reg.completed.retain(|(id, _)| id != op_id);

    let generation = TAKE_OP_GENERATION.fetch_add(1, Ordering::SeqCst);
    let token = TakeCancellationToken::new();
    if let Some(pos) = reg.pre_cancelled.iter().position(|(id, _)| id == op_id) {
        reg.pre_cancelled.remove(pos);
        let _ = token.try_cancel();
    }
    reg.active.insert(
        op_id.to_owned(),
        ActiveTakeOperation {
            generation,
            token: token.clone(),
        },
    );
    Ok((
        token.clone(),
        TakeOperationGuard {
            operation_id: Some(op_id.to_owned()),
            generation,
            token,
        },
    ))
}

fn register_take_operation(
    operation_id: Option<&str>,
) -> Result<(TakeCancellationToken, TakeOperationGuard), String> {
    register_take_operation_at(operation_id, Instant::now())
}

pub fn cancel_take_publish_op_at(operation_id: &str, now: Instant) -> bool {
    let op_id = operation_id.trim();
    if op_id.is_empty() {
        return false;
    }
    let mut reg = take_publish_registry().lock().unwrap();
    reg.prune_at(now);
    if let Some(entry) = reg.active.get(op_id) {
        return entry.token.try_cancel();
    }
    // Do not poison future operations with a late cancel for an already-completed operation ID.
    if reg.completed.iter().any(|(id, _)| id == op_id) {
        return false;
    }
    if !reg.pre_cancelled.iter().any(|(id, _)| id == op_id) {
        if reg.pre_cancelled.len() >= 128 {
            reg.pre_cancelled.pop_front();
        }
        reg.pre_cancelled.push_back((op_id.to_owned(), now));
    }
    false
}

pub fn cancel_take_publish_op(operation_id: &str) -> bool {
    cancel_take_publish_op_at(operation_id, Instant::now())
}

#[tauri::command]
pub fn cancel_take_publish(operation_id: String) -> Result<bool, String> {
    Ok(cancel_take_publish_op(&operation_id))
}

fn is_valid_sha256_lower_hex(s: &str) -> bool {
    s.len() == 64 && s.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
}

fn truncate_utf8_bytes_local(s: &str, max_bytes: usize) -> &str {
    if s.len() <= max_bytes {
        return s;
    }
    let mut end = 0;
    for (idx, ch) in s.char_indices() {
        let next = idx + ch.len_utf8();
        if next > max_bytes {
            break;
        }
        end = next;
    }
    &s[..end]
}

fn is_take_trim_char(ch: char) -> bool {
    ch.is_whitespace() || ch == '\u{FEFF}' || ch == '\u{0085}'
}

fn is_take_forbidden_char(ch: char) -> bool {
    let code = ch as u32;
    code <= 0x1F
        || code == 0x7F
        || (0x80..=0x9F).contains(&code)
        || code == 0xFEFF
        || matches!(ch, '<' | '>' | ':' | '"' | '/' | '\\' | '|' | '?' | '*')
}

fn split_take_stem_ext(name: &str) -> (&str, Option<&str>) {
    let Some(dot) = name.rfind('.') else {
        return (name, None);
    };
    if dot == 0 || dot >= name.len() - 1 {
        return (name, None);
    }
    let stem = &name[..dot];
    let ext = &name[dot + 1..];
    if !ext.is_empty() && ext.len() <= TAKE_MAX_EXT_BYTES && !stem.is_empty() {
        (stem, Some(ext))
    } else {
        (name, None)
    }
}

pub fn sanitize_take_filename(raw: &str) -> String {
    let base = raw
        .rsplit(['/', '\\'])
        .next()
        .unwrap_or("")
        .trim_matches(is_take_trim_char);

    let mut out = String::with_capacity(base.len());
    for ch in base.chars() {
        if is_take_forbidden_char(ch) {
            out.push('_');
        } else {
            out.push(ch);
        }
    }

    let mut trimmed = out
        .trim_matches(is_take_trim_char)
        .trim_end_matches(['.', ' '])
        .to_string();

    if trimmed.is_empty() || trimmed == "." || trimmed == ".." {
        return "attachment".to_string();
    }

    let stem_upper = trimmed
        .split('.')
        .next()
        .unwrap_or("")
        .to_ascii_uppercase();
    let is_windows_reserved = matches!(
        stem_upper.as_str(),
        "CON"
            | "PRN"
            | "AUX"
            | "NUL"
            | "COM1"
            | "COM2"
            | "COM3"
            | "COM4"
            | "COM5"
            | "COM6"
            | "COM7"
            | "COM8"
            | "COM9"
            | "LPT1"
            | "LPT2"
            | "LPT3"
            | "LPT4"
            | "LPT5"
            | "LPT6"
            | "LPT7"
            | "LPT8"
            | "LPT9"
    );
    if is_windows_reserved {
        trimmed.insert(0, '_');
    }

    if trimmed.len() > TAKE_MAX_FILENAME_BYTES {
        let (stem, ext) = split_take_stem_ext(&trimmed);
        if let Some(ext) = ext {
            let max_stem = TAKE_MAX_FILENAME_BYTES.saturating_sub(ext.len() + 1);
            let short_stem = truncate_utf8_bytes_local(stem, max_stem).trim_end_matches(['.', ' ']);
            let stem_final = if short_stem.is_empty() {
                "attachment"
            } else {
                short_stem
            };
            trimmed = format!("{stem_final}.{ext}");
        } else {
            let short = truncate_utf8_bytes_local(&trimmed, TAKE_MAX_FILENAME_BYTES)
                .trim_end_matches(['.', ' ']);
            trimmed = if short.is_empty() || short == "." || short == ".." {
                "attachment".to_string()
            } else {
                short.to_string()
            };
        }
    }

    trimmed
}

fn unicode_nfd(s: &str) -> String {
    if s.is_ascii() {
        return s.to_owned();
    }
    icu_normalizer::DecomposingNormalizer::new_nfd()
        .normalize(s)
        .into_owned()
}

fn take_collision_key(name: &str) -> String {
    unicode_nfd(name).to_lowercase()
}

pub fn disambiguate_take_filenames<S: AsRef<str>>(raw_names: &[S]) -> Vec<String> {
    let mut used = HashSet::<String>::with_capacity(raw_names.len());
    let mut out = Vec::with_capacity(raw_names.len());

    for raw in raw_names {
        let base = sanitize_take_filename(raw.as_ref());
        let (stem, ext) = split_take_stem_ext(&base);

        let mut candidate = base.clone();
        let mut n = 2usize;
        while used.contains(&take_collision_key(&candidate)) {
            let suffix = format!(" ({n})");
            candidate = if let Some(ext) = ext {
                let max_stem =
                    TAKE_MAX_FILENAME_BYTES.saturating_sub(suffix.len() + ext.len() + 1);
                let short_stem =
                    truncate_utf8_bytes_local(stem, max_stem).trim_end_matches(['.', ' ']);
                let stem_part = if short_stem.is_empty() {
                    "attachment"
                } else {
                    short_stem
                };
                format!("{stem_part}{suffix}.{ext}")
            } else {
                let max_stem = TAKE_MAX_FILENAME_BYTES.saturating_sub(suffix.len());
                let short_stem =
                    truncate_utf8_bytes_local(stem, max_stem).trim_end_matches(['.', ' ']);
                let stem_part = if short_stem.is_empty() {
                    "attachment"
                } else {
                    short_stem
                };
                format!("{stem_part}{suffix}")
            };
            n += 1;
        }

        used.insert(take_collision_key(&candidate));
        out.push(candidate);
    }

    out
}

#[tauri::command]
pub fn plan_take_filenames(names: Vec<String>) -> Vec<String> {
    disambiguate_take_filenames(&names)
}

pub fn resolve_take_hub_url(base_url: &str, relative_api_path: &str) -> Result<(Url, Url), String> {
    let trimmed = base_url.trim();
    if trimmed.is_empty() {
        return Err(TAKE_INVALID_HUB_URL_ERROR.to_owned());
    }
    let mut base = Url::parse(trimmed).map_err(|_| TAKE_INVALID_HUB_URL_ERROR.to_owned())?;
    if !matches!(base.scheme(), "http" | "https")
        || base.host_str().is_none()
        || !base.username().is_empty()
        || base.password().is_some()
        || base.query().is_some()
        || base.fragment().is_some()
    {
        return Err(TAKE_INVALID_HUB_URL_ERROR.to_owned());
    }
    if !base.path().ends_with('/') {
        let with_slash = format!("{}/", base.path());
        base.set_path(&with_slash);
    }
    let rel = relative_api_path.trim_start_matches('/');
    let resolved = base
        .join(rel)
        .map_err(|_| TAKE_INVALID_HUB_URL_ERROR.to_owned())?;
    if !matches!(resolved.scheme(), "http" | "https") || resolved.origin() != base.origin() {
        return Err(TAKE_INVALID_HUB_URL_ERROR.to_owned());
    }
    Ok((base, resolved))
}

async fn verify_take_with_hub(
    client: &reqwest::Client,
    base_url: &str,
    token: Option<&str>,
    seed_sha256: &str,
    entries: &[TakePublishEntry],
    cancel: &TakeCancellationToken,
) -> Result<(), String> {
    #[derive(Serialize)]
    struct VerifyTarget<'a> {
        item_id: &'a str,
        attachment_id: &'a str,
        expected_channel: &'a str,
        expected_hash: &'a str,
        expected_size: u64,
    }

    #[derive(Serialize)]
    struct VerifyRequest<'a> {
        seed_sha256: &'a str,
        targets: Vec<VerifyTarget<'a>>,
    }

    #[derive(Deserialize)]
    struct VerifyOkResponse {
        #[serde(default)]
        ok: bool,
        #[serde(default)]
        verified_count: usize,
    }

    #[derive(Deserialize)]
    struct VerifyErrorResponse {
        #[serde(default)]
        error: String,
        #[serde(default)]
        code: String,
    }

    if cancel.is_cancelled() {
        return Err(TAKE_CANCELLED_SENTINEL.to_owned());
    }

    let (base, url) = resolve_take_hub_url(base_url, "/api/v1/take/verify")
        .map_err(|e| format!("HUB_UNREACHABLE: {e}"))?;
    let mut req = client.post(url.clone()).json(&VerifyRequest {
        seed_sha256,
        targets: entries
            .iter()
            .map(|e| VerifyTarget {
                item_id: &e.item_id,
                attachment_id: &e.attachment_id,
                expected_channel: &e.channel_id,
                expected_hash: &e.sha256,
                expected_size: e.size,
            })
            .collect(),
    });
    if let Some(tok) = token.map(str::trim).filter(|t| !t.is_empty()) {
        if url.origin() == base.origin() {
            req = req.bearer_auth(tok);
        }
    }

    let resp = tokio::select! {
        biased;
        _ = cancel.cancelled() => return Err(TAKE_CANCELLED_SENTINEL.to_owned()),
        res = tokio::time::timeout(TAKE_HTTP_IDLE, req.send()) => {
            res.map_err(|_| "HUB_UNREACHABLE: Timed out verifying files with the hub.".to_owned())?
                .map_err(|e| format!("HUB_UNREACHABLE: Could not reach the hub: {}", e.without_url()))?
        }
    };

    let status = resp.status();
    if status.is_redirection() {
        return Err("HUB_UNREACHABLE: Refused redirect from the hub while verifying files.".to_owned());
    }
    if resp.url().origin() != base.origin() {
        return Err("HUB_UNREACHABLE: Refused cross-origin redirect while verifying files.".to_owned());
    }

    let mut body_bytes = Vec::new();
    let mut stream = resp.bytes_stream();
    loop {
        let next = tokio::select! {
            biased;
            _ = cancel.cancelled() => return Err(TAKE_CANCELLED_SENTINEL.to_owned()),
            chunk = tokio::time::timeout(TAKE_HTTP_IDLE, stream.next()) => {
                chunk.map_err(|_| "HUB_UNREACHABLE: Timed out reading hub verification response.".to_owned())?
            }
        };
        let Some(chunk) = next else {
            break;
        };
        let bytes = chunk
            .map_err(|e| format!("HUB_UNREACHABLE: Verification response interrupted: {}", e.without_url()))?;
        if body_bytes.len().saturating_add(bytes.len()) > TAKE_VERIFY_MAX_BODY_BYTES {
            return Err("HUB_UNREACHABLE: Hub verification response was unexpectedly large.".to_owned());
        }
        body_bytes.extend_from_slice(&bytes);
    }

    if status != reqwest::StatusCode::OK {
        if !status.is_success() {
            if let Ok(parsed) = serde_json::from_slice::<VerifyErrorResponse>(&body_bytes) {
                if parsed.code == "seed_removed" {
                    return Err(format!("SEED_REMOVED: {TAKE_SEED_REMOVED_ERROR}"));
                }
                let msg = parsed.error.trim();
                if !msg.is_empty() {
                    return Err(msg.to_owned());
                }
            }
        }
        return Err(format!(
            "HUB_UNREACHABLE: Could not verify files with the hub (HTTP {}).",
            status.as_u16()
        ));
    }

    let parsed = serde_json::from_slice::<VerifyOkResponse>(&body_bytes)
        .map_err(|_| "HUB_UNREACHABLE: Could not read hub verification confirmation.".to_owned())?;
    if !parsed.ok || parsed.verified_count != entries.len() {
        return Err("HUB_UNREACHABLE: Hub verification did not confirm every selected file.".to_owned());
    }
    Ok(())
}

async fn download_take_original_to_file(
    client: &reqwest::Client,
    base_url: &str,
    token: Option<&str>,
    entry: &TakePublishEntry,
    std_file: std::fs::File,
    cancel: &TakeCancellationToken,
) -> Result<(), String> {
    if cancel.is_cancelled() {
        return Err(TAKE_CANCELLED_SENTINEL.to_owned());
    }

    let route = format!("/api/v1/attachments/{}/content", entry.attachment_id);
    let (base, url) = resolve_take_hub_url(base_url, &route)
        .map_err(|e| format!("HUB_UNREACHABLE: {e}"))?;
    let mut req = client.get(url.clone());
    if let Some(tok) = token.map(str::trim).filter(|t| !t.is_empty()) {
        if url.origin() == base.origin() {
            req = req.bearer_auth(tok);
        }
    }

    let resp = tokio::select! {
        biased;
        _ = cancel.cancelled() => return Err(TAKE_CANCELLED_SENTINEL.to_owned()),
        res = tokio::time::timeout(TAKE_HTTP_IDLE, req.send()) => {
            res.map_err(|_| "HUB_UNREACHABLE: Timed out downloading original file from the hub.".to_owned())?
                .map_err(|e| format!("HUB_UNREACHABLE: Could not reach the hub: {}", e.without_url()))?
        }
    };

    if resp.status().is_redirection() {
        return Err("HUB_UNREACHABLE: Refused redirect from the hub while downloading original file.".to_owned());
    }
    if resp.status() != reqwest::StatusCode::OK {
        return Err(format!(
            "HUB_UNREACHABLE: Could not download '{}' from the hub (HTTP {}).",
            sanitize_take_filename(&entry.filename),
            resp.status().as_u16()
        ));
    }
    if resp.url().origin() != base.origin() {
        return Err("HUB_UNREACHABLE: Refused cross-origin redirect while downloading original file.".to_owned());
    }

    let cap = entry.size.clamp(4096, 128 * 1024) as usize;
    let mut file = tokio::io::BufWriter::with_capacity(cap, tokio::fs::File::from_std(std_file));
    let mut stream = resp.bytes_stream();
    let mut written: u64 = 0;

    loop {
        if cancel.is_cancelled() {
            return Err(TAKE_CANCELLED_SENTINEL.to_owned());
        }
        let next = tokio::select! {
            biased;
            _ = cancel.cancelled() => return Err(TAKE_CANCELLED_SENTINEL.to_owned()),
            chunk = tokio::time::timeout(TAKE_HTTP_IDLE, stream.next()) => {
                chunk.map_err(|_| "HUB_UNREACHABLE: Timed out while downloading original file.".to_owned())?
            }
        };
        let Some(chunk) = next else {
            break;
        };
        let bytes =
            chunk.map_err(|e| format!("HUB_UNREACHABLE: Download interrupted: {}", e.without_url()))?;
        written = written.saturating_add(bytes.len() as u64);
        if written > entry.size {
            return Err("Downloaded file exceeded expected original size.".to_owned());
        }
        file.write_all(&bytes)
            .await
            .map_err(|e| format!("Could not write staged file: {e}"))?;
    }

    if written != entry.size {
        return Err("Downloaded file length does not match the original.".to_owned());
    }

    file.flush()
        .await
        .map_err(|e| format!("Could not flush staged file: {e}"))?;
    file.get_ref()
        .sync_all()
        .await
        .map_err(|e| format!("Could not sync staged file: {e}"))?;
    Ok(())
}

fn make_cancelled_result(target_dir: &str, warning: Option<String>) -> TakePublishResult {
    TakePublishResult {
        status: "cancelled".to_owned(),
        target_dir: target_dir.to_owned(),
        written_paths: Vec::new(),
        written_names: Vec::new(),
        count: 0,
        warning,
        failed_name: None,
        message: Some("Export cancelled.".to_owned()),
    }
}

fn attach_cleanup_error(primary: String, cleanup_res: Result<(), String>) -> String {
    match cleanup_res {
        Ok(()) => primary,
        Err(cleanup_err) => format!("{primary} (Cleanup notice: {cleanup_err})"),
    }
}

#[allow(clippy::too_many_arguments)]
async fn publish_take_originals_with_hooks<F, Fut, H, A>(
    _client: &reqwest::Client,
    base_url: &str,
    token: Option<&str>,
    target_dir: &str,
    seed_sha256: &str,
    entries: &[TakePublishEntry],
    drag_cache: &Path,
    cancel: TakeCancellationToken,
    before_publish: F,
    on_before_each: H,
    on_after_commit: A,
) -> Result<TakePublishResult, String>
where
    F: FnOnce(&Path) -> Fut,
    Fut: Future<Output = Result<(), String>>,
    H: FnMut(usize, &str),
    A: FnOnce(),
{
    if cancel.is_cancelled() {
        return Ok(make_cancelled_result(target_dir, None));
    }
    if entries.is_empty() {
        return Err("Choose at least one file to put here.".to_owned());
    }
    if entries.len() > TAKE_MAX_ENTRIES {
        return Err(format!("You can put up to {TAKE_MAX_ENTRIES} files at once."));
    }
    if !is_valid_sha256_lower_hex(seed_sha256) {
        return Err("Invalid source file fingerprint.".to_owned());
    }
    if target_dir.is_empty() || target_dir.contains('\0') {
        return Err("TARGET_INVALID: Choose a valid destination folder.".to_owned());
    }
    // Preserve exact untrimmed folder path bytes (trailing spaces, NBSP, CJK space, tabs).
    let target_path = Path::new(target_dir);
    if !target_path.is_absolute() {
        return Err("TARGET_INVALID: Destination folder must be an absolute path.".to_owned());
    }
    // Validate base URL early with plain-English error before touching disk or network.
    let _ = resolve_take_hub_url(base_url, "/api/v1/take/verify")
        .map_err(|e| format!("HUB_UNREACHABLE: {e}"))?;

    for entry in entries {
        if entry.item_id.trim().is_empty() || entry.channel_id.trim().is_empty() {
            return Err("Invalid file reference.".to_owned());
        }
        if entry.attachment_id.is_empty() || sanitize_id(&entry.attachment_id) != entry.attachment_id
        {
            return Err("Invalid attachment reference.".to_owned());
        }
        if !is_valid_sha256_lower_hex(&entry.sha256) {
            return Err(format!(
                "'{}' is missing a verified SHA-256 digest.",
                sanitize_take_filename(&entry.filename)
            ));
        }
    }

    let raw_names: Vec<&str> = entries.iter().map(|e| e.filename.as_str()).collect();
    let final_names = disambiguate_take_filenames(&raw_names);

    if is_inside_drag_cache(target_path, drag_cache)
        .map_err(|e| format!("TARGET_INVALID: {e}"))?
    {
        return Err(format!("TARGET_INVALID: {TAKE_DRAG_CACHE_ERROR}"));
    }

    #[cfg(target_os = "macos")]
    let dest_dir = apfs_publish::NativeDirHandle::open_for_take(target_path)?;
    #[cfg(not(target_os = "macos"))]
    let dest_dir = fallback_take_publish::FallbackDirHandle::open_for_take(target_path)?;

    let normalized_target = normalize_os_path(dest_dir.path.clone())
        .to_string_lossy()
        .into_owned();

    // Always use the dedicated zero-redirect Take HTTP client so no caller can follow 3xx redirects.
    let http = take_http_client();

    // Pre-flight verification against the live hub BEFORE downloading any attachment bytes.
    if let Err(err) =
        verify_take_with_hub(http, base_url, token, seed_sha256, entries, &cancel).await
    {
        if err == TAKE_CANCELLED_SENTINEL {
            return Ok(make_cancelled_result(&normalized_target, None));
        }
        return Err(err);
    }

    if cancel.is_cancelled() {
        return Ok(make_cancelled_result(&normalized_target, None));
    }

    let mut staging = dest_dir.create_take_staging()?;
    let mut staged_meta: Vec<(String, u64, u64, u64, String)> = Vec::with_capacity(entries.len());

    for (entry, final_name) in entries.iter().zip(&final_names) {
        if cancel.is_cancelled() {
            return Ok(make_cancelled_result(
                &normalized_target,
                staging.cleanup().err(),
            ));
        }
        let (std_file, dev, ino) = match staging.create_staged_file(final_name) {
            Ok(created) => created,
            Err(err) => return Err(attach_cleanup_error(err, staging.cleanup())),
        };
        if let Err(err) =
            download_take_original_to_file(http, base_url, token, entry, std_file, &cancel).await
        {
            if err == TAKE_CANCELLED_SENTINEL {
                return Ok(make_cancelled_result(
                    &normalized_target,
                    staging.cleanup().err(),
                ));
            }
            return Err(attach_cleanup_error(err, staging.cleanup()));
        }
        staged_meta.push((
            final_name.clone(),
            dev,
            ino,
            entry.size,
            entry.sha256.clone(),
        ));
    }

    // Hook for tests to inject mid-copy tamper, dirfd rebind, FIFO, or live hub changes.
    if let Err(err) = before_publish(&staging.stage_path).await {
        return Err(attach_cleanup_error(err, staging.cleanup()));
    }

    if cancel.is_cancelled() {
        return Ok(make_cancelled_result(
            &normalized_target,
            staging.cleanup().err(),
        ));
    }

    // Reopen every staged file strictly relative to the pinned stage_fd (O_NOFOLLOW | O_NONBLOCK)
    // and independently verify regular file, nlink == 1, (dev, ino), byte length, and full SHA-256.
    let cache_for_verify = drag_cache.to_path_buf();
    let cancel_for_verify = cancel.clone();
    let (staging, verify_res) = tokio::task::spawn_blocking(move || {
        let res = (|| -> Result<_, String> {
            if cancel_for_verify.is_cancelled() {
                return Err(TAKE_CANCELLED_SENTINEL.to_owned());
            }
            if is_inside_drag_cache(&staging.stage_path, &cache_for_verify)? {
                return Err("Staged export file aliases the drag cache.".to_owned());
            }
            let mut verified = Vec::with_capacity(staged_meta.len());
            for (final_name, dev, ino, expected_size, expected_hash) in &staged_meta {
                if cancel_for_verify.is_cancelled() {
                    return Err(TAKE_CANCELLED_SENTINEL.to_owned());
                }
                #[cfg(target_os = "macos")]
                {
                    let c_name = std::ffi::CString::new(final_name.as_bytes())
                        .map_err(|_| "Invalid staged file name.".to_owned())?;
                    let v = staging.verify_staged_entry_fd(
                        final_name,
                        &c_name,
                        Some((*dev, *ino)),
                        *expected_size,
                        expected_hash,
                        Some(&cancel_for_verify),
                    )?;
                    verified.push(v);
                }
                #[cfg(not(target_os = "macos"))]
                {
                    let v = staging.verify_staged_entry(
                        final_name,
                        Some((*dev, *ino)),
                        *expected_size,
                        expected_hash,
                        Some(&cancel_for_verify),
                    )?;
                    verified.push(v);
                }
            }
            #[cfg(target_os = "macos")]
            staging.sync_stage_dir();
            Ok(verified)
        })();
        (staging, res)
    })
    .await
    .map_err(|e| format!("Verification task failed: {e}"))?;

    let verified_files = match verify_res {
        Ok(v) => v,
        Err(err) if err == TAKE_CANCELLED_SENTINEL => {
            return Ok(make_cancelled_result(
                &normalized_target,
                staging.cleanup().err(),
            ));
        }
        Err(err) => return Err(attach_cleanup_error(err, staging.cleanup())),
    };

    // Re-verify live hub authority right before final commit.
    if let Err(err) =
        verify_take_with_hub(http, base_url, token, seed_sha256, entries, &cancel).await
    {
        if err == TAKE_CANCELLED_SENTINEL {
            return Ok(make_cancelled_result(
                &normalized_target,
                staging.cleanup().err(),
            ));
        }
        return Err(attach_cleanup_error(err, staging.cleanup()));
    }

    if cancel.is_cancelled() {
        return Ok(make_cancelled_result(
            &normalized_target,
            staging.cleanup().err(),
        ));
    }

    match is_inside_drag_cache(target_path, drag_cache) {
        Ok(true) => {
            return Err(attach_cleanup_error(
                format!("TARGET_INVALID: {TAKE_DRAG_CACHE_ERROR}"),
                staging.cleanup(),
            ));
        }
        Err(err) => {
            return Err(attach_cleanup_error(
                format!("TARGET_INVALID: {err}"),
                staging.cleanup(),
            ));
        }
        Ok(false) => {}
    }
    if let Err(err) = dest_dir.verify_still_bound() {
        return Err(attach_cleanup_error(
            format!("TARGET_INVALID: {err}"),
            staging.cleanup(),
        ));
    }
    if let Err(err) = staging.verify_still_bound() {
        return Err(attach_cleanup_error(err, staging.cleanup()));
    }

    // Final stage-handle integrity verification AFTER verify #2 right before exclusive commit,
    // sampling cancellation during reads so cancellation stays responsive right up to commit CAS.
    for v in &verified_files {
        if cancel.is_cancelled() {
            return Ok(make_cancelled_result(
                &normalized_target,
                staging.cleanup().err(),
            ));
        }
        #[cfg(target_os = "macos")]
        let recheck = staging.verify_staged_entry_fd(
            &v.final_name,
            &v.c_name,
            Some((v.dev, v.ino)),
            v.size,
            &v.sha256,
            Some(&cancel),
        );
        #[cfg(not(target_os = "macos"))]
        let recheck = staging.verify_staged_entry(
            &v.final_name,
            Some((v.dev, v.ino)),
            v.size,
            &v.sha256,
            Some(&cancel),
        );
        if let Err(err) = recheck {
            if err == TAKE_CANCELLED_SENTINEL {
                return Ok(make_cancelled_result(
                    &normalized_target,
                    staging.cleanup().err(),
                ));
            }
            return Err(attach_cleanup_error(err, staging.cleanup()));
        }
    }

    let publish_outcome = dest_dir.publish_take_files_exclusive(
        &staging,
        &verified_files,
        &cancel,
        on_before_each,
        on_after_commit,
    );
    cancel.mark_done();

    let cleanup_res = staging.cleanup();
    match publish_outcome {
        Ok(BatchPublishOutcome::Committed {
            written_paths,
            written_names,
        }) => {
            let paths: Vec<String> = written_paths
                .into_iter()
                .filter(|p| !is_inside_drag_cache(p, drag_cache).unwrap_or(true))
                .map(|p| normalize_os_path(p).to_string_lossy().into_owned())
                .collect();
            let count = written_names.len();
            match cleanup_res {
                Ok(()) => Ok(TakePublishResult {
                    status: "ok".to_owned(),
                    target_dir: normalized_target,
                    written_paths: paths,
                    written_names,
                    count,
                    warning: None,
                    failed_name: None,
                    message: None,
                }),
                Err(warn) => Ok(TakePublishResult {
                    status: "ok_with_warning".to_owned(),
                    target_dir: normalized_target,
                    written_paths: paths,
                    written_names,
                    count,
                    warning: Some(warn),
                    failed_name: None,
                    message: Some(
                        "All selected files were saved, but temporary staging cleanup needs attention."
                            .to_owned(),
                    ),
                }),
            }
        }
        Ok(BatchPublishOutcome::Cancelled) => {
            Ok(make_cancelled_result(&normalized_target, cleanup_res.err()))
        }
        Ok(BatchPublishOutcome::Partial {
            written_paths,
            written_names,
            failed_name,
            message,
        }) => {
            let paths: Vec<String> = written_paths
                .into_iter()
                .filter(|p| !is_inside_drag_cache(p, drag_cache).unwrap_or(true))
                .map(|p| normalize_os_path(p).to_string_lossy().into_owned())
                .collect();
            let count = written_names.len();
            Ok(TakePublishResult {
                status: "partial".to_owned(),
                target_dir: normalized_target,
                written_paths: paths,
                written_names,
                count,
                warning: cleanup_res.err(),
                failed_name,
                message: Some(message),
            })
        }
        Err(err) => Err(attach_cleanup_error(err, cleanup_res)),
    }
}

pub async fn publish_take_originals_to<F, Fut>(
    client: &reqwest::Client,
    base_url: &str,
    token: Option<&str>,
    target_dir: &str,
    seed_sha256: &str,
    entries: &[TakePublishEntry],
    drag_cache: &Path,
    before_publish: F,
) -> Result<TakePublishResult, String>
where
    F: FnOnce(&Path) -> Fut,
    Fut: Future<Output = Result<(), String>>,
{
    publish_take_originals_with_hooks(
        client,
        base_url,
        token,
        target_dir,
        seed_sha256,
        entries,
        drag_cache,
        TakeCancellationToken::new(),
        before_publish,
        |_, _| {},
        || {},
    )
    .await
}

#[tauri::command]
pub async fn take_publish_originals(
    app: AppHandle,
    base_url: String,
    token: Option<String>,
    target_dir: String,
    seed_sha256: String,
    entries: Vec<TakePublishEntry>,
    operation_id: Option<String>,
) -> Result<TakePublishResult, String> {
    let drag_cache = drag_cache_root(&app)?;
    let (cancel, _guard) = register_take_operation(operation_id.as_deref())?;
    publish_take_originals_with_hooks(
        take_http_client(),
        &base_url,
        token.as_deref(),
        &target_dir,
        &seed_sha256,
        &entries,
        &drag_cache,
        cancel,
        |_| async { Ok(()) },
        |_, _| {},
        || {},
    )
    .await
}

#[tauri::command]
pub async fn export_workspace_folder(
    app: AppHandle,
    state: State<'_, AppState>,
    title: String,
    entries: Vec<WorkspaceEntry>,
    strict_files: Option<Vec<OriginalAttachment>>,
    strict_folder_name: Option<String>,
) -> Result<Option<ExportResult>, String> {
    let hub = load_hub_config(&app);
    let cache = drag_cache_root(&app)?;
    let Some(parent) =
        crate::files::pick_folder_path(app, Some("Choose where to export".into())).await?
    else {
        return Ok(None);
    };
    if let Some(files) = strict_files {
        let folder_name = match strict_folder_name {
            Some(name) => name,
            None => {
                let clean = title.split_whitespace().collect::<Vec<_>>().join(" ");
                let base = if clean.is_empty() { "wzyrm Shelf" } else { &clean };
                let date = time::OffsetDateTime::now_utc().date();
                format!("{}-{date}", slug(base))
            }
        };
        let strict = export_strict_files_to(
            &parent,
            &folder_name,
            &files,
            &state.http_client,
            &hub,
            &cache,
            |_| async { Ok(()) },
        )
        .await?;
        return Ok(Some(ExportResult {
            folder_path: strict.folder_path,
            file_count: strict.files.len(),
            skipped_count: 0,
        }));
    }
    export_to(
        &parent,
        &title,
        &entries,
        &state.http_client,
        &hub,
        &cache,
    )
    .await
    .map(Some)
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn file(id: &str, filename: &str) -> OriginalAttachment {
        serde_json::from_value(json!({
            "id":id,"filename":filename,"content_url":format!("/api/v1/attachments/{id}/content"),
            "kind":"image","storage_mode":"managed","size_bytes":8
        }))
        .unwrap()
    }

    fn fixture() -> PathBuf {
        use std::sync::atomic::{AtomicU64, Ordering};
        static NEXT: AtomicU64 = AtomicU64::new(0);
        let nonce = NEXT.fetch_add(1, Ordering::Relaxed);
        std::env::temp_dir().join(format!("wzyrm-export-{}-{nonce}", std::process::id()))
    }

    #[test]
    fn name_budget_preserves_utf8_and_avoids_a_trailing_separator() {
        assert_eq!(
            slug(&format!("{} / café", "字".repeat(26))),
            format!("{}-c", "字".repeat(26))
        );
        assert_eq!(slug(&format!("{} / 書", "字".repeat(26))), "字".repeat(26));
        assert_eq!(slug("../..."), "wzyrm-shelf");
    }

    #[test]
    fn preserves_note_lines_that_cannot_be_rendered_as_links() {
        let mut text = String::new();
        let entry = WorkspaceEntry {
            title: "Notes".into(),
            channel_slug: "general".into(),
            created_at: "2026-12-10T00:00:00Z".into(),
            tags: vec![],
            urls: vec!["https://example.test/".into(), "http://[invalid".into()],
            body: "Notes\nhttps://example.test/\nCheck this fragment\nhttp://[invalid".into(),
            attachments: vec![],
        };
        entry_header(&mut text, &entry);
        assert_eq!(text.matches("https://example.test/").count(), 1);
        assert!(text.contains("Check this fragment\nhttp://[invalid"), "{text}");
    }

    #[tokio::test]
    async fn editor_copies_follow_the_hub_session_library_and_original() {
        let dir = fixture();
        let cache = dir.join("drag-cache");
        let client = reqwest::Client::new();
        let mut seen = Vec::new();
        for (url, token, library, blob, bytes) in [
            ("https://first.invalid", "one", "lib", "a", "original"),
            ("https://second.invalid", "one", "lib", "a", "new hub!"),
            ("https://second.invalid", "two", "lib", "a", "new user"),
            ("https://second.invalid", "two", "new", "a", "restored"),
            ("https://second.invalid", "two", "new", "b", "new file"),
        ] {
            let hub = HubConfig {
                url: url.into(),
                token: Some(token.into()),
                ..Default::default()
            };
            let mut attachment = file("same", "recording.wav");
            attachment.file.library_id = Some(library.into());
            attachment.file.blob_hash = Some(blob.into());
            let source = attachment.file.cache_path(&cache, url, Some(token));
            fs::create_dir_all(source.parent().unwrap()).await.unwrap();
            fs::write(&source, bytes).await.unwrap();
            let path = attachment
                .materialize(&client, &hub, &cache, None)
                .await
                .unwrap();
            assert_eq!(fs::read_to_string(&path).await.unwrap(), bytes);
            assert!(!seen.contains(&path));
            fs::write(&path, "my edits").await.unwrap();
            let again = attachment
                .materialize(&client, &hub, &cache, None)
                .await
                .unwrap();
            assert_eq!(fs::read_to_string(&again).await.unwrap(), "my edits");
            assert_eq!(fs::read_to_string(&source).await.unwrap(), bytes);
            seen.push(path);
        }
        fs::remove_dir_all(dir).await.unwrap();
    }

    #[tokio::test]
    async fn preserves_originals_and_repeated_exports_without_path_traversal() {
        let dir = fixture();
        let cache = dir.join("drag-cache");
        let client = reqwest::Client::new();
        let hub = HubConfig {
            url: "https://unused.invalid".into(),
            ..Default::default()
        };
        for id in ["a", "b", "c"] {
            let name = if id == "c" {
                "proof #1.pdf"
            } else {
                "image.png"
            };
            let path = file(id, name).file.cache_path(&cache, &hub.url, None);
            fs::create_dir_all(path.parent().unwrap()).await.unwrap();
            fs::write(path, b"original").await.unwrap();
        }
        let image = file("a", "../../image.png");
        let editable = image
            .materialize(&client, &hub, &cache, None)
            .await
            .unwrap();
        assert_eq!(editable.file_name().unwrap(), "image.png");
        assert!(editable.starts_with(dir.join("open-cache")));
        fs::write(&editable, b"modified").await.unwrap();
        let reopened = image
            .materialize(&client, &hub, &cache, None)
            .await
            .unwrap();
        assert_eq!(fs::read(&reopened).await.unwrap(), b"modified");
        assert!(image
            .materialize(&client, &hub, &cache, Some(&reopened))
            .await
            .is_err());
        assert_eq!(fs::read(reopened).await.unwrap(), b"modified");
        let mut offline = file("missing", "offline.png");
        offline.source_offline = true;
        let mut pdf = file("c", "proof #1.pdf");
        pdf.file.kind = Some("document".into());
        let entries = [WorkspaceEntry {
            title: "Lens".into(),
            body: "Lens\nhttps://example.org/\n\nKeep this note".into(),
            channel_slug: "general".into(),
            created_at: "2026-12-14T22:00:00Z".into(),
            tags: vec!["print".into()],
            urls: vec!["https://example.org/".into()],
            attachments: vec![image, file("b", r"..\image.png"), pdf, offline],
        }];
        for n in 1..=2 {
            let result = export_to(&dir, "../../Studio Desk", &entries, &client, &hub, &cache)
                .await
                .unwrap();
            assert_eq!((result.file_count, result.skipped_count), (3, 1));
            let root = Path::new(&result.folder_path);
            assert_eq!(root.parent(), Some(dir.as_path()));
            assert!(root
                .file_name()
                .unwrap()
                .to_str()
                .unwrap()
                .starts_with("studio-desk-"));
            if n == 2 {
                assert!(result.folder_path.ends_with("-2"));
            }
            for name in ["image.png", "image-2.png", "proof #1.pdf"] {
                assert_eq!(
                    fs::read(root.join("files").join(name)).await.unwrap(),
                    b"original"
                );
            }
            let text = fs::read_to_string(root.join("INDEX.md")).await.unwrap();
            assert_eq!(text.matches("Lens").count(), 1);
            for want in [
                "1 item · 3 files · 1 skipped",
                "## Lens",
                "#general · Saved 2026-12-14T22:00:00Z · #print",
                "<https://example.org/>",
                "Keep this note",
                "![image.png](./files/image.png)",
                "![image-2.png](./files/image-2.png)",
                "[proof #1.pdf](./files/proof%20%231.pdf)",
                "Unavailable: offline.png",
            ] {
                assert!(text.contains(want), "{text}");
            }
        }
        fs::remove_dir_all(dir).await.unwrap();
    }

    #[tokio::test]
    async fn exports_reject_partial_or_corrupt_originals() {
        use sha2::{Digest, Sha256};
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let client = reqwest::Client::new();
        let mut attachment = file("id", "track.wav");
        attachment.file.blob_hash = Some(format!("{:x}", Sha256::digest(b"original")));
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let hub = HubConfig {
            url: format!("http://{}", listener.local_addr().unwrap()),
            ..Default::default()
        };
        let mut accepted = Vec::new();
        for (name, code, bytes) in [
            ("partial", "206 Partial Content", "original"),
            ("damaged", "200 OK", "modified"),
            ("valid", "200 OK", "original"),
        ] {
            let dest = dir.join(name);
            let server = async {
                let (mut socket, _) = listener.accept().await.unwrap();
                socket.read_exact(&mut [0; 4]).await.unwrap();
                let response = format!(
                    "HTTP/1.1 {code}\r\nContent-Length: 8\r\nConnection: close\r\n\r\n{bytes}"
                );
                socket.write_all(response.as_bytes()).await.unwrap();
            };
            let download = attachment.materialize(&client, &hub, &cache, Some(&dest));
            let (_, result) = tokio::join!(server, download);
            if name == "valid" {
                assert_eq!(fs::read(result.unwrap()).await.unwrap(), b"original");
            } else if result.is_ok() || dest.exists() {
                accepted.push(name);
            }
        }
        let staged = attachment.file.cache_path(&cache, &hub.url, None);
        fs::create_dir_all(staged.parent().unwrap()).await.unwrap();
        fs::write(&staged, b"modified").await.unwrap();
        let dest = dir.join("corrupt-cache");
        let result = attachment
            .materialize(&client, &hub, &cache, Some(&dest))
            .await;
        if result.is_ok() || dest.exists() {
            accepted.push("corrupt cache");
        }
        assert_eq!(
            fs::read(&staged).await.unwrap(),
            b"modified",
            "modified cached copy must never be silently unlinked"
        );
        fs::remove_dir_all(dir).await.unwrap();
        assert!(accepted.is_empty(), "accepted {accepted:?}");
    }

    #[tokio::test]
    async fn downloads_with_hub_token_and_checks_linked_location() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let linked = dir.join("original.png");
        fs::write(&linked, b"original").await.unwrap();
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let hub = HubConfig {
            url: format!("http://{}", listener.local_addr().unwrap()),
            token: Some("grant".into()),
            ..Default::default()
        };
        let location = json!({"kind":"linked","local_path":linked}).to_string();
        let server = tokio::spawn(async move {
            for (route, body) in [
                ("content", "original"),
                ("content", "short"),
                ("location", location.as_str()),
                ("location", location.as_str()),
                ("location", "{}"),
            ] {
                let (mut socket, _) = listener.accept().await.unwrap();
                let mut raw = [0; 2048];
                let n = socket.read(&mut raw).await.unwrap();
                let req = String::from_utf8_lossy(&raw[..n]).to_lowercase();
                assert!(req.starts_with(&format!("get /api/v1/attachments/id/{route} ")));
                assert!(req.contains("authorization: bearer grant\r\n"));
                socket.write_all(format!("HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",body.len()).as_bytes()).await.unwrap();
            }
        });
        let mut attachment = file("id", "original.png");
        let client = reqwest::Client::new();
        let cache = dir.join("cache");
        let export = dir.join("export.png");
        attachment
            .materialize(&client, &hub, &cache, Some(&export))
            .await
            .unwrap();
        assert_eq!(fs::read(export).await.unwrap(), b"original");
        let partial = dir.join("partial.png");
        assert!(attachment
            .materialize(&client, &hub, &cache, Some(&partial))
            .await
            .is_err());
        assert!(!partial.exists());
        attachment.storage_mode = "linked".into();
        assert_eq!(
            attachment
                .materialize(&client, &hub, &cache, None)
                .await
                .unwrap(),
            linked
        );
        let copy = dir.join("copy.png");
        attachment
            .materialize(&client, &hub, &cache, Some(&copy))
            .await
            .unwrap();
        fs::write(&linked, b"changed").await.unwrap();
        assert_eq!(fs::read(copy).await.unwrap(), b"original");
        let stale = dir.join("open-cache/id/original.png");
        fs::create_dir_all(stale.parent().unwrap()).await.unwrap();
        fs::write(&stale, b"old copy").await.unwrap();
        let err = attachment
            .materialize(&client, &hub, &cache, None)
            .await
            .unwrap_err();
        assert!(err.contains("linked original"), "{err}");
        server.await.unwrap();
        fs::remove_dir_all(dir).await.unwrap();
    }

    #[cfg(target_os = "macos")]
    #[tokio::test]
    async fn strict_apfs_export_preserves_order_duplicates_untrimmed_folders_and_isolation() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let client = reqwest::Client::new();
        let hub = HubConfig {
            url: "https://unused.invalid".into(),
            ..Default::default()
        };

        let make_managed = |id: &str, name: &str, bytes: &[u8]| -> OriginalAttachment {
            let mut att = file(id, name);
            att.file.size_bytes = Some(bytes.len() as u64);
            att.file.blob_hash = Some(format!("{:x}", Sha256::digest(bytes)));
            att
        };

        let a = make_managed("a", "lead.wav", b"AAAA1111");
        let b = make_managed("b", "room.wav", b"BBBB2222");
        for (att, bytes) in [(&a, b"AAAA1111".as_slice()), (&b, b"BBBB2222".as_slice())] {
            let p = att.file.cache_path(&cache, &hub.url, None);
            fs::create_dir_all(p.parent().unwrap()).await.unwrap();
            fs::write(&p, bytes).await.unwrap();
        }

        // 1. Whitespace-distinct destinations stay distinct and preserve [A, B, A] without INDEX.md.
        let folder_names = ["Mix", "Mix ", "Mix\u{00A0}", "Mix\u{3000}", "Mix\t"];
        for (idx, name) in folder_names.iter().enumerate() {
            let target = dir.join(name);
            fs::create_dir(&target).await.unwrap();
            let export_name = format!("take-{idx}");
            let res = export_strict_files_to(
                &target,
                &export_name,
                &[
                    make_managed("a", "lead.wav", b"AAAA1111"),
                    make_managed("b", "room.wav", b"BBBB2222"),
                    make_managed("a", "lead.wav", b"AAAA1111"),
                ],
                &client,
                &hub,
                &cache,
                |_| async { Ok(()) },
            )
            .await
            .unwrap();
            assert_eq!(res.files, vec!["01-lead.wav", "02-room.wav", "03-lead.wav"]);
            let published = PathBuf::from(&res.folder_path);
            assert_eq!(published, target.join(&export_name));
            assert!(!published.join("INDEX.md").exists());
            assert_eq!(fs::read(published.join("01-lead.wav")).await.unwrap(), b"AAAA1111");
            assert_eq!(fs::read(published.join("02-room.wav")).await.unwrap(), b"BBBB2222");
            assert_eq!(fs::read(published.join("03-lead.wav")).await.unwrap(), b"AAAA1111");
        }

        // 2. Published copies survive complete drag-cache deletion (independent copies).
        fs::remove_dir_all(&cache).await.unwrap();
        for (idx, name) in folder_names.iter().enumerate() {
            let published = dir.join(name).join(format!("take-{idx}"));
            assert_eq!(fs::read(published.join("01-lead.wav")).await.unwrap(), b"AAAA1111");
            assert_eq!(fs::read(published.join("03-lead.wav")).await.unwrap(), b"AAAA1111");
        }

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[cfg(target_os = "macos")]
    #[tokio::test]
    async fn strict_apfs_export_blocks_drag_cache_conflicts_rebind_and_mid_copy_tamper() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let client = reqwest::Client::new();
        let hub = HubConfig {
            url: "https://unused.invalid".into(),
            ..Default::default()
        };

        let make_managed = |id: &str, name: &str, bytes: &[u8]| -> OriginalAttachment {
            let mut att = file(id, name);
            att.file.size_bytes = Some(bytes.len() as u64);
            att.file.blob_hash = Some(format!("{:x}", Sha256::digest(bytes)));
            att
        };
        let payload = vec![0x42u8; 64];
        let a = make_managed("a", "stem.wav", &payload);
        let cached = a.file.cache_path(&cache, &hub.url, None);
        fs::create_dir_all(cached.parent().unwrap()).await.unwrap();
        fs::write(&cached, &payload).await.unwrap();

        // 1. Reject direct drag-cache, descendant, and symlink into drag-cache.
        let nested_cache = cache.join("nested");
        fs::create_dir_all(&nested_cache).await.unwrap();
        let link_to_cache = dir.join("link-to-cache");
        std::os::unix::fs::symlink(&nested_cache, &link_to_cache).unwrap();
        for bad_dest in [&cache, &nested_cache, &link_to_cache] {
            let err = export_strict_files_to(
                bad_dest,
                "out",
                &[make_managed("a", "stem.wav", &payload)],
                &client,
                &hub,
                &cache,
                |_| async { Ok(()) },
            )
            .await
            .unwrap_err();
            assert!(err.contains("drag cache"), "{err}");
            assert!(!bad_dest.join("out").exists());
        }

        // 2. Late destination conflict stops atomically via renameatx_np(RENAME_EXCL) without overwriting.
        let target = dir.join("Project");
        fs::create_dir(&target).await.unwrap();
        let target_clone = target.clone();
        let err = export_strict_files_to(
            &target,
            "deliverable",
            &[make_managed("a", "stem.wav", &payload)],
            &client,
            &hub,
            &cache,
            move |_| {
                let conflict = target_clone.join("deliverable");
                async move {
                    fs::create_dir(&conflict).await.unwrap();
                    fs::write(conflict.join("keep.txt"), b"existing").await.unwrap();
                    Ok(())
                }
            },
        )
        .await
        .unwrap_err();
        assert!(err.contains("already exists"), "{err}");
        assert_eq!(
            fs::read(target.join("deliverable/keep.txt")).await.unwrap(),
            b"existing"
        );

        // 3. Rebound/replaced destination folder is detected via (dev, ino) before publication.
        let rebind_target = dir.join("Rebound");
        let moved_aside = dir.join("Rebound.moved");
        fs::create_dir(&rebind_target).await.unwrap();
        let r_clone = rebind_target.clone();
        let m_clone = moved_aside.clone();
        let err = export_strict_files_to(
            &rebind_target,
            "deliverable",
            &[make_managed("a", "stem.wav", &payload)],
            &client,
            &hub,
            &cache,
            move |_| async move {
                fs::rename(&r_clone, &m_clone).await.unwrap();
                fs::create_dir(&r_clone).await.unwrap();
                Ok(())
            },
        )
        .await
        .unwrap_err();
        assert!(err.contains("replaced") || err.contains("changed"), "{err}");
        assert!(!rebind_target.join("deliverable").exists());
        assert!(!moved_aside.join("deliverable").exists());

        // 4. #128 concurrent same-size mutation is caught by reopen + destination SHA-256 check.
        let tamper_target = dir.join("Tamper");
        fs::create_dir(&tamper_target).await.unwrap();
        let err = export_strict_files_to(
            &tamper_target,
            "deliverable",
            &[make_managed("a", "stem.wav", &payload)],
            &client,
            &hub,
            &cache,
            |stage_dir| {
                let staged_file = stage_dir.join("01-stem.wav");
                async move {
                    let mut mutated = vec![0x42u8; 64];
                    mutated[0] = 0x21; // Same length, halved byte value!
                    fs::write(&staged_file, &mutated).await.unwrap();
                    Ok(())
                }
            },
        )
        .await
        .unwrap_err();
        assert!(err.contains("checksum"), "{err}");
        assert!(!tamper_target.join("deliverable").exists());

        // 5. Revoked authority before publish aborts and leaves zero public directory or staging leftovers.
        let revoked_target = dir.join("Revoked");
        fs::create_dir(&revoked_target).await.unwrap();
        let err = export_strict_files_to(
            &revoked_target,
            "deliverable",
            &[make_managed("a", "stem.wav", &payload)],
            &client,
            &hub,
            &cache,
            |_| async { Err("Token revoked before publication.".to_owned()) },
        )
        .await
        .unwrap_err();
        assert!(err.contains("revoked"), "{err}");
        assert!(!revoked_target.join("deliverable").exists());

        // Verify no private .wzyrm-stage-* directories leaked in `dir`.
        let mut rd = fs::read_dir(&dir).await.unwrap();
        while let Some(entry) = rd.next_entry().await.unwrap() {
            let name = entry.file_name().to_string_lossy().into_owned();
            assert!(!name.starts_with(".wzyrm-stage-"), "leaked staging dir {name}");
        }

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[test]
    fn disambiguate_take_filenames_sanitizes_and_deduplicates_deterministically() {
        let names = disambiguate_take_filenames(&[
            "../../dir/Lead.wav",
            "sub\\lead.wav",
            "lead (2).wav",
            "LEAD.WAV",
            "README",
            "readme",
            "archive.tar.gz",
            "archive.tar.gz",
            "..",
            ".env",
            ".env",
        ]);
        assert_eq!(
            names,
            vec![
                "Lead.wav",
                "lead (2).wav",
                "lead (2) (2).wav",
                "LEAD (3).WAV",
                "README",
                "readme (2)",
                "archive.tar.gz",
                "archive.tar (2).gz",
                "attachment",
                ".env",
                ".env (2)",
            ]
        );
        for name in &names {
            assert!(!name.contains('/'));
            assert!(!name.contains('\\'));
            assert_ne!(name, "..");
            assert_ne!(name, ".");
        }
    }

    struct MockTakeHub {
        base_url: String,
        requests: std::sync::Arc<std::sync::Mutex<Vec<(String, String)>>>,
        handle: tokio::task::JoinHandle<()>,
    }

    impl MockTakeHub {
        async fn start(
            expected_token: Option<String>,
            blobs: std::collections::HashMap<String, Vec<u8>>,
            verify_responses: Vec<(u16, String)>,
        ) -> Self {
            use std::sync::{Arc, Mutex};
            use tokio::io::{AsyncReadExt, AsyncWriteExt};

            let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
            let base_url = format!("http://{}", listener.local_addr().unwrap());
            let requests = Arc::new(Mutex::new(Vec::new()));
            let requests_clone = Arc::clone(&requests);
            let verify_idx = Arc::new(std::sync::atomic::AtomicUsize::new(0));

            let handle = tokio::spawn(async move {
                loop {
                    let Ok((mut socket, _)) = listener.accept().await else {
                        break;
                    };
                    let mut raw = Vec::new();
                    let mut chunk = [0u8; 4096];
                    let header_end = loop {
                        let Ok(n) = socket.read(&mut chunk).await else {
                            break None;
                        };
                        if n == 0 {
                            break None;
                        }
                        raw.extend_from_slice(&chunk[..n]);
                        if let Some(pos) = raw.windows(4).position(|w| w == b"\r\n\r\n") {
                            break Some(pos + 4);
                        }
                    };
                    let Some(header_end) = header_end else {
                        continue;
                    };
                    let header_text = String::from_utf8_lossy(&raw[..header_end]).into_owned();
                    let mut content_len = 0usize;
                    let mut auth_header = None;
                    for line in header_text.lines().skip(1) {
                        if let Some((k, v)) = line.split_once(':') {
                            if k.eq_ignore_ascii_case("content-length") {
                                content_len = v.trim().parse().unwrap_or(0);
                            } else if k.eq_ignore_ascii_case("authorization") {
                                auth_header = Some(v.trim().to_owned());
                            }
                        }
                    }
                    while raw.len() < header_end + content_len {
                        let Ok(n) = socket.read(&mut chunk).await else {
                            break;
                        };
                        if n == 0 {
                            break;
                        }
                        raw.extend_from_slice(&chunk[..n]);
                    }
                    let req_line = header_text.lines().next().unwrap_or("").to_owned();
                    let body_str = String::from_utf8_lossy(
                        &raw[header_end..(header_end + content_len).min(raw.len())],
                    )
                    .into_owned();

                    if let Some(ref tok) = expected_token {
                        assert_eq!(
                            auth_header.as_deref(),
                            Some(format!("Bearer {tok}").as_str()),
                            "missing/wrong auth header on {req_line}"
                        );
                    }

                    requests_clone
                        .lock()
                        .unwrap()
                        .push((req_line.clone(), body_str.clone()));

                    let mut parts = req_line.split_whitespace();
                    let method = parts.next().unwrap_or("");
                    let path = parts.next().unwrap_or("");

                    if method == "POST" && path == "/api/v1/take/verify" {
                        let i = verify_idx.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
                        let (status, resp_body) = if i < verify_responses.len() {
                            verify_responses[i].clone()
                        } else {
                            let v: serde_json::Value =
                                serde_json::from_str(&body_str).unwrap_or_default();
                            let count = v["targets"].as_array().map_or(0, |a| a.len());
                            (
                                200,
                                json!({ "ok": true, "verified_count": count }).to_string(),
                            )
                        };
                        let reason = match status {
                            200 => "OK",
                            403 => "Forbidden",
                            409 => "Conflict",
                            _ => "Error",
                        };
                        let resp = format!(
                            "HTTP/1.1 {status} {reason}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{resp_body}",
                            resp_body.len()
                        );
                        let _ = socket.write_all(resp.as_bytes()).await;
                    } else if method == "GET" && path.starts_with("/api/v1/attachments/") {
                        let id = path
                            .trim_start_matches("/api/v1/attachments/")
                            .trim_end_matches("/content");
                        if let Some(bytes) = blobs.get(id) {
                            let head = format!(
                                "HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                                bytes.len()
                            );
                            let _ = socket.write_all(head.as_bytes()).await;
                            let _ = socket.write_all(bytes).await;
                        } else {
                            let _ = socket
                                .write_all(b"HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
                                .await;
                        }
                    } else {
                        let _ = socket
                            .write_all(b"HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
                            .await;
                    }
                }
            });

            Self {
                base_url,
                requests,
                handle,
            }
        }
    }

    impl Drop for MockTakeHub {
        fn drop(&mut self) {
            self.handle.abort();
        }
    }

    fn take_entry(id: &str, filename: &str, bytes: &[u8]) -> TakePublishEntry {
        TakePublishEntry {
            item_id: "item-1".to_owned(),
            attachment_id: id.to_owned(),
            channel_id: "ch-audio".to_owned(),
            filename: filename.to_owned(),
            sha256: format!("{:x}", Sha256::digest(bytes)),
            size: bytes.len() as u64,
        }
    }

    async fn assert_no_take_stage_leftovers(dir: &Path) {
        let mut rd = fs::read_dir(dir).await.unwrap();
        while let Some(entry) = rd.next_entry().await.unwrap() {
            let name = entry.file_name().to_string_lossy().into_owned();
            assert!(!name.starts_with(".wzyrm-take-"), "leaked staging dir {name}");
        }
    }

    #[tokio::test]
    async fn take_publish_originals_publishes_verified_files_and_preserves_whitespace_dirs() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        fs::create_dir_all(&cache).await.unwrap();

        let lead_bytes = b"RIFF-lead-original-bytes-01".to_vec();
        let room_bytes = b"RIFF-room-original-bytes-02".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-take-bytes"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_lead".to_owned(), lead_bytes.clone());
        blobs.insert("att_room".to_owned(), room_bytes.clone());

        let hub = MockTakeHub::start(Some("take-tok".to_owned()), blobs, vec![]).await;
        let client = reqwest::Client::new();
        let entries = vec![
            take_entry("att_lead", "../../sub/lead.wav", &lead_bytes),
            take_entry("att_room", "room.wav", &room_bytes),
            take_entry("att_lead", "lead.wav", &lead_bytes),
        ];

        let folder_names = ["Mix", "Mix ", "Mix\u{00A0}", "Mix\u{3000}", "Mix\t"];
        for name in folder_names {
            let target = dir.join(name);
            fs::create_dir(&target).await.unwrap();
            let target_str = target.to_str().unwrap();

            let res = publish_take_originals_to(
                &client,
                &hub.base_url,
                Some("take-tok"),
                target_str,
                &seed_hash,
                &entries,
                &cache,
                |_| async { Ok(()) },
            )
            .await
            .unwrap();

            assert_eq!(res.status, "ok");
            assert_eq!(res.target_dir, target_str);
            assert_eq!(res.count, 3);
            assert_eq!(res.written_names, vec!["lead.wav", "room.wav", "lead (2).wav"]);
            assert_eq!(
                res.written_paths,
                vec![
                    target.join("lead.wav").to_str().unwrap().to_owned(),
                    target.join("room.wav").to_str().unwrap().to_owned(),
                    target.join("lead (2).wav").to_str().unwrap().to_owned(),
                ]
            );
            assert_eq!(fs::read(target.join("lead.wav")).await.unwrap(), lead_bytes);
            assert_eq!(fs::read(target.join("room.wav")).await.unwrap(), room_bytes);
            assert_eq!(fs::read(target.join("lead (2).wav")).await.unwrap(), lead_bytes);

            #[cfg(unix)]
            {
                use std::os::unix::fs::MetadataExt;
                for file_name in ["lead.wav", "room.wav", "lead (2).wav"] {
                    let meta = std::fs::symlink_metadata(target.join(file_name)).unwrap();
                    assert!(meta.is_file());
                    assert_eq!(meta.nlink(), 1);
                }
            }
            assert_no_take_stage_leftovers(&target).await;
        }
        assert_no_take_stage_leftovers(&dir).await;

        // Verify hub received pre-flight verify, content downloads, AND pre-publish re-verify per batch.
        {
            let logged = hub.requests.lock().unwrap();
            // 5 folders * (1 pre-verify + 3 downloads + 1 post-verify) = 25 requests
            assert_eq!(logged.len(), 25);
            assert!(logged[0].0.starts_with("POST /api/v1/take/verify "));
            let verify_body: serde_json::Value = serde_json::from_str(&logged[0].1).unwrap();
            assert_eq!(verify_body["seed_sha256"], seed_hash);
            assert_eq!(verify_body["targets"][0]["item_id"], "item-1");
            assert_eq!(verify_body["targets"][0]["attachment_id"], "att_lead");
            assert_eq!(verify_body["targets"][0]["expected_channel"], "ch-audio");
            assert_eq!(verify_body["targets"][0]["expected_size"], lead_bytes.len());
            assert!(logged[1].0.starts_with("GET /api/v1/attachments/att_lead/content "));
            assert!(logged[4].0.starts_with("POST /api/v1/take/verify "));
        }

        // Published originals remain completely intact after deleting drag-cache.
        fs::remove_dir_all(&cache).await.unwrap();
        for name in folder_names {
            assert_eq!(
                fs::read(dir.join(name).join("lead.wav")).await.unwrap(),
                lead_bytes
            );
        }

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn take_publish_originals_rejects_drag_cache_and_invalid_inputs_before_http() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let nested_cache = cache.join("nested");
        fs::create_dir_all(&nested_cache).await.unwrap();

        let bytes = b"payload".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed"));
        let hub = MockTakeHub::start(None, std::collections::HashMap::new(), vec![]).await;
        let client = reqwest::Client::new();
        let valid_entry = take_entry("att_1", "a.wav", &bytes);

        #[cfg(unix)]
        {
            let link_to_cache = dir.join("cache-link");
            std::os::unix::fs::symlink(&nested_cache, &link_to_cache).unwrap();
            for bad_dir in [&cache, &nested_cache, &link_to_cache] {
                let err = publish_take_originals_to(
                    &client,
                    &hub.base_url,
                    None,
                    bad_dir.to_str().unwrap(),
                    &seed_hash,
                    std::slice::from_ref(&valid_entry),
                    &cache,
                    |_| async { Ok(()) },
                )
                .await
                .unwrap_err();
                assert_eq!(err, format!("TARGET_INVALID: {TAKE_DRAG_CACHE_ERROR}"));
            }
        }

        // Reject invalid batches & hashes before any HTTP call.
        let target = dir.join("Valid");
        fs::create_dir(&target).await.unwrap();
        let target_str = target.to_str().unwrap();

        assert!(publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            target_str,
            &seed_hash,
            &[],
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .is_err());

        let too_many: Vec<TakePublishEntry> = (0..65)
            .map(|i| take_entry(&format!("att_{i}"), "a.wav", &bytes))
            .collect();
        assert!(publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            target_str,
            &seed_hash,
            &too_many,
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .is_err());

        // Uppercase SHA-256 rejected (must be 64 lowercase hex).
        assert!(publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            target_str,
            &seed_hash.to_ascii_uppercase(),
            std::slice::from_ref(&valid_entry),
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .is_err());

        // Traversal attachment_id rejected.
        let mut bad_att = valid_entry.clone();
        bad_att.attachment_id = "../escape".to_owned();
        assert!(publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            target_str,
            &seed_hash,
            &[bad_att],
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .is_err());

        // Zero HTTP calls were made for any invalid/drag-cache request.
        assert!(hub.requests.lock().unwrap().is_empty());

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn take_publish_originals_rolls_back_on_static_and_concurrent_eexist_conflict() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let a_bytes = b"AAAA-take-01".to_vec();
        let b_bytes = b"BBBB-take-02".to_vec();
        let c_bytes = b"CCCC-take-03".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-rollback"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        blobs.insert("att_b".to_owned(), b_bytes.clone());
        blobs.insert("att_c".to_owned(), c_bytes.clone());

        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let client = reqwest::Client::new();
        let entries = vec![
            take_entry("att_a", "a.wav", &a_bytes),
            take_entry("att_b", "b.wav", &b_bytes),
            take_entry("att_c", "c.wav", &c_bytes),
        ];

        // 1. Pre-existing destination file blocks entire batch without publishing earlier files.
        let static_target = dir.join("StaticConflict");
        fs::create_dir(&static_target).await.unwrap();
        fs::write(static_target.join("b.wav"), b"keep-existing")
            .await
            .unwrap();
        let err = publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            static_target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .unwrap_err();
        assert!(err.starts_with("CONFLICT: "), "{err}");
        assert!(err.contains("already exists"), "{err}");
        assert!(!static_target.join("a.wav").exists());
        assert!(!static_target.join("c.wav").exists());
        assert_eq!(
            fs::read(static_target.join("b.wav")).await.unwrap(),
            b"keep-existing"
        );
        assert_no_take_stage_leftovers(&dir).await;

        // 2. Concurrent EEXIST race on file #1 after file #0 was already published preserves file #0
        //    untouched (never unlinks public files!) and returns typed `status: "partial"`.
        let race_target = dir.join("RaceConflict");
        fs::create_dir(&race_target).await.unwrap();
        let race_clone = race_target.clone();
        let res = publish_take_originals_with_hooks(
            &client,
            &hub.base_url,
            None,
            race_target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            move |idx, name| {
                if idx == 1 {
                    // File 0 ("a.wav") has already been published into race_target!
                    assert!(race_clone.join("a.wav").exists());
                    std::fs::write(race_clone.join(name), b"concurrent-winner").unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res.status, "partial");
        assert_eq!(res.count, 1);
        assert_eq!(res.written_names, vec!["a.wav"]);
        assert_eq!(res.failed_name.as_deref(), Some("b.wav"));
        assert!(res.message.as_deref().unwrap_or("").contains("already exists"));
        assert_eq!(fs::read(race_target.join("a.wav")).await.unwrap(), a_bytes);
        assert!(!race_target.join("c.wav").exists());
        assert_eq!(
            fs::read(race_target.join("b.wav")).await.unwrap(),
            b"concurrent-winner"
        );
        assert_no_take_stage_leftovers(&dir).await;
        assert_no_take_stage_leftovers(&race_target).await;

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn take_publish_originals_catches_mid_copy_tamper_hardlink_and_dirfd_rebind() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let payload = vec![0x42u8; 64];
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-integrity"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), payload.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let client = reqwest::Client::new();
        let entries = vec![take_entry("att_a", "stem.wav", &payload)];

        // 1. Mid-copy same-size 1-byte mutation caught by reopen + SHA-256 verification.
        let tamper_target = dir.join("Tamper");
        fs::create_dir(&tamper_target).await.unwrap();
        let err = publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            tamper_target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |stage_dir| {
                let staged = stage_dir.join("stem.wav");
                async move {
                    let mut mutated = vec![0x42u8; 64];
                    mutated[0] = 0x21;
                    fs::write(&staged, &mutated).await.unwrap();
                    Ok(())
                }
            },
        )
        .await
        .unwrap_err();
        assert!(err.contains("checksum"), "{err}");
        assert!(!tamper_target.join("stem.wav").exists());
        assert_no_take_stage_leftovers(&dir).await;

        // 2. Hardlinked staged file (nlink != 1) is rejected before publication.
        #[cfg(unix)]
        {
            let link_target = dir.join("Hardlink");
            fs::create_dir(&link_target).await.unwrap();
            let extra_link = dir.join("extra-link.wav");
            let extra_clone = extra_link.clone();
            let err = publish_take_originals_to(
                &client,
                &hub.base_url,
                None,
                link_target.to_str().unwrap(),
                &seed_hash,
                &entries,
                &cache,
                move |stage_dir| {
                    let staged = stage_dir.join("stem.wav");
                    async move {
                        std::fs::hard_link(&staged, &extra_clone).unwrap();
                        Ok(())
                    }
                },
            )
            .await
            .unwrap_err();
            assert!(err.contains("independent copy"), "{err}");
            assert!(!link_target.join("stem.wav").exists());
            let _ = fs::remove_file(&extra_link).await;
            assert_no_take_stage_leftovers(&dir).await;
        }

        // 3. Rebound/replaced destination folder is detected via (dev, ino) before publication.
        let rebind_target = dir.join("Rebound");
        let moved_aside = dir.join("Rebound.moved");
        fs::create_dir(&rebind_target).await.unwrap();
        let r_clone = rebind_target.clone();
        let m_clone = moved_aside.clone();
        let err = publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            rebind_target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            move |_| async move {
                fs::rename(&r_clone, &m_clone).await.unwrap();
                fs::create_dir(&r_clone).await.unwrap();
                Ok(())
            },
        )
        .await
        .unwrap_err();
        assert!(err.contains("replaced") || err.contains("changed"), "{err}");
        assert!(!rebind_target.join("stem.wav").exists());
        assert!(!moved_aside.join("stem.wav").exists());
        assert_no_take_stage_leftovers(&dir).await;

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn take_publish_originals_fails_closed_on_live_hub_verify_seed_removed() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let payload = b"clean-wav-payload".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-live-verify"));
        let entries = vec![take_entry("att_a", "stem.wav", &payload)];
        let client = reqwest::Client::new();

        // 1. Pre-flight verify #1 returns 409 seed_removed -> stops BEFORE downloading any bytes.
        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), payload.clone());
        let hub1 = MockTakeHub::start(
            None,
            blobs.clone(),
            vec![(
                409,
                json!({ "error": "seed attachment deleted", "code": "seed_removed" }).to_string(),
            )],
        )
        .await;
        let target1 = dir.join("PreVerifyFail");
        fs::create_dir(&target1).await.unwrap();
        let err1 = publish_take_originals_to(
            &client,
            &hub1.base_url,
            None,
            target1.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .unwrap_err();
        assert_eq!(err1, format!("SEED_REMOVED: {TAKE_SEED_REMOVED_ERROR}"));
        assert!(!target1.join("stem.wav").exists());
        assert_eq!(hub1.requests.lock().unwrap().len(), 1);

        // 2. Pre-flight verify #1 passes, download succeeds, pre-publish verify #2 returns 409 seed_removed.
        let hub2 = MockTakeHub::start(
            None,
            blobs.clone(),
            vec![
                (200, json!({ "ok": true, "verified_count": 1 }).to_string()),
                (
                    409,
                    json!({ "error": "seed gone mid-flight", "code": "seed_removed" }).to_string(),
                ),
            ],
        )
        .await;
        let target2 = dir.join("PostVerifyFail");
        fs::create_dir(&target2).await.unwrap();
        let err2 = publish_take_originals_to(
            &client,
            &hub2.base_url,
            None,
            target2.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .unwrap_err();
        assert_eq!(err2, format!("SEED_REMOVED: {TAKE_SEED_REMOVED_ERROR}"));
        assert!(!target2.join("stem.wav").exists());
        assert_eq!(hub2.requests.lock().unwrap().len(), 3); // verify #1 + download + verify #2
        assert_no_take_stage_leftovers(&dir).await;

        // 3. Hub 403 surfaces plain-English error and fails closed.
        let hub3 = MockTakeHub::start(
            None,
            blobs,
            vec![(
                403,
                json!({ "error": "Channel access revoked." }).to_string(),
            )],
        )
        .await;
        let target3 = dir.join("RevokedFail");
        fs::create_dir(&target3).await.unwrap();
        let err3 = publish_take_originals_to(
            &client,
            &hub3.base_url,
            None,
            target3.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .unwrap_err();
        assert_eq!(err3, "Channel access revoked.");
        assert!(!target3.join("stem.wav").exists());

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn take_publish_originals_rejects_partial_truncated_and_oversized_downloads() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};

        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let payload = b"12345678".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-stream-checks"));
        let entries = vec![take_entry("att_a", "stem.wav", &payload)];
        let client = reqwest::Client::new();

        for (label, status_line, body) in [
            ("partial_206", "206 Partial Content", b"12345678".as_slice()),
            ("truncated", "200 OK", b"1234".as_slice()),
            ("oversized", "200 OK", b"1234567890".as_slice()),
            ("corrupt_same_len", "200 OK", b"87654321".as_slice()),
        ] {
            let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
            let base_url = format!("http://{}", listener.local_addr().unwrap());
            let status_owned = status_line.to_owned();
            let body_owned = body.to_vec();
            let server = tokio::spawn(async move {
                // Request 1: pre-flight POST /api/v1/take/verify -> 200 OK
                {
                    let (mut socket, _) = listener.accept().await.unwrap();
                    let mut raw = [0u8; 4096];
                    let _ = socket.read(&mut raw).await.unwrap();
                    let ok = json!({ "ok": true, "verified_count": 1 }).to_string();
                    let resp = format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{ok}",
                        ok.len()
                    );
                    socket.write_all(resp.as_bytes()).await.unwrap();
                }
                // Request 2: GET /api/v1/attachments/att_a/content -> faulty response
                {
                    let (mut socket, _) = listener.accept().await.unwrap();
                    let mut raw = [0u8; 4096];
                    let _ = socket.read(&mut raw).await.unwrap();
                    let head = format!(
                        "HTTP/1.1 {status_owned}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                        body_owned.len()
                    );
                    socket.write_all(head.as_bytes()).await.unwrap();
                    socket.write_all(&body_owned).await.unwrap();
                }
            });

            let target = dir.join(label);
            fs::create_dir(&target).await.unwrap();
            let res = publish_take_originals_to(
                &client,
                &base_url,
                None,
                target.to_str().unwrap(),
                &seed_hash,
                &entries,
                &cache,
                |_| async { Ok(()) },
            )
            .await;
            server.await.unwrap();
            assert!(res.is_err(), "{label} should have failed");
            assert!(!target.join("stem.wav").exists(), "{label} must not publish");
            assert_no_take_stage_leftovers(&dir).await;
            assert_no_take_stage_leftovers(&target).await;
        }

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn round1_01_rollback_preserves_unrelated_replacement_inplace_edit_and_directory() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let a_bytes = b"original".to_vec();
        let b_bytes = b"second02".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r1-01"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        blobs.insert("att_b".to_owned(), b_bytes.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let client = reqwest::Client::new();
        let entries = vec![
            take_entry("att_a", "a.txt", &a_bytes),
            take_entry("att_b", "b.txt", &b_bytes),
        ];

        // Case A: Unrelated replacement file at a.txt MUST survive when b.txt conflicts (partial outcome).
        let t_replace = dir.join("ReplaceSurvival");
        fs::create_dir(&t_replace).await.unwrap();
        let t_clone = t_replace.clone();
        let moved_a = dir.join("moved-a.txt");
        let moved_clone = moved_a.clone();
        let res = publish_take_originals_with_hooks(
            &client,
            &hub.base_url,
            None,
            t_replace.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 1 {
                    std::fs::rename(t_clone.join("a.txt"), &moved_clone).unwrap();
                    std::fs::write(t_clone.join("a.txt"), b"user-replacement-data").unwrap();
                    std::fs::write(t_clone.join("b.txt"), b"existing-b").unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res.status, "partial");
        assert_eq!(res.count, 1);
        assert_eq!(res.written_names, vec!["a.txt"]);
        assert!(
            res.written_paths.is_empty(),
            "replaced a.txt must not be returned in written_paths: {:?}",
            res.written_paths
        );
        assert_eq!(res.failed_name.as_deref(), Some("b.txt"));
        assert!(res.message.as_deref().unwrap_or("").contains("already exists"));
        assert_eq!(
            fs::read(t_replace.join("a.txt")).await.unwrap(),
            b"user-replacement-data"
        );
        assert_eq!(
            fs::read(t_replace.join("b.txt")).await.unwrap(),
            b"existing-b"
        );

        // Case B: Same-inode in-place edit of a.txt MUST survive when b.txt conflicts.
        let t_edit = dir.join("InPlaceEditSurvival");
        fs::create_dir(&t_edit).await.unwrap();
        let t_clone = t_edit.clone();
        let res = publish_take_originals_with_hooks(
            &client,
            &hub.base_url,
            None,
            t_edit.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 1 {
                    use std::io::{Seek, Write as _};
                    let mut f = std::fs::OpenOptions::new()
                        .write(true)
                        .open(t_clone.join("a.txt"))
                        .unwrap();
                    f.seek(std::io::SeekFrom::Start(0)).unwrap();
                    f.write_all(b"EDITED01").unwrap();
                    f.flush().unwrap();
                    std::fs::write(t_clone.join("b.txt"), b"existing-b").unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res.status, "partial");
        assert_eq!(res.count, 1);
        assert_eq!(res.written_names, vec!["a.txt"]);
        assert_eq!(res.written_paths, vec![t_edit.join("a.txt").to_string_lossy().into_owned()]);
        assert_eq!(res.failed_name.as_deref(), Some("b.txt"));
        assert_eq!(fs::read(t_edit.join("a.txt")).await.unwrap(), b"EDITED01");

        // Case C: Directory placed at a.txt MUST survive and be reported in partial outcome.
        let t_dir = dir.join("DirSurvival");
        fs::create_dir(&t_dir).await.unwrap();
        let t_clone = t_dir.clone();
        let moved_a2 = dir.join("moved-a2.txt");
        let moved_clone2 = moved_a2.clone();
        let res = publish_take_originals_with_hooks(
            &client,
            &hub.base_url,
            None,
            t_dir.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 1 {
                    std::fs::rename(t_clone.join("a.txt"), &moved_clone2).unwrap();
                    std::fs::create_dir(t_clone.join("a.txt")).unwrap();
                    std::fs::write(t_clone.join("a.txt").join("keep.txt"), b"important").unwrap();
                    std::fs::write(t_clone.join("b.txt"), b"existing-b").unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res.status, "partial");
        assert_eq!(res.count, 1);
        assert_eq!(res.written_names, vec!["a.txt"]);
        assert!(
            res.written_paths.is_empty(),
            "directory replacement at a.txt must not be returned in written_paths: {:?}",
            res.written_paths
        );
        assert_eq!(res.failed_name.as_deref(), Some("b.txt"));
        assert_eq!(
            fs::read(t_dir.join("a.txt").join("keep.txt")).await.unwrap(),
            b"important"
        );

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn round1_01_stage_cleanup_preserves_unrelated_replacement_dir_and_surfaces_error() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let a_bytes = b"original".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r1-01-stage"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let client = reqwest::Client::new();
        let entries = vec![take_entry("att_a", "a.txt", &a_bytes)];

        let target = dir.join("StageHijack");
        fs::create_dir(&target).await.unwrap();
        let moved_stage = dir.join("moved-stage-orig");
        let saved_stage_path = std::sync::Arc::new(std::sync::Mutex::new(None::<PathBuf>));
        let saved_clone = std::sync::Arc::clone(&saved_stage_path);
        let moved_clone = moved_stage.clone();

        let err = publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            move |stage_dir| {
                let stage_path = stage_dir.to_path_buf();
                *saved_clone.lock().unwrap() = Some(stage_path.clone());
                async move {
                    fs::rename(&stage_path, &moved_clone).await.unwrap();
                    fs::create_dir(&stage_path).await.unwrap();
                    fs::write(stage_path.join("other.txt"), b"do-not-delete")
                        .await
                        .unwrap();
                    Ok(())
                }
            },
        )
        .await
        .unwrap_err();

        assert!(
            err.contains("Cleanup notice") || err.contains("preserved"),
            "cleanup failure must be surfaced: {err}"
        );
        let stage_path = saved_stage_path.lock().unwrap().clone().unwrap();
        assert_eq!(
            fs::read(stage_path.join("other.txt")).await.unwrap(),
            b"do-not-delete",
            "unrelated replacement directory at old stage path must never be removed"
        );
        assert!(!target.join("a.txt").exists());

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn round1_02_moved_stage_decoy_pre_rename_tamper_and_post_commit_swap() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let a_bytes = b"original".to_vec();
        let b_bytes = b"second02".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r1-02"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        blobs.insert("att_b".to_owned(), b_bytes.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let client = reqwest::Client::new();
        let entries = vec![
            take_entry("att_a", "a.txt", &a_bytes),
            take_entry("att_b", "b.txt", &b_bytes),
        ];

        // Exploit 02-A: Move stage dir aside, put good decoy copies at old stage pathname,
        // and mutate a.txt inside the moved stage dir (pinned by stage_fd).
        let target_a = dir.join("DecoyTarget");
        fs::create_dir(&target_a).await.unwrap();
        let moved_stage = dir.join("moved-stage-02a");
        let moved_clone = moved_stage.clone();
        let a_clone = a_bytes.clone();
        let b_clone = b_bytes.clone();
        let err = publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            target_a.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            move |stage_dir| {
                let stage_path = stage_dir.to_path_buf();
                async move {
                    fs::rename(&stage_path, &moved_clone).await.unwrap();
                    fs::create_dir(&stage_path).await.unwrap();
                    fs::write(stage_path.join("a.txt"), &a_clone).await.unwrap();
                    fs::write(stage_path.join("b.txt"), &b_clone).await.unwrap();
                    fs::write(moved_clone.join("a.txt"), b"modified").await.unwrap();
                    Ok(())
                }
            },
        )
        .await
        .unwrap_err();
        assert!(
            err.contains("moved") || err.contains("replaced") || err.contains("checksum"),
            "{err}"
        );
        assert!(!target_a.join("a.txt").exists());
        assert!(!target_a.join("b.txt").exists());

        // Exploit 02-B: Same-size mutation immediately before rename of file #1 in on_before_each.
        // File #0 (already published) is preserved untouched, file #1 is NOT published, returns `partial`.
        let target_b = dir.join("LateTamperTarget");
        fs::create_dir(&target_b).await.unwrap();
        let stage_holder = std::sync::Arc::new(std::sync::Mutex::new(None::<PathBuf>));
        let holder_set = std::sync::Arc::clone(&stage_holder);
        let holder_use = std::sync::Arc::clone(&stage_holder);
        let res_b = publish_take_originals_with_hooks(
            &client,
            &hub.base_url,
            None,
            target_b.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            move |stage_dir| {
                *holder_set.lock().unwrap() = Some(stage_dir.to_path_buf());
                async { Ok(()) }
            },
            move |idx, _| {
                if idx == 1 {
                    let stage = holder_use.lock().unwrap().clone().unwrap();
                    use std::io::{Seek, Write as _};
                    let mut f = std::fs::OpenOptions::new()
                        .write(true)
                        .open(stage.join("b.txt"))
                        .unwrap();
                    f.seek(std::io::SeekFrom::Start(0)).unwrap();
                    f.write_all(b"TAMPER02").unwrap();
                    f.flush().unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_b.status, "partial");
        assert_eq!(res_b.written_names, vec!["a.txt"]);
        assert_eq!(res_b.failed_name.as_deref(), Some("b.txt"));
        assert!(res_b.message.as_deref().unwrap_or("").contains("checksum"));
        assert_eq!(fs::read(target_b.join("a.txt")).await.unwrap(), a_bytes);
        assert!(!target_b.join("b.txt").exists());

        // Exploit 02-C: Move destination and recreate empty directory at its path right after commit.
        // NEVER returns `status: "ok"`; returns `status: "partial"` preserving files in original dir.
        let target_c = dir.join("PostCommitSwap");
        let moved_c = dir.join("PostCommitSwap.moved");
        fs::create_dir(&target_c).await.unwrap();
        let tc = target_c.clone();
        let mc = moved_c.clone();
        let res_c = publish_take_originals_with_hooks(
            &client,
            &hub.base_url,
            None,
            target_c.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            |_, _| {},
            move || {
                std::fs::rename(&tc, &mc).unwrap();
                std::fs::create_dir(&tc).unwrap();
            },
        )
        .await
        .unwrap();
        assert_eq!(res_c.status, "partial");
        assert_eq!(res_c.count, 2);
        assert_eq!(res_c.written_names, vec!["a.txt", "b.txt"]);
        assert!(
            res_c.message.as_deref().unwrap_or("").contains("moved")
                && res_c.message.as_deref().unwrap_or("").contains("replaced"),
            "{:?}",
            res_c.message
        );
        assert!(!target_c.join("a.txt").exists());
        assert!(!target_c.join("b.txt").exists());
        assert_eq!(fs::read(moved_c.join("a.txt")).await.unwrap(), a_bytes);
        assert_eq!(fs::read(moved_c.join("b.txt")).await.unwrap(), b_bytes);
        #[cfg(unix)]
        {
            use std::os::unix::fs::MetadataExt;
            let m_a = std::fs::symlink_metadata(moved_c.join("a.txt")).unwrap();
            let m_b = std::fs::symlink_metadata(moved_c.join("b.txt")).unwrap();
            for p in &res_c.written_paths {
                let pm = std::fs::symlink_metadata(p).unwrap();
                let id = (pm.dev(), pm.ino());
                assert!(
                    id == (m_a.dev(), m_a.ino()) || id == (m_b.dev(), m_b.ino()),
                    "every returned path must resolve to a delivered file: {p}"
                );
            }
        }

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[cfg(unix)]
    #[tokio::test]
    async fn round1_02_staged_fifo_fails_immediately_without_blocking() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let a_bytes = b"original".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r1-fifo"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let client = reqwest::Client::new();
        let entries = vec![take_entry("att_a", "a.txt", &a_bytes)];

        let target = dir.join("FifoTarget");
        fs::create_dir(&target).await.unwrap();
        let start = std::time::Instant::now();
        let err = publish_take_originals_to(
            &client,
            &hub.base_url,
            None,
            target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |stage_dir| {
                let staged = stage_dir.join("a.txt");
                async move {
                    fs::remove_file(&staged).await.unwrap();
                    let c_path =
                        std::ffi::CString::new(staged.as_os_str().as_encoded_bytes()).unwrap();
                    assert_eq!(unsafe { libc::mkfifo(c_path.as_ptr(), 0o600) }, 0);
                    Ok(())
                }
            },
        )
        .await
        .unwrap_err();
        let elapsed = start.elapsed();
        assert!(
            elapsed < Duration::from_millis(500),
            "FIFO verification blocked for {elapsed:?}"
        );
        assert!(err.contains("regular file"), "{err}");
        assert!(!target.join("a.txt").exists());

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn round1_04_refuses_redirects_before_leaving_hub_and_rejects_non_200_verify() {
        use std::sync::atomic::AtomicUsize;
        use tokio::io::{AsyncReadExt, AsyncWriteExt};

        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let payload = b"original".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r1-04"));
        let entries = vec![take_entry("att_a", "a.txt", &payload)];

        // Second origin listener: MUST receive 0 connections/requests!
        let second_hits = Arc::new(AtomicUsize::new(0));
        let second_listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let second_url = format!("http://{}", second_listener.local_addr().unwrap());
        let hits_clone = Arc::clone(&second_hits);
        let second_task = tokio::spawn(async move {
            loop {
                let Ok((mut s, _)) = second_listener.accept().await else {
                    break;
                };
                hits_clone.fetch_add(1, Ordering::SeqCst);
                let _ = s
                    .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
                    .await;
            }
        });

        // Hub 1: returns 307 redirect to second_url on POST /api/v1/take/verify.
        let hub1_listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let hub1_url = format!("http://{}", hub1_listener.local_addr().unwrap());
        let loc_verify = format!("{second_url}/stolen-verify");
        let hub1_task = tokio::spawn(async move {
            let (mut s, _) = hub1_listener.accept().await.unwrap();
            let mut raw = [0u8; 4096];
            let _ = s.read(&mut raw).await.unwrap();
            let resp = format!(
                "HTTP/1.1 307 Temporary Redirect\r\nLocation: {loc_verify}\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
            );
            s.write_all(resp.as_bytes()).await.unwrap();
        });

        let target = dir.join("RedirectVerify");
        fs::create_dir(&target).await.unwrap();
        // Deliberately pass default redirect-following client to prove Take enforces Policy::none().
        let default_client = reqwest::Client::new();
        let err = publish_take_originals_to(
            &default_client,
            &hub1_url,
            Some("secret-tok"),
            target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .unwrap_err();
        hub1_task.await.unwrap();
        assert!(err.to_lowercase().contains("redirect"), "{err}");
        assert_eq!(
            second_hits.load(Ordering::SeqCst),
            0,
            "second origin must receive 0 requests on verify 307"
        );

        // Hub 2: returns 200 on verify, then 302 redirect to second_url on GET /content.
        let hub2_listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let hub2_url = format!("http://{}", hub2_listener.local_addr().unwrap());
        let loc_content = format!("{second_url}/stolen-content");
        let hub2_task = tokio::spawn(async move {
            let (mut s1, _) = hub2_listener.accept().await.unwrap();
            let mut raw = [0u8; 4096];
            let _ = s1.read(&mut raw).await.unwrap();
            let ok = json!({ "ok": true, "verified_count": 1 }).to_string();
            let r1 = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{ok}",
                ok.len()
            );
            s1.write_all(r1.as_bytes()).await.unwrap();

            let (mut s2, _) = hub2_listener.accept().await.unwrap();
            let _ = s2.read(&mut raw).await.unwrap();
            let r2 = format!(
                "HTTP/1.1 302 Found\r\nLocation: {loc_content}\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
            );
            s2.write_all(r2.as_bytes()).await.unwrap();
        });
        let err = publish_take_originals_to(
            &default_client,
            &hub2_url,
            Some("secret-tok"),
            target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .unwrap_err();
        hub2_task.await.unwrap();
        assert!(err.to_lowercase().contains("redirect"), "{err}");
        assert_eq!(
            second_hits.load(Ordering::SeqCst),
            0,
            "second origin must receive 0 requests on content 302"
        );

        // Reject 206 Partial Content and 204 No Content on POST /api/v1/take/verify.
        for (status, body) in [
            (206u16, json!({ "ok": true, "verified_count": 1 }).to_string()),
            (204u16, String::new()),
        ] {
            let hub_non200 =
                MockTakeHub::start(None, std::collections::HashMap::new(), vec![(status, body)])
                    .await;
            let err = publish_take_originals_to(
                &default_client,
                &hub_non200.base_url,
                None,
                target.to_str().unwrap(),
                &seed_hash,
                &entries,
                &cache,
                |_| async { Ok(()) },
            )
            .await
            .unwrap_err();
            assert!(err.contains(&status.to_string()), "{err}");
        }

        second_task.abort();
        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn round1_09_cancel_take_publish_aborts_before_verify_during_stream_and_before_commit() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};

        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let payload = b"0123456789abcdef".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r1-09"));
        let entries = vec![take_entry("att_a", "a.wav", &payload)];
        let target = dir.join("CancelTarget");
        fs::create_dir(&target).await.unwrap();

        // Case A: Pre-cancelled operation_id stops immediately before any HTTP request.
        let hub_a = MockTakeHub::start(None, std::collections::HashMap::new(), vec![]).await;
        let op_pre = format!("op-pre-{}", std::process::id());
        assert!(!cancel_take_publish(op_pre.clone()).unwrap());
        let (tok_pre, _guard_pre) = register_take_operation(Some(&op_pre)).unwrap();
        let res_pre = publish_take_originals_with_hooks(
            take_http_client(),
            &hub_a.base_url,
            None,
            target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            tok_pre,
            |_| async { Ok(()) },
            |_, _| {},
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_pre.status, "cancelled");
        assert_eq!(res_pre.count, 0);
        assert!(hub_a.requests.lock().unwrap().is_empty());

        // Case B: Cancel mid-stream interrupts stalled download immediately and cleans up stage.
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let slow_url = format!("http://{}", listener.local_addr().unwrap());
        let slow_server = tokio::spawn(async move {
            let (mut s1, _) = listener.accept().await.unwrap();
            let mut raw = [0u8; 4096];
            let _ = s1.read(&mut raw).await.unwrap();
            let ok = json!({ "ok": true, "verified_count": 1 }).to_string();
            let r1 = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{ok}",
                ok.len()
            );
            let _ = s1.write_all(r1.as_bytes()).await;

            let (mut s2, _) = listener.accept().await.unwrap();
            let _ = s2.read(&mut raw).await.unwrap();
            let _ = s2
                .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 16\r\nConnection: close\r\n\r\n0123")
                .await;
            // Hold stream open far longer than test expectation.
            tokio::time::sleep(Duration::from_secs(10)).await;
        });

        let op_stream = format!("op-stream-{}", std::process::id());
        let (tok_stream, _guard_stream) = register_take_operation(Some(&op_stream)).unwrap();
        let op_cancel_clone = op_stream.clone();
        let cancel_trigger = tokio::spawn(async move {
            tokio::time::sleep(Duration::from_millis(50)).await;
            assert!(cancel_take_publish(op_cancel_clone).unwrap());
        });
        let start = std::time::Instant::now();
        let res_stream = publish_take_originals_with_hooks(
            take_http_client(),
            &slow_url,
            None,
            target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            tok_stream,
            |_| async { Ok(()) },
            |_, _| {},
            || {},
        )
        .await
        .unwrap();
        cancel_trigger.await.unwrap();
        slow_server.abort();
        assert_eq!(res_stream.status, "cancelled");
        assert_eq!(res_stream.count, 0);
        assert!(start.elapsed() < Duration::from_secs(2));
        assert!(!target.join("a.wav").exists());
        assert_no_take_stage_leftovers(&dir).await;
        assert_no_take_stage_leftovers(&target).await;

        // Case C: Cancel right before final commit aborts cleanly with zero published files.
        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), payload.clone());
        let hub_c = MockTakeHub::start(None, blobs, vec![]).await;
        let op_commit = format!("op-commit-{}", std::process::id());
        let (tok_commit, _guard_commit) = register_take_operation(Some(&op_commit)).unwrap();
        let op_commit_clone = op_commit.clone();
        let res_commit = publish_take_originals_with_hooks(
            take_http_client(),
            &hub_c.base_url,
            None,
            target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            tok_commit,
            move |_| async move {
                assert!(cancel_take_publish(op_commit_clone).unwrap());
                Ok(())
            },
            |_, _| {},
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_commit.status, "cancelled");
        assert_eq!(res_commit.count, 0);
        assert!(!target.join("a.wav").exists());
        assert_no_take_stage_leftovers(&dir).await;

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn round1_13_plan_take_filenames_corpus_c1_bom_nel_nfd_and_240b_limit() {
        let long_ext_dup = format!("a.{}", "x".repeat(238));
        assert_eq!(long_ext_dup.len(), 240);
        let long_cjk_wav = format!("{}.wav", "音".repeat(90));

        let input = vec![
            "a\u{0081}b.bin".to_owned(),
            "a_b.bin".to_owned(),
            "\u{FEFF}report.txt".to_owned(),
            "note\u{FEFF}1.txt".to_owned(),
            "\u{FEFF}".to_owned(),
            "\u{0085}hello.txt".to_owned(),
            "hello\u{0085}world.txt".to_owned(),
            "\u{0085}".to_owned(),
            long_ext_dup.clone(),
            long_ext_dup.clone(),
            long_cjk_wav.clone(),
            long_cjk_wav.clone(),
            "caf\u{00E9}.txt".to_owned(),
            "cafe\u{0301}.txt".to_owned(),
            "CAF\u{00C9}.TXT".to_owned(),
        ];

        let planned = plan_take_filenames(input);
        assert_eq!(planned[0], "a_b.bin");
        assert_eq!(planned[1], "a_b (2).bin");
        assert_eq!(planned[2], "report.txt");
        assert_eq!(planned[3], "note_1.txt");
        assert_eq!(planned[4], "attachment");
        assert_eq!(planned[5], "hello.txt");
        assert_eq!(planned[6], "hello_world.txt");
        assert_eq!(planned[7], "attachment (2)");
        assert_eq!(planned[8], long_ext_dup);
        assert_eq!(planned[9], format!("a.{} (2)", "x".repeat(234)));
        assert!(planned[10].ends_with(".wav"));
        assert!(planned[11].ends_with(" (2).wav"));
        // NFC/NFD display spelling preserved while avoiding APFS collisions!
        assert_eq!(planned[12], "caf\u{00E9}.txt");
        assert_eq!(planned[13], "cafe\u{0301} (2).txt");
        assert_eq!(planned[14], "CAF\u{00C9} (3).TXT");

        for name in &planned {
            assert!(
                name.len() <= TAKE_MAX_FILENAME_BYTES,
                "planned name exceeded 240 UTF-8 bytes ({} B): {name:?}",
                name.len()
            );
        }

        // End-to-end real APFS publication of NFC + NFD sibling names must succeed without OS error 17.
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let target = dir.join("UnicodeNfdApfs");
        fs::create_dir(&target).await.unwrap();

        let b1 = b"nfc-bytes".to_vec();
        let b2 = b"nfd-bytes".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r1-13"));
        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_nfc".to_owned(), b1.clone());
        blobs.insert("att_nfd".to_owned(), b2.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;

        let res = publish_take_originals_to(
            take_http_client(),
            &hub.base_url,
            None,
            target.to_str().unwrap(),
            &seed_hash,
            &[
                take_entry("att_nfc", "caf\u{00E9}.txt", &b1),
                take_entry("att_nfd", "cafe\u{0301}.txt", &b2),
            ],
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .unwrap();
        assert_eq!(res.count, 2);
        assert_eq!(res.written_names, vec!["caf\u{00E9}.txt", "cafe\u{0301} (2).txt"]);
        assert_eq!(fs::read(&res.written_paths[0]).await.unwrap(), b1);
        assert_eq!(fs::read(&res.written_paths[1]).await.unwrap(), b2);

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn round1_21_base_url_prefix_preservation_plain_english_errors_and_apfs_preflight() {
        use tokio::io::{AsyncReadExt, AsyncWriteExt};

        // 1. Preserve URL path prefixes and reject invalid URLs in plain English.
        let (_, u1) = resolve_take_hub_url("https://example.test/proxy", "/api/v1/take/verify").unwrap();
        assert_eq!(u1.as_str(), "https://example.test/proxy/api/v1/take/verify");
        let (_, u2) = resolve_take_hub_url("https://example.test/proxy/", "/api/v1/take/verify").unwrap();
        assert_eq!(u2.as_str(), "https://example.test/proxy/api/v1/take/verify");
        let (_, u3) =
            resolve_take_hub_url("http://127.0.0.1:8080/sub/path/", "/api/v1/attachments/att_1/content")
                .unwrap();
        assert_eq!(
            u3.as_str(),
            "http://127.0.0.1:8080/sub/path/api/v1/attachments/att_1/content"
        );
        for bad in ["", "not a url", ":::", "ftp://example.test", "https://user:pass@example.test"] {
            let err = resolve_take_hub_url(bad, "/api/v1/take/verify").unwrap_err();
            assert_eq!(err, TAKE_INVALID_HUB_URL_ERROR);
            assert!(!err.contains("hub_url"), "{err}");
        }

        // 2. End-to-end live loopback publish with `/proxy/` base prefix preserves prefix on BOTH verify & content.
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let target = dir.join("ProxyTarget");
        fs::create_dir(&target).await.unwrap();
        let payload = b"proxy-payload".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r1-21"));
        let entries = vec![take_entry("att_p", "proxied.wav", &payload)];

        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let proxy_base = format!("http://{}/proxy/", listener.local_addr().unwrap());
        let seen_paths = Arc::new(Mutex::new(Vec::<String>::new()));
        let seen_clone = Arc::clone(&seen_paths);
        let payload_clone = payload.clone();
        let server = tokio::spawn(async move {
            for i in 0..3 {
                let (mut s, _) = listener.accept().await.unwrap();
                let mut raw = [0u8; 4096];
                let n = s.read(&mut raw).await.unwrap();
                let req = String::from_utf8_lossy(&raw[..n]);
                let first = req.lines().next().unwrap_or("").to_owned();
                seen_clone.lock().unwrap().push(first);
                if i == 0 || i == 2 {
                    let ok = json!({ "ok": true, "verified_count": 1 }).to_string();
                    let resp = format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{ok}",
                        ok.len()
                    );
                    s.write_all(resp.as_bytes()).await.unwrap();
                } else {
                    let head = format!(
                        "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                        payload_clone.len()
                    );
                    s.write_all(head.as_bytes()).await.unwrap();
                    s.write_all(&payload_clone).await.unwrap();
                }
            }
        });

        let res = publish_take_originals_to(
            take_http_client(),
            &proxy_base,
            None,
            target.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            |_| async { Ok(()) },
        )
        .await
        .unwrap();
        server.await.unwrap();
        assert_eq!(res.count, 1);
        assert_eq!(res.written_names, vec!["proxied.wav"]);
        assert_eq!(fs::read(target.join("proxied.wav")).await.unwrap(), payload);
        {
            let paths = seen_paths.lock().unwrap();
            assert!(paths[0].starts_with("POST /proxy/api/v1/take/verify "), "{paths:?}");
            assert!(
                paths[1].starts_with("GET /proxy/api/v1/attachments/att_p/content "),
                "{paths:?}"
            );
            assert!(paths[2].starts_with("POST /proxy/api/v1/take/verify "), "{paths:?}");
        }

        // 3. macOS non-APFS volume (/dev) returns concrete actionable recovery message.
        #[cfg(target_os = "macos")]
        {
            let err = preflight_take_volume(Path::new("/dev")).unwrap_err();
            assert_eq!(err, TAKE_LOCAL_APFS_ERROR);
            let pub_err = publish_take_originals_to(
                take_http_client(),
                &proxy_base,
                None,
                "/dev",
                &seed_hash,
                &entries,
                &cache,
                |_| async { Ok(()) },
            )
            .await
            .unwrap_err();
            assert_eq!(pub_err, format!("NON_LOCAL_VOLUME: {TAKE_LOCAL_APFS_ERROR}"));
        }

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[test]
    fn round1_01_fallback_publish_stages_inside_target_and_preserves_foreign_entries() {
        use std::io::Write as _;

        let dir = fixture();
        std::fs::create_dir_all(&dir).unwrap();
        let target = dir.join("FallbackTarget");
        std::fs::create_dir(&target).unwrap();

        let handle = fallback_take_publish::FallbackDirHandle::open_for_take(&target).unwrap();
        let mut staging = handle.create_take_staging().unwrap();
        // Finding #21: Fallback staging MUST live inside `target` (guaranteed same volume).
        assert_eq!(staging.stage_path.parent(), Some(target.as_path()));

        let a_bytes = b"fallbackA";
        let b_bytes = b"fallbackB";
        let a_hash = format!("{:x}", Sha256::digest(a_bytes));
        let b_hash = format!("{:x}", Sha256::digest(b_bytes));

        let (mut fa, a_dev, a_ino) = staging.create_staged_file("a.txt").unwrap();
        fa.write_all(a_bytes).unwrap();
        fa.sync_data().unwrap();
        drop(fa);

        let (mut fb, b_dev, b_ino) = staging.create_staged_file("b.txt").unwrap();
        fb.write_all(b_bytes).unwrap();
        fb.sync_data().unwrap();
        drop(fb);

        let va = staging
            .verify_staged_entry(
                "a.txt",
                Some((a_dev, a_ino)),
                a_bytes.len() as u64,
                &a_hash,
                None,
            )
            .unwrap();
        let vb = staging
            .verify_staged_entry(
                "b.txt",
                Some((b_dev, b_ino)),
                b_bytes.len() as u64,
                &b_hash,
                None,
            )
            .unwrap();

        // Simulate Exploit 01-A on fallback: replace published a.txt with unrelated user file + create conflicting b.txt.
        let t_clone = target.clone();
        let moved_a = dir.join("fallback-moved-a.txt");
        let moved_clone = moved_a.clone();
        let outcome = handle
            .publish_take_files_exclusive(
                &staging,
                &[va, vb],
                &TakeCancellationToken::new(),
                move |idx, _| {
                    if idx == 1 {
                        std::fs::rename(t_clone.join("a.txt"), &moved_clone).unwrap();
                        std::fs::write(t_clone.join("a.txt"), b"user-fallback-replacement").unwrap();
                        std::fs::write(t_clone.join("b.txt"), b"existing-b").unwrap();
                    }
                },
                || {},
            )
            .unwrap();
        match outcome {
            BatchPublishOutcome::Partial {
                written_paths,
                written_names,
                failed_name,
                message,
            } => {
                assert_eq!(written_names, vec!["a.txt"]);
                assert!(
                    written_paths.is_empty(),
                    "unrelated replacement at a.txt must be omitted from written_paths: {written_paths:?}"
                );
                assert_eq!(failed_name.as_deref(), Some("b.txt"));
                assert!(message.contains("already exists"), "{message}");
            }
            _ => panic!("expected Partial outcome on fallback mid-batch conflict"),
        }
        assert_eq!(
            std::fs::read(target.join("a.txt")).unwrap(),
            b"user-fallback-replacement"
        );

        // Safe cleanup removes remaining owned staged file b.txt and empty stage dir.
        staging.cleanup().unwrap();

        // Also verify stage hijack cleanup preserves unrelated directory on fallback.
        let mut staging2 = handle.create_take_staging().unwrap();
        let stage2_path = staging2.stage_path.clone();
        let (mut fc, _, _) = staging2.create_staged_file("c.txt").unwrap();
        fc.write_all(b"ccc").unwrap();
        drop(fc);
        let moved_s2 = dir.join("moved-stage2");
        std::fs::rename(&stage2_path, &moved_s2).unwrap();
        std::fs::create_dir(&stage2_path).unwrap();
        std::fs::write(stage2_path.join("foreign.txt"), b"keep-foreign").unwrap();
        let clean_err = staging2.cleanup().unwrap_err();
        assert!(clean_err.contains("preserved"), "{clean_err}");
        assert_eq!(
            std::fs::read(stage2_path.join("foreign.txt")).unwrap(),
            b"keep-foreign"
        );

        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[tokio::test]
    async fn round2_f01_concurrent_8mib_inplace_writer_never_loses_data_apfs_and_fallback() {
        use std::io::{Read as _, Seek as _, Write as _};

        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let a_bytes = vec![0x33u8; 8 * 1024 * 1024]; // 8 MiB
        let b_bytes = b"small-b".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r2-f01"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        blobs.insert("att_b".to_owned(), b_bytes.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let entries = vec![
            take_entry("att_a", "a.txt", &a_bytes),
            take_entry("att_b", "b.txt", &b_bytes),
        ];

        // 1. APFS: test both 5 ms and 15 ms delayed concurrent in-place writers during conflict on B.
        for delay_ms in [5u64, 15u64] {
            let target = dir.join(format!("Apfs8MiB-{delay_ms}ms"));
            fs::create_dir(&target).await.unwrap();
            let t_clone = target.clone();
            let writer_handle: Arc<Mutex<Option<std::thread::JoinHandle<()>>>> =
                Arc::new(Mutex::new(None));
            let writer_slot = Arc::clone(&writer_handle);
            let res = publish_take_originals_with_hooks(
                take_http_client(),
                &hub.base_url,
                None,
                target.to_str().unwrap(),
                &seed_hash,
                &entries,
                &cache,
                TakeCancellationToken::new(),
                |_| async { Ok(()) },
                move |idx, _| {
                    if idx == 1 {
                        std::fs::write(t_clone.join("b.txt"), b"existing-b").unwrap();
                        let a_path = t_clone.join("a.txt");
                        let jh = std::thread::spawn(move || {
                            std::thread::sleep(Duration::from_millis(delay_ms));
                            let mut f = std::fs::OpenOptions::new()
                                .read(true)
                                .write(true)
                                .open(&a_path)
                                .unwrap();
                            f.seek(std::io::SeekFrom::Start(0)).unwrap();
                            f.write_all(b"customer").unwrap();
                            f.sync_data().unwrap();
                            f.seek(std::io::SeekFrom::Start(0)).unwrap();
                            let mut prefix = [0u8; 8];
                            f.read_exact(&mut prefix).unwrap();
                            assert_eq!(&prefix, b"customer");
                        });
                        *writer_slot.lock().unwrap() = Some(jh);
                    }
                },
                || {},
            )
            .await
            .unwrap();
            writer_handle.lock().unwrap().take().unwrap().join().unwrap();

            assert_eq!(res.status, "partial");
            assert_eq!(res.count, 1);
            assert_eq!(res.written_names, vec!["a.txt"]);
            assert_eq!(res.failed_name.as_deref(), Some("b.txt"));
            let saved = fs::read(target.join("a.txt")).await.unwrap();
            assert_eq!(saved.len(), 8 * 1024 * 1024);
            assert_eq!(&saved[..8], b"customer", "saved concurrent edit must never be deleted");
            assert_eq!(fs::read(target.join("b.txt")).await.unwrap(), b"existing-b");
            assert_no_take_stage_leftovers(&dir).await;
            assert_no_take_stage_leftovers(&target).await;
        }

        // 2. Unix fallback: same 8 MiB concurrent writer during conflict on B preserves saved edit.
        let fb_target = dir.join("Fallback8MiB");
        std::fs::create_dir(&fb_target).unwrap();
        let handle = fallback_take_publish::FallbackDirHandle::open_for_take(&fb_target).unwrap();
        let mut staging = handle.create_take_staging().unwrap();
        let a_hash = format!("{:x}", Sha256::digest(&a_bytes));
        let b_hash = format!("{:x}", Sha256::digest(&b_bytes));
        let (mut fa, a_dev, a_ino) = staging.create_staged_file("a.txt").unwrap();
        fa.write_all(&a_bytes).unwrap();
        fa.sync_data().unwrap();
        drop(fa);
        let (mut fb, b_dev, b_ino) = staging.create_staged_file("b.txt").unwrap();
        fb.write_all(&b_bytes).unwrap();
        fb.sync_data().unwrap();
        drop(fb);
        let va = staging
            .verify_staged_entry("a.txt", Some((a_dev, a_ino)), a_bytes.len() as u64, &a_hash, None)
            .unwrap();
        let vb = staging
            .verify_staged_entry("b.txt", Some((b_dev, b_ino)), b_bytes.len() as u64, &b_hash, None)
            .unwrap();

        let fb_clone = fb_target.clone();
        let fb_writer: Arc<Mutex<Option<std::thread::JoinHandle<()>>>> = Arc::new(Mutex::new(None));
        let fb_slot = Arc::clone(&fb_writer);
        let outcome = handle
            .publish_take_files_exclusive(
                &staging,
                &[va, vb],
                &TakeCancellationToken::new(),
                move |idx, _| {
                    if idx == 1 {
                        std::fs::write(fb_clone.join("b.txt"), b"existing-b").unwrap();
                        let a_path = fb_clone.join("a.txt");
                        let jh = std::thread::spawn(move || {
                            std::thread::sleep(Duration::from_millis(5));
                            let mut f = std::fs::OpenOptions::new()
                                .read(true)
                                .write(true)
                                .open(&a_path)
                                .unwrap();
                            f.seek(std::io::SeekFrom::Start(0)).unwrap();
                            f.write_all(b"customer").unwrap();
                            f.sync_data().unwrap();
                        });
                        *fb_slot.lock().unwrap() = Some(jh);
                    }
                },
                || {},
            )
            .unwrap();
        fb_writer.lock().unwrap().take().unwrap().join().unwrap();
        staging.cleanup().unwrap();

        match outcome {
            BatchPublishOutcome::Partial {
                written_names,
                failed_name,
                ..
            } => {
                assert_eq!(written_names, vec!["a.txt"]);
                assert_eq!(failed_name.as_deref(), Some("b.txt"));
            }
            _ => panic!("expected Partial outcome on fallback 8 MiB concurrent conflict"),
        }
        let fb_saved = fs::read(fb_target.join("a.txt")).await.unwrap();
        assert_eq!(fb_saved.len(), 8 * 1024 * 1024);
        assert_eq!(&fb_saved[..8], b"customer");

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[tokio::test]
    async fn round2_f02_f07_foreign_stage_file_returns_ok_with_warning_and_preserves_foreign() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let target = dir.join("ForeignStageTarget");
        fs::create_dir(&target).await.unwrap();

        let a_bytes = b"alpha".to_vec();
        let b_bytes = b"bravo".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r2-f07"));
        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        blobs.insert("att_b".to_owned(), b_bytes.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;

        let stage_saved = Arc::new(Mutex::new(None::<PathBuf>));
        let stage_set = Arc::clone(&stage_saved);
        let res = publish_take_originals_to(
            take_http_client(),
            &hub.base_url,
            None,
            target.to_str().unwrap(),
            &seed_hash,
            &[
                take_entry("att_a", "a.txt", &a_bytes),
                take_entry("att_b", "b.txt", &b_bytes),
            ],
            &cache,
            move |stage_dir| {
                let foreign = stage_dir.join("foreign.txt");
                *stage_set.lock().unwrap() = Some(stage_dir.to_path_buf());
                async move {
                    fs::write(&foreign, b"keep-me").await.unwrap();
                    Ok(())
                }
            },
        )
        .await
        .unwrap();

        assert_eq!(res.status, "ok_with_warning");
        assert_eq!(res.count, 2);
        assert_eq!(res.written_names, vec!["a.txt", "b.txt"]);
        assert!(res.warning.is_some());
        assert_eq!(fs::read(target.join("a.txt")).await.unwrap(), a_bytes);
        assert_eq!(fs::read(target.join("b.txt")).await.unwrap(), b_bytes);
        let stage_path = stage_saved.lock().unwrap().clone().unwrap();
        assert_eq!(fs::read(stage_path.join("foreign.txt")).await.unwrap(), b"keep-me");

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[test]
    fn round2_f04_fallback_dir_swap_mid_batch_preserves_published_and_reports_partial() {
        use std::io::Write as _;

        let dir = fixture();
        std::fs::create_dir_all(&dir).unwrap();
        let target = dir.join("FallbackSwap");
        let moved = dir.join("FallbackSwap.moved");
        std::fs::create_dir(&target).unwrap();

        let handle = fallback_take_publish::FallbackDirHandle::open_for_take(&target).unwrap();
        let mut staging = handle.create_take_staging().unwrap();
        let a_bytes = b"file-a";
        let b_bytes = b"file-b";
        let a_hash = format!("{:x}", Sha256::digest(a_bytes));
        let b_hash = format!("{:x}", Sha256::digest(b_bytes));

        let (mut fa, a_dev, a_ino) = staging.create_staged_file("a.txt").unwrap();
        fa.write_all(a_bytes).unwrap();
        drop(fa);
        let (mut fb, b_dev, b_ino) = staging.create_staged_file("b.txt").unwrap();
        fb.write_all(b_bytes).unwrap();
        drop(fb);

        let va = staging
            .verify_staged_entry("a.txt", Some((a_dev, a_ino)), a_bytes.len() as u64, &a_hash, None)
            .unwrap();
        let vb = staging
            .verify_staged_entry("b.txt", Some((b_dev, b_ino)), b_bytes.len() as u64, &b_hash, None)
            .unwrap();

        let t_clone = target.clone();
        let m_clone = moved.clone();
        let outcome = handle
            .publish_take_files_exclusive(
                &staging,
                &[va, vb],
                &TakeCancellationToken::new(),
                move |idx, _| {
                    if idx == 1 {
                        std::fs::rename(&t_clone, &m_clone).unwrap();
                        std::fs::create_dir(&t_clone).unwrap();
                    }
                },
                || {},
            )
            .unwrap();
        match outcome {
            BatchPublishOutcome::Partial {
                written_names,
                written_paths,
                failed_name,
                message,
            } => {
                assert_eq!(written_names, vec!["a.txt"]);
                assert!(
                    written_paths.is_empty(),
                    "fallback swap must omit stale paths when location cannot be verified: {written_paths:?}"
                );
                assert_eq!(failed_name.as_deref(), Some("b.txt"));
                assert!(
                    message.contains("moved") && message.contains("replaced"),
                    "{message}"
                );
            }
            _ => panic!("expected Partial outcome on fallback destination swap"),
        }
        // Cleanup removes remaining staged b.txt and stage dir cleanly via pinned FDs inside moved dir!
        staging.cleanup().unwrap();
        assert_eq!(std::fs::read(moved.join("a.txt")).unwrap(), a_bytes);
        assert!(!moved.join("b.txt").exists());
        assert!(!target.join("a.txt").exists());

        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[tokio::test]
    async fn round2_f05_atomic_commit_cas_cancel_before_and_after_file_0() {
        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let a_bytes = b"alpha-05".to_vec();
        let b_bytes = b"bravo-05".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r2-f05"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        blobs.insert("att_b".to_owned(), b_bytes.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let entries = vec![
            take_entry("att_a", "a.txt", &a_bytes),
            take_entry("att_b", "b.txt", &b_bytes),
        ];

        // Subcase A: Cancel inside on_before_each(0) (after verify #2, BEFORE atomic commit CAS).
        // cancel_take_publish MUST return true AND ZERO files may be published!
        let target_before = dir.join("CancelBeforeCommit");
        fs::create_dir(&target_before).await.unwrap();
        let op_before = format!("op-f05-before-{}", std::process::id());
        let (tok_before, _g_before) = register_take_operation(Some(&op_before)).unwrap();
        let op_before_clone = op_before.clone();
        let res_before = publish_take_originals_with_hooks(
            take_http_client(),
            &hub.base_url,
            None,
            target_before.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            tok_before,
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 0 {
                    assert!(
                        cancel_take_publish(op_before_clone.clone()).unwrap(),
                        "pre-commit cancel in on_before_each(0) must return true"
                    );
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_before.status, "cancelled");
        assert_eq!(res_before.count, 0);
        assert!(!target_before.join("a.txt").exists());
        assert!(!target_before.join("b.txt").exists());
        assert_no_take_stage_leftovers(&dir).await;

        // Subcase B: Cancel inside on_before_each(1) (AFTER atomic commit CAS for file 0)
        // and inside on_after_commit MUST return false, and operation completes cleanly!
        let target_after = dir.join("CancelAfterCommit");
        fs::create_dir(&target_after).await.unwrap();
        let op_after = format!("op-f05-after-{}", std::process::id());
        let (tok_after, _g_after) = register_take_operation(Some(&op_after)).unwrap();
        let op_after_1 = op_after.clone();
        let op_after_2 = op_after.clone();
        let res_after = publish_take_originals_with_hooks(
            take_http_client(),
            &hub.base_url,
            None,
            target_after.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            tok_after,
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 1 {
                    assert!(
                        !cancel_take_publish(op_after_1.clone()).unwrap(),
                        "cancel after commit CAS started must return false"
                    );
                }
            },
            move || {
                assert!(
                    !cancel_take_publish(op_after_2.clone()).unwrap(),
                    "cancel after commit finished must return false"
                );
            },
        )
        .await
        .unwrap();
        assert_eq!(res_after.status, "ok");
        assert_eq!(res_after.count, 2);
        assert_eq!(fs::read(target_after.join("a.txt")).await.unwrap(), a_bytes);
        assert_eq!(fs::read(target_after.join("b.txt")).await.unwrap(), b_bytes);

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[test]
    fn round2_f14_duplicate_operation_id_generation_isolation_and_expiry() {
        let op = format!("op-f14-{}", std::process::id());
        let t0 = Instant::now();

        // 1. Active duplicate registration is rejected cleanly.
        let (tok1, guard1) = register_take_operation_at(Some(&op), t0).unwrap();
        let dup_err = register_take_operation_at(Some(&op), t0)
            .err()
            .expect("duplicate active operation_id must fail");
        assert!(dup_err.starts_with("DUPLICATE_OPERATION: "), "{dup_err}");

        // 2. After guard1 drops, op is recorded completed: late cancel returns false and
        //    MUST NOT poison a fresh reuse of the same operation_id!
        assert!(!tok1.is_cancelled());
        drop(guard1);
        assert!(!cancel_take_publish_op_at(&op, t0));

        let (tok2, guard2) = register_take_operation_at(Some(&op), t0).unwrap();
        assert!(
            !tok2.is_cancelled(),
            "late cancel on completed op must not poison reused operation_id"
        );
        assert!(cancel_take_publish_op_at(&op, t0));
        assert!(tok2.is_cancelled());
        drop(guard2);

        // 3. Early pre-cancel expires cleanly after TAKE_PRE_CANCEL_TTL.
        let op_exp = format!("op-f14-exp-{}", std::process::id());
        assert!(!cancel_take_publish_op_at(&op_exp, t0));
        let (tok_after_ttl, guard_ttl) =
            register_take_operation_at(Some(&op_exp), t0 + TAKE_PRE_CANCEL_TTL + Duration::from_secs(1))
                .unwrap();
        assert!(
            !tok_after_ttl.is_cancelled(),
            "expired pre-cancel record must not cancel future registration"
        );
        drop(guard_ttl);
    }

    #[test]
    fn round2_f17_complete_unicode_nfd_across_scripts() {
        let names = vec![
            "\u{01CE}.wav".to_owned(),         // Latin small letter a with caron (ǎ)
            "a\u{030C}.wav".to_owned(),        // decomposed a + combining caron
            "\u{03AC}.wav".to_owned(),         // Greek small letter alpha with tonos (ά)
            "\u{03B1}\u{0301}.wav".to_owned(), // alpha + combining acute
            "\u{0439}.wav".to_owned(),         // Cyrillic small letter short i (й)
            "\u{0438}\u{0306}.wav".to_owned(), // Cyrillic i + combining breve
            "\u{0622}.wav".to_owned(),         // Arabic letter alef with madda above (آ)
            "\u{0627}\u{0653}.wav".to_owned(), // Arabic alef + combining maddah
            "\u{AC00}.wav".to_owned(),         // Hangul syllable GA (가)
            "\u{1100}\u{1161}.wav".to_owned(), // Hangul Jamo G + A
            "a\u{0301}\u{0323}.wav".to_owned(), // Canonical combining order variant 1
            "a\u{0323}\u{0301}.wav".to_owned(), // Canonical combining order variant 2
        ];
        let planned = plan_take_filenames(names);
        assert_eq!(planned[0], "\u{01CE}.wav");
        assert_eq!(planned[1], "a\u{030C} (2).wav");
        assert_eq!(planned[2], "\u{03AC}.wav");
        assert_eq!(planned[3], "\u{03B1}\u{0301} (2).wav");
        assert_eq!(planned[4], "\u{0439}.wav");
        assert_eq!(planned[5], "\u{0438}\u{0306} (2).wav");
        assert_eq!(planned[6], "\u{0622}.wav");
        assert_eq!(planned[7], "\u{0627}\u{0653} (2).wav");
        assert_eq!(planned[8], "\u{AC00}.wav");
        assert_eq!(planned[9], "\u{1100}\u{1161} (2).wav");
        assert_eq!(planned[10], "a\u{0301}\u{0323}.wav");
        assert_eq!(planned[11], "a\u{0323}\u{0301} (2).wav");
        for n in &planned {
            assert!(n.len() <= TAKE_MAX_FILENAME_BYTES);
        }
    }

    #[cfg(unix)]
    #[test]
    fn round2_f20_private_stage_0700_and_0600_modes_on_apfs_and_fallback() {
        use std::os::unix::fs::PermissionsExt;

        struct UmaskGuard(libc::mode_t);
        impl Drop for UmaskGuard {
            fn drop(&mut self) {
                unsafe {
                    libc::umask(self.0);
                }
            }
        }

        let dir = fixture();
        std::fs::create_dir_all(&dir).unwrap();
        let target = dir.join("ModeCheck");
        std::fs::create_dir(&target).unwrap();

        // Exercise creation under a completely permissive umask(0) to prove 0700/0600 do not rely on process umask.
        let prev_umask = unsafe { libc::umask(0) };
        let _restore = UmaskGuard(prev_umask);

        let fb_handle = fallback_take_publish::FallbackDirHandle::open_for_take(&target).unwrap();
        let mut fb_stage = fb_handle.create_take_staging().unwrap();
        let fb_stage_path = fb_stage.stage_path.clone();
        let fb_dir_mode = std::fs::symlink_metadata(&fb_stage_path)
            .unwrap()
            .permissions()
            .mode()
            & 0o777;
        assert_eq!(fb_dir_mode, 0o700, "fallback stage dir must be 0700 even under umask(0)");
        let (fb_file, _, _) = fb_stage.create_staged_file("secret.wav").unwrap();
        let fb_file_mode = fb_file.metadata().unwrap().permissions().mode() & 0o777;
        assert_eq!(fb_file_mode, 0o600, "fallback staged file must be 0600 even under umask(0)");
        drop(fb_file);
        // Simulate interrupted cleanup (foreign file blocks rmdir): leftover stage dir MUST remain 0700.
        std::fs::write(fb_stage_path.join("foreign.txt"), b"leftover").unwrap();
        assert!(fb_stage.cleanup().is_err());
        let leftover_mode = std::fs::symlink_metadata(&fb_stage_path)
            .unwrap()
            .permissions()
            .mode()
            & 0o777;
        assert_eq!(leftover_mode, 0o700, "leftover stage dir after interrupted cleanup must stay 0700");

        #[cfg(target_os = "macos")]
        {
            let apfs_handle = apfs_publish::NativeDirHandle::open_for_take(&target).unwrap();
            let mut apfs_stage = apfs_handle.create_take_staging().unwrap();
            let apfs_dir_mode = std::fs::symlink_metadata(&apfs_stage.stage_path)
                .unwrap()
                .permissions()
                .mode()
                & 0o777;
            assert_eq!(apfs_dir_mode, 0o700, "APFS stage dir must be 0700 even under umask(0)");
            let (apfs_file, _, _) = apfs_stage.create_staged_file("secret.wav").unwrap();
            let apfs_file_mode = apfs_file.metadata().unwrap().permissions().mode() & 0o777;
            assert_eq!(apfs_file_mode, 0o600, "APFS staged file must be 0600 even under umask(0)");
            drop(apfs_file);
            apfs_stage.cleanup().unwrap();
        }

        drop(_restore);
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[cfg(target_os = "macos")]
    #[tokio::test]
    async fn round3_f04_apfs_swap_paths_never_point_at_replacement_or_stale_locations() {
        use std::os::unix::fs::{symlink, MetadataExt};

        let dir = fixture();
        fs::create_dir_all(&dir).await.unwrap();
        let cache = dir.join("drag-cache");
        let a_bytes = b"two".to_vec();
        let b_bytes = b"bravo-r3".to_vec();
        let seed_hash = format!("{:x}", Sha256::digest(b"seed-r3-f04-apfs"));

        let mut blobs = std::collections::HashMap::new();
        blobs.insert("att_a".to_owned(), a_bytes.clone());
        blobs.insert("att_b".to_owned(), b_bytes.clone());
        let hub = MockTakeHub::start(None, blobs, vec![]).await;
        let entries = vec![
            take_entry("att_a", "a.txt", &a_bytes),
            take_entry("att_b", "b.txt", &b_bytes),
        ];

        // Subcase A: Mid-batch swap with empty replacement dir -> written_paths resolves to moved/a.txt (never out/a.txt).
        let out_empty = dir.join("ApfsEmptySwap");
        let moved_empty = dir.join("ApfsEmptySwap.moved");
        fs::create_dir(&out_empty).await.unwrap();
        let oe = out_empty.clone();
        let me = moved_empty.clone();
        let res_a = publish_take_originals_with_hooks(
            take_http_client(),
            &hub.base_url,
            None,
            out_empty.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 1 {
                    std::fs::rename(&oe, &me).unwrap();
                    std::fs::create_dir(&oe).unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_a.status, "partial");
        assert_eq!(res_a.count, 1);
        assert_eq!(res_a.written_names, vec!["a.txt"]);
        assert_eq!(res_a.failed_name.as_deref(), Some("b.txt"));
        assert!(res_a.message.as_deref().unwrap_or("").contains("moved"));
        assert!(!out_empty.join("a.txt").exists());
        assert_eq!(fs::read(moved_empty.join("a.txt")).await.unwrap(), a_bytes);
        assert!(!moved_empty.join("b.txt").exists());
        assert_eq!(res_a.written_paths.len(), 1);
        let m_delivered = std::fs::symlink_metadata(moved_empty.join("a.txt")).unwrap();
        let m_returned = std::fs::symlink_metadata(&res_a.written_paths[0]).unwrap();
        assert_eq!(
            (m_returned.dev(), m_returned.ino()),
            (m_delivered.dev(), m_delivered.ino()),
            "returned path must identify the delivered file in moved dir"
        );
        assert_eq!(fs::read(&res_a.written_paths[0]).await.unwrap(), a_bytes);
        assert_no_take_stage_leftovers(&dir).await;
        assert_no_take_stage_leftovers(&moved_empty).await;

        // Subcase B: Mid-batch swap with unrelated replacement file `other` -> NEVER returns out/a.txt (`other`).
        let out_other = dir.join("ApfsOtherSwap");
        let moved_other = dir.join("ApfsOtherSwap.moved");
        fs::create_dir(&out_other).await.unwrap();
        let oo = out_other.clone();
        let mo = moved_other.clone();
        let res_b = publish_take_originals_with_hooks(
            take_http_client(),
            &hub.base_url,
            None,
            out_other.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 1 {
                    std::fs::rename(&oo, &mo).unwrap();
                    std::fs::create_dir(&oo).unwrap();
                    std::fs::write(oo.join("a.txt"), b"other").unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_b.status, "partial");
        assert_eq!(res_b.count, 1);
        assert_eq!(res_b.written_names, vec!["a.txt"]);
        assert_eq!(res_b.failed_name.as_deref(), Some("b.txt"));
        assert_eq!(fs::read(out_other.join("a.txt")).await.unwrap(), b"other");
        assert_eq!(fs::read(moved_other.join("a.txt")).await.unwrap(), a_bytes);
        assert_eq!(res_b.written_paths.len(), 1);
        let m_delivered = std::fs::symlink_metadata(moved_other.join("a.txt")).unwrap();
        let m_other = std::fs::symlink_metadata(out_other.join("a.txt")).unwrap();
        let m_returned = std::fs::symlink_metadata(&res_b.written_paths[0]).unwrap();
        assert_eq!(
            (m_returned.dev(), m_returned.ino()),
            (m_delivered.dev(), m_delivered.ino())
        );
        assert_ne!(
            (m_returned.dev(), m_returned.ino()),
            (m_other.dev(), m_other.ino()),
            "written_paths must never point at unrelated replacement file `other`"
        );
        assert_eq!(fs::read(&res_b.written_paths[0]).await.unwrap(), a_bytes);
        assert_no_take_stage_leftovers(&dir).await;
        assert_no_take_stage_leftovers(&moved_other).await;

        // Subcase C1: Unchanged symlink destination succeeds with verified paths.
        let real_ok = dir.join("ApfsSymRealOk");
        let link_ok = dir.join("ApfsSymLinkOk");
        fs::create_dir(&real_ok).await.unwrap();
        symlink(&real_ok, &link_ok).unwrap();
        let res_sym_ok = publish_take_originals_with_hooks(
            take_http_client(),
            &hub.base_url,
            None,
            link_ok.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            |_, _| {},
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_sym_ok.status, "ok");
        assert_eq!(res_sym_ok.count, 2);
        assert_eq!(res_sym_ok.written_paths.len(), 2);
        let m_real_a = std::fs::symlink_metadata(real_ok.join("a.txt")).unwrap();
        let m_ret_a = std::fs::symlink_metadata(&res_sym_ok.written_paths[0]).unwrap();
        assert_eq!((m_ret_a.dev(), m_ret_a.ino()), (m_real_a.dev(), m_real_a.ino()));

        // Subcase C2: Retargeted symlink destination -> NEVER points into retargeted folder containing `other`.
        let real_a = dir.join("ApfsSymRealA");
        let real_b = dir.join("ApfsSymRealB");
        let link_swap = dir.join("ApfsSymLinkSwap");
        fs::create_dir(&real_a).await.unwrap();
        fs::create_dir(&real_b).await.unwrap();
        fs::write(real_b.join("a.txt"), b"other").await.unwrap();
        symlink(&real_a, &link_swap).unwrap();
        let ls = link_swap.clone();
        let rb = real_b.clone();
        let res_sym_swap = publish_take_originals_with_hooks(
            take_http_client(),
            &hub.base_url,
            None,
            link_swap.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 1 {
                    std::fs::remove_file(&ls).unwrap();
                    symlink(&rb, &ls).unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_sym_swap.status, "partial");
        assert_eq!(res_sym_swap.count, 1);
        assert_eq!(res_sym_swap.written_names, vec!["a.txt"]);
        assert_eq!(res_sym_swap.failed_name.as_deref(), Some("b.txt"));
        assert_eq!(fs::read(real_b.join("a.txt")).await.unwrap(), b"other");
        assert_eq!(fs::read(real_a.join("a.txt")).await.unwrap(), a_bytes);
        assert_eq!(res_sym_swap.written_paths.len(), 1);
        let m_delivered = std::fs::symlink_metadata(real_a.join("a.txt")).unwrap();
        let m_other = std::fs::symlink_metadata(real_b.join("a.txt")).unwrap();
        let m_returned = std::fs::symlink_metadata(&res_sym_swap.written_paths[0]).unwrap();
        assert_eq!(
            (m_returned.dev(), m_returned.ino()),
            (m_delivered.dev(), m_delivered.ino())
        );
        assert_ne!(
            (m_returned.dev(), m_returned.ino()),
            (m_other.dev(), m_other.ino())
        );
        assert_eq!(fs::read(&res_sym_swap.written_paths[0]).await.unwrap(), a_bytes);

        // Subcase D: Post-commit move + unrelated replacement -> both written_paths identify moved originals.
        let out_post = dir.join("ApfsPostSwap");
        let moved_post = dir.join("ApfsPostSwap.moved");
        fs::create_dir(&out_post).await.unwrap();
        let op = out_post.clone();
        let mp = moved_post.clone();
        let res_post = publish_take_originals_with_hooks(
            take_http_client(),
            &hub.base_url,
            None,
            out_post.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            |_, _| {},
            move || {
                std::fs::rename(&op, &mp).unwrap();
                std::fs::create_dir(&op).unwrap();
                std::fs::write(op.join("a.txt"), b"other-a").unwrap();
                std::fs::write(op.join("b.txt"), b"other-b").unwrap();
            },
        )
        .await
        .unwrap();
        assert_eq!(res_post.status, "partial");
        assert_eq!(res_post.count, 2);
        assert_eq!(res_post.written_names, vec!["a.txt", "b.txt"]);
        assert_eq!(res_post.failed_name, None);
        assert_eq!(res_post.written_paths.len(), 2);
        let ma = std::fs::symlink_metadata(moved_post.join("a.txt")).unwrap();
        let mb = std::fs::symlink_metadata(moved_post.join("b.txt")).unwrap();
        let ra = std::fs::symlink_metadata(&res_post.written_paths[0]).unwrap();
        let rb = std::fs::symlink_metadata(&res_post.written_paths[1]).unwrap();
        assert_eq!((ra.dev(), ra.ino()), (ma.dev(), ma.ino()));
        assert_eq!((rb.dev(), rb.ino()), (mb.dev(), mb.ino()));
        assert_eq!(fs::read(&res_post.written_paths[0]).await.unwrap(), a_bytes);
        assert_eq!(fs::read(&res_post.written_paths[1]).await.unwrap(), b_bytes);
        assert_eq!(fs::read(out_post.join("a.txt")).await.unwrap(), b"other-a");
        assert_eq!(fs::read(out_post.join("b.txt")).await.unwrap(), b"other-b");

        // Subcase E: Moved folder AND delivered file relocated inside it -> written_paths MUST be empty
        // while count stays 1 (independent of written_paths.len()) and message explains folder moved.
        let out_unver = dir.join("ApfsUnverifiableSwap");
        let moved_unver = dir.join("ApfsUnverifiableSwap.moved");
        fs::create_dir(&out_unver).await.unwrap();
        let ou = out_unver.clone();
        let mu = moved_unver.clone();
        let res_unver = publish_take_originals_with_hooks(
            take_http_client(),
            &hub.base_url,
            None,
            out_unver.to_str().unwrap(),
            &seed_hash,
            &entries,
            &cache,
            TakeCancellationToken::new(),
            |_| async { Ok(()) },
            move |idx, _| {
                if idx == 1 {
                    std::fs::rename(&ou, &mu).unwrap();
                    std::fs::rename(mu.join("a.txt"), mu.join("relocated-a.txt")).unwrap();
                    std::fs::create_dir(&ou).unwrap();
                    std::fs::write(ou.join("a.txt"), b"other").unwrap();
                }
            },
            || {},
        )
        .await
        .unwrap();
        assert_eq!(res_unver.status, "partial");
        assert_eq!(res_unver.count, 1, "count must equal written_names.len() even when written_paths is empty");
        assert_eq!(res_unver.written_names, vec!["a.txt"]);
        assert!(
            res_unver.written_paths.is_empty(),
            "unverifiable file path must be omitted: {:?}",
            res_unver.written_paths
        );
        assert_eq!(res_unver.failed_name.as_deref(), Some("b.txt"));
        assert!(
            res_unver.message.as_deref().unwrap_or("").contains("moved")
                && res_unver.message.as_deref().unwrap_or("").contains("could not be confirmed"),
            "{:?}",
            res_unver.message
        );
        assert_eq!(fs::read(out_unver.join("a.txt")).await.unwrap(), b"other");
        assert_eq!(
            fs::read(moved_unver.join("relocated-a.txt")).await.unwrap(),
            a_bytes
        );

        fs::remove_dir_all(&dir).await.unwrap();
    }

    #[cfg(unix)]
    #[test]
    fn round3_f04_fallback_omits_stale_paths_for_unrelated_symlink_and_post_commit_swaps() {
        use std::io::Write as _;
        use std::os::unix::fs::{symlink, MetadataExt};

        let dir = fixture();
        std::fs::create_dir_all(&dir).unwrap();
        let a_bytes = b"two";
        let b_bytes = b"bravo-fb";
        let a_hash = format!("{:x}", Sha256::digest(a_bytes));
        let b_hash = format!("{:x}", Sha256::digest(b_bytes));

        let stage_pair = |handle: &fallback_take_publish::FallbackDirHandle| {
            let mut staging = handle.create_take_staging().unwrap();
            let (mut fa, a_dev, a_ino) = staging.create_staged_file("a.txt").unwrap();
            fa.write_all(a_bytes).unwrap();
            fa.sync_all().unwrap();
            drop(fa);
            let (mut fb, b_dev, b_ino) = staging.create_staged_file("b.txt").unwrap();
            fb.write_all(b_bytes).unwrap();
            fb.sync_all().unwrap();
            drop(fb);
            let va = staging
                .verify_staged_entry("a.txt", Some((a_dev, a_ino)), a_bytes.len() as u64, &a_hash, None)
                .unwrap();
            let vb = staging
                .verify_staged_entry("b.txt", Some((b_dev, b_ino)), b_bytes.len() as u64, &b_hash, None)
                .unwrap();
            (staging, vec![va, vb])
        };

        // Subcase A: Mid-batch swap with unrelated replacement file `other` -> written_paths MUST be empty.
        let out_other = dir.join("FbOtherSwap");
        let moved_other = dir.join("FbOtherSwap.moved");
        std::fs::create_dir(&out_other).unwrap();
        let handle = fallback_take_publish::FallbackDirHandle::open_for_take(&out_other).unwrap();
        let (staging, verified) = stage_pair(&handle);
        let oo = out_other.clone();
        let mo = moved_other.clone();
        match handle
            .publish_take_files_exclusive(
                &staging,
                &verified,
                &TakeCancellationToken::new(),
                move |idx, _| {
                    if idx == 1 {
                        std::fs::rename(&oo, &mo).unwrap();
                        std::fs::create_dir(&oo).unwrap();
                        std::fs::write(oo.join("a.txt"), b"other").unwrap();
                    }
                },
                || {},
            )
            .unwrap()
        {
            BatchPublishOutcome::Partial {
                written_paths,
                written_names,
                failed_name,
                message,
            } => {
                assert_eq!(written_names, vec!["a.txt"]);
                assert!(written_paths.is_empty(), "must omit stale path: {written_paths:?}");
                assert_eq!(failed_name.as_deref(), Some("b.txt"));
                assert!(message.contains("moved"), "{message}");
            }
            _ => panic!("expected Partial on fallback unrelated-file swap"),
        }
        staging.cleanup().unwrap();
        assert_eq!(std::fs::read(moved_other.join("a.txt")).unwrap(), a_bytes);
        assert!(!moved_other.join("b.txt").exists());
        assert_eq!(std::fs::read(out_other.join("a.txt")).unwrap(), b"other");

        // Subcase B: Unchanged symlink works and returns verified paths matching real_ok inodes.
        let real_ok = dir.join("FbSymRealOk");
        let link_ok = dir.join("FbSymLinkOk");
        std::fs::create_dir(&real_ok).unwrap();
        symlink(&real_ok, &link_ok).unwrap();
        let handle = fallback_take_publish::FallbackDirHandle::open_for_take(&link_ok).unwrap();
        let (staging, verified) = stage_pair(&handle);
        match handle
            .publish_take_files_exclusive(
                &staging,
                &verified,
                &TakeCancellationToken::new(),
                |_, _| {},
                || {},
            )
            .unwrap()
        {
            BatchPublishOutcome::Committed {
                written_paths,
                written_names,
            } => {
                assert_eq!(written_names, vec!["a.txt", "b.txt"]);
                assert_eq!(written_paths.len(), 2);
                let ma = std::fs::symlink_metadata(real_ok.join("a.txt")).unwrap();
                let mb = std::fs::symlink_metadata(real_ok.join("b.txt")).unwrap();
                let ra = std::fs::symlink_metadata(&written_paths[0]).unwrap();
                let rb = std::fs::symlink_metadata(&written_paths[1]).unwrap();
                assert_eq!((ra.dev(), ra.ino()), (ma.dev(), ma.ino()));
                assert_eq!((rb.dev(), rb.ino()), (mb.dev(), mb.ino()));
            }
            _ => panic!("expected Committed on unchanged fallback symlink"),
        }
        staging.cleanup().unwrap();

        // Subcase C: Retargeted symlink -> omits stale path pointing into real_b (`other`).
        let real_a = dir.join("FbSymRealA");
        let real_b = dir.join("FbSymRealB");
        let link_swap = dir.join("FbSymLinkSwap");
        std::fs::create_dir(&real_a).unwrap();
        std::fs::create_dir(&real_b).unwrap();
        std::fs::write(real_b.join("a.txt"), b"other").unwrap();
        symlink(&real_a, &link_swap).unwrap();
        let handle = fallback_take_publish::FallbackDirHandle::open_for_take(&link_swap).unwrap();
        let (staging, verified) = stage_pair(&handle);
        let ls = link_swap.clone();
        let rb = real_b.clone();
        match handle
            .publish_take_files_exclusive(
                &staging,
                &verified,
                &TakeCancellationToken::new(),
                move |idx, _| {
                    if idx == 1 {
                        std::fs::remove_file(&ls).unwrap();
                        symlink(&rb, &ls).unwrap();
                    }
                },
                || {},
            )
            .unwrap()
        {
            BatchPublishOutcome::Partial {
                written_paths,
                written_names,
                failed_name,
                message,
            } => {
                assert_eq!(written_names, vec!["a.txt"]);
                assert!(written_paths.is_empty(), "must omit retargeted symlink path: {written_paths:?}");
                assert_eq!(failed_name.as_deref(), Some("b.txt"));
                assert!(message.contains("moved"), "{message}");
            }
            _ => panic!("expected Partial on retargeted fallback symlink"),
        }
        staging.cleanup().unwrap();
        assert_eq!(std::fs::read(real_a.join("a.txt")).unwrap(), a_bytes);
        assert!(!real_a.join("b.txt").exists());
        assert_eq!(std::fs::read(real_b.join("a.txt")).unwrap(), b"other");

        // Subcase D: Post-commit move + unrelated replacement -> written_names has both, written_paths is empty.
        let out_post = dir.join("FbPostSwap");
        let moved_post = dir.join("FbPostSwap.moved");
        std::fs::create_dir(&out_post).unwrap();
        let handle = fallback_take_publish::FallbackDirHandle::open_for_take(&out_post).unwrap();
        let (staging, verified) = stage_pair(&handle);
        let op = out_post.clone();
        let mp = moved_post.clone();
        match handle
            .publish_take_files_exclusive(
                &staging,
                &verified,
                &TakeCancellationToken::new(),
                |_, _| {},
                move || {
                    std::fs::rename(&op, &mp).unwrap();
                    std::fs::create_dir(&op).unwrap();
                    std::fs::write(op.join("a.txt"), b"other-a").unwrap();
                    std::fs::write(op.join("b.txt"), b"other-b").unwrap();
                },
            )
            .unwrap()
        {
            BatchPublishOutcome::Partial {
                written_paths,
                written_names,
                failed_name,
                message,
            } => {
                assert_eq!(written_names, vec!["a.txt", "b.txt"]);
                assert!(written_paths.is_empty(), "post-commit fallback swap must omit stale paths: {written_paths:?}");
                assert_eq!(failed_name, None);
                assert!(message.contains("moved"), "{message}");
            }
            _ => panic!("expected Partial on fallback post-commit swap"),
        }
        staging.cleanup().unwrap();
        assert_eq!(std::fs::read(moved_post.join("a.txt")).unwrap(), a_bytes);
        assert_eq!(std::fs::read(moved_post.join("b.txt")).unwrap(), b_bytes);
        assert_eq!(std::fs::read(out_post.join("a.txt")).unwrap(), b"other-a");
        assert_eq!(std::fs::read(out_post.join("b.txt")).unwrap(), b"other-b");

        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[cfg(unix)]
    #[test]
    fn round3_readonly_reopen_verification_never_requires_write_access() {
        use std::io::Write as _;
        use std::os::unix::fs::PermissionsExt;

        let dir = fixture();
        std::fs::create_dir_all(&dir).unwrap();
        let target = dir.join("ReadOnlyVerify");
        std::fs::create_dir(&target).unwrap();

        let payload = b"read-only-verified-payload";
        let hash = format!("{:x}", Sha256::digest(payload));

        // 1. Fallback path: writable handle flushes/syncs, file becomes 0400 read-only, verify succeeds.
        let fb_handle = fallback_take_publish::FallbackDirHandle::open_for_take(&target).unwrap();
        let mut fb_stage = fb_handle.create_take_staging().unwrap();
        let (mut f, dev, ino) = fb_stage.create_staged_file("ro.txt").unwrap();
        f.write_all(payload).unwrap();
        f.sync_all().unwrap();
        drop(f);
        std::fs::set_permissions(
            fb_stage.stage_path.join("ro.txt"),
            std::fs::Permissions::from_mode(0o400),
        )
        .unwrap();
        let v = fb_stage
            .verify_staged_entry("ro.txt", Some((dev, ino)), payload.len() as u64, &hash, None)
            .unwrap();
        assert_eq!((v.dev, v.ino), (dev, ino));
        fb_stage.cleanup().unwrap();

        // 2. APFS path on macOS: same 0400 read-only verification succeeds.
        #[cfg(target_os = "macos")]
        {
            let apfs_handle = apfs_publish::NativeDirHandle::open_for_take(&target).unwrap();
            let mut apfs_stage = apfs_handle.create_take_staging().unwrap();
            let (mut f, dev, ino) = apfs_stage.create_staged_file("ro-apfs.txt").unwrap();
            f.write_all(payload).unwrap();
            f.sync_all().unwrap();
            drop(f);
            std::fs::set_permissions(
                apfs_stage.stage_path.join("ro-apfs.txt"),
                std::fs::Permissions::from_mode(0o400),
            )
            .unwrap();
            let c_name = std::ffi::CString::new("ro-apfs.txt").unwrap();
            let v = apfs_stage
                .verify_staged_entry_fd(
                    "ro-apfs.txt",
                    &c_name,
                    Some((dev, ino)),
                    payload.len() as u64,
                    &hash,
                    None,
                )
                .unwrap();
            assert_eq!((v.dev, v.ino), (dev, ino));
            apfs_stage.cleanup().unwrap();
        }

        std::fs::remove_dir_all(&dir).unwrap();
    }
}
