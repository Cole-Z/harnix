use serde::{Deserialize, Serialize};
use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::time::{Duration, Instant};
use tauri::State;

/// Minimum daemon semver the Desktop UI requires. Older healthy daemons from
/// v0.1/v0.2 .dmg installs must be restarted so new routes (trust, Agents OAuth)
/// and migrations run. Keep in sync with cmd/harnix/cli.Version.
const MIN_DAEMON_VERSION: &str = "0.3.0";

#[derive(Debug, Deserialize)]
struct DiscoveryFile {
    pid: i32,
    addr: String,
    token: String,
    #[serde(default)]
    version: Option<String>,
}

#[derive(Clone, Serialize)]
pub struct DaemonDiscovery {
    addr: String,
    token: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    version: Option<String>,
}

pub struct DaemonState {
    /// Held only until healthy; then detached so the daemon outlives the UI.
    spawned_child: Mutex<Option<Child>>,
}

impl Default for DaemonState {
    fn default() -> Self {
        Self {
            spawned_child: Mutex::new(None),
        }
    }
}

fn discovery_path() -> PathBuf {
    dirs::home_dir()
        .expect("home directory")
        .join(".harnix")
        .join("daemon.json")
}

fn read_discovery() -> Option<DiscoveryFile> {
    let raw = std::fs::read_to_string(discovery_path()).ok()?;
    serde_json::from_str(&raw).ok()
}

#[cfg(unix)]
fn pid_alive(pid: i32) -> bool {
    let pid_s = pid.to_string();
    Command::new("kill")
        .args(["-0", &pid_s])
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .status()
        .map(|s| s.success())
        .unwrap_or(false)
}

#[cfg(windows)]
fn pid_alive(pid: i32) -> bool {
    Command::new("tasklist")
        .args(["/FI", &format!("PID eq {}", pid)])
        .output()
        .map(|o| {
            let out = String::from_utf8_lossy(&o.stdout);
            out.contains(&pid.to_string())
        })
        .unwrap_or(false)
}

#[cfg(unix)]
fn stop_daemon_pid(pid: i32) {
    if pid <= 0 || !pid_alive(pid) {
        return;
    }
    let pid_s = pid.to_string();
    let _ = Command::new("kill")
        .args(["-TERM", &pid_s])
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .status();
    let deadline = Instant::now() + Duration::from_secs(5);
    while pid_alive(pid) && Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(100));
    }
    if pid_alive(pid) {
        let _ = Command::new("kill")
            .args(["-KILL", &pid_s])
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status();
    }
}

#[cfg(windows)]
fn stop_daemon_pid(pid: i32) {
    if pid <= 0 {
        return;
    }
    let _ = Command::new("taskkill")
        .args(["/PID", &pid.to_string(), "/F"])
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .status();
}

fn normalize_http_base(addr: &str) -> String {
    let a = addr.trim().trim_end_matches('/');
    if a.starts_with("http://") || a.starts_with("https://") {
        a.to_string()
    } else {
        format!("http://{a}")
    }
}

fn host_is_loopback(host: &str) -> bool {
    let h = host.trim().trim_matches(|c| c == '[' || c == ']');
    h.eq_ignore_ascii_case("localhost")
        || h == "127.0.0.1"
        || h == "::1"
        || h.parse::<std::net::IpAddr>()
            .map(|ip| ip.is_loopback())
            .unwrap_or(false)
}

/// Extract hostname from `host:port`, `[::1]:port`, or `http://host:port/...`.
fn discovery_host(addr: &str) -> Option<String> {
    let mut a = addr.trim();
    if let Some(rest) = a.strip_prefix("http://") {
        a = rest;
    } else if let Some(rest) = a.strip_prefix("https://") {
        a = rest;
    }
    let a = a.split('/').next().unwrap_or(a);
    if let Some(rest) = a.strip_prefix('[') {
        let end = rest.find(']')?;
        return Some(rest[..end].to_string());
    }
    // host:port — split on last ':' only when it looks like IPv4/hostname
    if let Some((host, _port)) = a.rsplit_once(':') {
        if !host.is_empty() && !host.contains(':') {
            return Some(host.to_string());
        }
    }
    Some(a.to_string())
}

fn discovery_addr_loopback(addr: &str) -> bool {
    discovery_host(addr)
        .map(|h| host_is_loopback(&h))
        .unwrap_or(false)
}

#[derive(Debug, Deserialize)]
struct HealthBody {
    #[serde(default)]
    ok: bool,
    #[serde(default)]
    version: Option<String>,
}

fn parse_semver(v: &str) -> Option<(u64, u64, u64)> {
    let cleaned = v.trim().trim_start_matches('v');
    let mut parts = cleaned.split('.');
    let major = parts.next()?.parse().ok()?;
    let minor = parts.next().unwrap_or("0").parse().unwrap_or(0);
    let patch_raw = parts.next().unwrap_or("0");
    let patch = patch_raw
        .split(|c: char| !c.is_ascii_digit())
        .next()
        .unwrap_or("0")
        .parse()
        .unwrap_or(0);
    Some((major, minor, patch))
}

fn version_meets_min(have: &str, min: &str) -> bool {
    let Some(h) = parse_semver(have) else {
        return false;
    };
    let Some(m) = parse_semver(min) else {
        return false;
    };
    h >= m
}

fn health_probe(addr: &str, token: &str) -> Option<HealthBody> {
    if !discovery_addr_loopback(addr) {
        return None;
    }
    let url = format!("{}/v1/health", normalize_http_base(addr));
    let client = reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(3))
        .build()
        .ok()?;
    let res = client
        .get(&url)
        .header("Authorization", format!("Bearer {}", token))
        .header("Host", "127.0.0.1")
        .send()
        .ok()?;
    if !res.status().is_success() {
        return None;
    }
    res.json::<HealthBody>().ok()
}

fn health_ok(addr: &str, token: &str) -> bool {
    health_probe(addr, token).is_some_and(|h| h.ok || h.version.is_some())
}

fn trust_route_ok(addr: &str, token: &str) -> bool {
    // Old daemons may 404 or method-not-allow without a spaces trust sub-route.
    // Probe with a nonsense id; anything other than connection failure / 404-on-parent
    // that indicates the route table lacks /trust is acceptable if we get JSON 404 space.
    if !discovery_addr_loopback(addr) {
        return false;
    }
    let url = format!(
        "{}/v1/spaces/__harnix_probe__/trust",
        normalize_http_base(addr)
    );
    let client = match reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(3))
        .build()
    {
        Ok(c) => c,
        Err(_) => return false,
    };
    let res = match client
        .post(&url)
        .header("Authorization", format!("Bearer {}", token))
        .header("Content-Type", "application/json")
        .header("Host", "127.0.0.1")
        .body(r#"{"trust":"trusted"}"#)
        .send()
    {
        Ok(r) => r,
        Err(_) => return false,
    };
    // 404 space not found / 400 invalid = route exists. 404 bare / 405 = missing route.
    let status = res.status().as_u16();
    if status == 404 {
        let body = res.text().unwrap_or_default();
        return body.contains("space not found") || body.contains("\"error\"");
    }
    status == 400 || status == 200 || status == 401 || status == 403
}

fn discover_version(d: &DiscoveryFile) -> String {
    if let Some(v) = d.version.as_deref().filter(|s| !s.is_empty()) {
        return v.to_string();
    }
    health_probe(&d.addr, &d.token)
        .and_then(|h| h.version)
        .unwrap_or_default()
}

fn verify_discovery(d: &DiscoveryFile) -> bool {
    if !discovery_addr_loopback(&d.addr) || !pid_alive(d.pid) || !health_ok(&d.addr, &d.token) {
        return false;
    }
    let ver = discover_version(d);
    if !version_meets_min(&ver, MIN_DAEMON_VERSION) {
        return false;
    }
    trust_route_ok(&d.addr, &d.token)
}

fn candidate_sidecar_paths() -> Vec<PathBuf> {
    let mut out = Vec::new();
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            // Tauri externalBin copies the sidecar next to the app executable.
            out.push(dir.join("harnix"));
            out.push(dir.join("harnix.exe"));
            // macOS .app/Contents/MacOS → sibling Resources/harnix
            if dir.file_name().and_then(|s| s.to_str()) == Some("MacOS") {
                if let Some(contents) = dir.parent() {
                    out.push(contents.join("Resources").join("harnix"));
                    out.push(contents.join("MacOS").join("harnix"));
                }
            }
        }
    }
    out
}

fn find_harnix_binary() -> Option<PathBuf> {
    for p in candidate_sidecar_paths() {
        if p.is_file() {
            return Some(p);
        }
    }
    which::which("harnix").ok()
}

fn spawn_daemon() -> Result<Child, String> {
    let bin = find_harnix_binary().ok_or_else(|| {
        "harnix not found next to the app binary or on PATH".to_string()
    })?;
    Command::new(&bin)
        .arg("daemon")
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("failed to spawn {}: {e}", bin.display()))
}

fn wait_for_healthy(timeout: Duration) -> Result<DiscoveryFile, String> {
    let start = Instant::now();
    while start.elapsed() < timeout {
        if let Some(d) = read_discovery() {
            if verify_discovery(&d) {
                return Ok(d);
            }
        }
        std::thread::sleep(Duration::from_millis(250));
    }
    Err("daemon did not become healthy within timeout".to_string())
}

fn discovery_from_file(d: DiscoveryFile) -> DaemonDiscovery {
    let version = d.version.clone().filter(|s| !s.is_empty()).or_else(|| {
        health_probe(&d.addr, &d.token).and_then(|h| h.version)
    });
    DaemonDiscovery {
        addr: normalize_http_base(&d.addr),
        token: d.token,
        version,
    }
}

fn retire_stale_daemon(d: &DiscoveryFile) {
    stop_daemon_pid(d.pid);
    // Clear stale discovery so wait_for_healthy does not latch onto the old file.
    if let Ok(raw) = std::fs::read_to_string(discovery_path()) {
        if let Ok(cur) = serde_json::from_str::<DiscoveryFile>(&raw) {
            if cur.pid == d.pid {
                let _ = std::fs::remove_file(discovery_path());
            }
        }
    }
}

#[tauri::command]
fn daemon_discovery() -> Result<DaemonDiscovery, String> {
    let d = read_discovery().ok_or_else(|| "no ~/.harnix/daemon.json".to_string())?;
    if !verify_discovery(&d) {
        return Err("daemon discovery stale, outdated, or unhealthy".to_string());
    }
    Ok(discovery_from_file(d))
}

#[tauri::command]
async fn ensure_daemon(state: State<'_, DaemonState>) -> Result<DaemonDiscovery, String> {
    if let Some(d) = read_discovery() {
        if verify_discovery(&d) {
            return Ok(discovery_from_file(d));
        }
        // Healthy-but-outdated (or half-dead) daemon from an older .dmg — replace it.
        if pid_alive(d.pid) {
            retire_stale_daemon(&d);
        }
    }

    let child = spawn_daemon()?;
    {
        let mut guard = state.spawned_child.lock().map_err(|e| e.to_string())?;
        *guard = Some(child);
    }

    let d = tokio::task::spawn_blocking(|| wait_for_healthy(Duration::from_secs(45)))
        .await
        .map_err(|e| e.to_string())??;

    // Detach: forget the Child handle so Drop does not kill the persistent daemon.
    if let Ok(mut guard) = state.spawned_child.lock() {
        if let Some(child) = guard.take() {
            std::mem::forget(child);
        }
    }

    Ok(discovery_from_file(d))
}

fn normalize_picked_folder(raw: String) -> String {
    let s = raw.trim().to_string();
    if let Some(rest) = s.strip_prefix("file://") {
        // file:///Users/... or file://localhost/Users/...
        if rest.starts_with('/') {
            return rest.to_string();
        }
        if let Some(idx) = rest.find('/') {
            return rest[idx..].to_string();
        }
    }
    s
}

#[tauri::command]
async fn pick_folder(app: tauri::AppHandle) -> Result<Option<String>, String> {
    use tauri_plugin_dialog::DialogExt;
    let path = app
        .dialog()
        .file()
        .set_title("Choose workspace folder")
        .blocking_pick_folder();
    Ok(path.map(|p| normalize_picked_folder(p.to_string())))
}

#[tauri::command]
async fn notify(app: tauri::AppHandle, title: String, body: String) -> Result<(), String> {
    use tauri_plugin_notification::NotificationExt;
    app.notification()
        .builder()
        .title(title)
        .body(body)
        .show()
        .map_err(|e| e.to_string())
}

/// Opens an interactive OS terminal for the vendor CLI login.
/// Harnix never captures stdout/stderr or credentials from this process.
#[tauri::command]
fn open_login_terminal(argv: Vec<String>) -> Result<(), String> {
    if argv.is_empty() {
        return Err("empty login argv".into());
    }
    let bin = &argv[0];
    // Only allow absolute paths returned by the daemon LookPath.
    let p = std::path::Path::new(bin);
    if !p.is_absolute() {
        return Err("login binary must be an absolute path".into());
    }
    if bin.contains('\n') || bin.contains('\r') || bin.contains('\0') {
        return Err("invalid binary path".into());
    }
    for a in &argv {
        if a.contains('\0') {
            return Err("invalid argv".into());
        }
    }

    #[cfg(target_os = "macos")]
    {
        let escaped: Vec<String> = argv
            .iter()
            .map(|a| format!("'{}'", a.replace('\'', "'\\''")))
            .collect();
        let cmd = escaped.join(" ");
        let script = format!("tell application \"Terminal\" to do script \"{}\"", cmd.replace('\\', "\\\\").replace('"', "\\\""));
        let status = Command::new("osascript")
            .arg("-e")
            .arg(script)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status()
            .map_err(|e| e.to_string())?;
        if !status.success() {
            return Err("failed to open Terminal.app".into());
        }
        return Ok(());
    }

    #[cfg(target_os = "windows")]
    {
        let mut args = vec!["/C".to_string(), "start".to_string(), "Harnix Login".to_string()];
        args.extend(argv);
        Command::new("cmd")
            .args(&args)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .map_err(|e| e.to_string())?;
        return Ok(());
    }

    #[cfg(not(any(target_os = "macos", target_os = "windows")))]
    {
        let terminals = [
            ("x-terminal-emulator", vec!["-e"]),
            ("gnome-terminal", vec!["--"]),
            ("konsole", vec!["-e"]),
            ("xfce4-terminal", vec!["-e"]),
            ("alacritty", vec!["-e"]),
            ("kitty", vec!["-e"]),
        ];
        for (term, prefix) in terminals {
            let mut cmd = Command::new(term);
            for p in &prefix {
                cmd.arg(p);
            }
            for a in &argv {
                cmd.arg(a);
            }
            cmd.stdout(Stdio::null()).stderr(Stdio::null());
            if cmd.spawn().is_ok() {
                return Ok(());
            }
        }
        // Last resort: detach without a TTY (user may still complete device flows).
        Command::new(&argv[0])
            .args(&argv[1..])
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .stdin(Stdio::null())
            .spawn()
            .map_err(|e| format!("could not open terminal or spawn login: {e}"))?;
        Ok(())
    }
}

#[cfg(test)]
mod version_tests {
    use super::{parse_semver, version_meets_min};

    #[test]
    fn semver_compare() {
        assert!(version_meets_min("0.3.0", "0.3.0"));
        assert!(version_meets_min("0.3.1", "0.3.0"));
        assert!(version_meets_min("1.0.0", "0.3.0"));
        assert!(!version_meets_min("0.2.0", "0.3.0"));
        assert!(!version_meets_min("", "0.3.0"));
        assert_eq!(parse_semver("v0.3.0-rc.1"), Some((0, 3, 0)));
    }
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_notification::init())
        .manage(DaemonState::default())
        .invoke_handler(tauri::generate_handler![
            pick_folder,
            notify,
            daemon_discovery,
            ensure_daemon,
            open_login_terminal,
        ])
        // No Exit kill — daemon stays persistent with valid daemon.json.
        .run(tauri::generate_context!())
        .expect("error while running tauri application");
}
