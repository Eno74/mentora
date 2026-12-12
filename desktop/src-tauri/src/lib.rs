//! The Mentora desktop app: one window around the study service, which runs on
//! this PC as the sidecar `mentora-core` (cmd/mentora in the repository).
//!
//! At start the window shows the bundled splash page while the backend starts.
//! The backend gets a launch token on its standard input and answers with the
//! address it serves on; the window then opens that address with the token,
//! which gives it its session. Links to anywhere else open in the default
//! browser. Closing the backend's standard input stops it.
//!
//! The backend may then ask for a second window, in which the student signs
//! in to their school's LMS on the school's own pages (MENTORA_LMS_LOGIN).
//! The window keeps nothing (a private profile); after each page it loads,
//! the cookies of the LMS's address go to the backend on its standard input,
//! which keeps them once they open the LMS and closes the window
//! (MENTORA_LMS_CLOSE). The app never sees a password.

use std::io::{BufRead, BufReader, Write};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{mpsc, Mutex, OnceLock};
use std::thread;
use std::time::Duration;

use tauri::webview::{NewWindowResponse, PageLoadEvent};
use tauri::{AppHandle, Manager, RunEvent, Url, WebviewUrl, WebviewWindow, WebviewWindowBuilder, WindowEvent};
use tauri_plugin_opener::OpenerExt;

const MAIN_WINDOW: &str = "main";
const LOGIN_WINDOW: &str = "lms-login";
/// How long the backend may take to open its database and listen.
const READY_TIMEOUT: Duration = Duration::from_secs(30);
/// How long the backend gets to finish its answers after its input closed.
const STOP_TIMEOUT: Duration = Duration::from_secs(8);

/// The backend process, shared by the app's threads.
#[derive(Default)]
struct Core {
    process: Mutex<Option<(Child, ChildStdin)>>,
    /// The backend's origin (http://127.0.0.1:<port>) once it is ready.
    origin: OnceLock<String>,
    /// The bundled splash page, where the window goes when the backend fails.
    splash: OnceLock<Url>,
    exiting: AtomicBool,
    /// The LMS whose cookies the sign-in window hands over.
    lms: Mutex<Option<Url>>,
}

pub fn run() {
    tauri::Builder::default()
        // First: a second start of the app only brings this window forward.
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| show(app)))
        .plugin(tauri_plugin_window_state::Builder::default().build())
        .plugin(tauri_plugin_opener::init())
        .manage(Core::default())
        .setup(|app| {
            let handle = app.handle().clone();
            let navigation = handle.clone();
            let popups = handle.clone();
            let window = WebviewWindowBuilder::new(app, MAIN_WINDOW, WebviewUrl::App("index.html".into()))
                .title("Mentora")
                .inner_size(1200.0, 800.0)
                .min_inner_size(720.0, 520.0)
                .on_navigation(move |url| allow_navigation(&navigation, url))
                // Links with a target and window.open (the Google sign-in for
                // Drive) go to the default browser; the app opens no windows.
                .on_new_window(move |url, _features| {
                    open_outside(&popups, &url);
                    NewWindowResponse::Deny
                })
                .build()?;
            let _ = app.state::<Core>().splash.set(window.url()?);
            thread::spawn(move || start(handle, window));
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("Mentora could not start")
        .run(|app, event| {
            if let RunEvent::Exit = event {
                stop(app);
            }
        });
}

fn show(app: &AppHandle) {
    if let Some(window) = app.get_webview_window(MAIN_WINDOW) {
        let _ = window.unminimize();
        let _ = window.show();
        let _ = window.set_focus();
    }
}

/// The window may show the bundled splash page and the backend's pages.
/// Anything else is a link out of the app.
fn allow_navigation(app: &AppHandle, url: &Url) -> bool {
    let own = match url.scheme() {
        "tauri" => true,
        "http" | "https" if url.host_str() == Some("tauri.localhost") => true,
        _ => app
            .state::<Core>()
            .origin
            .get()
            .is_some_and(|origin| url.origin().ascii_serialization() == *origin),
    };
    if !own {
        open_outside(app, url);
    }
    own
}

/// Opens a link in the default browser. Web and mail links only: nothing a
/// page could use to start a program.
fn open_outside(app: &AppHandle, url: &Url) {
    if matches!(url.scheme(), "http" | "https" | "mailto") {
        if let Err(err) = app.opener().open_url(url.as_str(), None::<&str>) {
            eprintln!("mentora: open {}: {err}", url.scheme());
        }
    }
}

fn start(app: AppHandle, window: WebviewWindow) {
    let opened = start_core(&app).and_then(|token| {
        let origin = app.state::<Core>().origin.get().cloned().unwrap_or_default();
        let url = Url::parse(&format!("{origin}/api/desktop/open?token={token}")).map_err(|e| e.to_string())?;
        window.navigate(url).map_err(|e| e.to_string())
    });
    if let Err(err) = opened {
        eprintln!("mentora: {err}");
        show_error(&app, &window, "start");
    }
}

/// Sends the window back to the splash page, which says what went wrong.
fn show_error(app: &AppHandle, window: &WebviewWindow, reason: &str) {
    if let Some(splash) = app.state::<Core>().splash.get() {
        let mut url = splash.clone();
        url.set_query(Some(&format!("error={reason}")));
        let _ = window.navigate(url);
    }
}

/// A new launch token: 256 random bits as hex.
fn launch_token() -> Result<String, String> {
    let mut bytes = [0u8; 32];
    getrandom::fill(&mut bytes).map_err(|e| format!("random source: {e}"))?;
    Ok(bytes.iter().map(|b| format!("{b:02x}")).collect())
}

/// Starts the backend, hands it the launch token and waits until it says
/// where it listens. Returns the token.
fn start_core(app: &AppHandle) -> Result<String, String> {
    let exe = std::env::current_exe().map_err(|e| format!("own path: {e}"))?;
    let dir = exe.parent().ok_or("own directory unknown")?;
    // Tauri installs a sidecar next to the app, without its target triple.
    let core = dir.join(if cfg!(windows) {
        "mentora-core.exe"
    } else {
        "mentora-core"
    });
    let web = app
        .path()
        .resource_dir()
        .map_err(|e| format!("resource directory: {e}"))?
        .join("web");

    let mut command = Command::new(&core);
    command
        .arg("-web")
        .arg(&web)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        command.creation_flags(CREATE_NO_WINDOW);
    }
    let mut child = command.spawn().map_err(|e| format!("start {}: {e}", core.display()))?;
    let (Some(mut stdin), Some(stdout)) = (child.stdin.take(), child.stdout.take()) else {
        let _ = child.kill();
        return Err("the backend's pipes are missing".into());
    };
    let token = launch_token()?;
    if let Err(err) = writeln!(stdin, "{token}").and_then(|()| stdin.flush()) {
        let _ = child.kill();
        return Err(format!("hand over the launch token: {err}"));
    }

    let (ready, first_line) = mpsc::channel();
    let watcher = app.clone();
    thread::spawn(move || {
        let mut lines = BufReader::new(stdout).lines();
        let _ = ready.send(lines.next().and_then(Result::ok));
        // Then only the LMS sign-in window's lines; the end comes when the
        // backend exits.
        for line in lines.map_while(Result::ok) {
            command(&watcher, &line);
        }
        stopped(&watcher);
    });
    let origin = match first_line.recv_timeout(READY_TIMEOUT) {
        Ok(Some(line)) => line
            .strip_prefix("MENTORA_READY ")
            .filter(|origin| origin.starts_with("http://127.0.0.1:"))
            .map(str::to_owned),
        _ => None,
    };
    let Some(origin) = origin else {
        let _ = child.kill();
        return Err("the backend did not report ready".into());
    };
    let state = app.state::<Core>();
    *state.process.lock().unwrap_or_else(|e| e.into_inner()) = Some((child, stdin));
    let _ = state.origin.set(origin);
    Ok(token)
}

/// Does what a line of the backend asks.
fn command(app: &AppHandle, line: &str) {
    if let Some(address) = line.strip_prefix("MENTORA_LMS_LOGIN ") {
        match Url::parse(address) {
            Ok(url) if matches!(url.scheme(), "http" | "https") => open_login(app, url),
            _ => send(app, "LMS_LOGIN_CLOSED"),
        }
    } else if line == "MENTORA_LMS_CLOSE" {
        if let Some(window) = app.get_webview_window(LOGIN_WINDOW) {
            let _ = window.destroy();
        }
        show(app);
    }
}

/// Shows the school's LMS in the sign-in window, opening it if needed.
fn open_login(app: &AppHandle, url: Url) {
    *app.state::<Core>().lms.lock().unwrap_or_else(|e| e.into_inner()) = Some(url.clone());
    if let Some(window) = app.get_webview_window(LOGIN_WINDOW) {
        let _ = window.navigate(url);
        let _ = window.set_focus();
        return;
    }
    let loads = app.clone();
    let popups = app.clone();
    let built = WebviewWindowBuilder::new(app, LOGIN_WINDOW, WebviewUrl::External(url))
        .title("학교 LMS 로그인 · Mentora")
        .inner_size(960.0, 760.0)
        .min_inner_size(480.0, 480.0)
        // A private profile: nothing of the sign-in stays in the webview.
        .incognito(true)
        .on_navigation(|url| matches!(url.scheme(), "http" | "https"))
        // A sign-in that opens a pop-up goes on in this window.
        .on_new_window(move |url, _features| {
            if matches!(url.scheme(), "http" | "https") {
                let app = popups.clone();
                thread::spawn(move || {
                    if let Some(window) = app.get_webview_window(LOGIN_WINDOW) {
                        let _ = window.navigate(url);
                    }
                });
            }
            NewWindowResponse::Deny
        })
        .on_page_load(move |window, payload| {
            if payload.event() == PageLoadEvent::Finished {
                // Reading cookies inside the handler deadlocks on Windows.
                let app = loads.clone();
                thread::spawn(move || send_cookies(&app, &window));
            }
        })
        .build();
    match built {
        Ok(window) => {
            let closes = app.clone();
            let this = window.clone();
            window.on_window_event(move |event| {
                if let WindowEvent::CloseRequested { api, .. } = event {
                    // The last page's cookies go first: the student may close
                    // the window as soon as the LMS shows.
                    api.prevent_close();
                    let app = closes.clone();
                    let window = this.clone();
                    thread::spawn(move || {
                        send_cookies(&app, &window);
                        send(&app, "LMS_LOGIN_CLOSED");
                        let _ = window.destroy();
                    });
                }
            });
        }
        Err(err) => {
            eprintln!("mentora: sign-in window: {err}");
            send(app, "LMS_LOGIN_CLOSED");
        }
    }
}

/// Hands the cookies of the LMS's address to the backend, hex-encoded JSON.
fn send_cookies(app: &AppHandle, window: &WebviewWindow) {
    let Some(lms) = app
        .state::<Core>()
        .lms
        .lock()
        .unwrap_or_else(|e| e.into_inner())
        .clone()
    else {
        return;
    };
    let Ok(cookies) = window.cookies_for_url(lms) else {
        return;
    };
    let list: Vec<serde_json::Value> = cookies
        .iter()
        .map(|c| {
            serde_json::json!({
                "name": c.name(),
                "value": c.value(),
                "domain": c.domain().unwrap_or(""),
                "path": c.path().unwrap_or("/"),
                "secure": c.secure().unwrap_or(false),
                "http_only": c.http_only().unwrap_or(false),
                "expires": c.expires_datetime().map(|t| t.unix_timestamp()).unwrap_or(0),
            })
        })
        .collect();
    if list.is_empty() {
        return;
    }
    let Ok(json) = serde_json::to_vec(&list) else {
        return;
    };
    let hex: String = json.iter().map(|b| format!("{b:02x}")).collect();
    send(app, &format!("LMS_COOKIES {hex}"));
}

/// Writes a line to the backend's standard input.
fn send(app: &AppHandle, line: &str) {
    let state = app.state::<Core>();
    let mut process = state.process.lock().unwrap_or_else(|e| e.into_inner());
    if let Some((_, stdin)) = process.as_mut() {
        if let Err(err) = writeln!(stdin, "{line}").and_then(|()| stdin.flush()) {
            eprintln!("mentora: write to the backend: {err}");
        }
    }
}

/// The backend exited. Unless the app is quitting, the window says so.
fn stopped(app: &AppHandle) {
    let state = app.state::<Core>();
    if state.exiting.load(Ordering::SeqCst) || state.origin.get().is_none() {
        return;
    }
    if let Some(window) = app.get_webview_window(MAIN_WINDOW) {
        show_error(app, &window, "stopped");
    }
}

/// Stops the backend: its input closes, it finishes what it answers and puts
/// a running job back in its queue. One that does not end in time is killed.
fn stop(app: &AppHandle) {
    let state = app.state::<Core>();
    state.exiting.store(true, Ordering::SeqCst);
    let Some((mut child, stdin)) = state.process.lock().unwrap_or_else(|e| e.into_inner()).take() else {
        return;
    };
    drop(stdin);
    let step = Duration::from_millis(100);
    let mut waited = Duration::ZERO;
    while waited < STOP_TIMEOUT {
        if let Ok(Some(_)) = child.try_wait() {
            return;
        }
        thread::sleep(step);
        waited += step;
    }
    let _ = child.kill();
    let _ = child.wait();
}
