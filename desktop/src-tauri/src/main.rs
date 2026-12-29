//! RAGFlow desktop shell.
//!
//! The shell is a window and a process supervisor, nothing else. All product
//! logic lives in the Go sidecar (the `desktop` build of `ragflow_server.go`),
//! which serves the bundled web frontend on a loopback port and publishes that
//! URL (or a fatal startup error) in a ready file. The shell supervises the
//! sidecar, stops it gracefully when the window closes, and shows an in-window
//! error with a restart button instead of exiting or hanging forever.

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use std::io::{Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::{Arc, Condvar, Mutex, MutexGuard};
use std::time::{Duration, Instant};

use tauri::{Manager, RunEvent, WebviewUrl, WebviewWindowBuilder};

/// How long the shell waits for the engine to publish its UI URL. First run has
/// to migrate the store and start the in-process backends, so this is generous.
const DEFAULT_READY_TIMEOUT: Duration = Duration::from_secs(90);

/// How long a graceful shutdown may run before falling back to SIGKILL. The Go
/// side closes HTTP (30s budget) and then Infinity/S3/backends (30s budget), so
/// 45s covers a slow checkpoint without leaving the window hanging forever.
const DEFAULT_STOP_TIMEOUT: Duration = Duration::from_secs(45);

const MAX_LOG_BYTES_BEFORE_ROTATE: u64 = 20 * 1024 * 1024;
const LOG_TAIL_BYTES: u64 = 16 * 1024;

/// CREATE_NO_WINDOW: start a console-subsystem child without giving it a console
/// window. Windows has no userland equivalent of "run this quietly" for a
/// console binary, so the flag is spelled out here rather than pulled in from a
/// crate for one constant.
#[cfg(windows)]
const CREATE_NO_WINDOW: u32 = 0x0800_0000;

struct Inner {
    child: Option<Child>,
    status: &'static str, // "starting" | "ready" | "failed"
    message: String,
    log_tail: String,
    log_path: PathBuf,
    stopping: bool,
    restart: bool,
    data_dir: PathBuf,
    settings_file: Option<PathBuf>,
    ready_file: PathBuf,
    pid_file: PathBuf,
    initial_url: String,
    ready_timeout: Duration,
    stop_timeout: Duration,
}

struct Shared {
    inner: Mutex<Inner>,
    cv: Condvar,
}

type SharedState = Arc<Shared>;

/// Keeps the OS single-instance lock file alive until process exit.
struct InstanceLock {
    #[allow(dead_code)]
    file: std::fs::File,
}

#[tauri::command]
fn get_engine_status(state: tauri::State<'_, SharedState>) -> serde_json::Value {
    let inner = lock_inner(&state);
    serde_json::json!({
        "status": inner.status,
        "message": inner.message,
        "log_tail": inner.log_tail,
        "log_path": inner.log_path.to_string_lossy(),
    })
}

#[tauri::command]
fn restart_engine(state: tauri::State<'_, SharedState>) -> Result<(), String> {
    let mut inner = lock_inner(&state);
    if inner.stopping {
        return Err("the app is shutting down".to_string());
    }
    inner.restart = true;
    state.cv.notify_all();
    Ok(())
}

#[tauri::command]
fn quit_engine(app: tauri::AppHandle) {
    app.exit(0);
}

fn lock_inner(shared: &Shared) -> MutexGuard<'_, Inner> {
    shared.inner.lock().unwrap_or_else(|e| e.into_inner())
}

fn main() {
    tauri::Builder::default()
        .setup(|app| {
            let instance_lock = acquire_instance_lock(app.handle());
            if instance_lock.is_none() {
                eprintln!("ragflow: another RAGFlow Desktop window is already running");
                app.handle().exit(0);
                return Ok(());
            }
            if let Some(lock) = instance_lock {
                app.manage(lock);
            }

            let settings_file = settings_path(app.handle()).ok();
            if let Some(path) = settings_file.as_deref() {
                if let Err(err) = seed_settings(app.handle(), path) {
                    eprintln!("could not seed {}: {err}", path.display());
                }
            }
            let data_dir = data_dir(app.handle(), settings_file.as_deref())?;
            let ready_file = ready_file(app.handle())?;
            let _ = std::fs::remove_file(&ready_file);

            let log_dir = app.path().app_log_dir()?;
            std::fs::create_dir_all(&log_dir)?;
            let log_path = log_dir.join("engine.log");
            let pid_file = app
                .path()
                .app_cache_dir()
                .map(|d| d.join("sidecar.pid"))
                .unwrap_or_else(|_| log_dir.join("sidecar.pid"));

            // Clean up an orphaned sidecar from a previous shell that was
            // SIGKILLed or crashed: it still holds the data-dir lock.
            stop_orphan_sidecar(&pid_file, &data_dir);

            let window = WebviewWindowBuilder::new(app, "main", WebviewUrl::App("index.html".into()))
                .title("RAGFlow")
                .inner_size(1280.0, 840.0)
                .min_inner_size(960.0, 640.0)
                .build()?;
            let initial_url = window
                .url()
                .map(|u| u.to_string())
                .unwrap_or_else(|_| "tauri://localhost/index.html".to_string());

            let ready_timeout = env_duration("RAGFLOW_DESKTOP_READY_TIMEOUT_SECS", DEFAULT_READY_TIMEOUT);
            let stop_timeout = env_duration("RAGFLOW_DESKTOP_STOP_TIMEOUT_SECS", DEFAULT_STOP_TIMEOUT);

            let shared: SharedState = Arc::new(Shared {
                inner: Mutex::new(Inner {
                    child: None,
                    status: "starting",
                    message: String::new(),
                    log_tail: String::new(),
                    log_path,
                    stopping: false,
                    restart: false,
                    data_dir,
                    settings_file,
                    ready_file,
                    pid_file,
                    initial_url,
                    ready_timeout,
                    stop_timeout,
                }),
                cv: Condvar::new(),
            });
            app.manage(shared.clone());

            let handle = app.handle().clone();
            std::thread::Builder::new()
                .name("ragflow-supervisor".to_string())
                .spawn(move || run_supervisor(shared, handle))
                .expect("spawn supervisor thread");
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            get_engine_status,
            restart_engine,
            quit_engine
        ])
        .build(tauri::generate_context!())
        .expect("build the RAGFlow window")
        .run(|app, event| {
            if matches!(event, RunEvent::ExitRequested { .. } | RunEvent::Exit) {
                handle_exit(app);
            }
        });
}

fn env_duration(key: &str, fallback: Duration) -> Duration {
    if let Ok(raw) = std::env::var(key) {
        if let Ok(secs) = raw.parse::<u64>() {
            if secs > 0 {
                return Duration::from_secs(secs);
            }
        }
    }
    fallback
}

fn acquire_instance_lock(app: &tauri::AppHandle) -> Option<InstanceLock> {
    let dir = app.path().app_cache_dir().ok()?;
    std::fs::create_dir_all(&dir).ok()?;
    let path = dir.join("desktop-shell.lock");
    #[cfg(unix)]
    {
        use std::os::unix::io::AsRawFd;
        let file = std::fs::OpenOptions::new()
            .create(true)
            .read(true)
            .write(true)
            .open(path)
            .ok()?;
        let rc = unsafe { libc::flock(file.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) };
        if rc != 0 {
            return None;
        }
        return Some(InstanceLock { file });
    }
    #[cfg(windows)]
    {
        use std::os::windows::fs::OpenOptionsExt;
        const FILE_SHARE_NONE: u32 = 0;
        let file = std::fs::OpenOptions::new()
            .create(true)
            .read(true)
            .write(true)
            .share_mode(FILE_SHARE_NONE)
            .open(path)
            .ok()?;
        return Some(InstanceLock { file });
    }
}

fn handle_exit(app: &tauri::AppHandle) {
    if let Some(state) = app.try_state::<SharedState>() {
        let (child_opt, ready_file, stop_timeout) = {
            let mut inner = lock_inner(&state);
            inner.stopping = true;
            inner.restart = false;
            state.cv.notify_all();
            (inner.child.take(), inner.ready_file.clone(), inner.stop_timeout)
        };
        if let Some(mut child) = child_opt {
            stop_child_gracefully(&mut child, &ready_file, stop_timeout);
        }
    }
}

/// One long-lived supervisor thread owns spawning and monitoring sidecars.
/// Restarts (manual button after a crash, or a failed first start) are handled
/// inside this loop so two supervisor threads never run at once.
fn run_supervisor(shared: SharedState, app: tauri::AppHandle) {
    let mut first_run = true;
    loop {
        let (data_dir, settings_file, ready_file, log_path) = {
            let mut inner = lock_inner(&shared);
            if inner.stopping {
                return;
            }
            inner.restart = false;
            inner.status = "starting";
            inner.message.clear();
            inner.log_tail.clear();
            (
                inner.data_dir.clone(),
                inner.settings_file.clone(),
                inner.ready_file.clone(),
                inner.log_path.clone(),
            )
        };

        if !first_run {
            show_placeholder(&app);
        }
        first_run = false;
        let _ = std::fs::remove_file(&ready_file);

        let spawned = spawn_sidecar(&app, &data_dir, settings_file.as_deref(), &ready_file);
        let child = match spawned {
            Ok(c) => c,
            Err(err) => {
                mark_failed(&shared, format!("Could not start the RAGFlow engine: {err}"), &log_path);
                show_placeholder(&app);
                wait_for_restart(&shared);
                continue;
            }
        };

        let pid = child.id();
        {
            let mut inner = lock_inner(&shared);
            if let Some(pf) = inner.pid_file.parent() {
                let _ = std::fs::create_dir_all(pf);
            }
            let _ = std::fs::write(&inner.pid_file, pid.to_string());
            inner.child = Some(child);
        }

        let started = Instant::now();
        let mut failure: Option<String> = None;
        let mut manual_restart = false;

        loop {
            let mut immediate_stop: Option<(Child, Duration)> = None;
            {
                let mut inner = lock_inner(&shared);
                if inner.stopping {
                    return;
                }
                if inner.restart {
                    inner.restart = false;
                    manual_restart = true;
                    if let Some(old) = inner.child.take() {
                        immediate_stop = Some((old, Duration::from_secs(15)));
                    }
                } else {
                    if inner.status == "starting" {
                        let ready_val = read_ready_json(&inner.ready_file);
                        let err_msg = ready_val.as_ref().and_then(ready_error_from_value);
                        let ready_url = ready_val.as_ref().and_then(ready_url_from_value);
                        if let Some(err_msg) = err_msg {
                            inner.status = "failed";
                            failure = Some(err_msg);
                        } else if let Some(url) = ready_url {
                            if let Some(window) = app.get_webview_window("main") {
                                let script = format!("window.location.replace({url:?});");
                                if let Err(err) = window.eval(&script) {
                                    inner.status = "failed";
                                    failure = Some(format!("Could not open the app window: {err}"));
                                } else {
                                    inner.status = "ready";
                                }
                            }
                        }
                    }

                    if inner.status != "failed" {
                        let exited = inner
                            .child
                            .as_mut()
                            .and_then(|c| c.try_wait().ok().flatten());
                        if let Some(exit_status) = exited {
                            inner.status = "failed";
                            failure = Some(format!(
                                "The RAGFlow engine exited unexpectedly ({exit_status}). Your data is on disk and a restart is safe to try."
                            ));
                        } else if inner.status == "starting" && started.elapsed() > inner.ready_timeout {
                            inner.status = "failed";
                            failure = Some(format!(
                                "The engine did not report ready within {}s. Check the log below for what it is stuck on.",
                                inner.ready_timeout.as_secs()
                            ));
                        }
                    }

                    if inner.status == "failed" {
                        if let Some(stuck) = inner.child.take() {
                            immediate_stop = Some((stuck, Duration::from_secs(8)));
                        }
                    }
                }
            }

            if let Some((mut child, grace)) = immediate_stop {
                let rpath = lock_inner(&shared).ready_file.clone();
                stop_child_gracefully(&mut child, &rpath, grace);
            }
            if manual_restart || failure.is_some() {
                break;
            }
            std::thread::sleep(Duration::from_millis(300));
        }

        let pid_file = {
            let inner = lock_inner(&shared);
            inner.pid_file.clone()
        };
        let _ = std::fs::remove_file(&pid_file);

        if let Some(msg) = failure {
            mark_failed(&shared, msg, &log_path);
            show_placeholder(&app);
            wait_for_restart(&shared);
            continue;
        }
        if manual_restart {
            continue;
        }
    }
}

fn wait_for_restart(shared: &SharedState) {
    let mut inner = lock_inner(shared);
    while !inner.stopping && !inner.restart {
        let (guard, _) = shared
            .cv
            .wait_timeout(inner, Duration::from_secs(1))
            .unwrap_or_else(|e| e.into_inner());
        inner = guard;
    }
    inner.restart = false;
}

fn mark_failed(shared: &SharedState, message: String, log_path: &Path) {
    let mut inner = lock_inner(shared);
    inner.status = "failed";
    inner.message = message;
    inner.log_tail = read_log_tail(log_path);
    inner.log_path = log_path.to_path_buf();
    shared.cv.notify_all();
}

fn show_placeholder(app: &tauri::AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        let initial = app
            .try_state::<SharedState>()
            .map(|state| lock_inner(&state).initial_url.clone())
            .unwrap_or_default();
        if !initial.is_empty() {
            let script = format!("window.location.replace({initial:?});");
            let _ = window.eval(&script);
        }
    }
}

fn read_ready_json(path: &Path) -> Option<serde_json::Value> {
    let raw = std::fs::read(path).ok()?;
    serde_json::from_slice(&raw).ok()
}

fn ready_error_from_value(value: &serde_json::Value) -> Option<String> {
    let err = value.get("error")?.as_str()?.trim();
    if err.is_empty() {
        None
    } else {
        Some(format!("The engine failed to start: {err}"))
    }
}

fn ready_url_from_value(value: &serde_json::Value) -> Option<String> {
    let url = value.get("url")?.as_str()?.trim();
    if url.starts_with("http://127.0.0.1:") || url.starts_with("http://localhost:") {
        Some(url.to_string())
    } else {
        None
    }
}

fn read_ready_url(path: &Path) -> Option<String> {
    ready_url_from_value(&read_ready_json(path)?)
}

fn read_log_tail(path: &Path) -> String {
    use std::io::Seek;
    let Ok(mut f) = std::fs::File::open(path) else {
        return String::new();
    };
    let len = f.metadata().map(|m| m.len()).unwrap_or(0);
    let start = len.saturating_sub(LOG_TAIL_BYTES);
    if f.seek(std::io::SeekFrom::Start(start)).is_err() {
        return String::new();
    }
    let mut buf = String::new();
    let _ = f.read_to_string(&mut buf);
    if start > 0 {
        if let Some(pos) = buf.find('\n') {
            return buf[pos + 1..].to_string();
        }
    }
    buf
}

/// Gracefully stop a sidecar: ask it to shut down over loopback HTTP (which
/// runs Go's full SIGTERM path: HTTP drain, Infinity checkpoint, Badger and
/// JetStream flush), then SIGTERM as a nudge, and SIGKILL only as a last resort.
fn stop_child_gracefully(child: &mut Child, ready_file: &Path, timeout: Duration) {
    if matches!(child.try_wait(), Ok(Some(_))) {
        let _ = child.wait();
        return;
    }

    if let Some(url) = read_ready_url(ready_file) {
        let _ = request_http_shutdown(&url);
    }

    let deadline = Instant::now() + timeout;
    // Give the HTTP shutdown path a brief window before nudging with SIGTERM;
    // on Windows SIGTERM does not exist, so this block is Unix-only.
    let mut nudged = false;
    while Instant::now() < deadline {
        match child.try_wait() {
            Ok(Some(_)) => {
                let _ = child.wait();
                return;
            }
            Ok(None) => {}
            Err(_) => break,
        }
        if !nudged && deadline.saturating_duration_since(Instant::now()) < timeout.saturating_sub(Duration::from_secs(3)) {
            #[cfg(unix)]
            unsafe {
                libc::kill(child.id() as i32, libc::SIGTERM);
            }
            nudged = true;
        }
        std::thread::sleep(Duration::from_millis(150));
    }
    let _ = child.kill();
    let _ = child.wait();
}

fn request_http_shutdown(url: &str) -> std::io::Result<()> {
    let rest = url.trim_start_matches("http://");
    let authority = rest.split('/').next().unwrap_or(rest);
    let addr: SocketAddr = authority
        .parse()
        .map_err(|_| std::io::Error::new(std::io::ErrorKind::InvalidInput, "invalid loopback authority"))?;
    let mut stream = TcpStream::connect_timeout(&addr, Duration::from_secs(2))?;
    stream.set_write_timeout(Some(Duration::from_secs(2)))?;
    stream.set_read_timeout(Some(Duration::from_secs(2)))?;
    let req = format!(
        "POST /api/v1/system/desktop-shutdown HTTP/1.1\r\nHost: {authority}\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
    );
    stream.write_all(req.as_bytes())?;
    // Read one byte so we know the handler accepted before returning (or close
    // immediately after write; Go delays shutdown cancel by 150ms to flush).
    let mut one = [0u8; 1];
    let _ = stream.read(&mut one);
    Ok(())
}

fn stop_orphan_sidecar(pid_file: &Path, data_dir: &Path) {
    let Ok(raw) = std::fs::read_to_string(pid_file) else {
        return;
    };
    let Ok(pid) = raw.trim().parse::<u32>() else {
        return;
    };
    if pid == 0 || pid == std::process::id() {
        return;
    }
    let dir_str = data_dir.to_string_lossy().to_string();

    #[cfg(unix)]
    {
        // Verify the PID belongs to a ragflow-desktop process for THIS data
        // directory before touching it (PID numbers get reused).
        let out = Command::new("ps")
            .args(["-p", &pid.to_string(), "-o", "command="])
            .output();
        let cmdline = out.map(|o| String::from_utf8_lossy(&o.stdout).into_owned()).unwrap_or_default();
        if !cmdline.contains("ragflow-desktop") || !cmdline.contains(&dir_str) {
            let _ = std::fs::remove_file(pid_file);
            return;
        }
        unsafe { libc::kill(pid as i32, libc::SIGTERM) };
        let deadline = Instant::now() + Duration::from_secs(8);
        while Instant::now() < deadline {
            if unsafe { libc::kill(pid as i32, 0) } != 0 {
                break;
            }
            std::thread::sleep(Duration::from_millis(200));
        }
        if unsafe { libc::kill(pid as i32, 0) } == 0 {
            unsafe { libc::kill(pid as i32, libc::SIGKILL) };
            std::thread::sleep(Duration::from_millis(300));
        }
    }

    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        // CREATE_NO_WINDOW so a GUI-subsystem shell never flashes console
        // windows while querying or terminating the orphaned sidecar.
        let out = Command::new("tasklist")
            .creation_flags(CREATE_NO_WINDOW)
            .args(["/FI", &format!("PID eq {pid}"), "/FO", "CSV", "/NH"])
            .output();
        let text = out.map(|o| String::from_utf8_lossy(&o.stdout).into_owned()).unwrap_or_default();
        if !text.contains("ragflow-desktop") {
            let _ = std::fs::remove_file(pid_file);
            return;
        }
        // Non-force taskkill asks the process to close; follow up with /F only
        // if it has not exited so a healthy engine can still flush first.
        let _ = Command::new("taskkill")
            .creation_flags(CREATE_NO_WINDOW)
            .args(["/PID", &pid.to_string(), "/T"])
            .output();
        std::thread::sleep(Duration::from_secs(5));
        let _ = Command::new("taskkill")
            .creation_flags(CREATE_NO_WINDOW)
            .args(["/PID", &pid.to_string(), "/F", "/T"])
            .output();
    }

    let _ = std::fs::remove_file(pid_file);
}

fn default_data_dir(app: &tauri::AppHandle) -> Result<PathBuf, Box<dyn std::error::Error>> {
    Ok(app.path().home_dir()?.join(".ragflow"))
}

fn settings_path(app: &tauri::AppHandle) -> Result<PathBuf, Box<dyn std::error::Error>> {
    Ok(app
        .path()
        .config_dir()?
        .join("ragflow-desktop")
        .join("settings.json"))
}

fn settings_data_dir(path: &Path) -> Option<PathBuf> {
    let raw = std::fs::read_to_string(path).ok()?;
    let value: serde_json::Value = serde_json::from_str(&raw).ok()?;
    let dir = value.get("data_dir")?.as_str()?.trim();
    if dir.is_empty() {
        return None;
    }
    Some(PathBuf::from(dir))
}

fn write_settings(path: &Path, data_dir: &Path) -> Result<(), Box<dyn std::error::Error>> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent)?;
    }
    let body = serde_json::json!({ "data_dir": data_dir.to_string_lossy() });
    let temp = path.with_extension("json.tmp");
    std::fs::write(&temp, serde_json::to_vec_pretty(&body)?)?;
    rename_settings_atomic(&temp, path, 0)?;
    Ok(())
}

// Retry transient Windows locks (access denied / sharing / lock violation:
// 5, 32, 33) from antivirus or search indexers with 10..60ms linear backoff.
fn rename_settings_atomic(temp: &Path, path: &Path, _attempt: u64) -> std::io::Result<()> {
    match std::fs::rename(temp, path) {
        Ok(()) => Ok(()),
        Err(err) => {
            #[cfg(windows)]
            {
                let transient = matches!(err.raw_os_error(), Some(5 | 32 | 33));
                if transient && _attempt < 5 {
                    std::thread::sleep(std::time::Duration::from_millis(10 * (_attempt + 1)));
                    return rename_settings_atomic(temp, path, _attempt + 1);
                }
                if path.exists() {
                    std::fs::remove_file(path)?;
                    return std::fs::rename(temp, path);
                }
            }
            Err(err)
        }
    }
}

fn seed_settings(app: &tauri::AppHandle, path: &Path) -> Result<(), Box<dyn std::error::Error>> {
    if path.is_file() {
        return Ok(());
    }
    let legacy = app.path().app_local_data_dir()?.join("data");
    let chosen = if legacy.join("metadata.db").is_file() {
        legacy
    } else {
        default_data_dir(app)?
    };
    write_settings(path, &chosen)
}

fn data_dir(
    app: &tauri::AppHandle,
    settings_file: Option<&Path>,
) -> Result<PathBuf, Box<dyn std::error::Error>> {
    if let Ok(dir) = std::env::var("RAGFLOW_DATA_DIR") {
        if !dir.trim().is_empty() {
            return Ok(PathBuf::from(dir));
        }
    }
    if let Some(path) = settings_file {
        if let Some(dir) = settings_data_dir(path) {
            return Ok(dir);
        }
    }
    default_data_dir(app)
}

fn ready_file(app: &tauri::AppHandle) -> Result<PathBuf, Box<dyn std::error::Error>> {
    let dir = app.path().app_cache_dir()?;
    std::fs::create_dir_all(&dir)?;
    Ok(dir.join("ui-ready.json"))
}

/// The sidecar is bundled as a resource next to the shell (`binaries/` inside
/// the macOS bundle's Resources, the resource dir on Windows and Linux).
/// `RAGFLOW_SIDECAR` points the shell at a locally built binary during
/// development.
fn spawn_sidecar(
    app: &tauri::AppHandle,
    data_dir: &Path,
    settings_file: Option<&Path>,
    ready_file: &Path,
) -> Result<Child, Box<dyn std::error::Error>> {
    // Do NOT create data_dir on an unmounted external volume here: the sidecar
    // checks the mount root itself and reports a precise error to ready_file.
    let exe = sidecar_path(app)?;
    let log = app.path().app_log_dir()?;
    std::fs::create_dir_all(&log)?;
    let log_file = log.join("engine.log");
    if let Ok(meta) = std::fs::metadata(&log_file) {
        if meta.len() > MAX_LOG_BYTES_BEFORE_ROTATE {
            let rotated = log.join("engine.log.1");
            let _ = std::fs::remove_file(&rotated);
            let _ = std::fs::rename(&log_file, &rotated);
        }
    }
    let log = std::fs::OpenOptions::new().create(true).append(true).open(&log_file)?;

    let mut command = Command::new(&exe);
    command
        .arg("--ui")
        .arg("--data-dir")
        .arg(data_dir);
    if let Some(path) = settings_file {
        command.arg("--settings-file").arg(path);
    }
    command
        .arg("--ui-ready-file")
        .arg(ready_file)
        .stdin(Stdio::null())
        .stdout(Stdio::from(log.try_clone()?))
        .stderr(Stdio::from(log));

    // Only chdir into data_dir when it already exists; an unmounted volume path
    // must fail in the sidecar's own check (which writes ready_file), not in
    // Rust spawn with an opaque ENOENT.
    if data_dir.is_dir() {
        command.current_dir(data_dir);
    }

    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        command.creation_flags(CREATE_NO_WINDOW);
    }

    let resources = app.path().resource_dir()?;
    for (key, dir) in [
        ("RAGFLOW_DICT_PATH", resources.join("resource")),
        ("RAGFLOW_CONF_DIR", resources.join("conf")),
        ("DEEPDOC_MODEL_DIR", resources.join("deepdoc")),
    ] {
        if dir.is_dir() {
            command.env(key, dir);
        }
    }

    let child = command
        .spawn()
        .map_err(|err| format!("start {}: {err}", exe.display()))?;
    Ok(child)
}

fn sidecar_path(app: &tauri::AppHandle) -> Result<PathBuf, Box<dyn std::error::Error>> {
    if let Ok(path) = std::env::var("RAGFLOW_SIDECAR") {
        if !path.is_empty() {
            return Ok(PathBuf::from(path));
        }
    }
    let resources = app.path().resource_dir()?;
    let names: [&str; 2] = if cfg!(windows) {
        ["binaries/ragflow-desktop.exe", "binaries/ragflow-desktop"]
    } else {
        ["binaries/ragflow-desktop", "binaries/ragflow-desktop.exe"]
    };
    for name in names {
        let candidate = resources.join(name);
        if candidate.is_file() {
            return Ok(candidate);
        }
    }
    Err(format!(
        "the engine binary is missing from {}; rebuild the app, or set RAGFLOW_SIDECAR",
        resources.display()
    )
    .into())
}
