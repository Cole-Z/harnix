use serde::{Deserialize, Serialize};
use std::path::PathBuf;
use std::process::{Child, Command};
use std::sync::Mutex;
use std::time::{Duration, Instant};
use tauri::{Manager, RunEvent, State};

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
}

pub struct DaemonState {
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
    Command::new("kill")
        .args(["-0", pid.to_string()])
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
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

fn normalize_http_base(addr: &str) -> String {
    let a = addr.trim().trim_end_matches('/');
    if a.starts_with("http://") || a.starts_with("https://") {
        a.to_string()
    } else {
        format!("http://{a}")
    }
}

fn health_ok(addr: &str, token: &str) -> bool {
    let url = format!("{}/v1/health", normalize_http_base(addr));
    let client = match reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(3))
        .build()
    {
        Ok(c) => c,
        Err(_) => return false,
    };
    client
        .get(&url)
        .header("Authorization", format!("Bearer {}", token))
        .header("Host", "127.0.0.1")
        .send()
        .map(|r| r.status().is_success())
        .unwrap_or(false)
}

fn verify_discovery(d: &DiscoveryFile) -> bool {
    pid_alive(d.pid) && health_ok(&d.addr, &d.token)
}

fn find_harnix_binary() -> Option<PathBuf> {
    which::which("harnix").ok()
}

fn spawn_daemon() -> Result<Child, String> {
    let bin = find_harnix_binary().ok_or_else(|| "harnix not found on PATH".to_string())?;
    Command::new(bin)
        .arg("daemon")
        .spawn()
        .map_err(|e| format!("failed to spawn harnix daemon: {e}"))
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
    DaemonDiscovery {
        addr: normalize_http_base(&d.addr),
        token: d.token,
    }
}

#[tauri::command]
fn daemon_discovery() -> Result<DaemonDiscovery, String> {
    let d = read_discovery().ok_or_else(|| "no ~/.harnix/daemon.json".to_string())?;
    if !verify_discovery(&d) {
        return Err("daemon discovery stale or unhealthy".to_string());
    }
    Ok(discovery_from_file(d))
}

#[tauri::command]
async fn ensure_daemon(state: State<'_, DaemonState>) -> Result<DaemonDiscovery, String> {
    if let Some(d) = read_discovery() {
        if verify_discovery(&d) {
            return Ok(discovery_from_file(d));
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

    Ok(discovery_from_file(d))
}

#[tauri::command]
async fn pick_folder(app: tauri::AppHandle) -> Result<Option<String>, String> {
    use tauri_plugin_dialog::DialogExt;
    let path = app
        .dialog()
        .file()
        .set_title("Choose workspace folder")
        .blocking_pick_folder();
    Ok(path.map(|p| p.to_string()))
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

fn stop_spawned_daemon(state: &DaemonState) {
    if let Ok(mut guard) = state.spawned_child.lock() {
        if let Some(mut child) = guard.take() {
            let _ = child.kill();
            let _ = child.wait();
        }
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
        ])
        .build(tauri::generate_context!())
        .expect("error while building tauri application")
        .run(|app, event| {
            if matches!(event, RunEvent::Exit) {
                if let Some(state) = app.try_state::<DaemonState>() {
                    stop_spawned_daemon(&state);
                }
            }
        });
}