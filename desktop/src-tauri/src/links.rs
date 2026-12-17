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
        return Err(format!(
            "only http:// and https:// URLs are allowed (got '{}')",
            parsed.scheme()
        ));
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
    launch_url(&validate_http_url(raw)?)
}

fn launch_url(url: &Url) -> Result<(), String> {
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

// Only explicit link clicks can launch a mail client. Tabs and navigation stay HTTP-only.
fn validate_external_link(raw: &str) -> Result<Url, String> {
    if !raw
        .get(..7)
        .is_some_and(|s| s.eq_ignore_ascii_case("mailto:"))
    {
        return validate_http_url(raw);
    }
    let url = Url::parse(raw).map_err(|e| e.to_string())?;
    let address = url.path().to_ascii_lowercase();
    if !url.cannot_be_a_base()
        || address.is_empty()
        || ["%00", "%0a", "%0d"].iter().any(|s| address.contains(s))
        || raw
            .chars()
            .any(|c| c.is_control() || c.is_whitespace() || matches!(c, '<' | '>' | '"' | '\\'))
    {
        return Err("Invalid email link".into());
    }
    for (key, value) in url.query_pairs() {
        let key = key.to_ascii_lowercase();
        if !matches!(key.as_str(), "to" | "cc" | "bcc" | "subject" | "body")
            || value.contains('\0')
            || (key != "body" && value.contains(['\r', '\n']))
        {
            return Err("Invalid email field".into());
        }
    }
    Ok(url)
}

#[tauri::command]
pub fn open_external_url(url: String) -> Result<(), String> {
    launch_url(&validate_external_link(&url)?)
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
    fn explicit_links_admit_email_but_deny_attachments_and_header_injection() {
        let email = "mailto:artist@example.test?subject=Feedback&body=First%0ASecond";
        assert_eq!(validate_external_link(email).unwrap().as_str(), email);
        assert!(validate_http_url(email).is_err());
        assert!(validate_external_link("https://example.test/page").is_ok());
        for invalid in [
            "mailto:",
            "mailto://host/path",
            "mailto:a@b.test?attach=/local",
            "mailto:a@b.test?subject=text%0D%0ABcc:x@y.test",
            "mailto:a%0a@b.test",
            "javascript:alert(1)",
            "vbscript:bad",
            "file:///local",
        ] {
            assert!(validate_external_link(invalid).is_err(), "{invalid}");
        }
    }

    #[test]
    fn is_internal_app_url_distinguishes_webview_origin_from_external_links() {
        assert!(is_internal_app_url(
            &Url::parse("tauri://localhost/index.html").unwrap()
        ));
        assert!(is_internal_app_url(
            &Url::parse("http://tauri.localhost/").unwrap()
        ));
        assert!(is_internal_app_url(
            &Url::parse("http://127.0.0.1:5173/").unwrap()
        ));
        assert!(is_internal_app_url(&Url::parse("about:blank").unwrap()));

        assert!(!is_internal_app_url(
            &Url::parse("https://github.com/wzyrm").unwrap()
        ));
        assert!(!is_internal_app_url(
            &Url::parse("http://127.0.0.1:7433/s/token").unwrap()
        ));
    }
}
