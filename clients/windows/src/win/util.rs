//! Small Win32 helpers.

use std::path::{Path, PathBuf};
use std::ptr::null_mut;
use windows_sys::Win32::System::LibraryLoader::GetModuleFileNameW;
use windows_sys::Win32::UI::Shell::ShellExecuteW;
use windows_sys::Win32::UI::WindowsAndMessaging::{MB_ICONERROR, MB_ICONINFORMATION, MB_OK, MB_SETFOREGROUND, MessageBoxW, SW_SHOWNORMAL};

/// Internal name: settings folder, startup entry, single-instance lock. Never changes.
pub const APP_NAME: &str = "CrossCopyPaste";
/// The name people see.
pub const DISPLAY_NAME: &str = "Cross Copy Paste";
pub const REPO_URL: &str = "https://github.com/DenocyteLab/CrossCopyPaste";

/// NUL-terminated UTF-16.
pub fn wide(s: &str) -> Vec<u16> {
    s.encode_utf16().chain(Some(0)).collect()
}

/// Copies `s` into a fixed UTF-16 buffer, truncating and NUL-terminating.
pub fn copy_wide(dst: &mut [u16], s: &str) {
    let mut n = 0;
    for (i, c) in s.encode_utf16().take(dst.len() - 1).enumerate() {
        dst[i] = c;
        n = i + 1;
    }
    // don't leave half a surrogate pair at the end
    if n > 0 && (0xD800..0xDC00).contains(&dst[n - 1]) {
        n -= 1;
    }
    dst[n] = 0;
}

pub fn message_box(text: &str, error: bool) {
    let icon = if error { MB_ICONERROR } else { MB_ICONINFORMATION };
    unsafe { MessageBoxW(null_mut(), wide(text).as_ptr(), wide(DISPLAY_NAME).as_ptr(), MB_OK | icon | MB_SETFOREGROUND) };
}

pub fn exe_path() -> PathBuf {
    let mut buf = vec![0u16; 32768];
    let n = unsafe { GetModuleFileNameW(null_mut(), buf.as_mut_ptr(), buf.len() as u32) } as usize;
    PathBuf::from(String::from_utf16_lossy(&buf[..n]))
}

/// Opens a file, folder or URL with its default handler.
pub fn shell_open(target: &str) {
    unsafe { ShellExecuteW(null_mut(), wide("open").as_ptr(), wide(target).as_ptr(), std::ptr::null(), std::ptr::null(), SW_SHOWNORMAL) };
}

/// Opens a text file in Notepad (an .ini may be associated with something odd).
pub fn edit_in_notepad(path: &Path) {
    let args = format!("\"{}\"", path.display());
    unsafe { ShellExecuteW(null_mut(), wide("open").as_ptr(), wide("notepad.exe").as_ptr(), wide(&args).as_ptr(), std::ptr::null(), SW_SHOWNORMAL) };
}
