use std::fs::OpenOptions;
use std::io::{ErrorKind, Write};
use std::path::Path;
use tauri::AppHandle;

#[tauri::command]
pub async fn save_backup_key(
    app: AppHandle,
    recovery_key: String,
    backup_folder: Option<String>,
) -> Result<Option<String>, String> {
    let Some(dir) = crate::files::pick_folder(
        app,
        Some("Save the recovery key separately from your backup".into()),
    )
    .await?
    else {
        return Ok(None);
    };
    tokio::task::spawn_blocking(move || {
        write_key(
            Path::new(&dir),
            &recovery_key,
            backup_folder.as_deref().map(Path::new),
        )
        .map(Some)
    })
    .await
    .map_err(|_| "Couldn’t save the recovery key.".to_string())?
}

fn write_key(dir: &Path, key: &str, backup: Option<&Path>) -> Result<String, String> {
    let valid = key.strip_prefix("WZYRM-").is_some_and(|body| {
        body.len() == 63
            && body.split('-').all(|part| {
                part.len() == 7
                    && part
                        .bytes()
                        .all(|c| c.is_ascii_uppercase() || (b'2'..=b'7').contains(&c))
            })
    });
    if !valid {
        return Err("Invalid recovery key.".into());
    }
    let failure = "Couldn’t save the key. Choose another private folder.";
    let dir = dir.canonicalize().map_err(|_| failure)?;
    if dir.ancestors().any(|p| {
        p.file_name()
            .is_some_and(|n| n.eq_ignore_ascii_case("wzyrm-backup"))
    }) || backup.is_some_and(|path| {
        path.canonicalize()
            .map(|root| dir.starts_with(root))
            .unwrap_or(true)
    }) {
        return Err("Choose a location outside your backup folder.".into());
    }
    let mut options = OpenOptions::new();
    options.write(true).create_new(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o600);
    }
    for i in 1..=100 {
        let name = if i == 1 {
            "wzyrm-recovery-key.txt".to_string()
        } else {
            format!("wzyrm-recovery-key-{i}.txt")
        };
        let path = dir.join(&name);
        match options.open(&path) {
            Err(e) if e.kind() == ErrorKind::AlreadyExists => continue,
            Err(_) => return Err(failure.into()),
            Ok(mut file) => {
                if writeln!(file, "{key}")
                    .and_then(|_| file.sync_all())
                    .is_err()
                {
                    drop(file);
                    let _ = std::fs::remove_file(path);
                    return Err(failure.into());
                }
                return Ok(name);
            }
        }
    }
    Err(failure.into())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn private_key_file_is_separate_and_never_overwrites() {
        let dir = std::env::temp_dir().join(format!("wzyrm-key-{}", std::process::id()));
        std::fs::create_dir(&dir).unwrap();
        let dest = dir.join("destination");
        std::fs::create_dir(&dest).unwrap();
        let root = dir.join("wzyrm-backup");
        std::fs::create_dir(&root).unwrap();
        let key = format!("WZYRM-{}", ["TESTABC"; 8].join("-"));
        assert!(write_key(&dest, &key, Some(&dest)).is_err());
        assert!(write_key(&root, &key, None).is_err());
        assert!(write_key(&dir, "other content", None).is_err());
        let first = write_key(&dir, &key, Some(&dest)).unwrap();
        let second = write_key(&dir, &key, Some(&dest)).unwrap();
        assert_ne!(first, second);
        let path = dir.join(first);
        assert!(std::fs::read_to_string(&path).unwrap().trim() == key);
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert_eq!(path.metadata().unwrap().permissions().mode() & 0o777, 0o600);
        }
        std::fs::remove_dir_all(dir).unwrap();
    }
}
