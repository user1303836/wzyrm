use std::collections::HashSet;
use std::fmt::Write;
use std::future::Future;
use std::path::{Path, PathBuf};
use std::sync::atomic::AtomicU64;

use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use tauri::{AppHandle, State};
use tokio::fs;

use crate::drag::{drag_cache_root, normalize_os_path, sanitize_filename, OriginalAttachment};
use crate::hub::{load_hub_config, HubConfig};
use crate::AppState;

static STRICT_STAGE_COUNTER: AtomicU64 = AtomicU64::new(1);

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

#[cfg(unix)]
fn is_inside_drag_cache(target: &Path, cache: &Path) -> Result<bool, String> {
    use std::os::unix::fs::MetadataExt;

    if target == cache || target.starts_with(cache) {
        return Ok(true);
    }
    let canon_target = std::fs::canonicalize(target)
        .map_err(|e| format!("Could not resolve destination folder: {e}"))?;
    if let Ok(canon_cache) = std::fs::canonicalize(cache) {
        if canon_target == canon_cache || canon_target.starts_with(&canon_cache) {
            return Ok(true);
        }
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

    pub(super) fn verify_apfs_exclusive_rename_support(fd: &OwnedFd) -> Result<(), String> {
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
            return Err(
                "Strict exclusive export requires a local APFS volume.".to_owned(),
            );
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
            return Err(
                "Destination volume does not support exclusive atomic publication.".to_owned(),
            );
        }
        Ok(())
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
}
