mod sidecar;
#[cfg(feature = "package-smoke")]
mod package_smoke;

use serde_json::Value;
use sidecar::{EngineHub, EngineStatus};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use tauri::image::Image;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{
    AppHandle, Emitter, LogicalSize, Manager, PhysicalPosition, PhysicalSize, RunEvent, State,
    Theme, WindowEvent,
};
use tauri_plugin_clipboard_manager::ClipboardExt;
use tauri_plugin_global_shortcut::{GlobalShortcutExt, ShortcutState};

struct AppState {
    hub: Arc<EngineHub>,
    close_to_tray: AtomicBool,
    window_shown: AtomicBool,
    always_on_top: AtomicBool,
    mini_mode: AtomicBool,
    saved_full_bounds: Mutex<Option<(PhysicalSize<u32>, PhysicalPosition<i32>)>>,
}

fn reveal_window_once(app: &AppHandle) {
    let state = app.state::<AppState>();
    if !state.window_shown.swap(true, Ordering::SeqCst) {
        show_main_window(app);
    }
}

#[tauri::command]
fn window_ready(app: AppHandle) {
    reveal_window_once(&app);
    #[cfg(feature = "package-smoke")]
    package_smoke::on_window_ready(&app);
}

#[tauri::command]
async fn media_rpc(
    state: State<'_, AppState>,
    method: String,
    params: Option<Value>,
    timeout_secs: Option<u64>,
) -> Result<Value, String> {
    state
        .hub
        .call_media(&method, params.unwrap_or(Value::Null), timeout_secs.unwrap_or(120))
        .await
}

#[tauri::command]
async fn pan_rpc(
    state: State<'_, AppState>,
    method: String,
    params: Option<Value>,
    timeout_secs: Option<u64>,
) -> Result<Value, String> {
    state
        .hub
        .call_pan(&method, params.unwrap_or(Value::Null), timeout_secs.unwrap_or(180))
        .await
}

#[tauri::command]
fn engine_status(state: State<'_, AppState>) -> EngineStatus {
    state.hub.status()
}

#[tauri::command]
fn restart_pan(state: State<'_, AppState>) -> Result<(), String> {
    state.hub.restart_pan()
}

#[tauri::command]
fn set_close_to_tray(state: State<'_, AppState>, enabled: bool) {
    state.close_to_tray.store(enabled, Ordering::Relaxed);
}

#[tauri::command]
fn set_app_theme(app: AppHandle, theme: String) {
    if let Some(win) = app.get_webview_window("main") {
        let target = match theme.as_str() {
            "light" => Some(Theme::Light),
            "dark" => Some(Theme::Dark),
            _ => None,
        };
        let _ = win.set_theme(target);
    }
}

#[tauri::command]
fn read_clipboard_text(app: AppHandle) -> Result<String, String> {
    app.clipboard().read_text().map_err(|e| e.to_string())
}

#[tauri::command]
fn set_always_on_top(
    app: AppHandle,
    state: State<'_, AppState>,
    enabled: bool,
) -> Result<bool, String> {
    if let Some(win) = app.get_webview_window("main") {
        win.set_always_on_top(enabled).map_err(|e| e.to_string())?;
        state.always_on_top.store(enabled, Ordering::Relaxed);
        return Ok(enabled);
    }
    Err("main window not available".to_string())
}

#[tauri::command]
fn set_mini_mode(
    app: AppHandle,
    state: State<'_, AppState>,
    enabled: bool,
) -> Result<bool, String> {
    let win = app
        .get_webview_window("main")
        .ok_or_else(|| "main window not available".to_string())?;

    let was_mini = state.mini_mode.load(Ordering::Relaxed);
    if enabled == was_mini {
        return Ok(enabled);
    }

    if enabled {
        // Save full-mode inner size + outer position before shrinking
        if let (Ok(size), Ok(pos)) = (win.inner_size(), win.outer_position()) {
            if let Ok(mut guard) = state.saved_full_bounds.lock() {
                *guard = Some((size, pos));
            }
        }
        let _ = win.unmaximize();
        win.set_min_size(Some(LogicalSize::new(380.0, 320.0)))
            .map_err(|e| e.to_string())?;
        win.set_size(LogicalSize::new(430.0, 480.0))
            .map_err(|e| e.to_string())?;
        state.mini_mode.store(true, Ordering::Relaxed);
    } else {
        win.set_min_size(Some(LogicalSize::new(840.0, 560.0)))
            .map_err(|e| e.to_string())?;
        let restored = state
            .saved_full_bounds
            .lock()
            .ok()
            .and_then(|mut g| g.take());
        if let Some((size, pos)) = restored {
            let _ = win.set_size(size);
            let _ = win.set_position(pos);
        } else {
            let _ = win.set_size(LogicalSize::new(1274.0, 720.0));
            let _ = win.center();
        }
        state.mini_mode.store(false, Ordering::Relaxed);
    }
    Ok(enabled)
}

#[tauri::command]
fn read_text_file(path: String) -> Result<String, String> {
    use std::io::Read;
    let file = std::fs::File::open(&path).map_err(|e| format!("无法读取文件：{e}"))?;
    let mut buf = Vec::new();
    // Cap at 4 MiB so accidental binary drops never exhaust memory
    file.take(4 * 1024 * 1024)
        .read_to_end(&mut buf)
        .map_err(|e| format!("读取文件内容失败：{e}"))?;
    Ok(String::from_utf8_lossy(&buf).into_owned())
}

fn show_main_window(app: &AppHandle) {
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.unminimize();
        let _ = win.show();
        let _ = win.set_focus();
    }
}

fn setup_tray(app: &tauri::App) -> tauri::Result<()> {
    let show_item = MenuItem::with_id(app, "show", "显示 Sift", true, None::<&str>)?;
    let parse_item = MenuItem::with_id(app, "parse_clip", "解析剪贴板链接", true, None::<&str>)?;
    let sep = PredefinedMenuItem::separator(app)?;
    let quit_item = MenuItem::with_id(app, "quit", "退出 Sift", true, None::<&str>)?;
    let menu = Menu::with_items(app, &[&show_item, &parse_item, &sep, &quit_item])?;

    #[cfg(target_os = "macos")]
    let icon = Image::from_bytes(include_bytes!("../icons/tray-template.png"))?;
    #[cfg(not(target_os = "macos"))]
    let icon = Image::from_bytes(include_bytes!("../icons/32x32.png"))?;

    let builder = TrayIconBuilder::with_id("sift-tray")
        .tooltip("Sift · 析流")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id.as_ref() {
            "show" => show_main_window(app),
            "parse_clip" => {
                show_main_window(app);
                let _ = app.emit("sift-hotkey-parse", ());
            }
            "quit" => {
                let state = app.state::<AppState>();
                state.hub.shutdown_all();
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

    #[cfg(target_os = "macos")]
    let builder = builder.icon_templated(icon);
    #[cfg(not(target_os = "macos"))]
    let builder = builder.icon(icon);

    builder.build(app)?;
    Ok(())
}

pub fn run() {
    let builder = tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_notification::init())
        .plugin(
            tauri_plugin_global_shortcut::Builder::new()
                .with_handler(|app, _shortcut, event| {
                    if event.state() == ShortcutState::Pressed {
                        show_main_window(app);
                        let _ = app.emit("sift-hotkey-parse", ());
                    }
                })
                .build(),
        )
        .setup(|app| {
            let hub = EngineHub::new(app.handle().clone());
            // Spawn Go sidecar off the main UI thread so WKWebView boots in parallel
            let hub_bg = hub.clone();
            std::thread::Builder::new()
                .name("sift-engine-boot".to_string())
                .spawn(move || {
                    hub_bg.start_all();
                })
                .ok();
            app.manage(AppState {
                hub,
                close_to_tray: AtomicBool::new(true),
                window_shown: AtomicBool::new(false),
                always_on_top: AtomicBool::new(false),
                mini_mode: AtomicBool::new(false),
                saved_full_bounds: Mutex::new(None),
            });

            // Safety fallback: guarantee the window becomes visible even if JS fails to signal ready
            let app_fallback = app.handle().clone();
            std::thread::Builder::new()
                .name("sift-window-fallback".to_string())
                .spawn(move || {
                    std::thread::sleep(std::time::Duration::from_millis(1500));
                    reveal_window_once(&app_fallback);
                })
                .ok();

            if let Err(e) = setup_tray(app) {
                eprintln!("[Sift] Tray init warning: {e}");
            }

            // Register default Ctrl+Alt+D (Ctrl+Option+D on macOS) global shortcut (best-effort)
            if let Err(e) = app.global_shortcut().register("Control+Alt+KeyD") {
                eprintln!("[Sift] Global shortcut warning: {e}");
            }

            Ok(())
        })
        .on_window_event(|window, event| {
            if let WindowEvent::CloseRequested { api, .. } = event {
                let state = window.state::<AppState>();
                if state.close_to_tray.load(Ordering::Relaxed) {
                    api.prevent_close();
                    let _ = window.hide();
                } else {
                    state.hub.shutdown_all();
                }
            }
        })
        .invoke_handler(tauri::generate_handler![
            media_rpc,
            pan_rpc,
            engine_status,
            restart_pan,
            set_close_to_tray,
            set_app_theme,
            set_always_on_top,
            set_mini_mode,
            read_text_file,
            read_clipboard_text,
            window_ready,
        ]);

    let app = builder
        .build(tauri::generate_context!())
        .expect("error while building Sift Tauri application");

    app.run(|app_handle, event| match event {
        #[cfg(target_os = "macos")]
        RunEvent::Reopen {
            has_visible_windows,
            ..
        } => {
            if !has_visible_windows {
                show_main_window(app_handle);
            }
        }
        RunEvent::Exit => {
            let state = app_handle.state::<AppState>();
            state.hub.shutdown_all();
        }
        _ => {}
    });
}
