use std::path::{Path, PathBuf};

pub const MACOS_LAUNCH_AGENT_LABEL: &str = "io.wzyrm.desktop";
pub const MACOS_LAUNCH_AGENT_FILENAME: &str = "io.wzyrm.desktop.plist";
pub const LINUX_AUTOSTART_FILENAME: &str = "wzyrm.desktop";

pub fn xml_escape(raw: &str) -> String {
    let mut out = String::with_capacity(raw.len());
    for ch in raw.chars() {
        match ch {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&quot;"),
            '\'' => out.push_str("&apos;"),
            _ => out.push(ch),
        }
    }
    out
}

pub fn render_macos_launch_agent_plist(exe_path: &Path) -> String {
    let escaped = xml_escape(&exe_path.to_string_lossy());
    format!(
        r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>{MACOS_LAUNCH_AGENT_LABEL}</string>
    <key>ProgramArguments</key>
    <array>
        <string>{escaped}</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <false/>
</dict>
</plist>
"#
    )
}

pub fn escape_desktop_exec(exe_path: &Path) -> String {
    let raw = exe_path.to_string_lossy();
    let mut escaped = String::with_capacity(raw.len() + 2);
    escaped.push('"');
    for ch in raw.chars() {
        if matches!(ch, '\\' | '"' | '$' | '`') {
            escaped.push('\\');
        }
        escaped.push(ch);
    }
    escaped.push('"');
    escaped
}

pub fn render_linux_autostart_desktop(exe_path: &Path) -> String {
    let exec = escape_desktop_exec(exe_path);
    let icon = env!("CARGO_PKG_NAME");
    format!(
        "[Desktop Entry]\n\
         Type=Application\n\
         Version=1.0\n\
         Name=wzyrm\n\
         Icon={icon}\n\
         Comment=wzyrm personal media inbox\n\
         Exec={exec}\n\
         Terminal=false\n\
         X-GNOME-Autostart-enabled=true\n"
    )
}

fn write_file_atomic(target: &Path, content: &str) -> Result<(), String> {
    if let Some(parent) = target.parent() {
        std::fs::create_dir_all(parent)
            .map_err(|e| format!("failed to create autostart dir '{}': {e}", parent.display()))?;
    }
    let tmp = target.with_extension(format!("tmp.{}", std::process::id()));
    std::fs::write(&tmp, content)
        .map_err(|e| format!("failed to write autostart temp file: {e}"))?;
    #[cfg(target_os = "windows")]
    if target.exists() {
        let _ = std::fs::remove_file(target);
    }
    if let Err(e) = std::fs::rename(&tmp, target) {
        let _ = std::fs::remove_file(&tmp);
        return Err(format!(
            "failed to install autostart file '{}': {e}",
            target.display()
        ));
    }
    Ok(())
}

fn remove_file_if_exists(target: &Path) -> Result<(), String> {
    match std::fs::remove_file(target) {
        Ok(()) => Ok(()),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(e) => Err(format!(
            "failed to remove autostart file '{}': {e}",
            target.display()
        )),
    }
}

pub fn sync_macos_launch_agent_in_dir(
    agents_dir: &Path,
    exe_path: &Path,
    enabled: bool,
) -> Result<PathBuf, String> {
    let target = agents_dir.join(MACOS_LAUNCH_AGENT_FILENAME);
    if enabled {
        let plist = render_macos_launch_agent_plist(exe_path);
        write_file_atomic(&target, &plist)?;
    } else {
        remove_file_if_exists(&target)?;
    }
    Ok(target)
}

pub fn sync_linux_autostart_in_dir(
    autostart_dir: &Path,
    exe_path: &Path,
    enabled: bool,
) -> Result<PathBuf, String> {
    let target = autostart_dir.join(LINUX_AUTOSTART_FILENAME);
    if enabled {
        let desktop = render_linux_autostart_desktop(exe_path);
        write_file_atomic(&target, &desktop)?;
    } else {
        remove_file_if_exists(&target)?;
    }
    Ok(target)
}

#[cfg(target_os = "macos")]
fn macos_launch_agents_dir() -> Result<PathBuf, String> {
    let home = std::env::var_os("HOME")
        .map(PathBuf::from)
        .ok_or_else(|| "HOME environment variable is not set".to_string())?;
    Ok(home.join("Library/LaunchAgents"))
}

#[cfg(all(unix, not(target_os = "macos")))]
fn linux_autostart_dir() -> Result<PathBuf, String> {
    if let Some(xdg) = std::env::var_os("XDG_CONFIG_HOME").filter(|v| !v.is_empty()) {
        return Ok(PathBuf::from(xdg).join("autostart"));
    }
    let home = std::env::var_os("HOME")
        .map(PathBuf::from)
        .ok_or_else(|| "HOME environment variable is not set".to_string())?;
    Ok(home.join(".config/autostart"))
}

pub fn set_launch_at_login(enabled: bool) -> Result<(), String> {
    let exe = std::env::current_exe()
        .map_err(|e| format!("failed to resolve current executable path: {e}"))?;

    #[cfg(target_os = "macos")]
    {
        let dir = macos_launch_agents_dir()?;
        sync_macos_launch_agent_in_dir(&dir, &exe, enabled)?;
        Ok(())
    }

    #[cfg(all(unix, not(target_os = "macos")))]
    {
        let dir = linux_autostart_dir()?;
        sync_linux_autostart_in_dir(&dir, &exe, enabled)?;
        Ok(())
    }

    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        use std::process::{Command, Stdio};

        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        const RUN_KEY: &str = r"HKCU\Software\Microsoft\Windows\CurrentVersion\Run";
        const VALUE_NAME: &str = "wzyrm";

        if enabled {
            let exe_norm = crate::drag::normalize_os_path(exe);
            let value_data = format!("\"{}\"", exe_norm.to_string_lossy());
            let status = Command::new("reg")
                .args([
                    "add", RUN_KEY, "/v", VALUE_NAME, "/t", "REG_SZ", "/d", &value_data, "/f",
                ])
                .creation_flags(CREATE_NO_WINDOW)
                .stdin(Stdio::null())
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status()
                .map_err(|e| format!("failed to update Windows startup registry: {e}"))?;
            if !status.success() {
                return Err("failed to enable Windows launch-at-login registry entry".to_string());
            }
        } else {
            let _ = Command::new("reg")
                .args(["delete", RUN_KEY, "/v", VALUE_NAME, "/f"])
                .creation_flags(CREATE_NO_WINDOW)
                .stdin(Stdio::null())
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status();
        }
        Ok(())
    }

    #[cfg(not(any(unix, target_os = "windows")))]
    {
        let _ = (&exe, enabled);
        Ok(())
    }
}

pub fn is_launch_at_login_enabled() -> Option<bool> {
    #[cfg(target_os = "macos")]
    {
        let dir = macos_launch_agents_dir().ok()?;
        Some(dir.join(MACOS_LAUNCH_AGENT_FILENAME).is_file())
    }

    #[cfg(all(unix, not(target_os = "macos")))]
    {
        let dir = linux_autostart_dir().ok()?;
        Some(dir.join(LINUX_AUTOSTART_FILENAME).is_file())
    }

    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        use std::process::{Command, Stdio};

        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        const RUN_KEY: &str = r"HKCU\Software\Microsoft\Windows\CurrentVersion\Run";

        Command::new("reg")
            .args(["query", RUN_KEY, "/v", "wzyrm"])
            .creation_flags(CREATE_NO_WINDOW)
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status()
            .ok()
            .map(|s| s.success())
    }

    #[cfg(not(any(unix, target_os = "windows")))]
    {
        None
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn macos_launch_agent_plist_escapes_xml_and_toggles_cleanly() {
        let dir = std::env::temp_dir().join(format!(
            "wzyrm_autostart_macos_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);

        let exe = PathBuf::from("/Applications/wzyrm & Studio.app/Contents/MacOS/wzyrm-desktop");
        let plist_path = sync_macos_launch_agent_in_dir(&dir, &exe, true).unwrap();
        assert_eq!(plist_path, dir.join(MACOS_LAUNCH_AGENT_FILENAME));
        assert!(plist_path.is_file());

        let content = std::fs::read_to_string(&plist_path).unwrap();
        assert!(content.contains("<string>io.wzyrm.desktop</string>"));
        assert!(content.contains("<string>/Applications/wzyrm &amp; Studio.app/Contents/MacOS/wzyrm-desktop</string>"));
        assert!(content.contains("<key>RunAtLoad</key>\n    <true/>"));
        assert!(content.contains("<key>KeepAlive</key>\n    <false/>"));

        // Disabling removes the plist cleanly; repeating disable is idempotent.
        sync_macos_launch_agent_in_dir(&dir, &exe, false).unwrap();
        assert!(!plist_path.exists());
        sync_macos_launch_agent_in_dir(&dir, &exe, false).unwrap();

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn linux_autostart_desktop_entry_quotes_exec_and_toggles_cleanly() {
        let dir = std::env::temp_dir().join(format!(
            "wzyrm_autostart_linux_test_{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&dir);

        let exe = PathBuf::from("/home/user/My Apps/wzyrm$desktop");
        let desktop_path = sync_linux_autostart_in_dir(&dir, &exe, true).unwrap();
        assert_eq!(desktop_path, dir.join(LINUX_AUTOSTART_FILENAME));
        assert!(desktop_path.is_file());

        let content = std::fs::read_to_string(&desktop_path).unwrap();
        assert!(content.contains("[Desktop Entry]"));
        assert!(content.contains("Name=wzyrm"));
        assert!(content.contains("Icon=wzyrm-desktop\n"));
        assert!(content.contains(r#"Exec="/home/user/My Apps/wzyrm\$desktop""#));
        assert!(content.contains("X-GNOME-Autostart-enabled=true"));

        sync_linux_autostart_in_dir(&dir, &exe, false).unwrap();
        assert!(!desktop_path.exists());
        sync_linux_autostart_in_dir(&dir, &exe, false).unwrap();

        let _ = std::fs::remove_dir_all(&dir);
    }
}
