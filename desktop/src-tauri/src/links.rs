use tauri::webview::NewWindowResponse;
use tauri::{Manager, Runtime, WebviewWindowBuilder};
use url::Url;

pub fn validate_http_url(raw: &str) -> Result<Url, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err("URL is empty".to_string());
    }
    let parsed = Url::parse(trimmed).map_err(|e| format!("invalid URL '{trimmed}': {e}"))?;
    if !matches!(parsed.scheme(), "http" | "https") {
        return Err(format!("only http:// and https:// URLs are allowed (got '{}')", parsed.scheme()));
    }
    if parsed.host_str().map(str::is_empty).unwrap_or(true) {
        return Err(format!("URL is missing host: '{trimmed}'"));
    }
    Ok(parsed)
}

pub fn is_internal_app_url(url: &Url) -> bool {
    match url.scheme() {
        "tauri" | "about" | "blob" | "data" => true,
        "http" | "https" => {
            if url.host_str() == Some("tauri.localhost") {
                return true;
            }
            matches!(url.host_str(), Some("127.0.0.1" | "localhost")) && url.port() == Some(5173)
        }
        _ => false,
    }
}

#[cfg(target_os = "windows")]
pub(crate) fn shell_open(target: &std::ffi::OsStr) -> Result<(), String> {
    use std::ffi::OsStr;
    use std::os::windows::ffi::OsStrExt;
    use windows_sys::Win32::UI::Shell::ShellExecuteW;
    let op: Vec<u16> = OsStr::new("open").encode_wide().chain(Some(0)).collect();
    let target: Vec<u16> = target.encode_wide().chain(Some(0)).collect();
    // ShellExecuteW bypasses cmd.exe so query chars like '&' and '|' cannot trigger shell injection.
    let rc = unsafe {
        ShellExecuteW(
            std::ptr::null_mut(),
            op.as_ptr(),
            target.as_ptr(),
            std::ptr::null(),
            std::ptr::null(),
            1,
        )
    };
    if (rc as isize) <= 32 {
        return Err(format!(
            "ShellExecuteW failed to open target (code {})",
            rc as isize
        ));
    }
    Ok(())
}

pub fn open_url_in_browser(raw: &str) -> Result<(), String> {
    let url = validate_http_url(raw)?;

    #[cfg(target_os = "macos")]
    {
        std::process::Command::new("open")
            .arg(url.as_str())
            .spawn()
            .map_err(|e| format!("failed to launch default browser: {e}"))?;
    }

    #[cfg(target_os = "windows")]
    shell_open(std::ffi::OsStr::new(url.as_str()))?;

    #[cfg(all(unix, not(target_os = "macos")))]
    {
        std::process::Command::new("xdg-open")
            .arg(url.as_str())
            .spawn()
            .map_err(|e| format!("failed to launch default browser: {e}"))?;
    }

    Ok(())
}

pub fn attach_external_link_handlers<'a, R: Runtime, M: Manager<R>>(
    builder: WebviewWindowBuilder<'a, R, M>,
) -> WebviewWindowBuilder<'a, R, M> {
    builder
        .on_navigation(|url| {
            if is_internal_app_url(url) {
                return true;
            }
            if matches!(url.scheme(), "http" | "https") {
                let _ = open_url_in_browser(url.as_str());
            }
            false
        })
        .on_new_window(|url, _features| {
            if matches!(url.scheme(), "http" | "https") && !is_internal_app_url(&url) {
                let _ = open_url_in_browser(url.as_str());
            }
            NewWindowResponse::Deny
        })
}

#[tauri::command]
pub fn open_external_url(url: String) -> Result<(), String> {
    open_url_in_browser(&url)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn validate_http_url_accepts_http_https_and_rejects_other_schemes() {
        assert_eq!(
            validate_http_url("https://soundcloud.com/ilian-tape/itps104-seba?ref=1&a=2")
                .unwrap()
                .as_str(),
            "https://soundcloud.com/ilian-tape/itps104-seba?ref=1&a=2"
        );
        assert!(validate_http_url("http://127.0.0.1:7433/s/abc").is_ok());
        assert!(validate_http_url("javascript:alert(1)").is_err());
        assert!(validate_http_url("file:///etc/passwd").is_err());
        assert!(validate_http_url("chrome://settings").is_err());
        assert!(validate_http_url("data:text/html,hi").is_err());
        assert!(validate_http_url("").is_err());
    }

    #[test]
    fn is_internal_app_url_distinguishes_webview_origin_from_external_links() {
        assert!(is_internal_app_url(&Url::parse("tauri://localhost/index.html").unwrap()));
        assert!(is_internal_app_url(&Url::parse("http://tauri.localhost/").unwrap()));
        assert!(is_internal_app_url(&Url::parse("http://127.0.0.1:5173/").unwrap()));
        assert!(is_internal_app_url(&Url::parse("about:blank").unwrap()));

        assert!(!is_internal_app_url(&Url::parse("https://github.com/wzyrm").unwrap()));
        assert!(!is_internal_app_url(&Url::parse("http://127.0.0.1:7433/s/token").unwrap()));
    }
}
