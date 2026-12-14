use std::sync::Mutex;
use std::time::Duration;

use tauri::image::Image;
use tauri::menu::{CheckMenuItem, Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{App, AppHandle, Manager, Wry};

use crate::clipboard::apply_double_copy_setting;
use crate::hub::load_hub_config;
use crate::windows::QuickWindow;
use crate::AppState;

const TRAY_ICON_PNG: &[u8] = include_bytes!("../icons/tray-icon.png");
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

    #[cfg(target_os = "macos")]
    let dc_label = "Double-⌘C Stash";
    #[cfg(not(target_os = "macos"))]
    let dc_label = "Double-Ctrl+C Stash";

    let quick_capture_item =
        MenuItem::with_id(app, "quick_capture", "Quick Capture", true, None::<&str>)?;
    let quick_find_item = MenuItem::with_id(app, "quick_find", "Quick Find", true, None::<&str>)?;
    let show_item = MenuItem::with_id(app, "toggle", "Open wzyrm", true, None::<&str>)?;
    let sep1 = PredefinedMenuItem::separator(app)?;
    let double_copy_item = CheckMenuItem::with_id(
        app,
        "double_copy",
        dc_label,
        true,
        cfg.double_copy_enabled,
        None::<&str>,
    )?;
    let sep2 = PredefinedMenuItem::separator(app)?;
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
            &sep1,
            &double_copy_item,
            &sep2,
            &quit_item,
        ],
    )?;

    let icon = Image::from_bytes(TRAY_ICON_PNG).or_else(|_| {
        app.default_window_icon()
            .cloned()
            .ok_or_else(|| tauri::Error::AssetNotFound("tray icon".into()))
    })?;

    #[cfg_attr(not(target_os = "macos"), allow(unused_mut))]
    let mut builder = TrayIconBuilder::with_id(TRAY_ID)
        .icon(icon)
        .tooltip("wzyrm")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            "quick_capture" => QuickWindow::Capture.toggle(app),
            "quick_find" => QuickWindow::Find.toggle(app),
            "toggle" => show_main_window(app),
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
        });

    #[cfg(target_os = "macos")]
    {
        builder = builder.icon_as_template(true);
    }

    builder.build(app)?;
    Ok(())
}
