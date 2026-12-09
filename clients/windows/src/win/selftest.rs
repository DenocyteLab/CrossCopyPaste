//! `crosscopypaste.exe --self-test [log-file]`: exercises the clipboard and the server
//! end to end, without the tray UI. Overwrites the clipboard and the
//! server's clip. Used for diagnostics and automated testing.

use super::util::{APP_NAME, wide};
use super::{clipboard, setup};
use crate::text;
use std::fmt::Write as _;
use std::path::PathBuf;
use std::ptr;
use windows_sys::Win32::System::Console::{ATTACH_PARENT_PROCESS, AttachConsole};
use windows_sys::Win32::System::LibraryLoader::GetModuleHandleW;
use windows_sys::Win32::UI::WindowsAndMessaging::{CreateWindowExW, HWND_MESSAGE};

pub fn run(log_path: Option<&str>) -> i32 {
    let mut log = String::new();
    let mut failures = 0;
    let mut step = |name: &str, result: Result<String, String>| {
        match result {
            Ok(detail) => writeln!(log, "PASS  {name}{}", if detail.is_empty() { String::new() } else { format!(" ({detail})") }),
            Err(e) => {
                failures += 1;
                writeln!(log, "FAIL  {name}: {e}")
            }
        }
        .ok();
    };

    let dir = setup::config_dir();
    // A message-only window to own the clipboard.
    let hwnd = unsafe {
        CreateWindowExW(
            0,
            wide("STATIC").as_ptr(),
            wide(APP_NAME).as_ptr(),
            0,
            0,
            0,
            0,
            0,
            HWND_MESSAGE,
            ptr::null_mut(),
            GetModuleHandleW(ptr::null()),
            ptr::null(),
        )
    };
    step("create window", if hwnd.is_null() { Err("CreateWindowExW failed".into()) } else { Ok(String::new()) });

    match dir.clone().and_then(|dir| setup::load(&dir).map(|loaded| (dir, loaded))) {
        Err(e) => step("load settings", Err(e)),
        Ok((dir, loaded)) => {
            step("load settings", Ok(format!("{}", dir.display())));
            for w in &loaded.warnings {
                step("settings warning", Err(w.clone()));
            }
            match &loaded.client {
                None => step("set up", Err("not set up yet: paste a setup code in the window first".into())),
                Some(c) => {
                    step("server reachable, token accepted", c.device().map(|d| format!("as {}", d.name)).map_err(|e| e.message));

                    let original = "CrossCopyPaste self-test\r\nline 2: ünïcödé 🎉\r\n";
                    step("write clipboard", clipboard::set_text(hwnd, original, true).map(|_| String::new()));
                    for f in clipboard::PRIVACY_FORMATS {
                        step(&format!("clipboard marked {f}=0"), if clipboard::has_format(hwnd, f) { Ok(String::new()) } else { Err("format missing".into()) });
                    }
                    step("read clipboard back", expect_clipboard(hwnd, original));

                    step("encrypt and send", c.send(&text::to_wire(original), APP_NAME).map(|s| format!("{} characters", s.chars)).map_err(|e| e.message));
                    match c.receive() {
                        Ok(Some(r)) => {
                            step(
                                "receive and decrypt",
                                if r.text == text::to_wire(original) { Ok(format!("from {:?}", r.from)) } else { Err(format!("got {:?}", r.text)) },
                            );
                            step("put received text on clipboard", clipboard::set_text(hwnd, &text::to_windows(&r.text), true).map(|_| String::new()));
                            step("clipboard has Windows line endings", expect_clipboard(hwnd, original));
                        }
                        Ok(None) => step("receive and decrypt", Err("server had nothing".into())),
                        Err(e) => step("receive and decrypt", Err(e.message)),
                    }
                    step("delete clip", c.clear().map(|()| String::new()).map_err(|e| e.message));
                    step(
                        "nothing left",
                        match c.receive() {
                            Ok(None) => Ok(String::new()),
                            other => Err(format!("{other:?}")),
                        },
                    );
                }
            }
        }
    }

    let verdict = if failures == 0 { "ALL PASSED".to_string() } else { format!("{failures} FAILED") };
    let _ = writeln!(log, "{verdict}");
    if let Some(path) = log_path.map(PathBuf::from).or_else(|| dir.ok().map(|dir| dir.join("selftest.log"))) {
        let _ = std::fs::write(&path, &log);
    }
    unsafe { AttachConsole(ATTACH_PARENT_PROCESS) };
    print!("{log}");
    if failures == 0 { 0 } else { 1 }
}

fn expect_clipboard(hwnd: windows_sys::Win32::Foundation::HWND, want: &str) -> Result<String, String> {
    match clipboard::get_text(hwnd, crate::client::MAX_CLIP, String::new) {
        Ok(Some(t)) if t == want => Ok(String::new()),
        Ok(other) => Err(format!("got {other:?}")),
        Err(e) => Err(e),
    }
}
