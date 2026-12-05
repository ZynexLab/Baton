use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;

use tauri::{
    menu::{Menu, MenuItem},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Manager, State, WindowEvent,
};
use tauri_plugin_notification::NotificationExt;

#[cfg(not(any(target_os = "android", target_os = "ios")))]
use tauri_plugin_autostart::{MacosLauncher, ManagerExt as AutostartExt};

#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

struct RunnerManager {
    child: Mutex<Option<Child>>,
    binary: Mutex<Option<String>>,
}

impl RunnerManager {
    fn new() -> Self {
        Self {
            child: Mutex::new(None),
            binary: Mutex::new(None),
        }
    }

    fn stop_inner(&self) {
        if let Ok(mut guard) = self.child.lock() {
            if let Some(mut child) = guard.take() {
                let _ = child.kill();
                let _ = child.wait();
            }
        }
    }
}

fn find_runner_binary() -> Option<PathBuf> {
    let exe_name = if cfg!(target_os = "windows") {
        "baton-runner.exe"
    } else {
        "baton-runner"
    };

    if let Ok(cur_exe) = std::env::current_exe() {
        if let Some(dir) = cur_exe.parent() {
            let beside = dir.join(exe_name);
            if beside.is_file() {
                return Some(beside);
            }
        }
    }

    // Check dev repo layout (desktop/src-tauri -> ../../backend/bin/)
    if let Ok(cwd) = std::env::current_dir() {
        for rel in [
            format!("backend/bin/{}", exe_name),
            format!("../backend/bin/{}", exe_name),
            format!("../../backend/bin/{}", exe_name),
        ] {
            let cand = cwd.join(rel);
            if cand.is_file() {
                return Some(cand);
            }
        }
    }

    // Fall back to PATH lookup
    if let Ok(path_var) = std::env::var("PATH") {
        for dir in std::env::split_paths(&path_var) {
            let cand = dir.join(exe_name);
            if cand.is_file() {
                return Some(cand);
            }
        }
    }
    None
}

#[tauri::command]
fn get_platform_info() -> serde_json::Value {
    serde_json::json!({
        "os": std::env::consts::OS,
        "arch": std::env::consts::ARCH,
        "app": "Baton Desktop"
    })
}

#[tauri::command]
fn send_native_notification(app: AppHandle, title: String, body: String) -> Result<(), String> {
    app.notification()
        .builder()
        .title(title)
        .body(body)
        .show()
        .map_err(|e| e.to_string())
}

#[tauri::command]
fn set_unread_badge(app: AppHandle, count: u64) -> Result<(), String> {
    if let Some(win) = app.get_webview_window("main") {
        let title = if count > 0 {
            format!("({}) Baton", count)
        } else {
            "Baton".to_string()
        };
        let _ = win.set_title(&title);
        #[cfg(target_os = "macos")]
        {
            let badge = if count > 0 { Some(count as i64) } else { None };
            let _ = win.set_badge_count(badge);
        }
    }
    Ok(())
}

#[tauri::command]
fn get_autostart_status(app: AppHandle) -> serde_json::Value {
    #[cfg(not(any(target_os = "android", target_os = "ios")))]
    {
        let enabled = app.autolaunch().is_enabled().unwrap_or(false);
        return serde_json::json!({ "enabled": enabled });
    }
    #[cfg(any(target_os = "android", target_os = "ios"))]
    {
        let _ = app;
        serde_json::json!({ "enabled": false })
    }
}

#[tauri::command]
fn set_autostart_enabled(app: AppHandle, enabled: bool) -> Result<serde_json::Value, String> {
    #[cfg(not(any(target_os = "android", target_os = "ios")))]
    {
        if enabled {
            app.autolaunch().enable().map_err(|e| e.to_string())?;
        } else {
            app.autolaunch().disable().map_err(|e| e.to_string())?;
        }
        let now = app.autolaunch().is_enabled().unwrap_or(enabled);
        return Ok(serde_json::json!({ "enabled": now }));
    }
    #[cfg(any(target_os = "android", target_os = "ios"))]
    {
        let _ = (app, enabled);
        Ok(serde_json::json!({ "enabled": false }))
    }
}

#[tauri::command]
fn get_local_runner_status(mgr: State<'_, RunnerManager>) -> serde_json::Value {
    let mut guard = mgr.child.lock().unwrap();
    if let Some(child) = guard.as_mut() {
        match child.try_wait() {
            Ok(None) => {
                let bin = mgr.binary.lock().unwrap().clone().unwrap_or_default();
                return serde_json::json!({
                    "running": true,
                    "pid": child.id(),
                    "binary": bin
                });
            }
            Ok(Some(status)) => {
                *guard = None;
                return serde_json::json!({
                    "running": false,
                    "detail": format!("上次进程已退出 ({})", status)
                });
            }
            Err(_) => {
                *guard = None;
            }
        }
    }
    let found = find_runner_binary().map(|p| p.to_string_lossy().to_string());
    let detail = if found.is_some() {
        "已找到本机 baton-runner，点击即可后台启动".to_string()
    } else {
        "未在同目录或 PATH 找到 baton-runner 可执行文件".to_string()
    };
    serde_json::json!({
        "running": false,
        "binary": found,
        "detail": detail
    })
}

#[tauri::command]
fn start_local_runner(mgr: State<'_, RunnerManager>) -> Result<serde_json::Value, String> {
    {
        let mut guard = mgr.child.lock().unwrap();
        if let Some(child) = guard.as_mut() {
            if matches!(child.try_wait(), Ok(None)) {
                return Ok(serde_json::json!({ "running": true, "pid": child.id() }));
            }
            *guard = None;
        }
    }

    let bin = find_runner_binary()
        .ok_or_else(|| "未找到 baton-runner 可执行文件，请先将其放到同目录或 PATH 中".to_string())?;
    let mut cmd = Command::new(&bin);
    cmd.arg("run")
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());

    #[cfg(target_os = "windows")]
    {
        const CREATE_NO_WINDOW: u32 = 0x08000000;
        cmd.creation_flags(CREATE_NO_WINDOW);
    }

    let child = cmd.spawn().map_err(|e| format!("启动 baton-runner 失败: {}", e))?;
    let pid = child.id();
    let bin_str = bin.to_string_lossy().to_string();
    *mgr.child.lock().unwrap() = Some(child);
    *mgr.binary.lock().unwrap() = Some(bin_str.clone());
    Ok(serde_json::json!({ "running": true, "pid": pid, "binary": bin_str }))
}

#[tauri::command]
fn stop_local_runner(mgr: State<'_, RunnerManager>) -> serde_json::Value {
    mgr.stop_inner();
    serde_json::json!({ "running": false })
}

fn show_main_window(app: &AppHandle) {
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.unminimize();
        let _ = win.show();
        let _ = win.set_focus();
    }
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let mut builder = tauri::Builder::default()
        .manage(RunnerManager::new())
        .plugin(tauri_plugin_notification::init());

    #[cfg(not(any(target_os = "android", target_os = "ios")))]
    {
        builder = builder.plugin(tauri_plugin_autostart::init(
            MacosLauncher::LaunchAgent,
            Some(vec!["--minimized"]),
        ));
    }

    builder
        .setup(|app| {
            let show_i = MenuItem::with_id(app, "show", "打开 Baton", true, None::<&str>)?;
            let quit_i = MenuItem::with_id(app, "quit", "退出 Baton", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&show_i, &quit_i])?;

            let mut tray_builder = TrayIconBuilder::with_id("baton-tray")
                .menu(&menu)
                .tooltip("Baton — Personal Agent IM")
                .show_menu_on_left_click(false)
                .on_menu_event(|app, event| match event.id.as_ref() {
                    "show" => show_main_window(app),
                    "quit" => {
                        if let Some(mgr) = app.try_state::<RunnerManager>() {
                            mgr.stop_inner();
                        }
                        app.exit(0);
                    }
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if let TrayIconEvent::Click {
                        button: MouseButton::Left,
                        button_state: MouseButtonState::Up,
                        ..
                    } = event
                    {
                        show_main_window(tray.app_handle());
                    }
                });

            if let Some(icon) = app.default_window_icon() {
                tray_builder = tray_builder.icon(icon.clone());
            }
            let _ = tray_builder.build(app)?;

            // Minimize to tray instead of killing app on window close (keeps WS & notifications alive)
            if let Some(win) = app.get_webview_window("main") {
                let win_clone = win.clone();
                win.on_window_event(move |event| {
                    if let WindowEvent::CloseRequested { api, .. } = event {
                        api.prevent_close();
                        let _ = win_clone.hide();
                    }
                });
            }

            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            get_platform_info,
            send_native_notification,
            set_unread_badge,
            get_autostart_status,
            set_autostart_enabled,
            get_local_runner_status,
            start_local_runner,
            stop_local_runner
        ])
        .run(tauri::generate_context!())
        .expect("error while running Baton desktop");
}
