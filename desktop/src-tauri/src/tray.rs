use std::sync::Mutex;
use std::time::Duration;

use tauri::image::Image;
use tauri::menu::{CheckMenuItem, Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{App, AppHandle, Emitter, Manager, Wry};

use crate::clipboard::{apply_double_copy_setting, get_double_copy_capabilities};
use crate::hub::load_hub_config;
use crate::windows::QuickWindow;
use crate::AppState;

#[cfg(any(target_os = "macos", test))]
const TRAY_TEMPLATE_PNG: &[u8] = include_bytes!("../icons/tray-icon.png");
#[cfg(any(not(target_os = "macos"), test))]
const TRAY_TILE_PNG: &[u8] = include_bytes!("../icons/32x32.png");
pub const TRAY_ID: &str = "wzyrm-tray";

pub struct TrayState {
    double_copy_item: Mutex<Option<CheckMenuItem<Wry>>>,
}

impl Default for TrayState {
    fn default() -> Self {
        Self::new()
    }
}

impl TrayState {
    pub fn new() -> Self {
        Self {
            double_copy_item: Mutex::new(None),
        }
    }
}

pub fn sync_double_copy_menu(app: &AppHandle, enabled: bool) {
    if let Ok(guard) = app.state::<AppState>().tray.double_copy_item.lock() {
        if let Some(item) = guard.as_ref() {
            let _ = item.set_checked(enabled);
        }
    }
}

pub fn flash_tray_tooltip(app: &AppHandle, message: String) {
    let app_handle = app.clone();
    if let Some(tray) = app_handle.tray_by_id(TRAY_ID) {
        let _ = tray.set_tooltip(Some(message));
        tauri::async_runtime::spawn(async move {
            tokio::time::sleep(Duration::from_millis(2500)).await;
            if let Some(tray) = app_handle.tray_by_id(TRAY_ID) {
                let _ = tray.set_tooltip(Some("wzyrm"));
            }
        });
    }
}

fn toggle_main_window(app: &AppHandle) {
    let Some(window) = app.get_webview_window("main") else {
        return;
    };

    let is_visible = window.is_visible().unwrap_or(false);
    let is_minimized = window.is_minimized().unwrap_or(false);
    let is_focused = window.is_focused().unwrap_or(false);

    if is_visible && !is_minimized && is_focused {
        let _ = window.hide();
    } else {
        let _ = window.unminimize();
        let _ = window.show();
        let _ = window.set_focus();
    }
}

pub fn show_main_window(app: &AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.unminimize();
        let _ = window.show();
        let _ = window.set_focus();
    }
}

pub fn setup_tray(app: &App) -> tauri::Result<()> {
    let cfg = load_hub_config(app.handle());

    let capabilities = get_double_copy_capabilities();
    let dc_label = if !capabilities.supported {
        "Double-Copy unavailable on this system"
    } else if cfg!(target_os = "macos") {
        "Double-Copy Stash (Cmd+C twice)"
    } else {
        "Double-Copy Stash (Ctrl+C twice)"
    };

    let quick_capture_item =
        MenuItem::with_id(app, "quick_capture", "Quick Capture", true, None::<&str>)?;
    let quick_find_item = MenuItem::with_id(app, "quick_find", "Quick Find", true, None::<&str>)?;
    let show_item = MenuItem::with_id(app, "toggle", "Open wzyrm", true, None::<&str>)?;
    let safe_theme_item = MenuItem::with_id(
        app,
        "open_safe_theme",
        "Open Without Custom Theme",
        true,
        None::<&str>,
    )?;
    let sep1 = PredefinedMenuItem::separator(app)?;
    let double_copy_item = CheckMenuItem::with_id(
        app,
        "double_copy",
        dc_label,
        capabilities.supported,
        capabilities.supported && cfg.double_copy_enabled,
        None::<&str>,
    )?;
    let sep2 = PredefinedMenuItem::separator(app)?;
    let updates_item = MenuItem::with_id(app, "updates", "Check for Updates…", true, None::<&str>)?;
    let quit_item = MenuItem::with_id(app, "quit", "Quit wzyrm (Stop Hub)", true, None::<&str>)?;

    if let Ok(mut guard) = app.state::<AppState>().tray.double_copy_item.lock() {
        *guard = Some(double_copy_item.clone());
    }

    let menu = Menu::with_items(
        app,
        &[
            &quick_capture_item,
            &quick_find_item,
            &show_item,
            &safe_theme_item,
            &sep1,
            &double_copy_item,
            &sep2,
            &updates_item,
            &quit_item,
        ],
    )?;

    let builder = TrayIconBuilder::with_id(TRAY_ID);
    #[cfg(target_os = "macos")]
    let builder = builder
        .icon(Image::from_bytes(TRAY_TEMPLATE_PNG)?)
        .icon_as_template(true);
    #[cfg(not(target_os = "macos"))]
    let builder = builder.icon(Image::from_bytes(TRAY_TILE_PNG)?);

    builder
        .tooltip("wzyrm")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            "quick_capture" => QuickWindow::Capture.toggle(app),
            "quick_find" => QuickWindow::Find.toggle(app),
            "toggle" => show_main_window(app),
            "open_safe_theme" => crate::open_main_window_safe_theme(app),
            "updates" => {
                show_main_window(app);
                let _ = app.emit_to("main", "wzyrm://check-updates", ());
            }
            "double_copy" => {
                let next = !app.state::<AppState>().clipboard.is_enabled();
                let _ = apply_double_copy_setting(app, next, true);
            }
            "quit" => {
                let state = app.state::<AppState>();
                state.clipboard.stop();
                state.hub.stop_managed();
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
                toggle_main_window(tray.app_handle());
            }
        })
        .build(app)?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tray_template_has_a_black_glyph_on_transparency() {
        let icon = Image::from_bytes(TRAY_TEMPLATE_PNG).unwrap();
        assert_eq!((icon.width(), icon.height()), (44, 44));
        let pixels = icon.rgba().chunks_exact(4);
        assert!(pixels.clone().all(|p| p[3] == 0 || p[..3] == [0; 3]));
        assert!(pixels.clone().filter(|p| p[3] == 255).count() > pixels.len() / 10);
        assert!(pixels.clone().filter(|p| p[3] == 0).count() > pixels.len() / 2);
    }

    #[test]
    fn non_template_tray_has_a_light_backdrop() {
        let icon = Image::from_bytes(TRAY_TILE_PNG).unwrap();
        assert_eq!((icon.width(), icon.height()), (32, 32));
        assert!(icon.rgba().chunks_exact(4).any(|p| p == [255; 4]));
        assert!(icon.rgba().chunks_exact(4).any(|p| p == [24, 24, 27, 255]));
    }
}
