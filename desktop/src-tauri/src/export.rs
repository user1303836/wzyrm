use std::collections::HashSet;
use std::fmt::Write;
use std::path::{Path, PathBuf};

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, State};
use tokio::fs;

use crate::drag::{drag_cache_root, normalize_os_path, sanitize_filename, OriginalAttachment};
use crate::hub::{load_hub_config, HubConfig};
use crate::AppState;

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

#[tauri::command]
pub async fn export_workspace_folder(
    app: AppHandle,
    state: State<'_, AppState>,
    title: String,
    entries: Vec<WorkspaceEntry>,
) -> Result<Option<ExportResult>, String> {
    let hub = load_hub_config(&app);
    let cache = drag_cache_root(&app)?;
    let Some(parent) =
        crate::files::pick_folder(app, Some("Choose where to export".into())).await?
    else {
        return Ok(None);
    };
    export_to(
        Path::new(&parent),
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
        assert!(!staged.exists(), "a retry would reuse the damaged copy");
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
}
