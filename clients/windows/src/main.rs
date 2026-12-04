//! CrossCopyPaste for Windows: a tray app that sends the clipboard to your
//! CrossCopyPaste server and receives clips from it, using global hotkeys.
#![cfg_attr(windows, windows_subsystem = "windows")]
#![cfg_attr(not(windows), allow(dead_code))]

mod argon2;
mod b64;
mod client;
mod cloud;
mod config;
mod hotkey;
mod icon;
mod proto;
mod reports;
mod targets;
mod text;
mod ui;
#[cfg(windows)]
mod win;

fn main() {
    #[cfg(windows)]
    win::main();

    #[cfg(not(windows))]
    {
        eprintln!("ccopy is the CrossCopyPaste tray app for Windows. On Linux or macOS, use the ccopy command (clients/cli).");
        std::process::exit(1);
    }
}
