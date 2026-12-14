//! Cross Copy Paste for Windows: a tray app that sends the clipboard, encrypted,
//! through Cross Copy Paste Cloud or your own server, and receives clips, using
//! global hotkeys.
#![cfg_attr(windows, windows_subsystem = "windows")]
#![cfg_attr(not(windows), allow(dead_code))]

mod account;
mod argon2;
mod b64;
mod client;
mod cloud;
mod config;
mod hotkey;
mod icon;
mod load_config;
mod menu;
mod proto;
mod reports;
mod targets;
mod text;
mod ui;
mod update;
#[cfg(windows)]
mod win;

fn main() {
    #[cfg(windows)]
    win::main();

    #[cfg(not(windows))]
    {
        eprintln!("crosscopypaste.exe is the Cross Copy Paste app for Windows. On a Mac, use the Mac app; on Linux, the ccopy command (clients/cli).");
        std::process::exit(1);
    }
}
