// Prevents an additional console window on Windows in release builds.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    #[cfg(target_os = "macos")]
    if std::env::args_os().nth(1).as_deref() == Some(std::ffi::OsStr::new("--version")) {
        println!("wzyrm-desktop v{}", env!("CARGO_PKG_VERSION"));
        return;
    }
    wzyrm_desktop_lib::run();
}
