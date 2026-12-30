//! RAGFlow desktop shell.
//!
//! The shell is a window, a tray menu and a launcher for the Go backend
//! (`ragflow-desktop` built with the `desktop` tag). The backend is a daemon:
//! closing the UI window (or hiding it with Cmd+Q) only hides the window while
//! the daemon keeps serving loopback HTTP, background indexing and watchers.
//! Reopening the window or relaunching the app attaches to the already-running
//! backend via its published `daemon.json` (or legacy `ui-ready.json`) instead
//! of killing and respawning it. Only an explicit "Quit and Stop Backend" or
//! "Restart Backend" action stops or replaces the daemon.

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use std::io::{Read, Write};
use std::net::{TcpStream, ToSocketAddrs};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::{Arc, Condvar, Mutex, MutexGuard};
use std::time::{Duration, Instant};

use tauri::menu::{MenuBuilder, MenuItemBuilder};
use tauri::tray::TrayIconBuilder;
use tauri::{Manager, RunEvent, WebviewUrl, WebviewWindowBuilder, WindowEvent};

/// How long the shell waits for the engine to publish its UI URL. First run has
/// to migrate the store and start the in-process backends, so this is generous.
const DEFAULT_READY_TIMEOUT: Duration = Duration::from_secs(90);

/// How long a graceful shutdown may run before falling back to a forced kill.
const DEFAULT_STOP_TIMEOUT: Duration = Duration::from_secs(45);

const MAX_LOG_BYTES_BEFORE_ROTATE: u64 = 20 * 1024 * 1024;
const LOG_TAIL_BYTES: u64 = 16 * 1024;
const PING_PATH: &str = "/api/v1/system/ping";

/// CREATE_NO_WINDOW: start a console-subsystem child without giving it a console
/// window. Windows has no userland equivalent of "run this quietly" for a
/// console binary, so the flag is spelled out here rather than pulled in from a
/// crate for one constant.
#[cfg(windows)]
const CREATE_NO_WINDOW: u32 = 0x0800_0000;
#[cfg(windows)]
const CREATE_NEW_PROCESS_GROUP: u32 = 0x0000_0200;
#[cfg(windows)]
const CREATE_BREAKAWAY_FROM_JOB: u32 = 0x0100_0000;

struct Inner {
    child: Option<Child>,
    status: &'static str, // "starting" | "ready" | "failed"
    message: String,
    log_tail: String,
    log_path: PathBuf,
    stopping: bool,
    restart: bool,
    stop_backend_on_exit: bool,
    attached: bool,
    ui_url: Option<String>,
    backend_pid: Option<u32>,
    data_dir: PathBuf,
    settings_file: Option<PathBuf>,
    ready_file: PathBuf,
    daemon_file: PathBuf,
    pid_file: PathBuf,
    show_request_file: PathBuf,
    show_request_seen: String,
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
        "attached": inner.attached,
        "ui_url": inner.ui_url,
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

/// Error-page Quit button: stop the backend and exit the shell.
#[tauri::command]
fn quit_engine(app: tauri::AppHandle) {
    request_quit_and_stop(app);
}

fn lock_inner(shared: &Shared) -> MutexGuard<'_, Inner> {
    shared.inner.lock().unwrap_or_else(|e| e.into_inner())
}

fn main() {
    tauri::Builder::default()
        .setup(|app| {
            let instance_lock = acquire_instance_lock(app.handle());
            if instance_lock.is_none() {
                // Another shell window owns the lock (possibly hidden). Ask it
                // to show its window via a tiny request file, then exit.
                if let Ok(cache_dir) = app.path().app_cache_dir() {
                    let _ = std::fs::create_dir_all(&cache_dir);
                    let token = format!("{}", unix_millis());
                    let _ = std::fs::write(cache_dir.join("show-window.request"), token);
                }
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
            // Do not delete daemon_file or ready_file here: an already-running
            // daemon still points to them and the attach probe needs to read them.
            let daemon_file = daemon_runtime_file(app.handle(), settings_file.as_deref());

            let log_dir = app.path().app_log_dir()?;
            std::fs::create_dir_all(&log_dir)?;
            let log_path = log_dir.join("engine.log");
            let cache_dir = app
                .path()
                .app_cache_dir()
                .unwrap_or_else(|_| log_dir.clone());
            let pid_file = cache_dir.join("sidecar.pid");
            let show_request_file = cache_dir.join("show-window.request");

            let window =
                WebviewWindowBuilder::new(app, "main", WebviewUrl::App("index.html".into()))
                    .title("RAGFlow")
                    .inner_size(1280.0, 840.0)
                    .min_inner_size(960.0, 640.0)
                    .build()?;
            let initial_url = window
                .url()
                .map(|u| u.to_string())
                .unwrap_or_else(|_| "tauri://localhost/index.html".to_string());

            let ready_timeout =
                env_duration("RAGFLOW_DESKTOP_READY_TIMEOUT_SECS", DEFAULT_READY_TIMEOUT);
            let stop_timeout =
                env_duration("RAGFLOW_DESKTOP_STOP_TIMEOUT_SECS", DEFAULT_STOP_TIMEOUT);

            let shared: SharedState = Arc::new(Shared {
                inner: Mutex::new(Inner {
                    child: None,
                    status: "starting",
                    message: String::new(),
                    log_tail: String::new(),
                    log_path,
                    stopping: false,
                    restart: false,
                    stop_backend_on_exit: false,
                    attached: false,
                    ui_url: None,
                    backend_pid: None,
                    data_dir,
                    settings_file,
                    ready_file,
                    daemon_file,
                    pid_file,
                    show_request_seen: read_small_text(&show_request_file),
                    show_request_file,
                    initial_url,
                    ready_timeout,
                    stop_timeout,
                }),
                cv: Condvar::new(),
            });
            app.manage(shared.clone());

            if let Err(err) = setup_tray(app.handle()) {
                eprintln!("ragflow: could not create tray icon: {err}");
            }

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
        .run(|app, event| match event {
            RunEvent::WindowEvent {
                label,
                event: WindowEvent::CloseRequested { api, .. },
                ..
            } if label == "main" => {
                // Closing the UI window never closes the backend daemon.
                api.prevent_close();
                if let Some(window) = app.get_webview_window("main") {
                    let _ = window.hide();
                }
            }
            RunEvent::ExitRequested { api, .. } => {
                let keep_running = match app.try_state::<SharedState>() {
                    Some(state) => {
                        let inner = lock_inner(&state);
                        !inner.stopping && !inner.stop_backend_on_exit
                    }
                    None => false,
                };
                if keep_running {
                    // Cmd+Q / Dock Quit while the shell is alive: hide the UI and
                    // keep the tray icon and the backend daemon running.
                    api.prevent_exit();
                    if let Some(window) = app.get_webview_window("main") {
                        let _ = window.hide();
                    }
                }
            }
            RunEvent::Exit => {
                handle_exit(app);
            }
            #[cfg(target_os = "macos")]
            RunEvent::Reopen { .. } => {
                show_main_window(app);
            }
            _ => {}
        });
}

fn unix_millis() -> u128 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_millis())
        .unwrap_or(0)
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

fn setup_tray(app: &tauri::AppHandle) -> tauri::Result<()> {
    let open_item = MenuItemBuilder::with_id("tray-open", "Open RAGFlow").build(app)?;
    let restart_item = MenuItemBuilder::with_id("tray-restart", "Restart Backend").build(app)?;
    let quit_shell_item =
        MenuItemBuilder::with_id("tray-quit-shell", "Exit Shell Only (Keep Backend Running)")
            .build(app)?;
    let quit_stop_item =
        MenuItemBuilder::with_id("tray-quit-stop", "Quit and Stop Backend").build(app)?;
    let menu = MenuBuilder::new(app)
        .item(&open_item)
        .item(&restart_item)
        .separator()
        .item(&quit_shell_item)
        .item(&quit_stop_item)
        .build()?;

    let mut builder = TrayIconBuilder::with_id("main-tray")
        .menu(&menu)
        .show_menu_on_left_click(true)
        .tooltip("RAGFlow (background daemon)");
    if let Some(icon) = app.default_window_icon() {
        builder = builder.icon(icon.clone());
    }
    #[cfg(target_os = "macos")]
    {
        builder = builder.icon_as_template(true);
    }
    let tray = builder
        .on_menu_event(|app, event| match event.id.0.as_str() {
            "tray-open" => {
                show_main_window(app);
            }
            "tray-restart" => {
                if let Some(state) = app.try_state::<SharedState>() {
                    let mut inner = lock_inner(&state);
                    if !inner.stopping {
                        inner.restart = true;
                        state.cv.notify_all();
                    }
                }
                show_main_window(app);
            }
            "tray-quit-shell" => {
                request_exit_shell_only(app.clone());
            }
            "tray-quit-stop" => {
                request_quit_and_stop(app.clone());
            }
            _ => {}
        })
        .build(app)?;
    app.manage(tray);
    Ok(())
}

fn request_exit_shell_only(app: tauri::AppHandle) {
    {
        let state: tauri::State<'_, SharedState> = app.state::<SharedState>();
        let mut inner = lock_inner(&state);
        inner.stopping = true;
        inner.restart = false;
        inner.stop_backend_on_exit = false;
        state.cv.notify_all();
    }
    app.exit(0);
}

/// Gracefully stop the daemon off the UI thread, then exit the shell.
fn request_quit_and_stop(app: tauri::AppHandle) {
    {
        let state: tauri::State<'_, SharedState> = app.state::<SharedState>();
        let mut inner = lock_inner(&state);
        if inner.stop_backend_on_exit {
            return;
        }
        inner.stopping = true;
        inner.restart = false;
        inner.stop_backend_on_exit = true;
        state.cv.notify_all();
    }
    std::thread::spawn(move || {
        let (child_opt, ui_url, pid, ready_file, timeout) = {
            let state: tauri::State<'_, SharedState> = app.state::<SharedState>();
            let mut inner = lock_inner(&state);
            (
                inner.child.take(),
                inner.ui_url.take(),
                inner.backend_pid.take(),
                inner.ready_file.clone(),
                inner.stop_timeout,
            )
        };
        stop_daemon_process(child_opt, ui_url, &ready_file, pid, timeout);
        app.exit(0);
    });
}

/// Shell process exit: only stops the backend when explicitly requested
/// (`stop_backend_on_exit`); otherwise the detached daemon keeps running.
fn handle_exit(app: &tauri::AppHandle) {
    if let Some(state) = app.try_state::<SharedState>() {
        let (stop_backend, child_opt, ui_url, pid, ready_file, stop_timeout) = {
            let mut inner = lock_inner(&state);
            inner.stopping = true;
            inner.restart = false;
            state.cv.notify_all();
            (
                inner.stop_backend_on_exit,
                inner.child.take(),
                inner.ui_url.take(),
                inner.backend_pid,
                inner.ready_file.clone(),
                inner.stop_timeout,
            )
        };
        if stop_backend {
            stop_daemon_process(child_opt, ui_url, &ready_file, pid, stop_timeout);
        }
    }
}

fn show_main_window(app: &tauri::AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.show();
        let _ = window.unminimize();
        let _ = window.set_focus();
    }
}

fn check_show_request(shared: &SharedState, app: &tauri::AppHandle) {
    let (path, current) = {
        let inner = lock_inner(shared);
        (
            inner.show_request_file.clone(),
            inner.show_request_seen.clone(),
        )
    };
    let raw = read_small_text(&path);
    if raw.is_empty() || raw == current {
        return;
    }
    {
        let mut inner = lock_inner(shared);
        inner.show_request_seen = raw;
    }
    show_main_window(app);
}

fn read_small_text(path: &Path) -> String {
    std::fs::read_to_string(path)
        .map(|s| s.trim().to_string())
        .unwrap_or_default()
}

enum ExistingBackend {
    Attached {
        ui_url: String,
        pid: u32,
    },
    RestartDifferentDataDir {
        ui_url: String,
        pid: u32,
    },
    SpawnFresh,
    Unresponsive {
        pid: u32,
        ui_url: Option<String>,
        waited: Duration,
    },
    Aborted,
}

/// Looks for a daemon already serving this data directory and waits briefly
/// for one that is still booting, instead of killing it or starting a second.
/// `daemon.json` only appears once the backend is serving; before that, a
/// backend spawned by an earlier shell is tracked through `sidecar.pid` (which
/// the spawning shell writes immediately after spawn) and `ui-ready.json`.
fn find_existing_backend(shared: &SharedState, app: &tauri::AppHandle) -> ExistingBackend {
    let (daemon_file, pid_file, ready_file, data_dir, ready_timeout, stopping_check) = {
        let inner = lock_inner(shared);
        (
            inner.daemon_file.clone(),
            inner.pid_file.clone(),
            inner.ready_file.clone(),
            inner.data_dir.clone(),
            inner.ready_timeout,
            inner.stopping,
        )
    };
    if stopping_check {
        return ExistingBackend::Aborted;
    }

    let deadline = Instant::now() + ready_timeout;
    loop {
        {
            let inner = lock_inner(shared);
            if inner.stopping {
                return ExistingBackend::Aborted;
            }
        }
        check_show_request(shared, app);

        // (pid, best-known ui_url) of a live backend that has not answered ping.
        let mut starting: Option<(u32, Option<String>)> = None;
        let mut live_daemon: Option<DaemonCandidate> = None;
        match read_daemon_candidate(&daemon_file, &data_dir) {
            Some(candidate) if pid_is_our_backend(candidate.pid) => {
                live_daemon = Some(candidate);
            }
            Some(_) => {
                // Stale daemon.json: either the daemon exited or its PID was
                // reused by an unrelated process. Never attach or signal it.
                let _ = std::fs::remove_file(&daemon_file);
            }
            None => {}
        }

        if let Some(candidate) = live_daemon {
            if http_ping_ok(&candidate.ui_url) {
                let expected_dir = normalize_dir(&data_dir);
                let actual_dir = normalize_dir(Path::new(&candidate.data_dir_raw));
                if expected_dir != actual_dir {
                    return ExistingBackend::RestartDifferentDataDir {
                        ui_url: candidate.ui_url,
                        pid: candidate.pid,
                    };
                }
                return ExistingBackend::Attached {
                    ui_url: candidate.ui_url,
                    pid: candidate.pid,
                };
            }
            // Process alive and owns this data_dir, but UI/API has not answered
            // ping yet: keep waiting so a mid-startup daemon is adopted, not replaced.
            starting = Some((candidate.pid, Some(candidate.ui_url)));
        } else if let Some(orphan_pid) = read_pid_file(&pid_file) {
            if orphan_pid != std::process::id()
                && is_pid_alive(orphan_pid)
                && pid_is_our_backend(orphan_pid)
            {
                // A backend spawned by a previous shell is still booting (or
                // already published ui-ready.json but crashed before publishing
                // daemon.json). Adopt it once ready, never spawn a competitor
                // that would only fail on the data-directory lock.
                let url = ready_url_for_pid(&ready_file, orphan_pid);
                if let Some(u) = url.as_deref() {
                    if http_ping_ok(u) {
                        return ExistingBackend::Attached {
                            ui_url: u.to_string(),
                            pid: orphan_pid,
                        };
                    }
                }
                starting = Some((orphan_pid, url));
            } else {
                // Dead or non-backend PID recorded: clean the stale marker so a
                // fresh spawn does not keep rediscovering it.
                let _ = std::fs::remove_file(&pid_file);
            }
        }

        let Some((pid, url_hint)) = starting else {
            // Nothing running for this data_dir: spawn immediately.
            return ExistingBackend::SpawnFresh;
        };
        // Remember the live starting PID while waiting so Quit and Stop Backend
        // can terminate it even during the startup window.
        {
            let mut inner = lock_inner(shared);
            inner.backend_pid = Some(pid);
            inner.ui_url = url_hint.clone();
        }
        if Instant::now() >= deadline {
            return ExistingBackend::Unresponsive {
                pid,
                ui_url: url_hint,
                waited: ready_timeout,
            };
        }
        std::thread::sleep(Duration::from_millis(400));
    }
}

fn read_pid_file(path: &Path) -> Option<u32> {
    let raw = std::fs::read_to_string(path).ok()?;
    raw.trim().parse::<u32>().ok().filter(|p| *p > 0)
}

fn ready_url_for_pid(ready_file: &Path, pid: u32) -> Option<String> {
    let value = read_ready_json(ready_file)?;
    if value.get("pid")?.as_u64()? as u32 != pid {
        return None;
    }
    ready_url_from_value(&value)
}

struct DaemonCandidate {
    pid: u32,
    ui_url: String,
    data_dir_raw: String,
}

fn read_daemon_candidate(path: &Path, _expected_dir: &Path) -> Option<DaemonCandidate> {
    let value = read_ready_json(path)?;
    let pid = value.get("pid")?.as_u64()? as u32;
    let url = value
        .get("ui_url")
        .and_then(|v| v.as_str())
        .and_then(valid_loopback_url)?;
    let dir_str = value.get("data_dir").and_then(|v| v.as_str()).unwrap_or("");
    if dir_str.trim().is_empty() {
        return None;
    }
    Some(DaemonCandidate {
        pid,
        ui_url: url,
        data_dir_raw: dir_str.to_string(),
    })
}

fn normalize_dir(path: &Path) -> String {
    let raw = std::fs::canonicalize(path).unwrap_or_else(|_| path.to_path_buf());
    let mut text = raw.to_string_lossy().replace('\\', "/");
    while text.ends_with('/') && text.len() > 1 {
        text.pop();
    }
    lowercase_path(&text)
}

#[cfg(windows)]
fn lowercase_path(text: &str) -> String {
    text.to_lowercase()
}

#[cfg(not(windows))]
fn lowercase_path(text: &str) -> String {
    text.to_string()
}

fn run_supervisor(shared: SharedState, app: tauri::AppHandle) {
    let mut first_run = true;
    loop {
        let (data_dir, settings_file, ready_file, log_path, ready_timeout, stop_timeout) = {
            let mut inner = lock_inner(&shared);
            if inner.stopping {
                return;
            }
            // Re-read the data_dir on each restart so applying a new working
            // directory takes effect on Restart, preserving data_dir's
            // precedence (RAGFLOW_DATA_DIR env override first, then settings).
            if let Some(dir) = current_data_dir(inner.settings_file.as_deref()) {
                inner.data_dir = dir;
            }
            inner.restart = false;
            inner.status = "starting";
            inner.message.clear();
            inner.log_tail.clear();
            inner.attached = false;
            inner.ui_url = None;
            inner.backend_pid = None;
            (
                inner.data_dir.clone(),
                inner.settings_file.clone(),
                inner.ready_file.clone(),
                inner.log_path.clone(),
                inner.ready_timeout,
                inner.stop_timeout,
            )
        };

        if !first_run {
            show_placeholder(&app);
        }
        first_run = false;

        match find_existing_backend(&shared, &app) {
            ExistingBackend::Attached { ui_url, pid } => {
                {
                    let mut inner = lock_inner(&shared);
                    inner.attached = true;
                    inner.ui_url = Some(ui_url.clone());
                    inner.backend_pid = Some(pid);
                    if navigate_to_url(&app, &ui_url).is_err() {
                        inner.status = "failed";
                    } else {
                        inner.status = "ready";
                    }
                }
                if lock_inner(&shared).status == "failed" {
                    mark_failed(
                        &shared,
                        "Could not open the app window for the running backend.".into(),
                        &log_path,
                    );
                    show_placeholder(&app);
                }
                monitor_attached(
                    &shared,
                    &app,
                    &ui_url,
                    pid,
                    stop_timeout,
                    &ready_file,
                    &log_path,
                );
                if lock_inner(&shared).stopping {
                    return;
                }
                continue;
            }
            ExistingBackend::RestartDifferentDataDir { ui_url, pid } => {
                stop_daemon_process(None, Some(ui_url), &ready_file, Some(pid), stop_timeout);
                let pf = lock_inner(&shared).pid_file.clone();
                let _ = std::fs::remove_file(&pf);
                continue;
            }
            ExistingBackend::Unresponsive {
                pid,
                ui_url,
                waited,
            } => {
                // Keep (backend_pid, ui_url) populated in Inner: Quit and Stop
                // Backend uses them, and the Restart path below uses them to
                // terminate the stuck daemon before discovering again.
                {
                    let mut inner = lock_inner(&shared);
                    inner.backend_pid = Some(pid);
                    inner.ui_url = ui_url.clone();
                }
                mark_failed(
                    &shared,
                    format!(
                        "A RAGFlow backend process (pid {pid}) for this data directory is running but did not respond within {}s. Click Restart to stop it and start a fresh one.",
                        waited.as_secs()
                    ),
                    &log_path,
                );
                show_placeholder(&app);
                show_main_window(&app);
                wait_for_restart(&shared, &app);
                if lock_inner(&shared).stopping {
                    // Quit-and-Stop's worker owns termination from here.
                    return;
                }
                stop_daemon_process(None, ui_url, &ready_file, Some(pid), stop_timeout);
                {
                    let mut inner = lock_inner(&shared);
                    inner.ui_url = None;
                    inner.backend_pid = None;
                    let _ = std::fs::remove_file(&inner.pid_file);
                }
                continue;
            }
            ExistingBackend::Aborted => return,
            ExistingBackend::SpawnFresh => {}
        }

        // Spawn a new detached daemon process.
        let _ = std::fs::remove_file(&ready_file);
        let spawned = spawn_sidecar(&app, &data_dir, settings_file.as_deref(), &ready_file);
        let child = match spawned {
            Ok(c) => c,
            Err(err) => {
                mark_failed(
                    &shared,
                    format!("Could not start the RAGFlow engine: {err}"),
                    &log_path,
                );
                show_placeholder(&app);
                wait_for_restart(&shared, &app);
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
            inner.backend_pid = Some(pid);
        }

        let started = Instant::now();
        let mut failure: Option<String> = None;
        let mut manual_restart = false;

        loop {
            check_show_request(&shared, &app);
            let mut immediate_stop: Option<Duration> = None;
            {
                let mut inner = lock_inner(&shared);
                if inner.stopping {
                    return;
                }
                if inner.restart {
                    inner.restart = false;
                    manual_restart = true;
                    immediate_stop = Some(Duration::from_secs(15));
                } else {
                    if inner.status == "starting" {
                        let ready_val = read_ready_json(&inner.ready_file);
                        let err_msg = ready_val.as_ref().and_then(ready_error_from_value);
                        let ready_url = ready_val.as_ref().and_then(ready_url_from_value);
                        if let Some(err_msg) = err_msg {
                            inner.status = "failed";
                            failure = Some(err_msg);
                        } else if let Some(url) = ready_url {
                            match navigate_to_url(&app, &url) {
                                Ok(()) => {
                                    inner.status = "ready";
                                    inner.ui_url = Some(url);
                                }
                                Err(err) => {
                                    inner.status = "failed";
                                    failure = Some(format!("Could not open the app window: {err}"));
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
                            inner.child = None;
                            inner.ui_url = None;
                            failure = Some(format!(
                                "The RAGFlow backend exited unexpectedly ({exit_status}). Your data is on disk and a restart is safe to try."
                            ));
                        } else if inner.status == "starting" && started.elapsed() > ready_timeout {
                            inner.status = "failed";
                            failure = Some(format!(
                                "The engine did not report ready within {}s. Check the log below for what it is stuck on.",
                                ready_timeout.as_secs()
                            ));
                        }
                    }

                    if inner.status == "failed" {
                        immediate_stop = Some(Duration::from_secs(8));
                    }
                }
            }

            if let Some(grace) = immediate_stop {
                let (taken_child, url, backend_pid) = {
                    let mut inner = lock_inner(&shared);
                    (
                        inner.child.take(),
                        inner.ui_url.take(),
                        inner.backend_pid.take(),
                    )
                };
                stop_daemon_process(taken_child, url, &ready_file, backend_pid, grace);
            }
            if manual_restart || failure.is_some() {
                break;
            }
            std::thread::sleep(Duration::from_millis(300));
        }

        let pf = {
            let inner = lock_inner(&shared);
            inner.pid_file.clone()
        };
        let _ = std::fs::remove_file(&pf);

        if let Some(msg) = failure {
            mark_failed(&shared, msg, &log_path);
            show_placeholder(&app);
            wait_for_restart(&shared, &app);
        }
        if manual_restart || lock_inner(&shared).stopping {
            if lock_inner(&shared).stopping {
                return;
            }
            continue;
        }
    }
}

#[allow(clippy::too_many_arguments)]
fn monitor_attached(
    shared: &SharedState,
    app: &tauri::AppHandle,
    ui_url: &str,
    pid: u32,
    stop_timeout: Duration,
    ready_file: &Path,
    log_path: &Path,
) {
    let mut last_probe = Instant::now();
    let mut ping_failures = 0u32;
    loop {
        check_show_request(shared, app);
        let mut restart = false;
        let mut failure_msg: Option<String> = None;
        {
            let mut inner = lock_inner(shared);
            if inner.stopping {
                return;
            }
            if inner.restart {
                inner.restart = false;
                restart = true;
            } else if !is_pid_alive(pid) {
                // Process is gone: clear its identity.
                inner.status = "failed";
                inner.ui_url = None;
                inner.backend_pid = None;
                failure_msg = Some(
                    "The RAGFlow backend daemon stopped. Your data is on disk; click Restart to start it again."
                        .to_string(),
                );
            } else if last_probe.elapsed() >= Duration::from_secs(3) {
                last_probe = Instant::now();
                if http_ping_ok(ui_url) {
                    ping_failures = 0;
                } else {
                    ping_failures += 1;
                    if ping_failures >= 3 {
                        // Health checks failed but the process is still alive:
                        // retain backend_pid/ui_url so Quit-and-Stop and Restart
                        // can both terminate it.
                        inner.status = "failed";
                        inner.ui_url = Some(ui_url.to_string());
                        inner.backend_pid = Some(pid);
                        failure_msg = Some(
                            "The RAGFlow backend stopped responding to health checks. Click Restart to stop it and start a fresh one, or Quit and Stop Backend to stop it."
                                .to_string(),
                        );
                    }
                }
            }
        }
        if restart {
            stop_daemon_process(
                None,
                Some(ui_url.to_string()),
                ready_file,
                Some(pid),
                stop_timeout,
            );
            let pf = lock_inner(shared).pid_file.clone();
            let _ = std::fs::remove_file(&pf);
            return;
        }
        if let Some(msg) = failure_msg {
            mark_failed(shared, msg, log_path);
            show_placeholder(app);
            show_main_window(app);
            wait_for_restart(shared, app);
            if lock_inner(shared).stopping {
                return;
            }
            // Restart after a failure must also stop the daemon if it is still
            // alive; no-op if the process already exited.
            stop_daemon_process(
                None,
                Some(ui_url.to_string()),
                ready_file,
                Some(pid),
                stop_timeout,
            );
            {
                let mut inner = lock_inner(shared);
                inner.ui_url = None;
                inner.backend_pid = None;
                let _ = std::fs::remove_file(&inner.pid_file);
            }
            return;
        }
        std::thread::sleep(Duration::from_millis(500));
    }
}

fn wait_for_restart(shared: &SharedState, app: &tauri::AppHandle) {
    loop {
        let done = {
            let inner = lock_inner(shared);
            inner.stopping || inner.restart
        };
        if done {
            let mut inner = lock_inner(shared);
            inner.restart = false;
            return;
        }
        check_show_request(shared, app);
        let guard = lock_inner(shared);
        let (guard, _) = shared
            .cv
            .wait_timeout(guard, Duration::from_millis(500))
            .unwrap_or_else(|e| e.into_inner());
        drop(guard);
    }
}

fn navigate_to_url(app: &tauri::AppHandle, url: &str) -> Result<(), String> {
    if let Some(window) = app.get_webview_window("main") {
        let script = format!("window.location.replace({url:?});");
        window.eval(&script).map_err(|e| e.to_string())
    } else {
        Err("main window is missing".to_string())
    }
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

fn valid_loopback_url(url: &str) -> Option<String> {
    let trimmed = url.trim();
    if trimmed.starts_with("http://127.0.0.1:") || trimmed.starts_with("http://localhost:") {
        Some(trimmed.to_string())
    } else {
        None
    }
}

fn ready_url_from_value(value: &serde_json::Value) -> Option<String> {
    valid_loopback_url(value.get("url")?.as_str()?)
}

fn read_ready_url(path: &Path) -> Option<String> {
    ready_url_from_value(&read_ready_json(path)?)
}

fn loopback_authority(url: &str) -> Option<String> {
    let valid = valid_loopback_url(url)?;
    let rest = valid.trim_start_matches("http://");
    Some(rest.split('/').next().unwrap_or(rest).to_string())
}

fn http_ping_ok(ui_url: &str) -> bool {
    let Some(authority) = loopback_authority(ui_url) else {
        return false;
    };
    let Ok(mut addrs) = authority.to_socket_addrs() else {
        return false;
    };
    let Some(addr) = addrs.next() else {
        return false;
    };
    let Ok(mut stream) = TcpStream::connect_timeout(&addr, Duration::from_millis(700)) else {
        return false;
    };
    let _ = stream.set_read_timeout(Some(Duration::from_millis(1200)));
    let _ = stream.set_write_timeout(Some(Duration::from_millis(700)));
    let req = format!("GET {PING_PATH} HTTP/1.1\r\nHost: {authority}\r\nConnection: close\r\n\r\n");
    if stream.write_all(req.as_bytes()).is_err() {
        return false;
    }
    let mut raw = Vec::with_capacity(512);
    let mut buf = [0u8; 512];
    loop {
        match stream.read(&mut buf) {
            Ok(0) => break,
            Ok(n) => {
                raw.extend_from_slice(&buf[..n]);
                if raw.len() >= 32 * 1024 {
                    break;
                }
            }
            Err(_) => break,
        }
    }
    let text = String::from_utf8_lossy(&raw);
    let status_ok = text
        .lines()
        .next()
        .map(|line| line.contains(" 200 ") || line.ends_with(" 200"))
        .unwrap_or(false);
    status_ok && text.contains("pong")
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

/// Gracefully stop the daemon: HTTP shutdown (runs Go's full SIGTERM path:
/// HTTP drain, Infinity checkpoint, Badger/JetStream flush), then SIGTERM (or
/// taskkill on Windows) as a nudge, and force kill only as a last resort.
fn stop_daemon_process(
    mut child: Option<Child>,
    ui_url: Option<String>,
    ready_file: &Path,
    pid: Option<u32>,
    timeout: Duration,
) {
    if let Some(c) = child.as_mut() {
        if matches!(c.try_wait(), Ok(Some(_))) {
            return;
        }
    }
    let target_pid = child.as_ref().map(|c| c.id()).or(pid);
    if child.is_none() {
        if let Some(p) = target_pid {
            // A persisted PID may be stale or reused by an unrelated process.
            // Verify executable identity before HTTP shutdown or any signal.
            if !pid_is_our_backend(p) {
                return;
            }
        }
    }
    let shutdown_url = ui_url
        .as_deref()
        .filter(|u| valid_loopback_url(u).is_some())
        .map(|u| u.to_string())
        .or_else(|| read_ready_url(ready_file));

    if let Some(url) = shutdown_url {
        let _ = request_http_shutdown(&url);
    }

    let deadline = Instant::now() + timeout;
    let nudge_at = Instant::now() + Duration::from_secs(3);
    let mut nudged = false;
    while Instant::now() < deadline {
        if let Some(c) = child.as_mut() {
            match c.try_wait() {
                Ok(Some(_)) => return,
                Ok(None) => {}
                Err(_) => return,
            }
        } else if let Some(p) = target_pid {
            if !is_pid_alive(p) {
                return;
            }
        } else {
            return;
        }

        if !nudged && Instant::now() >= nudge_at {
            if let Some(p) = target_pid {
                if pid_is_our_backend(p) {
                    nudge_process(p);
                }
            }
            nudged = true;
        }
        std::thread::sleep(Duration::from_millis(200));
    }

    if let Some(mut c) = child {
        let _ = c.kill();
        let _ = c.wait();
    } else if let Some(p) = target_pid {
        if pid_is_our_backend(p) {
            force_kill_process(p);
        }
    }
}

/// Whether `pid` is a live RAGFlow desktop backend executable (and not this
/// shell process). Used before attaching to or signalling a PID read from a
/// runtime file so a reused PID never targets an unrelated process.
fn pid_is_our_backend(pid: u32) -> bool {
    if pid == 0 || pid == std::process::id() || !is_pid_alive(pid) {
        return false;
    }
    let Some(exe) = process_executable_path(pid) else {
        return false;
    };
    let trimmed = exe.trim();
    let base = Path::new(trimmed)
        .file_name()
        .map(|s| s.to_string_lossy().to_string())
        .unwrap_or_else(|| trimmed.to_string());
    is_backend_executable_name(&base)
}

fn is_backend_executable_name(name: &str) -> bool {
    let lower = name.trim().to_ascii_lowercase();
    if lower.is_empty() {
        return false;
    }
    if matches!(
        lower.as_str(),
        "ragflow-desktop" | "ragflow-desktop.exe" | "ragflow_desktop" | "ragflow_desktop.exe"
    ) || lower.starts_with("ragflow_desktop-")
    {
        return true;
    }
    if let Ok(sidecar) = std::env::var("RAGFLOW_SIDECAR") {
        if let Some(custom) = Path::new(sidecar.trim())
            .file_name()
            .map(|s| s.to_string_lossy().to_ascii_lowercase())
        {
            if custom.len() >= 6 && lower == custom {
                return true;
            }
        }
    }
    false
}

fn process_executable_path(pid: u32) -> Option<String> {
    if pid == 0 || pid > i32::MAX as u32 {
        return None;
    }
    #[cfg(target_os = "linux")]
    {
        // argv[0] ends at the first NUL; paths containing spaces stay intact.
        let bytes = std::fs::read(format!("/proc/{pid}/cmdline")).ok()?;
        let end = bytes.iter().position(|b| *b == 0).unwrap_or(bytes.len());
        if end == 0 {
            return None;
        }
        Some(String::from_utf8_lossy(&bytes[..end]).into_owned())
    }
    #[cfg(target_os = "macos")]
    {
        let mut buf = vec![0u8; libc::PROC_PIDPATHINFO_MAXSIZE as usize];
        let n = unsafe {
            libc::proc_pidpath(
                pid as libc::c_int,
                buf.as_mut_ptr() as *mut libc::c_void,
                buf.len() as u32,
            )
        };
        if n <= 0 {
            return None;
        }
        buf.truncate(n as usize);
        Some(String::from_utf8_lossy(&buf).into_owned())
    }
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        let out = Command::new("tasklist")
            .creation_flags(CREATE_NO_WINDOW)
            .args(["/FI", &format!("PID eq {pid}"), "/FO", "CSV", "/NH"])
            .output()
            .ok()?;
        let text = String::from_utf8_lossy(&out.stdout);
        let first_field = text.split(',').next()?.trim().trim_matches('"');
        if first_field.is_empty() || first_field.starts_with("INFO:") {
            None
        } else {
            Some(first_field.to_string())
        }
    }
    #[cfg(all(unix, not(any(target_os = "linux", target_os = "macos"))))]
    {
        let out = Command::new("ps")
            .args(["-p", &pid.to_string(), "-o", "comm="])
            .output()
            .ok()?;
        let s = String::from_utf8_lossy(&out.stdout).trim().to_string();
        if s.is_empty() {
            None
        } else {
            Some(s)
        }
    }
}

#[cfg(unix)]
fn nudge_process(pid: u32) {
    if pid > 0 && pid <= i32::MAX as u32 {
        unsafe {
            libc::kill(pid as i32, libc::SIGTERM);
        }
    }
}

#[cfg(windows)]
fn nudge_process(pid: u32) {
    use std::os::windows::process::CommandExt;
    let _ = Command::new("taskkill")
        .creation_flags(CREATE_NO_WINDOW)
        .args(["/PID", &pid.to_string(), "/T"])
        .output();
}

#[cfg(unix)]
fn force_kill_process(pid: u32) {
    if pid > 0 && pid <= i32::MAX as u32 {
        unsafe {
            libc::kill(pid as i32, libc::SIGKILL);
        }
    }
}

#[cfg(windows)]
fn force_kill_process(pid: u32) {
    use std::os::windows::process::CommandExt;
    let _ = Command::new("taskkill")
        .creation_flags(CREATE_NO_WINDOW)
        .args(["/PID", &pid.to_string(), "/F", "/T"])
        .output();
}

#[cfg(unix)]
fn is_pid_alive(pid: u32) -> bool {
    if pid == 0 || pid > i32::MAX as u32 {
        return false;
    }
    if unsafe { libc::kill(pid as i32, 0) } == 0 {
        return true;
    }
    std::io::Error::last_os_error().raw_os_error() == Some(libc::EPERM)
}

#[cfg(windows)]
fn is_pid_alive(pid: u32) -> bool {
    use std::os::windows::process::CommandExt;
    if pid == 0 {
        return false;
    }
    let out = Command::new("tasklist")
        .creation_flags(CREATE_NO_WINDOW)
        .args(["/FI", &format!("PID eq {pid}"), "/FO", "CSV", "/NH"])
        .output();
    out.map(|o| {
        let text = String::from_utf8_lossy(&o.stdout);
        text.contains(&format!(",\"{pid}\","))
    })
    .unwrap_or(false)
}

fn request_http_shutdown(url: &str) -> std::io::Result<()> {
    let authority = loopback_authority(url).ok_or_else(|| {
        std::io::Error::new(std::io::ErrorKind::InvalidInput, "invalid loopback url")
    })?;
    let addr = authority.to_socket_addrs()?.next().ok_or_else(|| {
        std::io::Error::new(
            std::io::ErrorKind::InvalidInput,
            "unresolvable loopback authority",
        )
    })?;
    let mut stream = TcpStream::connect_timeout(&addr, Duration::from_secs(2))?;
    stream.set_write_timeout(Some(Duration::from_secs(2)))?;
    stream.set_read_timeout(Some(Duration::from_secs(2)))?;
    let req = format!(
        "POST /api/v1/system/desktop-shutdown HTTP/1.1\r\nHost: {authority}\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
    );
    stream.write_all(req.as_bytes())?;
    // Read one byte so we know the handler accepted before returning (Go delays
    // shutdown cancel by 150ms to flush the HTTP response).
    let mut one = [0u8; 1];
    let _ = stream.read(&mut one);
    Ok(())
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

fn preferred_data_dir(env_dir: Option<&str>, settings_file: Option<&Path>) -> Option<PathBuf> {
    if let Some(dir) = env_dir.map(str::trim).filter(|d| !d.is_empty()) {
        return Some(PathBuf::from(dir));
    }
    settings_file.and_then(settings_data_dir)
}

fn current_data_dir(settings_file: Option<&Path>) -> Option<PathBuf> {
    let env_dir = std::env::var("RAGFLOW_DATA_DIR").ok();
    preferred_data_dir(env_dir.as_deref(), settings_file)
}

fn data_dir(
    app: &tauri::AppHandle,
    settings_file: Option<&Path>,
) -> Result<PathBuf, Box<dyn std::error::Error>> {
    if let Some(dir) = current_data_dir(settings_file) {
        return Ok(dir);
    }
    default_data_dir(app)
}

fn daemon_runtime_file(app: &tauri::AppHandle, settings_file: Option<&Path>) -> PathBuf {
    if let Ok(env_path) = std::env::var("RAGFLOW_DESKTOP_DAEMON_FILE") {
        if !env_path.trim().is_empty() {
            return PathBuf::from(env_path.trim());
        }
    }
    if let Some(parent) = settings_file.and_then(Path::parent) {
        return parent.join("daemon.json");
    }
    app.path()
        .config_dir()
        .map(|d| d.join("ragflow-desktop").join("daemon.json"))
        .unwrap_or_else(|_| PathBuf::from("daemon.json"))
}

fn ready_file(app: &tauri::AppHandle) -> Result<PathBuf, Box<dyn std::error::Error>> {
    let dir = app.path().app_cache_dir()?;
    std::fs::create_dir_all(&dir)?;
    Ok(dir.join("ui-ready.json"))
}

/// Spawns the Go backend as a detached daemon: its own session on Unix
/// (`setsid`) and its own process group off any console on Windows, so closing
/// the shell window, quitting the shell or closing a launching terminal never
/// signals or terminates the backend.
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
    let log = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(&log_file)?;

    let mut command = Command::new(&exe);
    command.arg("--ui").arg("--data-dir").arg(data_dir);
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

    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        unsafe {
            command.pre_exec(|| {
                if libc::setsid() == -1 {
                    return Err(std::io::Error::last_os_error());
                }
                Ok(())
            });
        }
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

    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        command.creation_flags(
            CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP | CREATE_BREAKAWAY_FROM_JOB,
        );
        match command.spawn() {
            Ok(child) => return Ok(child),
            Err(_) => {
                // Some Job objects (installers, dev runners) disallow breakaway;
                // retry with a new process group and no console window.
                command.creation_flags(CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP);
                return command
                    .spawn()
                    .map_err(|err| format!("start {}: {err}", exe.display()).into());
            }
        }
    }

    #[cfg(not(windows))]
    {
        let child = command
            .spawn()
            .map_err(|err| format!("start {}: {err}", exe.display()))?;
        Ok(child)
    }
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn loopback_url_validation_rejects_non_loopback() {
        assert!(valid_loopback_url("http://127.0.0.1:54321").is_some());
        assert!(valid_loopback_url(" http://localhost:8080/ ").is_some());
        assert!(valid_loopback_url("http://0.0.0.0:8080").is_none());
        assert!(valid_loopback_url("http://192.168.1.5:8080").is_none());
        assert!(valid_loopback_url("https://127.0.0.1:8080").is_none());
    }

    #[test]
    fn normalize_dir_ignores_trailing_separator() {
        let dir = std::env::temp_dir().join(format!("rf-shell-dir-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let mut with_sep = dir.to_string_lossy().to_string();
        with_sep.push(std::path::MAIN_SEPARATOR);
        assert_eq!(normalize_dir(&dir), normalize_dir(Path::new(&with_sep)));
        let _ = std::fs::remove_dir(&dir);
    }

    #[test]
    fn read_daemon_candidate_parses_matching_fields() {
        let dir = std::env::temp_dir().join(format!("rf-daemon-json-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let file = dir.join("daemon.json");
        let data_dir = dir.join("data");
        let body = serde_json::json!({
            "pid": 43210,
            "ui_url": "http://127.0.0.1:4567",
            "api_url": "http://127.0.0.1:4566",
            "data_dir": data_dir.to_string_lossy(),
        });
        std::fs::write(&file, serde_json::to_vec(&body).unwrap()).unwrap();
        let candidate = read_daemon_candidate(&file, &data_dir).expect("candidate");
        assert_eq!(candidate.pid, 43210);
        assert_eq!(candidate.ui_url, "http://127.0.0.1:4567");
        assert!(is_pid_alive(std::process::id()));
        let _ = std::fs::remove_file(&file);
        let _ = std::fs::remove_dir(&dir);
    }

    #[test]
    fn preferred_data_dir_keeps_env_override_precedence() {
        let dir = std::env::temp_dir().join(format!("rf-shell-pref-dir-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let settings = dir.join("settings.json");
        write_settings(&settings, Path::new("/tmp/rf-from-settings")).unwrap();

        assert_eq!(
            preferred_data_dir(Some("/tmp/rf-from-env"), Some(&settings)),
            Some(PathBuf::from("/tmp/rf-from-env"))
        );
        assert_eq!(
            preferred_data_dir(Some("   "), Some(&settings)),
            Some(PathBuf::from("/tmp/rf-from-settings"))
        );
        assert_eq!(
            preferred_data_dir(None, Some(&settings)),
            Some(PathBuf::from("/tmp/rf-from-settings"))
        );
        assert_eq!(preferred_data_dir(None, None), None);

        let _ = std::fs::remove_file(&settings);
        let _ = std::fs::remove_dir(&dir);
    }

    #[test]
    fn backend_executable_name_matching_rules() {
        assert!(is_backend_executable_name("ragflow-desktop"));
        assert!(is_backend_executable_name("ragflow-desktop.exe"));
        assert!(is_backend_executable_name("ragflow_desktop-9f8e7d6c"));
        assert!(!is_backend_executable_name("ragflow"));
        assert!(!is_backend_executable_name("ragflow-desktop-helper"));
        assert!(!is_backend_executable_name("sleep"));
        assert!(!is_backend_executable_name("bash"));
    }

    #[test]
    fn process_executable_path_resolves_current_test_binary() {
        let exe = process_executable_path(std::process::id()).expect("self executable path");
        let base = Path::new(exe.trim())
            .file_name()
            .map(|s| s.to_string_lossy().to_string())
            .expect("basename");
        assert!(is_backend_executable_name(&base), "unexpected exe: {exe}");
        // A shell must never classify its own PID as a backend to stop.
        assert!(!pid_is_our_backend(std::process::id()));
        assert!(!pid_is_our_backend(0));
    }

    #[cfg(unix)]
    #[test]
    fn stop_daemon_process_never_signals_unrelated_pid() {
        let sleep_bin = ["/bin/sleep", "/usr/bin/sleep"]
            .into_iter()
            .find(|p| Path::new(p).is_file())
            .expect("sleep binary");
        let mut child = Command::new(sleep_bin)
            .arg("30")
            .spawn()
            .expect("spawn sleep");
        let pid = child.id();
        assert!(is_pid_alive(pid));
        assert!(!pid_is_our_backend(pid));

        let started = Instant::now();
        let ready_file = std::env::temp_dir().join("rf-nonexistent-ready-file.json");
        stop_daemon_process(
            None,
            Some("http://127.0.0.1:1".to_string()),
            &ready_file,
            Some(pid),
            Duration::from_secs(6),
        );
        assert!(
            started.elapsed() < Duration::from_secs(2),
            "stop_daemon_process should bail out before shutdown/signals"
        );
        assert!(
            child.try_wait().unwrap().is_none(),
            "unrelated process must not be signalled"
        );
        let _ = child.kill();
        let _ = child.wait();
    }

    #[test]
    fn ready_url_and_pid_file_matching() {
        let dir = std::env::temp_dir().join(format!("rf-shell-ready-pid-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let pid_file = dir.join("sidecar.pid");
        std::fs::write(&pid_file, "  4242\n").unwrap();
        assert_eq!(read_pid_file(&pid_file), Some(4242));

        let ready_file = dir.join("ui-ready.json");
        std::fs::write(
            &ready_file,
            br#"{"url":"http://127.0.0.1:4567","pid":4242}"#,
        )
        .unwrap();
        assert_eq!(
            ready_url_for_pid(&ready_file, 4242).as_deref(),
            Some("http://127.0.0.1:4567")
        );
        assert_eq!(ready_url_for_pid(&ready_file, 9999), None);

        let _ = std::fs::remove_file(&pid_file);
        let _ = std::fs::remove_file(&ready_file);
        let _ = std::fs::remove_dir(&dir);
    }
}
