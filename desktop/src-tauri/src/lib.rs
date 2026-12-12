pub mod drag;
pub mod hub;
pub mod tray;

use std::time::Duration;

use tauri::{Manager, RunEvent};

pub struct AppState {
    pub http_client: reqwest::Client,
    pub hub: hub::HubManager,
}

impl AppState {
    fn new() -> Self {
        let http_client = reqwest::Client::builder()
            .user_agent("wzyrm-desktop/0.1.0")
            .connect_timeout(Duration::from_secs(5))
            .build()
            .expect("failed to construct HTTP client");

        Self {
            http_client,
            hub: hub::HubManager::new(),
        }
    }
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .manage(AppState::new())
        .setup(|app| {
            tray::setup_tray(app)?;

            // Auto-start local wzyrmd silently when configured for local mode.
            let cfg = hub::load_hub_config(app.handle());
            if cfg.autostart_local && hub::is_loopback_url(&cfg.url) {
                let handle = app.handle().clone();
                tauri::async_runtime::spawn(async move {
                    let _ = hub::ensure_local_hub_running(&handle).await;
                });
            }

            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            drag::prepare_drag_files,
            drag::start_native_drag,
            drag::reveal_in_finder,
            drag::save_attachment_to_downloads,
            hub::get_hub_config,
            hub::set_hub_config,
            hub::check_local_hub,
            hub::start_local_hub,
            hub::stop_local_hub,
        ])
        .build(tauri::generate_context!())
        .expect("error while building wzyrm desktop application");

    app.run(|app_handle, event| match event {
        RunEvent::Exit => {
            app_handle.state::<AppState>().hub.stop_managed();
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
