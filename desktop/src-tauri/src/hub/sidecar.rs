use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

use serde::Deserialize;

use super::{extract_listen_addr, is_loopback_url, probe_hub_health, HealthResponse, HubConfig};

#[cfg(target_os = "linux")]
mod linux;
#[cfg(target_os = "linux")]
use linux::Process;
#[cfg(target_os = "macos")]
mod macos;
#[cfg(target_os = "macos")]
use macos::Process;

#[cfg(target_os = "macos")]
const LSOF: &str = "/usr/sbin/lsof";
#[cfg(target_os = "linux")]
const LSOF: &str = "/usr/bin/lsof";

#[derive(Deserialize)]
struct DesktopProbe {
    version: String,
    server_role: String,
    db_path: PathBuf,
}

fn bundled_binary(binary: &Path) -> bool {
    let Ok(exe) = std::env::current_exe() else {
        return false;
    };
    let Some(dir) = exe.parent() else {
        return false;
    };
    #[cfg(target_os = "macos")]
    if !dir.ends_with("Contents/MacOS") {
        return false;
    }
    [dir.join("wzyrmd"), dir.join("../Resources/wzyrmd")]
        .iter()
        .any(|path| {
            path.is_file() && !path.is_symlink() && path.canonicalize().is_ok_and(|p| p == binary)
        })
}

// All commands have bounded, small output. Missing tools or a failed probe leave the listener alone.
fn output(cmd: &mut Command) -> Option<String> {
    let mut child = cmd
        .env("LC_ALL", "C")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .ok()?;
    let deadline = Instant::now() + Duration::from_millis(1500);
    while child.try_wait().ok()?.is_none() {
        if Instant::now() >= deadline {
            let _ = child.kill();
            let _ = child.wait();
            return None;
        }
        std::thread::sleep(Duration::from_millis(10));
    }
    let result = child.wait_with_output().ok()?;
    if !result.status.success() {
        return None;
    }
    String::from_utf8(result.stdout).ok()
}

fn unique_field(data: &str, field: char) -> Option<&str> {
    let mut values = data.lines().filter_map(|line| line.strip_prefix(field));
    let value = values.next()?;
    values.next().is_none().then_some(value)
}

fn orphan_identity(data: &str, listen: &str, uid: u32) -> Option<(i32, i32)> {
    let pid = unique_field(data, 'p')?.parse::<i32>().ok()?;
    let group = unique_field(data, 'g')?.parse::<i32>().ok()?;
    (pid > 1
        && group > 1
        && group != pid
        && unique_field(data, 'R')? == "1"
        && unique_field(data, 'c')? == "wzyrmd"
        && unique_field(data, 'u')?.parse::<u32>().ok()? == uid
        && unique_field(data, 'n')? == listen)
        .then_some((pid, group))
}

fn listener(listen: &str) -> Option<i32> {
    let data = output(Command::new(LSOF).args([
        "-nP",
        "-a",
        &format!("-iTCP@{listen}"),
        "-sTCP:LISTEN",
        "-FpcuRgn",
    ]))?;
    let (pid, group) = orphan_identity(&data, listen, unsafe { libc::geteuid() })?;
    // A live process group leader may still supervise this daemon.
    if unsafe { libc::getpgid(group) } >= 0
        || std::io::Error::last_os_error().raw_os_error() != Some(libc::ESRCH)
    {
        return None;
    }
    Some(pid)
}

fn launch_matches(files: &str, log: &Path, executable: &Path, bundled: &Path) -> bool {
    let mut descriptors = std::collections::HashMap::new();
    let mut current = None;
    for line in files.lines() {
        if let Some(fd) = line.strip_prefix('f') {
            current = Some(fd);
        } else if let Some(name) = line.strip_prefix('n') {
            let Some(fd) = current.take() else {
                return false;
            };
            if descriptors.insert(fd, Path::new(name)).is_some() {
                return false;
            }
        }
    }
    // Old desktop launches used null stdin and sent both output streams to our app log.
    if descriptors.get("0") != Some(&Path::new("/dev/null"))
        || descriptors.get("1") != Some(&log)
        || descriptors.get("2") != Some(&log)
    {
        return false;
    }
    executable == bundled
        || descriptors.get("cwd").is_some_and(|cwd| {
            cwd.ends_with("desktop/src-tauri")
                && cwd
                    .ancestors()
                    .nth(2)
                    .is_some_and(|root| root.join("bin/wzyrmd") == executable)
        })
}

struct Orphan {
    pid: i32,
    process: Process,
    executable: PathBuf,
}

fn identify(binary: &Path, log: &Path, listen: &str) -> Option<Orphan> {
    if !bundled_binary(binary) {
        return None;
    }
    let pid = listener(listen)?;
    let mut process = Process::open(pid)?;
    let executable = process.path()?;
    let id = pid.to_string();
    let files =
        output(Command::new(LSOF).args(["-nP", "-a", "-p", &id, "-d", "cwd,0,1,2", "-Ffn"]))?;
    if !launch_matches(&files, log, &executable, binary) {
        return None;
    }
    let args = output(Command::new("/bin/ps").args(["-ww", "-p", &id, "-o", "command="]))?;
    if args.trim_end() != format!("{} --listen {listen}", executable.to_str()?) {
        return None;
    }

    // A standalone daemon also defaults to role "desktop". Prove that the replacement
    // will use the same database before requesting shutdown, without opening SQLite.
    let probe: DesktopProbe =
        serde_json::from_str(&output(Command::new(binary).arg("--desktop-probe"))?).ok()?;
    if probe.server_role != "desktop"
        || probe.version != env!("CARGO_PKG_VERSION")
        || !probe.db_path.is_absolute()
    {
        return None;
    }
    let db = probe.db_path.canonicalize().ok()?;
    let opened = output(
        Command::new(LSOF)
            .args(["-nP", "-a", "-p", &id, "-Fpn", "--"])
            .arg(&db),
    )?;
    let name = db.to_str()?;
    if unique_field(&opened, 'p')? != id
        || !opened
            .lines()
            .any(|line| line.strip_prefix('n') == Some(name))
    {
        return None;
    }
    Some(Orphan {
        pid,
        process,
        executable,
    })
}

pub(super) async fn stop_stale_orphan(
    client: &reqwest::Client,
    url: &str,
    config: &HubConfig,
    health: &HealthResponse,
    binary: Option<&Path>,
    log: Option<&Path>,
) -> Result<bool, String> {
    let saved_id = config
        .library_id
        .as_deref()
        .filter(|_| is_loopback_url(&config.url));
    if !health.upgrade_candidate(url, saved_id, env!("CARGO_PKG_VERSION")) {
        return Ok(false);
    }
    let (Some(binary), Some(log), Some(listen)) = (binary, log, extract_listen_addr(url)) else {
        return Ok(false);
    };
    let (binary, log, addr) = (binary.to_owned(), log.to_owned(), listen.clone());
    let Some(mut old) = tokio::task::spawn_blocking(move || identify(&binary, &log, &addr))
        .await
        .ok()
        .flatten()
    else {
        return Ok(false);
    };

    if !matches!(probe_hub_health(client, url).await, Ok(Some(current)) if &current == health) {
        return Ok(false);
    }
    let current = tokio::task::spawn_blocking(move || listener(&listen))
        .await
        .ok()
        .flatten();
    if current != Some(old.pid)
        || old.process.path() != Some(old.executable)
        || !old.process.terminate()
    {
        return Ok(false);
    }
    let deadline = Instant::now() + Duration::from_secs(12);
    while !old.process.exited() {
        if Instant::now() >= deadline {
            return Err("The older hub is still stopping. Try connecting again shortly.".into());
        }
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;

    const ADDRESS: &str = "127.0.0.1:12345";
    const LISTENER: &str = "p101\ng95\nR1\ncwzyrmd\nu501\nf10\nn127.0.0.1:12345\n";

    #[test]
    fn require_one_exact_loopback_listener_owned_by_this_user_and_no_live_parent() {
        let check = |data: &str| orphan_identity(data, ADDRESS, 501);
        assert_eq!(check(LISTENER), Some((101, 95)));
        for (field, other) in [
            ("p101", "p1"),
            ("g95", "g101"),
            ("g95", ""),
            ("R1", "R95"),
            ("R1", ""),
            ("u501", "u502"),
            ("cwzyrmd", "cother"),
            ("127.0.0.1", "*"),
            ("12345", "12346"),
        ] {
            assert_eq!(check(&LISTENER.replace(field, other)), None);
        }
        assert_eq!(check(&LISTENER.repeat(2)), None);
        assert_eq!(check(&format!("{LISTENER}f12\nn{ADDRESS}\n")), None);
    }

    #[test]
    fn reject_standalone_daemons_even_if_their_health_reports_desktop() {
        let log = Path::new("/logs/wzyrmd.log");
        let bundled = Path::new("/wzyrm.app/Contents/MacOS/wzyrmd");
        let files = "p101\nfcwd\nn/repo/desktop/src-tauri\nf0\nn/dev/null\nf1\nn/logs/wzyrmd.log\nf2\nn/logs/wzyrmd.log\n";
        let launched = |record: &str, binary: &Path| launch_matches(record, log, binary, bundled);
        assert!(launched(files, bundled));
        assert!(launched(files, Path::new("/repo/bin/wzyrmd")));
        assert!(!launched(files, Path::new("/usr/local/bin/wzyrmd")));
        assert!(!launched(
            &files.replace("/repo", "/elsewhere"),
            Path::new("/repo/bin/wzyrmd")
        ));
        assert!(!launched(&files.replace("/dev/null", "/dev/tty"), bundled));
        assert!(!launched(&files.replacen("/logs", "/other", 1), bundled));
        assert!(!launched(&files.replace("f2", "f3"), bundled));
        assert!(!bundled_binary(Path::new("/usr/local/bin/wzyrmd")));
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn audit_token_stays_bound_to_our_test_child() {
        use std::os::unix::process::ExitStatusExt;

        let mut child = Command::new("/bin/cat")
            .stdin(Stdio::piped())
            .spawn()
            .unwrap();
        let mut process = Process::open(child.id() as i32).unwrap();
        assert_eq!(process.path().as_deref(), Some(Path::new("/bin/cat")));
        assert!(process.terminate());
        drop(child.stdin.take());
        assert_eq!(child.wait().unwrap().signal(), Some(libc::SIGTERM));
        assert!(process.exited());
        assert!(!process.terminate());
    }
}
