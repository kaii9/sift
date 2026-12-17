mod sidecar;
#[cfg(feature = "package-smoke")]
mod package_smoke;

use serde_json::Value;
use sidecar::{EngineHub, EngineStatus};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use tokio::sync::Mutex;
use tokio::time::{Duration, Instant};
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
    tray_available: AtomicBool,
    window_shown: AtomicBool,
    always_on_top: AtomicBool,
    saved_full_bounds: Mutex<Option<WindowBounds>>,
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
fn set_app_theme(app: AppHandle, theme: String, canvas: tauri::window::Color) -> tauri::Result<()> {
    if let Some(win) = app.get_webview_window("main") {
        let target = match theme.as_str() {
            "light" => Some(Theme::Light),
            "dark" => Some(Theme::Dark),
            _ => None,
        };
        let _ = win.set_theme(target);
        // Newly exposed pixels can precede WebKit's next paint while expanding.
        // WebviewWindow updates both the host and the under-page background.
        win.set_background_color(Some(canvas))?;
    }
    Ok(())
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

#[derive(Clone, Copy, Debug, PartialEq)]
struct WindowBounds {
    size: PhysicalSize<u32>,
    position: Option<PhysicalPosition<i32>>,
}

impl WindowBounds {
    fn read(win: &tauri::WebviewWindow) -> tauri::Result<Self> {
        Ok(Self {
            size: win.inner_size()?,
            position: win.outer_position().ok(),
        })
    }

    fn interpolate(self, target: Self, t: f64) -> Self {
        // Smoothstep eases both ends without overshooting the minimum size.
        let progress = t * t * (3.0 - 2.0 * t);
        let mix = |a: f64, b: f64| (a + (b - a) * progress).round();
        let position = match (self.position, target.position) {
            (Some(a), Some(b)) => Some(PhysicalPosition::new(
                mix(a.x.into(), b.x.into()) as i32,
                mix(a.y.into(), b.y.into()) as i32,
            )),
            (_, target_pos) => target_pos,
        };
        Self {
            size: PhysicalSize::new(
                mix(self.size.width.into(), target.size.width.into()) as u32,
                mix(self.size.height.into(), target.size.height.into()) as u32,
            ),
            position,
        }
    }
}

async fn resize_window(
    win: &tauri::WebviewWindow,
    start: WindowBounds,
    target: WindowBounds,
    animate: bool,
) -> tauri::Result<()> {
    const DURATION: Duration = Duration::from_millis(280);
    let mut last = start;
    if animate && start != target {
        let began = Instant::now();
        let mut frames = tokio::time::interval(Duration::from_millis(16));
        frames.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);
        loop {
            frames.tick().await;
            let elapsed = began.elapsed();
            if elapsed >= DURATION {
                break;
            }
            let frame = start.interpolate(target, elapsed.as_secs_f64() / DURATION.as_secs_f64());
            if frame.size != last.size {
                win.set_size(frame.size)?;
            }
            if let Some(pos) = frame.position {
                if frame.position != last.position {
                    let _ = win.set_position(pos);
                }
            }
            last = frame;
        }
    }
    win.set_size(target.size)?;
    if let Some(pos) = target.position {
        if start.position != target.position {
            let _ = win.set_position(pos);
        }
    }
    Ok(())
}

#[tauri::command]
async fn set_mini_mode(
    app: AppHandle,
    state: State<'_, AppState>,
    enabled: bool,
    animate: Option<bool>,
) -> Result<bool, String> {
    let win = app
        .get_webview_window("main")
        .ok_or_else(|| "main window not available".to_string())?;

    // A saved frame identifies mini mode. Serialize switches so the return
    // frame can never be replaced by an intermediate animation frame.
    let mut saved = state.saved_full_bounds.lock().await;
    if enabled == saved.is_some() {
        return Ok(enabled);
    }
    let full_min = LogicalSize::new(840.0, 560.0);
    let mini_min = LogicalSize::new(380.0, 320.0);
    let original = WindowBounds::read(&win).map_err(|e| e.to_string())?;
    let (start, target) = if let Some(full) = *saved {
        (original, full)
    } else {
        let scale = win.scale_factor().map_err(|e| e.to_string())?;
        win.unmaximize().map_err(|e| e.to_string())?;
        let start = WindowBounds::read(&win).map_err(|e| e.to_string())?;
        let mini = WindowBounds {
            size: LogicalSize::new(430.0, 480.0).to_physical(scale),
            position: start.position,
        };
        win.set_min_size(Some(mini_min)).map_err(|e| e.to_string())?;
        (start, mini)
    };

    // Keep the smaller constraint until expansion finishes to avoid a jump.
    let result = resize_window(&win, start, target, animate.unwrap_or(true))
        .await
        .and_then(|_| if enabled { Ok(()) } else { win.set_min_size(Some(full_min)) });
    if let Err(error) = result {
        let _ = win.set_min_size(Some(if enabled { full_min } else { mini_min }));
        let _ = win.set_size(original.size);
        if let Some(pos) = original.position {
            let _ = win.set_position(pos);
        }
        return Err(error.to_string());
    }
    *saved = enabled.then_some(original);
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
                tray_available: AtomicBool::new(false),
                window_shown: AtomicBool::new(false),
                always_on_top: AtomicBool::new(false),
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

            match setup_tray(app) {
                Ok(()) => {
                    app.state::<AppState>().tray_available.store(true, Ordering::Relaxed);
                }
                Err(e) => {
                    eprintln!("[Sift] Tray init warning: {e}");
                }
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
                if state.close_to_tray.load(Ordering::Relaxed)
                    && state.tray_available.load(Ordering::Relaxed)
                {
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
