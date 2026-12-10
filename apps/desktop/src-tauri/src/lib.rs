//! PATRIK VPN desktop shell.
//!
//! The webview UI is unprivileged. This Rust layer:
//! * forwards UI requests to the privileged daemon on 127.0.0.1, attaching the
//!   IPC token that only this process reads from disk (the UI never sees it);
//! * stores the account refresh token in the OS keychain;
//! * owns the system tray (status tooltip, connect/disconnect, quit);
//! * checks for and installs signed updates when the build embeds an update
//!   key (see `updater`).

mod updater;

use std::{fs, path::PathBuf, sync::Mutex, time::Duration};

use serde::Serialize;
use tauri::{
    menu::{Menu, MenuItem},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Emitter, Manager, State,
};

const DAEMON_ADDR: &str = "127.0.0.1:47823";
const KEYRING_SERVICE: &str = "com.patrikvpn.desktop";

#[derive(Serialize)]
struct DaemonResponse {
    status: u16,
    body: String,
}

/// Directory where the daemon writes its IPC token.
fn daemon_dir() -> PathBuf {
    if let Ok(dir) = std::env::var("PATRIK_DAEMON_DIR") {
        return PathBuf::from(dir);
    }
    #[cfg(target_os = "windows")]
    {
        PathBuf::from(std::env::var("ProgramData").unwrap_or_else(|_| "C:\\ProgramData".into())).join("PatrikVPN")
    }
    #[cfg(target_os = "macos")]
    {
        PathBuf::from("/Library/Application Support/PatrikVPN")
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        PathBuf::from("/var/lib/patrik-vpn")
    }
}

fn read_token() -> Result<String, String> {
    let path = daemon_dir().join("ipc-token");
    fs::read_to_string(&path)
        .map(|t| t.trim().to_string())
        .map_err(|e| format!("cannot read daemon token at {}: {e}", path.display()))
}

/// Only the daemon's own API paths may be called.
fn valid_path(path: &str) -> bool {
    path.starts_with("/v1/") && !path.contains("..") && path.chars().all(|c| c.is_ascii_alphanumeric() || "/-_?=&.".contains(c))
}

#[tauri::command]
fn daemon_request(method: String, path: String, body: Option<String>) -> Result<DaemonResponse, String> {
    if !valid_path(&path) {
        return Err("invalid daemon path".into());
    }
    let token = read_token()?;
    let url = format!("http://{DAEMON_ADDR}{path}");
    let agent = ureq::AgentBuilder::new().timeout(Duration::from_secs(95)).build();
    let req = match method.as_str() {
        "GET" => agent.get(&url),
        "POST" => agent.post(&url),
        "PUT" => agent.put(&url),
        // Only imported profiles can be deleted.
        "DELETE" if path.starts_with("/v1/profiles/") => agent.delete(&url),
        _ => return Err("unsupported method".into()),
    }
    .set("Authorization", &format!("Bearer {token}"));
    let result = match body {
        Some(b) => req.set("Content-Type", "application/json").send_string(&b),
        None => req.call(),
    };
    match result {
        Ok(resp) => Ok(DaemonResponse { status: resp.status(), body: resp.into_string().unwrap_or_default() }),
        Err(ureq::Error::Status(code, resp)) => Ok(DaemonResponse { status: code, body: resp.into_string().unwrap_or_default() }),
        Err(e) => Err(format!("VPN service unreachable: {e}")),
    }
}

fn entry(key: &str) -> Result<keyring::Entry, String> {
    if !matches!(key, "refresh_token") {
        return Err("unknown secret".into());
    }
    keyring::Entry::new(KEYRING_SERVICE, key).map_err(|e| e.to_string())
}

#[tauri::command]
fn secret_get(key: String) -> Result<Option<String>, String> {
    match entry(&key)?.get_password() {
        Ok(v) => Ok(Some(v)),
        Err(keyring::Error::NoEntry) => Ok(None),
        Err(e) => Err(e.to_string()),
    }
}

#[tauri::command]
fn secret_set(key: String, value: String) -> Result<(), String> {
    entry(&key)?.set_password(&value).map_err(|e| e.to_string())
}

#[tauri::command]
fn secret_delete(key: String) -> Result<(), String> {
    match entry(&key)?.delete_credential() {
        Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
        Err(e) => Err(e.to_string()),
    }
}

struct TrayState(Mutex<String>);

#[tauri::command]
fn set_tray_state(app: AppHandle, tray: State<TrayState>, state: String, server: Option<String>) -> Result<(), String> {
    let label = match server {
        Some(srv) if state == "connected" => format!("PATRIK VPN — connected ({srv})"),
        _ => format!("PATRIK VPN — {state}"),
    };
    let mut last = tray.0.lock().map_err(|e| e.to_string())?;
    if *last != label {
        if let Some(icon) = app.tray_by_id("main") {
            icon.set_tooltip(Some(&label)).map_err(|e| e.to_string())?;
        }
        *last = label;
    }
    Ok(())
}

fn show_main(app: &AppHandle) {
    if let Some(w) = app.get_webview_window("main") {
        let _ = w.show();
        let _ = w.unminimize();
        let _ = w.set_focus();
    }
}

pub fn run() {
    let mut context = tauri::generate_context!();
    let (builder, updates) = updater::install(tauri::Builder::default(), &mut context);
    builder
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| show_main(app)))
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_autostart::init(tauri_plugin_autostart::MacosLauncher::LaunchAgent, Some(vec!["--hidden"])))
        .manage(TrayState(Mutex::new(String::new())))
        .manage(updates)
        .invoke_handler(tauri::generate_handler![
            daemon_request,
            secret_get,
            secret_set,
            secret_delete,
            set_tray_state,
            updater::update_check,
            updater::update_install
        ])
        .setup(|app| {
            let show = MenuItem::with_id(app, "show", "Show PATRIK VPN", true, None::<&str>)?;
            let connect = MenuItem::with_id(app, "connect", "Connect", true, None::<&str>)?;
            let disconnect = MenuItem::with_id(app, "disconnect", "Disconnect", true, None::<&str>)?;
            let quit = MenuItem::with_id(app, "quit", "Quit", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&show, &connect, &disconnect, &quit])?;
            TrayIconBuilder::with_id("main")
                .icon(app.default_window_icon().cloned().expect("bundled icon"))
                .tooltip("PATRIK VPN")
                .menu(&menu)
                .show_menu_on_left_click(false)
                .on_menu_event(|app, event| match event.id.as_ref() {
                    "show" => show_main(app),
                    "connect" => {
                        let _ = app.emit("tray-connect", ());
                    }
                    "disconnect" => {
                        let _ = app.emit("tray-disconnect", ());
                    }
                    // Quitting the UI does not stop the daemon or drop the tunnel.
                    "quit" => app.exit(0),
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if let TrayIconEvent::Click { button: MouseButton::Left, button_state: MouseButtonState::Up, .. } = event {
                        show_main(tray.app_handle());
                    }
                })
                .build(app)?;
            if std::env::args().any(|a| a == "--hidden") {
                if let Some(w) = app.get_webview_window("main") {
                    let _ = w.hide();
                }
            }
            Ok(())
        })
        .on_window_event(|window, event| {
            // Closing the window keeps the app in the tray.
            if let tauri::WindowEvent::CloseRequested { api, .. } = event {
                let _ = window.hide();
                api.prevent_close();
            }
        })
        .run(context)
        .expect("error while running PATRIK VPN");
}

#[cfg(test)]
mod tests {
    use super::valid_path;

    #[test]
    fn daemon_paths_are_restricted() {
        assert!(valid_path("/v1/status"));
        assert!(valid_path("/v1/key/rotate"));
        assert!(valid_path("/v1/profiles/0a1b2c3d4e5f6071/connect"));
        assert!(!valid_path("/admin"));
        assert!(!valid_path("/v1/../secret"));
        assert!(!valid_path("/v1/status\r\nHost: evil"));
        assert!(!valid_path("http://evil/v1/status"));
    }
}
