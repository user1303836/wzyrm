use serde::{Deserialize, Serialize};
use tauri::AppHandle;
use url::Url;

#[cfg(target_os = "macos")]
use crate::hub::load_hub_config;
use crate::hub::{normalize_hub_url, DEFAULT_HUB_URL};
use crate::links::{open_url_in_browser, validate_http_url};

const MAX_OPEN_URLS: usize = 200;

pub const SUPPORTED_BROWSERS: &[&str] = &[
    "Brave Browser",
    "Google Chrome",
    "Arc",
    "Safari",
    "Microsoft Edge",
    "Vivaldi",
    "Dia",
];

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct DetectedTab {
    pub url: String,
    pub title: String,
    pub pinned: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct BrowserWindowTabs {
    pub browser: String,
    pub window_title: String,
    pub tabs: Vec<DetectedTab>,
}

#[derive(Debug, Deserialize)]
struct RawJxaWindowTabs {
    window_title: Option<String>,
    tabs: Vec<RawJxaTab>,
}

#[derive(Debug, Deserialize)]
struct RawJxaTab {
    url: String,
    title: Option<String>,
    #[serde(default)]
    pinned: bool,
}

pub fn validate_browser_name(raw: &str) -> Result<&'static str, String> {
    let trimmed = raw.trim();
    SUPPORTED_BROWSERS
        .iter()
        .copied()
        .find(|b| b.eq_ignore_ascii_case(trimmed))
        .ok_or_else(|| format!("unsupported browser '{raw}'"))
}

pub fn validate_open_urls(urls: Vec<String>) -> Result<Vec<String>, String> {
    let mut valid = Vec::new();
    for raw in urls {
        if valid.len() >= MAX_OPEN_URLS {
            break;
        }
        if let Ok(parsed) = validate_http_url(&raw) {
            valid.push(parsed.to_string());
        }
    }
    if valid.is_empty() {
        return Err("no valid http:// or https:// URLs provided".to_string());
    }
    Ok(valid)
}

pub fn is_dumpable_tab_url(raw: &str, hub_url: Option<&str>) -> bool {
    let Ok(parsed) = validate_http_url(raw) else {
        return false;
    };

    if matches!(parsed.host_str(), Some("127.0.0.1" | "localhost"))
        && matches!(parsed.port(), Some(7433 | 5173))
    {
        return false;
    }

    if let Some(hub) = hub_url {
        let norm = normalize_hub_url(hub);
        if let Ok(hub_parsed) = Url::parse(&norm) {
            if parsed.origin() == hub_parsed.origin() {
                return false;
            }
        }
    }

    if let Ok(default_hub) = Url::parse(DEFAULT_HUB_URL) {
        if parsed.origin() == default_hub.origin() {
            return false;
        }
    }

    true
}

pub fn parse_running_browsers_from_lsappinfo(output: &str) -> Vec<&'static str> {
    let mut found = Vec::new();
    for &browser in SUPPORTED_BROWSERS {
        let needle = format!("\"{browser}\"");
        if output.contains(&needle) {
            found.push(browser);
        }
    }
    found
}

pub fn parse_jxa_tabs_json(
    raw_json: &str,
    browser: &str,
    hub_url: &str,
) -> Result<Option<BrowserWindowTabs>, String> {
    let trimmed = raw_json.trim();
    if trimmed.is_empty() || trimmed == "null" {
        return Ok(None);
    }
    let raw: RawJxaWindowTabs =
        serde_json::from_str(trimmed).map_err(|e| format!("failed to parse tabs from {browser}: {e}"))?;

    let mut tabs = Vec::with_capacity(raw.tabs.len());
    for t in raw.tabs {
        if !is_dumpable_tab_url(&t.url, Some(hub_url)) {
            continue;
        }
        let title = t
            .title
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .unwrap_or_else(|| t.url.clone());
        tabs.push(DetectedTab {
            url: t.url.trim().to_string(),
            title,
            pinned: t.pinned,
        });
    }

    if tabs.is_empty() {
        return Ok(None);
    }

    Ok(Some(BrowserWindowTabs {
        browser: browser.to_string(),
        window_title: raw.window_title.unwrap_or_default().trim().to_string(),
        tabs,
    }))
}

pub fn format_automation_error(browser: &str, stderr: &str) -> String {
    let lower = stderr.to_ascii_lowercase();
    if stderr.contains("-1743")
        || lower.contains("not authorized")
        || lower.contains("not permitted")
    {
        return format!(
            "Permission needed: allow wzyrm to control {browser} in System Settings -> Privacy & Security -> Automation, then try again."
        );
    }
    let clean = stderr.trim();
    if clean.is_empty() {
        format!("failed to communicate with {browser}")
    } else {
        format!("{browser}: {clean}")
    }
}

#[cfg(target_os = "macos")]
const JXA_DETECT_TABS: &str = r#"
function run(argv) {
  var browser = argv[0];
  var app = Application(browser);
  if (!app.running()) return "null";
  var wins = app.windows();
  if (!wins || wins.length === 0) return "null";
  var win = wins[0];
  var winTitle = "";
  try { winTitle = String(win.name() || ""); } catch (e) {}
  var tabs = win.tabs();
  var out = [];
  for (var i = 0; i < tabs.length; i++) {
    var t = tabs[i];
    var url = "";
    var title = "";
    var pinned = false;
    try { url = String(t.url() || ""); } catch (e) {}
    if (!url) continue;
    try {
      title = browser === "Safari" ? String(t.name() || "") : String(t.title() || "");
    } catch (e) {}
    try {
      if (browser === "Arc") {
        var loc = String(t.location() || "");
        pinned = (loc === "pinned" || loc === "topApp");
      } else if (typeof t.pinned === "function") {
        pinned = Boolean(t.pinned());
      }
    } catch (e) {}
    out.push({ url: url, title: title, pinned: pinned });
  }
  return JSON.stringify({ window_title: winTitle, tabs: out });
}
"#;

#[cfg(target_os = "macos")]
const JXA_CLOSE_TABS: &str = r#"
function run(argv) {
  var browser = argv[0];
  var keepPinned = argv[1] === "true";
  var targetUrls = JSON.parse(argv[2]);
  var urlSet = {};
  for (var k = 0; k < targetUrls.length; k++) {
    urlSet[targetUrls[k]] = true;
  }
  var app = Application(browser);
  if (!app.running()) return "0";
  var wins = app.windows();
  if (!wins || wins.length === 0) return "0";
  var win = wins[0];
  var tabs = win.tabs();
  var closed = 0;
  var kept = 0;
  for (var i = tabs.length - 1; i >= 0; i--) {
    var t = tabs[i];
    var url = "";
    var pinned = false;
    try { url = String(t.url() || ""); } catch (e) {}
    try {
      if (browser === "Arc") {
        var loc = String(t.location() || "");
        pinned = (loc === "pinned" || loc === "topApp");
      } else if (typeof t.pinned === "function") {
        pinned = Boolean(t.pinned());
      }
    } catch (e) {}
    if (url && urlSet[url] && !(keepPinned && pinned)) {
      try {
        t.close();
        closed++;
      } catch (e) {}
    } else {
      kept++;
    }
  }
  if (kept === 0 && closed > 0) {
    try {
      if (win.tabs().length === 0) win.close();
    } catch (e) {}
  }
  return String(closed);
}
"#;

#[cfg(target_os = "macos")]
const JXA_OPEN_WINDOW: &str = r#"
function run(argv) {
  var browser = argv[0];
  var urls = JSON.parse(argv[1]);
  if (!urls || urls.length === 0) return "0";
  var app = Application(browser);
  if (browser === "Safari") {
    app.Document({ url: urls[0] }).make();
    var win = app.windows[0];
    for (var i = 1; i < urls.length; i++) {
      win.tabs.push(app.Tab({ url: urls[i] }));
    }
  } else if (browser === "Arc") {
    var win = app.Window().make();
    for (var i = 0; i < urls.length; i++) {
      win.tabs.push(app.Tab({ url: urls[i] }));
    }
  } else {
    var win = app.Window().make();
    win.activeTab().url = urls[0];
    for (var i = 1; i < urls.length; i++) {
      win.tabs.push(app.Tab({ url: urls[i] }));
    }
  }
  app.activate();
  return String(urls.length);
}
"#;

#[cfg(target_os = "macos")]
fn running_browsers_macos() -> Vec<&'static str> {
    let Ok(output) = std::process::Command::new("lsappinfo").arg("list").output() else {
        return Vec::new();
    };
    if !output.status.success() {
        return Vec::new();
    }
    let text = String::from_utf8_lossy(&output.stdout);
    parse_running_browsers_from_lsappinfo(&text)
}

#[cfg(target_os = "macos")]
fn run_jxa(script: &str, args: &[&str]) -> Result<String, String> {
    let mut cmd = std::process::Command::new("osascript");
    cmd.args(["-l", "JavaScript", "-e", script, "--"]);
    for arg in args {
        cmd.arg(arg);
    }
    let out = cmd
        .output()
        .map_err(|e| format!("failed to run osascript: {e}"))?;
    if !out.status.success() {
        return Err(String::from_utf8_lossy(&out.stderr).into_owned());
    }
    Ok(String::from_utf8_lossy(&out.stdout).into_owned())
}

#[tauri::command]
pub async fn open_urls_in_new_browser_window(urls: Vec<String>) -> Result<usize, String> {
    let valid = validate_open_urls(urls)?;

    tokio::task::spawn_blocking(move || {
        #[cfg(target_os = "macos")]
        {
            if let Ok(urls_json) = serde_json::to_string(&valid) {
                for browser in running_browsers_macos() {
                    if let Ok(out) = run_jxa(JXA_OPEN_WINDOW, &[browser, &urls_json]) {
                        if let Ok(n) = out.trim().parse::<usize>() {
                            if n > 0 {
                                return Ok(n);
                            }
                        }
                    }
                }
            }
        }

        let mut opened = 0usize;
        for u in &valid {
            open_url_in_browser(u)?;
            opened += 1;
        }
        Ok(opened)
    })
    .await
    .map_err(|e| format!("failed to open browser window: {e}"))?
}

#[tauri::command]
pub async fn detect_browser_tabs(app: AppHandle) -> Result<Vec<BrowserWindowTabs>, String> {
    #[cfg(not(target_os = "macos"))]
    {
        let _ = app;
        Ok(Vec::new())
    }

    #[cfg(target_os = "macos")]
    {
        let hub_url = load_hub_config(&app).url;
        tokio::task::spawn_blocking(move || {
            let browsers = running_browsers_macos();
            let mut results = Vec::new();
            let mut permission_err: Option<String> = None;

            for browser in browsers {
                match run_jxa(JXA_DETECT_TABS, &[browser]) {
                    Ok(stdout) => {
                        if let Ok(Some(win_tabs)) = parse_jxa_tabs_json(&stdout, browser, &hub_url)
                        {
                            results.push(win_tabs);
                        }
                    }
                    Err(stderr) => {
                        let friendly = format_automation_error(browser, &stderr);
                        if stderr.contains("-1743")
                            || stderr.to_ascii_lowercase().contains("not authorized")
                        {
                            permission_err.get_or_insert(friendly);
                        }
                    }
                }
            }

            if results.is_empty() {
                if let Some(err) = permission_err {
                    return Err(err);
                }
            }

            Ok(results)
        })
        .await
        .map_err(|e| format!("browser tab detection failed: {e}"))?
    }
}

pub fn expand_close_target_urls(urls: Vec<String>) -> Vec<String> {
    let mut expanded = Vec::new();
    for raw in urls {
        let trimmed = raw.trim();
        let Ok(parsed) = validate_http_url(trimmed) else {
            continue;
        };
        let normalized = parsed.to_string();
        if !expanded.iter().any(|existing| existing == trimmed) {
            expanded.push(trimmed.to_string());
        }
        if normalized != trimmed && !expanded.iter().any(|existing| existing == &normalized) {
            expanded.push(normalized);
        }
    }
    expanded
}

#[tauri::command]
pub async fn close_browser_window(
    browser: String,
    urls_to_close: Vec<String>,
    keep_pinned: bool,
) -> Result<usize, String> {
    let safe_browser = validate_browser_name(&browser)?;
    let valid_urls = expand_close_target_urls(urls_to_close);
    if valid_urls.is_empty() {
        return Ok(0);
    }

    #[cfg(not(target_os = "macos"))]
    {
        let _ = (safe_browser, keep_pinned);
        Err("native browser tab closing is only available on macOS".to_string())
    }

    #[cfg(target_os = "macos")]
    {
        let urls_json = serde_json::to_string(&valid_urls)
            .map_err(|e| format!("failed to serialize URL list: {e}"))?;
        let keep_str = if keep_pinned { "true" } else { "false" };

        tokio::task::spawn_blocking(move || {
            let stdout = run_jxa(JXA_CLOSE_TABS, &[safe_browser, keep_str, &urls_json])
                .map_err(|stderr| format_automation_error(safe_browser, &stderr))?;
            Ok(stdout.trim().parse::<usize>().unwrap_or(0))
        })
        .await
        .map_err(|e| format!("failed to close browser tabs: {e}"))?
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn is_dumpable_tab_url_filters_internal_and_hub_urls() {
        let hub = Some("https://mac-mini.tail123.ts.net");
        assert!(is_dumpable_tab_url("https://news.ycombinator.com/item?id=1", hub));
        assert!(is_dumpable_tab_url("http://example.org/docs", hub));

        assert!(!is_dumpable_tab_url("chrome://extensions", hub));
        assert!(!is_dumpable_tab_url("brave://settings", hub));
        assert!(!is_dumpable_tab_url("edge://history", hub));
        assert!(!is_dumpable_tab_url("about:blank", hub));
        assert!(!is_dumpable_tab_url("safari-resource://favorites", hub));
        assert!(!is_dumpable_tab_url("chrome-extension://abc/popup.html", hub));
        assert!(!is_dumpable_tab_url("http://127.0.0.1:7433/#general", hub));
        assert!(!is_dumpable_tab_url("http://localhost:5173/", hub));
        assert!(!is_dumpable_tab_url("https://mac-mini.tail123.ts.net/#_", hub));
    }

    #[test]
    fn validate_browser_name_enforces_allowlist() {
        assert_eq!(validate_browser_name("Brave Browser").unwrap(), "Brave Browser");
        assert_eq!(validate_browser_name("google chrome").unwrap(), "Google Chrome");
        assert_eq!(validate_browser_name("Arc").unwrap(), "Arc");
        assert!(validate_browser_name("Terminal").is_err());
        assert!(validate_browser_name("Google Chrome\"; do shell script \"id").is_err());
    }

    #[test]
    fn validate_open_urls_filters_invalid_and_caps_at_200() {
        assert!(validate_open_urls(vec!["javascript:alert(1)".into()]).is_err());

        let mut many: Vec<String> = (0..220).map(|i| format!("https://example.com/{i}")).collect();
        many.insert(0, "chrome://settings".into());
        let ok = validate_open_urls(many).unwrap();
        assert_eq!(ok.len(), MAX_OPEN_URLS);
        assert_eq!(ok[0], "https://example.com/0");
    }

    #[test]
    fn parse_running_browsers_matches_exact_quoted_names() {
        let sample = r#"
 1) "loginwindow" ASN:0x0-0x3003:
 6) "Google Chrome" ASN:0x0-0x11011:
 9) "Arc" ASN:0x0-0x14014:
12) "Google Chrome Helper" ASN:0x0-0x19019:
"#;
        assert_eq!(
            parse_running_browsers_from_lsappinfo(sample),
            vec!["Google Chrome", "Arc"]
        );
    }

    #[test]
    fn parse_jxa_tabs_json_filters_and_normalizes_tabs() {
        let raw = r#"{
            "window_title": "Research",
            "tabs": [
                {"url": "chrome://newtab", "title": "New Tab", "pinned": false},
                {"url": "http://127.0.0.1:7433/#_", "title": "wzyrm", "pinned": true},
                {"url": "https://figma.com/file/abc", "title": "Design System", "pinned": true},
                {"url": "https://rust-lang.org/", "title": "", "pinned": false}
            ]
        }"#;
        let parsed = parse_jxa_tabs_json(raw, "Brave Browser", "http://127.0.0.1:7433")
            .unwrap()
            .unwrap();
        assert_eq!(parsed.browser, "Brave Browser");
        assert_eq!(parsed.window_title, "Research");
        assert_eq!(parsed.tabs.len(), 2);
        assert_eq!(
            parsed.tabs[0],
            DetectedTab {
                url: "https://figma.com/file/abc".into(),
                title: "Design System".into(),
                pinned: true,
            }
        );
        assert_eq!(parsed.tabs[1].title, "https://rust-lang.org/");
    }

    #[test]
    fn format_automation_error_returns_friendly_macos_guidance() {
        let msg = format_automation_error(
            "Brave Browser",
            "execution error: Not authorized to send Apple events to Brave Browser. (-1743)",
        );
        assert!(msg.contains("System Settings"));
        assert!(msg.contains("Automation"));
        assert!(msg.contains("Brave Browser"));
    }

    #[test]
    fn expand_close_target_urls_includes_raw_and_normalized_forms() {
        let expanded = expand_close_target_urls(vec![
            "https://example.com".into(),
            "https://en.wikipedia.org/wiki/Café".into(),
            "chrome://settings".into(),
        ]);
        assert!(expanded.contains(&"https://example.com".to_string()));
        assert!(expanded.contains(&"https://example.com/".to_string()));
        assert!(expanded.contains(&"https://en.wikipedia.org/wiki/Café".to_string()));
        assert!(expanded.contains(&"https://en.wikipedia.org/wiki/Caf%C3%A9".to_string()));
        assert!(!expanded.iter().any(|u| u.starts_with("chrome://")));
    }
}
