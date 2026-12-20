use std::collections::HashMap;
use std::io::Read;
use std::net::IpAddr;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

use futures_util::stream::{self, StreamExt};
use serde::{Deserialize, Serialize};

pub const MAX_PEER_PROBES: usize = 32;
const CLI_TIMEOUT: Duration = Duration::from_secs(2);
const PEER_CONNECT_TIMEOUT: Duration = Duration::from_millis(700);
const PEER_REQUEST_TIMEOUT: Duration = Duration::from_millis(900);
const PEER_CONCURRENCY: usize = 8;
const MAX_STATUS_STDOUT_BYTES: u64 = 4 * 1024 * 1024;
const MAX_HEALTH_BODY_BYTES: usize = 4096;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct DiscoveredTailscaleHub {
    pub name: String,
    pub host: String,
    pub ip: String,
    pub port: u16,
    pub url: String,
    pub library_id: String,
    pub role: String,
    pub pair_enabled: bool,
    pub transport: String,
    pub tailscale_url: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct TailscalePeer {
    pub host_name: String,
    pub dns_name: String,
    pub tailscale_ips: Vec<String>,
    pub online: bool,
    pub active: bool,
}

#[derive(Debug, Deserialize)]
struct StatusPayload {
    #[serde(rename = "BackendState", default)]
    backend_state: String,
    #[serde(rename = "Self")]
    self_node: Option<SelfNodePayload>,
    #[serde(rename = "Peer", default)]
    peers: HashMap<String, Option<PeerPayload>>,
}

#[derive(Debug, Deserialize)]
struct SelfNodePayload {
    #[serde(rename = "DNSName", default)]
    dns_name: String,
}

#[derive(Debug, Deserialize)]
struct PeerPayload {
    #[serde(rename = "HostName", default)]
    host_name: String,
    #[serde(rename = "DNSName", default)]
    dns_name: String,
    #[serde(rename = "TailscaleIPs", default)]
    tailscale_ips: Vec<String>,
    #[serde(rename = "Online", default)]
    online: bool,
    #[serde(rename = "Active", default)]
    active: bool,
}

#[derive(Debug, Deserialize)]
struct PeerHealthResponse {
    #[serde(default)]
    ok: bool,
    #[serde(default)]
    service: Option<String>,
    #[serde(default)]
    version: Option<String>,
    #[serde(default)]
    library_id: Option<String>,
    #[serde(default)]
    server_role: Option<String>,
    #[serde(default)]
    hub_name: Option<String>,
}

fn is_executable_file(path: &Path) -> bool {
    let Ok(meta) = std::fs::metadata(path) else {
        return false;
    };
    if !meta.is_file() {
        return false;
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        meta.permissions().mode() & 0o111 != 0
    }
    #[cfg(not(unix))]
    {
        true
    }
}

pub fn tailscale_cli_candidates(path_var: Option<&std::ffi::OsStr>) -> Vec<PathBuf> {
    #[cfg(target_os = "windows")]
    let bin_name = "tailscale.exe";
    #[cfg(not(target_os = "windows"))]
    let bin_name = "tailscale";

    let mut candidates = Vec::new();
    if let Some(pv) = path_var {
        for dir in std::env::split_paths(pv) {
            candidates.push(dir.join(bin_name));
        }
    }

    #[cfg(target_os = "macos")]
    {
        candidates.push(PathBuf::from("/usr/local/bin/tailscale"));
        candidates.push(PathBuf::from("/opt/homebrew/bin/tailscale"));
        candidates.push(PathBuf::from(
            "/Applications/Tailscale.app/Contents/MacOS/Tailscale",
        ));
    }
    #[cfg(target_os = "linux")]
    {
        candidates.push(PathBuf::from("/usr/bin/tailscale"));
        candidates.push(PathBuf::from("/usr/local/bin/tailscale"));
    }
    #[cfg(target_os = "windows")]
    {
        candidates.push(PathBuf::from(r"C:\Program Files\Tailscale\tailscale.exe"));
        candidates.push(PathBuf::from(
            r"C:\Program Files (x86)\Tailscale\tailscale.exe",
        ));
    }

    candidates
}

pub fn find_tailscale_cli() -> Option<PathBuf> {
    let path_var = std::env::var_os("PATH");
    tailscale_cli_candidates(path_var.as_deref())
        .into_iter()
        .find(|p| is_executable_file(p))
}

fn normalize_peer_dns(raw: &str) -> String {
    raw.trim().trim_end_matches('.').to_ascii_lowercase()
}

fn is_valid_peer_dns(host: &str) -> bool {
    if host.is_empty() || host.len() > 253 || host.parse::<IpAddr>().is_ok() {
        return false;
    }
    if host == "localhost" || host.ends_with(".localhost") {
        return false;
    }
    if host.starts_with('.') || host.ends_with('.') || host.contains("..") || !host.contains('.') {
        return false;
    }
    host.split('.').all(|label| {
        !label.is_empty()
            && label.len() <= 63
            && !label.starts_with('-')
            && !label.ends_with('-')
            && label
                .bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
    })
}

pub fn parse_tailscale_peers(raw: &[u8]) -> Vec<TailscalePeer> {
    let Ok(payload) = serde_json::from_slice::<StatusPayload>(raw) else {
        return Vec::new();
    };
    if !payload.backend_state.eq_ignore_ascii_case("Running") {
        return Vec::new();
    }
    let self_dns = payload
        .self_node
        .as_ref()
        .map(|s| normalize_peer_dns(&s.dns_name))
        .unwrap_or_default();

    let mut seen = std::collections::HashSet::new();
    let mut peers = Vec::new();
    for entry in payload.peers.into_values().flatten() {
        if !entry.online {
            continue;
        }
        let dns = normalize_peer_dns(&entry.dns_name);
        if !is_valid_peer_dns(&dns) || dns == self_dns || !seen.insert(dns.clone()) {
            continue;
        }
        peers.push(TailscalePeer {
            host_name: entry.host_name.trim().to_string(),
            dns_name: dns,
            tailscale_ips: entry.tailscale_ips,
            online: entry.online,
            active: entry.active,
        });
    }

    peers.sort_by(|a, b| b.active.cmp(&a.active).then_with(|| a.dns_name.cmp(&b.dns_name)));
    peers.truncate(MAX_PEER_PROBES);
    peers
}

fn first_peer_ip(ips: &[String]) -> String {
    for raw in ips {
        if let Ok(IpAddr::V4(v4)) = raw.trim().parse::<IpAddr>() {
            return v4.to_string();
        }
    }
    for raw in ips {
        if let Ok(ip) = raw.trim().parse::<IpAddr>() {
            return ip.to_string();
        }
    }
    String::new()
}

pub fn validate_health_payload(
    raw: &[u8],
    peer: &TailscalePeer,
    base_url: &str,
    exclude_library_id: Option<&str>,
) -> Option<DiscoveredTailscaleHub> {
    let health = serde_json::from_slice::<PeerHealthResponse>(raw).ok()?;
    if !health.ok {
        return None;
    }
    if let Some(svc) = health.service.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
        if svc != "wzyrm" {
            return None;
        }
    }
    let library_id = health.library_id.as_deref()?.trim();
    let version = health.version.as_deref()?.trim();
    if library_id.is_empty() || version.is_empty() {
        return None;
    }
    if exclude_library_id
        .map(str::trim)
        .is_some_and(|ex| !ex.is_empty() && ex == library_id)
    {
        return None;
    }

    let name = health
        .hub_name
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .or_else(|| {
            let h = peer.host_name.trim();
            (!h.is_empty()).then_some(h)
        })
        .or_else(|| peer.dns_name.split('.').next().filter(|s| !s.is_empty()))
        .unwrap_or(&peer.dns_name)
        .to_string();

    let role = health
        .server_role
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .unwrap_or("desktop")
        .to_string();

    let clean_url = base_url.trim_end_matches('/').to_string();
    let port = url::Url::parse(&clean_url)
        .ok()
        .and_then(|u| u.port_or_known_default())
        .unwrap_or(443);

    Some(DiscoveredTailscaleHub {
        name,
        host: peer.dns_name.clone(),
        ip: first_peer_ip(&peer.tailscale_ips),
        port,
        url: clean_url.clone(),
        library_id: library_id.to_string(),
        role,
        pair_enabled: true,
        transport: "tailscale".to_string(),
        tailscale_url: clean_url,
    })
}

async fn run_tailscale_status_cli(cli_path: PathBuf) -> Option<Vec<u8>> {
    tokio::task::spawn_blocking(move || {
        let mut cmd = Command::new(&cli_path);
        cmd.args(["status", "--json"])
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::null());
        #[cfg(target_os = "windows")]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x0800_0000;
            cmd.creation_flags(CREATE_NO_WINDOW);
        }

        let mut child = cmd.spawn().ok()?;
        let stdout = child.stdout.take()?;
        let reader = std::thread::spawn(move || {
            let mut buf = Vec::new();
            let _ = stdout.take(MAX_STATUS_STDOUT_BYTES).read_to_end(&mut buf);
            buf
        });

        let deadline = Instant::now() + CLI_TIMEOUT;
        let exited_ok = loop {
            match child.try_wait() {
                Ok(Some(status)) => break status.success(),
                Ok(None) => {
                    if Instant::now() >= deadline {
                        let _ = child.kill();
                        let _ = child.wait();
                        break false;
                    }
                    std::thread::sleep(Duration::from_millis(20));
                }
                Err(_) => {
                    let _ = child.kill();
                    let _ = child.wait();
                    break false;
                }
            }
        };

        let bytes = reader.join().ok()?;
        if exited_ok && !bytes.is_empty() {
            Some(bytes)
        } else {
            None
        }
    })
    .await
    .ok()
    .flatten()
}

async fn probe_single_peer(
    client: &reqwest::Client,
    peer: TailscalePeer,
    base_url: String,
    exclude_library_id: Option<String>,
    request_timeout: Duration,
) -> Option<DiscoveredTailscaleHub> {
    let clean_base = base_url.trim_end_matches('/');
    let health_url = format!("{clean_base}/api/v1/health");
    let mut resp = client
        .get(&health_url)
        .timeout(request_timeout)
        .send()
        .await
        .ok()?;
    if resp.status() != reqwest::StatusCode::OK {
        return None;
    }
    let mut body = Vec::new();
    while let Ok(Some(chunk)) = resp.chunk().await {
        let remaining = MAX_HEALTH_BODY_BYTES.saturating_sub(body.len());
        if remaining == 0 {
            break;
        }
        let take = chunk.len().min(remaining);
        body.extend_from_slice(&chunk[..take]);
        if body.len() >= MAX_HEALTH_BODY_BYTES {
            break;
        }
    }
    validate_health_payload(&body, &peer, clean_base, exclude_library_id.as_deref())
}

pub async fn probe_peer_targets(
    client: &reqwest::Client,
    targets: Vec<(TailscalePeer, String)>,
    exclude_library_id: Option<&str>,
    request_timeout: Duration,
) -> Vec<DiscoveredTailscaleHub> {
    let exclude = exclude_library_id.map(str::to_string);
    let mut hubs: Vec<DiscoveredTailscaleHub> = stream::iter(targets.into_iter().take(MAX_PEER_PROBES))
        .map(|(peer, base_url)| {
            let client = client.clone();
            let exclude = exclude.clone();
            async move { probe_single_peer(&client, peer, base_url, exclude, request_timeout).await }
        })
        .buffer_unordered(PEER_CONCURRENCY)
        .filter_map(|res| async move { res })
        .collect()
        .await;

    hubs.sort_by(|a, b| {
        a.name
            .to_ascii_lowercase()
            .cmp(&b.name.to_ascii_lowercase())
            .then_with(|| a.url.cmp(&b.url))
    });
    hubs
}

/// Discovers online wzyrm hubs reachable over Tailscale directly via the local Tailscale CLI,
/// even before any local `wzyrmd` daemon has been started. Returns `[]` silently if Tailscale
/// is absent, disconnected, or unreachable.
#[tauri::command]
pub async fn discover_tailscale_hubs(
    exclude_library_id: Option<String>,
) -> Vec<DiscoveredTailscaleHub> {
    let Some(cli) = find_tailscale_cli() else {
        return Vec::new();
    };
    let Some(raw) = run_tailscale_status_cli(cli).await else {
        return Vec::new();
    };
    let peers = parse_tailscale_peers(&raw);
    if peers.is_empty() {
        return Vec::new();
    }
    let Ok(client) = reqwest::Client::builder()
        .user_agent(concat!("wzyrm-desktop/", env!("CARGO_PKG_VERSION")))
        .no_proxy()
        .redirect(reqwest::redirect::Policy::none())
        .connect_timeout(PEER_CONNECT_TIMEOUT)
        .timeout(PEER_REQUEST_TIMEOUT)
        .build()
    else {
        return Vec::new();
    };

    let targets: Vec<(TailscalePeer, String)> = peers
        .into_iter()
        .map(|peer| {
            let url = format!("https://{}", peer.dns_name);
            (peer, url)
        })
        .collect();

    probe_peer_targets(
        &client,
        targets,
        exclude_library_id.as_deref(),
        PEER_REQUEST_TIMEOUT,
    )
    .await
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use tokio::net::TcpListener;

    #[test]
    fn parse_peers_filters_offline_self_invalid_and_caps() {
        let mut peer_entries = Vec::new();
        // Self peer (should be excluded)
        peer_entries.push(
            r#""self": {"HostName":"my-laptop","DNSName":"my-laptop.tail1.ts.net.","TailscaleIPs":["100.64.0.1"],"Online":true,"Active":true}"#.to_string(),
        );
        // Offline peer (should be excluded)
        peer_entries.push(
            r#""offline": {"HostName":"old-pc","DNSName":"old-pc.tail1.ts.net.","TailscaleIPs":["100.64.0.2"],"Online":false,"Active":false}"#.to_string(),
        );
        // Invalid DNS peer (should be excluded)
        peer_entries.push(
            r#""bad": {"HostName":"bad","DNSName":"100.64.0.99","TailscaleIPs":["100.64.0.99"],"Online":true,"Active":true}"#.to_string(),
        );
        // 35 valid online peers -> capped at 32, active sorted first
        for i in 0..35 {
            let active = i == 34;
            peer_entries.push(format!(
                r#""p{i}": {{"HostName":"host-{i:02}","DNSName":"host-{i:02}.tail1.ts.net.","TailscaleIPs":["100.64.1.{i}"],"Online":true,"Active":{active}}}"#
            ));
        }
        let raw = format!(
            r#"{{"BackendState":"Running","Self":{{"DNSName":"my-laptop.tail1.ts.net."}},"Peer":{{{}}}}}"#,
            peer_entries.join(",")
        );

        let peers = parse_tailscale_peers(raw.as_bytes());
        assert_eq!(peers.len(), MAX_PEER_PROBES);
        assert_eq!(peers[0].dns_name, "host-34.tail1.ts.net");
        assert!(peers[0].active);
        assert!(peers.iter().all(|p| p.dns_name != "my-laptop.tail1.ts.net"));
        assert!(peers.iter().all(|p| p.dns_name != "old-pc.tail1.ts.net"));
    }

    #[test]
    fn parse_peers_returns_empty_when_disconnected() {
        let raw = br#"{"BackendState":"Stopped","Self":{"DNSName":"laptop.tail1.ts.net."},"Peer":{"p1":{"HostName":"mini","DNSName":"mini.tail1.ts.net.","Online":true}}}"#;
        assert!(parse_tailscale_peers(raw).is_empty());
        assert!(parse_tailscale_peers(b"not-json").is_empty());
    }

    #[test]
    fn validate_health_checks_service_version_and_self_exclusion() {
        let peer = TailscalePeer {
            host_name: "jeremys-mac-mini".into(),
            dns_name: "jeremys-mac-mini.tail6fb64f.ts.net".into(),
            tailscale_ips: vec!["fd7a:115c:a1e0::1".into(), "100.64.0.10".into()],
            online: true,
            active: true,
        };
        let base = "https://jeremys-mac-mini.tail6fb64f.ts.net";

        // Valid new wzyrm health payload
        let good = br#"{"ok":true,"service":"wzyrm","version":"0.4.13","library_id":"lib-mini","server_role":"desktop","hub_name":"Jeremy's Mac mini"}"#;
        let hub = validate_health_payload(good, &peer, base, Some("lib-self")).expect("expected valid hub");
        assert_eq!(hub.name, "Jeremy's Mac mini");
        assert_eq!(hub.ip, "100.64.0.10");
        assert_eq!(hub.port, 443);
        assert_eq!(hub.transport, "tailscale");
        assert_eq!(hub.tailscale_url, base);
        assert_eq!(hub.library_id, "lib-mini");

        // Self library_id excluded
        assert!(validate_health_payload(good, &peer, base, Some("lib-mini")).is_none());

        // Foreign service rejected
        let foreign = br#"{"ok":true,"service":"grafana","version":"10.0","library_id":"lib-mini"}"#;
        assert!(validate_health_payload(foreign, &peer, base, None).is_none());

        // Missing library_id rejected
        let generic_ok = br#"{"ok":true}"#;
        assert!(validate_health_payload(generic_ok, &peer, base, None).is_none());

        // Legacy wzyrm hub without service field still accepted when ok + library_id + version present
        let legacy = br#"{"ok":true,"version":"0.4.12","library_id":"lib-legacy","server_role":"nas"}"#;
        let legacy_hub = validate_health_payload(legacy, &peer, base, None).expect("legacy wzyrm accepted");
        assert_eq!(legacy_hub.name, "jeremys-mac-mini");
        assert_eq!(legacy_hub.role, "nas");
    }

    async fn spawn_mock_http_server(status_line: &'static str, body: &'static str, delay: Duration) -> String {
        let listener = TcpListener::bind("127.0.0.1:0").await.expect("bind");
        let addr = listener.local_addr().expect("addr");
        tokio::spawn(async move {
            if let Ok((mut sock, _)) = listener.accept().await {
                let mut req_buf = [0u8; 512];
                let _ = sock.read(&mut req_buf).await;
                if !delay.is_zero() {
                    tokio::time::sleep(delay).await;
                }
                let resp = format!(
                    "HTTP/1.1 {status_line}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                    body.len()
                );
                let _ = sock.write_all(resp.as_bytes()).await;
            }
        });
        format!("http://{addr}")
    }

    #[tokio::test]
    async fn probe_peers_parallel_filters_foreign_self_and_slow_peers() {
        let valid_url = spawn_mock_http_server(
            "200 OK",
            r#"{"ok":true,"service":"wzyrm","version":"0.4.13","library_id":"lib-studio","server_role":"desktop","hub_name":"Studio Mac"}"#,
            Duration::ZERO,
        )
        .await;
        let self_url = spawn_mock_http_server(
            "200 OK",
            r#"{"ok":true,"service":"wzyrm","version":"0.4.13","library_id":"lib-self","server_role":"desktop"}"#,
            Duration::ZERO,
        )
        .await;
        let foreign_url = spawn_mock_http_server(
            "200 OK",
            r#"{"ok":true,"service":"other","version":"1.0","library_id":"xyz"}"#,
            Duration::ZERO,
        )
        .await;
        let slow_url = spawn_mock_http_server(
            "200 OK",
            r#"{"ok":true,"service":"wzyrm","version":"0.4.13","library_id":"lib-slow"}"#,
            Duration::from_millis(700),
        )
        .await;

        let mk_peer = |name: &str, dns: &str| TailscalePeer {
            host_name: name.into(),
            dns_name: dns.into(),
            tailscale_ips: vec!["100.64.0.22".into()],
            online: true,
            active: true,
        };

        let client = reqwest::Client::builder()
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .expect("client");

        let hubs = probe_peer_targets(
            &client,
            vec![
                (mk_peer("studio", "studio.tail.ts.net"), valid_url.clone()),
                (mk_peer("self", "self.tail.ts.net"), self_url),
                (mk_peer("foreign", "foreign.tail.ts.net"), foreign_url),
                (mk_peer("slow", "slow.tail.ts.net"), slow_url),
            ],
            Some("lib-self"),
            Duration::from_millis(250),
        )
        .await;

        assert_eq!(hubs.len(), 1);
        assert_eq!(hubs[0].name, "Studio Mac");
        assert_eq!(hubs[0].library_id, "lib-studio");
        assert_eq!(hubs[0].url, valid_url);
        assert_eq!(hubs[0].transport, "tailscale");
    }

    #[tokio::test]
    async fn absent_tailscale_cli_degrades_gracefully() {
        let missing = PathBuf::from("/definitely/does/not/exist/tailscale-binary");
        assert!(run_tailscale_status_cli(missing).await.is_none());
    }

    #[test]
    fn peer_dns_validation_rejects_localhost_and_malformed_labels() {
        let too_long_label = format!("{}.tail1.ts.net", "a".repeat(64));
        for bad in [
            "",
            "localhost",
            "foo.localhost",
            "a.b.localhost",
            "-bad.tail1.ts.net",
            "bad-.tail1.ts.net",
            "ok.-bad.ts.net",
            "ok.bad-.ts.net",
            "bad_name.tail1.ts.net",
            "100.64.0.1",
            "::1",
            "singlelabel",
            ".leading.ts.net",
            "double..dot.ts.net",
            too_long_label.as_str(),
        ] {
            assert!(!is_valid_peer_dns(bad), "expected {bad:?} to be rejected");
        }
        let max_label = format!("{}.tail1.ts.net", "a".repeat(63));
        for good in [
            "jeremys-mac-mini.tail6fb64f.ts.net",
            "a1.b2.ts.net",
            max_label.as_str(),
        ] {
            assert!(is_valid_peer_dns(good), "expected {good:?} to be valid");
        }
    }
}
