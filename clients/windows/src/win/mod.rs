//! Everything that touches Windows APIs.

mod autostart;
mod clipboard;
mod dpapi;
mod keys;
mod pointer;
mod selftest;
mod setup;
mod theme;
mod toast;
mod tray;
mod util;
mod webauthn;
mod window;

pub fn main() {
    let args: Vec<String> = std::env::args().collect();
    match args.get(1).map(String::as_str) {
        Some("--self-test") => std::process::exit(selftest::run(args.get(2).map(String::as_str))),
        Some("--version") => util::message_box(&format!("{} {}", util::DISPLAY_NAME, env!("CARGO_PKG_VERSION")), false),
        _ => tray::run(),
    }
}
