//! Everything that touches Windows APIs.

mod autostart;
mod clipboard;
mod dpapi;
mod keys;
mod owner_menu;
mod pointer;
mod selftest;
mod setup;
mod theme;
mod toast;
mod tray;
mod update;
mod util;
mod webauthn;
mod window;

pub fn main() {
    // Windows read it before this ran (the exe's DLLs come from System32 only):
    // used here, so the linker keeps it.
    std::hint::black_box(&crate::load_config::LOAD_CONFIG);
    // Libraries loaded by name later come from System32 only too, never from
    // the exe's folder (a portable copy may be in the Downloads folder) or the
    // current one.
    unsafe {
        use windows_sys::Win32::System::LibraryLoader::{LOAD_LIBRARY_SEARCH_SYSTEM32, SetDefaultDllDirectories};
        SetDefaultDllDirectories(LOAD_LIBRARY_SEARCH_SYSTEM32);
    }
    let args: Vec<String> = std::env::args().collect();
    match args.get(1).map(String::as_str) {
        Some("--self-test") => std::process::exit(selftest::run(args.get(2).map(String::as_str))),
        Some("--version") => util::message_box(&format!("{} {}", util::DISPLAY_NAME, env!("CARGO_PKG_VERSION")), false),
        _ => tray::run(),
    }
}
