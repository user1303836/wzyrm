pub mod autostart;
pub mod clipboard;
mod backup_key;
mod clipboard_write;
pub mod drag;
pub mod drag_preview;
pub mod export;
pub mod files;
pub mod hub;
pub mod icons;
pub mod links;
pub mod open_with;
pub mod tabs;
pub mod tailscale;
pub mod tray;
pub mod updater;
pub mod windows;

use std::time::Duration;

use tauri::{AppHandle, Emitter, Manager, RunEvent, WebviewUrl, WebviewWindow, WebviewWindowBuilder, WindowEvent};
use url::Url;

pub fn has_safe_theme_arg<I, S>(args: I) -> bool
where
    I: IntoIterator<Item = S>,
    S: AsRef<str>,
{
    args.into_iter()
        .any(|arg| matches!(arg.as_ref(), "--safe-theme" | "--no-custom-theme"))
}

pub fn with_safe_theme_query(url: &Url) -> Url {
    let mut next = url.clone();
    let pairs: Vec<(String, String)> = url
        .query_pairs()
        .filter(|(k, _)| k != "safe-theme")
        .map(|(k, v)| (k.into_owned(), v.into_owned()))
        .collect();
    {
        let mut query = next.query_pairs_mut();
        query.clear();
        for (k, v) in pairs {
            query.append_pair(&k, &v);
        }
        query.append_pair("safe-theme", "1");
    }
    next
}

fn build_main_window(app: &AppHandle, safe_theme: bool) -> tauri::Result<Option<WebviewWindow>> {
    let Some(mut main_cfg) = app.config().app.windows.first().cloned() else {
        return Ok(None);
    };
    if safe_theme {
        main_cfg.url = WebviewUrl::App("index.html?safe-theme=1".into());
    }
    let cfg = hub::load_hub_config(app);
    let builder = WebviewWindowBuilder::from_config(app, &main_cfg)?;
    let main_win = links::attach_external_link_handlers(builder).build()?;
    if (cfg.ui_zoom - hub::DEFAULT_UI_ZOOM).abs() > f64::EPSILON {
        let _ = main_win.set_zoom(cfg.ui_zoom);
    }
    let app_for_close = app.clone();
    let win_for_close = main_win.clone();
    main_win.on_window_event(move |event| {
        if let WindowEvent::CloseRequested { api, .. } = event {
            if hub::load_hub_config(&app_for_close).keep_running_in_background {
                api.prevent_close();
                let _ = win_for_close.hide();
                tray::flash_tray_tooltip(
                    &app_for_close,
                    "wzyrm — Running in background".to_string(),
                );
            }
        }
    });
    Ok(Some(main_win))
}

pub fn open_main_window_safe_theme(app: &AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        tray::show_main_window(app);
        if let Ok(current) = window.url() {
            let target = with_safe_theme_query(&current);
            let _ = window.navigate(target);
        }
        let _ = app.emit_to("main", "wzyrm://enter-safe-theme", ());
    } else if let Ok(Some(window)) = build_main_window(app, true) {
        let _ = window.show();
        let _ = window.set_focus();
    }
}

pub struct AppState {
    pub http_client: reqwest::Client,
    pub hub: hub::HubManager,
    pub icons: icons::FileIconCache,
    pub outbound_drag: drag::OutboundDragTracker,
    pub windows: windows::WindowManager,
    pub clipboard: clipboard::ClipboardWatcher,
    pub tray: tray::TrayState,
    pub updater: tokio::sync::Mutex<updater::PendingUpdate>,
}

impl AppState {
    fn new() -> Self {
        let http_client = reqwest::Client::builder()
            .user_agent(concat!("wzyrm-desktop/", env!("CARGO_PKG_VERSION")))
            .connect_timeout(Duration::from_secs(5))
            .build()
            .expect("failed to construct HTTP client");

        Self {
            http_client,
            hub: hub::HubManager::new(),
            icons: icons::FileIconCache::new(),
            outbound_drag: drag::OutboundDragTracker::new(),
            windows: windows::WindowManager::new(),
            clipboard: clipboard::ClipboardWatcher::new(),
            tray: tray::TrayState::new(),
            updater: Default::default(),
        }
    }
}

fn app_context() -> tauri::Context<tauri::Wry> {
    tauri::generate_context!()
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .plugin(tauri_plugin_global_shortcut::Builder::new().build())
        .plugin(tauri_plugin_updater::Builder::new().build())
        .manage(AppState::new())
        .setup(|app| {
            #[cfg(target_os = "macos")]
            icons::set_dock_icon();

            let cfg = hub::load_hub_config(app.handle());
            if cfg.autostart_local && hub::is_loopback_url(&cfg.url) {
                hub::autostart_local_hub(app.handle());
            }

            // Build `main` from tauri.conf.json here so external link navigation & target=_blank handlers attach.
            let safe_theme = has_safe_theme_arg(std::env::args().skip(1));
            build_main_window(app.handle(), safe_theme)?;

            tray::setup_tray(app)?;

            windows::register_shortcuts(app.handle(), &cfg);

            if cfg.double_copy_enabled && clipboard::get_double_copy_capabilities().supported {
                app.state::<AppState>()
                    .clipboard
                    .set_enabled(app.handle(), true);
            }

            // Support passing local files via CLI args (e.g. dropping onto Windows .exe).
            let cli_files: Vec<std::path::PathBuf> = std::env::args_os()
                .skip(1)
                .map(std::path::PathBuf::from)
                .filter(|p| p.is_file())
                .collect();
            windows::stash_desktop_drop(app.handle(), cli_files);

            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            drag::prepare_drag_files,
            drag::prepare_png_drag,
            drag::prepare_wav_drag,
            drag::start_native_drag,
            drag::is_outbound_drag_active,
            drag::reveal_in_finder,
            drag::reveal_in_file_manager,
            drag::save_attachment_to_downloads,
            hub::get_hub_config,
            hub::set_device_preferences,
            hub::set_hub_config,
            hub::check_local_hub,
            hub::start_local_hub,
            hub::stop_local_hub,
            tailscale::discover_tailscale_hubs,
            updater::get_updater_info,
            updater::check_for_update,
            updater::install_update,
            hub::get_ui_zoom,
            hub::set_ui_zoom,
            hub::get_host_settings,
            hub::set_host_settings,
            files::pick_folder,
            files::pick_local_file_digest,
            files::pick_take_folder,
            backup_key::save_backup_key,
            export::export_workspace_folder,
            export::take_publish_originals,
            export::plan_take_filenames,
            export::cancel_take_publish,
            open_with::list_open_with_apps,
            open_with::open_attachment_with,
            icons::get_file_type_icon,
            windows::show_quick_capture,
            windows::hide_quick_capture,
            windows::get_quick_capture_shortcut,
            windows::set_quick_capture_shortcut,
            windows::show_quick_find,
            windows::hide_quick_find,
            windows::get_quick_find_shortcut,
            windows::set_quick_find_shortcut,
            windows::open_quick_find_result,
            windows::open_shelf_window,
            windows::close_shelf_window,
            windows::open_float_window,
            windows::get_float_payload,
            windows::close_float_window,
            windows::stash_files_to_hub,
            clipboard_write::copy_attachment_to_clipboard,
            clipboard_write::copy_png_bytes_to_clipboard,
            clipboard_write::copy_text_to_clipboard,
            clipboard::get_double_copy_capabilities,
            clipboard::get_double_copy_enabled,
            clipboard::set_double_copy_enabled,
            links::open_external_url,
            tabs::open_urls_in_new_browser_window,
            tabs::detect_browser_tabs,
            tabs::close_browser_window,
        ])
        .build(app_context())
        .expect("error while building wzyrm desktop application");

    #[cfg(target_os = "macos")]
    let mut mouse_monitor = drag::macos::monitor_presses();
    app.run(move |app_handle, event| match event {
        RunEvent::Exit => {
            #[cfg(target_os = "macos")]
            drop(mouse_monitor.take());
            let state = app_handle.state::<AppState>();
            state.clipboard.stop();
            state.hub.stop_managed();
        }
        #[cfg(target_os = "macos")]
        RunEvent::Opened { urls } => {
            let paths: Vec<std::path::PathBuf> = urls
                .into_iter()
                .filter_map(|u| u.to_file_path().ok())
                .filter(|p| p.is_file())
                .collect();
            windows::stash_desktop_drop(app_handle, paths);
        }
        #[cfg(target_os = "macos")]
        RunEvent::Reopen {
            has_visible_windows: false,
            ..
        } => {
            tray::show_main_window(app_handle);
        }
        _ => {}
    });
}

#[cfg(test)]
mod safe_theme_tests {
    use super::*;

    #[test]
    fn safe_theme_cli_args_are_detected() {
        assert!(!has_safe_theme_arg(["foo.png", "--other"]));
        assert!(has_safe_theme_arg(["--safe-theme"]));
        assert!(has_safe_theme_arg(["file.txt", "--no-custom-theme"]));
    }

    #[test]
    fn with_safe_theme_query_sets_flag_and_preserves_other_parts() {
        let tauri_url = Url::parse("tauri://localhost/index.html#channel/general").unwrap();
        assert_eq!(
            with_safe_theme_query(&tauri_url).as_str(),
            "tauri://localhost/index.html?safe-theme=1#channel/general"
        );

        let dev_url = Url::parse("http://127.0.0.1:5173/?foo=bar&safe-theme=0#feed").unwrap();
        assert_eq!(
            with_safe_theme_query(&dev_url).as_str(),
            "http://127.0.0.1:5173/?foo=bar&safe-theme=1#feed"
        );
    }
}
