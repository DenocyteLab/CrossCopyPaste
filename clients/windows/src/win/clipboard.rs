//! Reading and writing Unicode text on the Windows clipboard.

use super::util::wide;
use std::{ptr, thread, time::Duration};
use windows_sys::Win32::Foundation::{GlobalFree, HWND};
use windows_sys::Win32::System::DataExchange::{
    CloseClipboard, EmptyClipboard, GetClipboardData, GetClipboardSequenceNumber, IsClipboardFormatAvailable, OpenClipboard, RegisterClipboardFormatW,
    SetClipboardData,
};
use windows_sys::Win32::System::Memory::{GMEM_MOVEABLE, GlobalAlloc, GlobalLock, GlobalSize, GlobalUnlock};
use windows_sys::Win32::System::Ole::CF_UNICODETEXT;

const CF_TEXT: u32 = CF_UNICODETEXT as u32;

/// Formats that tell Windows not to keep a copy in Clipboard History (Win+V)
/// or sync it to the cloud. A DWORD 0 in each means "no".
pub const PRIVACY_FORMATS: [&str; 2] = ["CanIncludeInClipboardHistory", "CanUploadToCloudClipboard"];

struct Open;

impl Drop for Open {
    fn drop(&mut self) {
        unsafe { CloseClipboard() };
    }
}

/// Opens the clipboard, retrying briefly if another app has it open.
fn open(hwnd: HWND) -> Result<Open, String> {
    for _ in 0..20 {
        if unsafe { OpenClipboard(hwnd) } != 0 {
            return Ok(Open);
        }
        thread::sleep(Duration::from_millis(25));
    }
    Err("The clipboard is in use by another app. Try again.".into())
}

/// The clipboard's text, or `None` if it holds no text. `limit` is the most
/// bytes of UTF-8 the caller takes: far more isn't even read (each UTF-16 unit
/// is at least half a byte as sent, where `\r\n` becomes `\n`), so a huge
/// clipboard can't stall the app or use up its memory; `too_large` says so.
pub fn get_text(hwnd: HWND, limit: u64, too_large: impl FnOnce() -> String) -> Result<Option<String>, String> {
    let _open = open(hwnd)?;
    unsafe {
        if IsClipboardFormatAvailable(CF_TEXT) == 0 {
            return Ok(None);
        }
        let h = GetClipboardData(CF_TEXT);
        if h.is_null() {
            return Ok(None);
        }
        let p = GlobalLock(h) as *const u16;
        if p.is_null() {
            return Err("Couldn't read the clipboard.".into());
        }
        let units = GlobalSize(h) / 2;
        let data = std::slice::from_raw_parts(p, units);
        let len = data.iter().position(|&c| c == 0).unwrap_or(units);
        if len as u64 / 2 > limit {
            GlobalUnlock(h);
            return Err(too_large());
        }
        let text = String::from_utf16_lossy(&data[..len]);
        GlobalUnlock(h);
        Ok(Some(text))
    }
}

/// Replaces the clipboard with `text`. With `private`, Windows is asked to
/// keep it out of Clipboard History and Cloud Clipboard. Returns the
/// clipboard sequence number afterwards, to detect later changes.
pub fn set_text(hwnd: HWND, text: &str, private: bool) -> Result<u32, String> {
    let units: Vec<u16> = text.encode_utf16().chain(Some(0)).collect();
    {
        let _open = open(hwnd)?;
        unsafe {
            EmptyClipboard();
            put(CF_TEXT, units.as_ptr() as *const u8, units.len() * 2)?;
            if private {
                for name in PRIVACY_FORMATS {
                    let fmt = RegisterClipboardFormatW(wide(name).as_ptr());
                    if fmt != 0 {
                        let zero = 0u32;
                        let _ = put(fmt, &zero as *const u32 as *const u8, 4);
                    }
                }
            }
        }
    }
    Ok(unsafe { GetClipboardSequenceNumber() })
}

unsafe fn put(format: u32, data: *const u8, len: usize) -> Result<(), String> {
    unsafe {
        let h = GlobalAlloc(GMEM_MOVEABLE, len);
        if h.is_null() {
            return Err("Out of memory while copying to the clipboard.".into());
        }
        let p = GlobalLock(h) as *mut u8;
        if p.is_null() {
            GlobalFree(h);
            return Err("Couldn't write to the clipboard.".into());
        }
        ptr::copy_nonoverlapping(data, p, len);
        GlobalUnlock(h);
        if SetClipboardData(format, h).is_null() {
            GlobalFree(h);
            return Err("Couldn't write to the clipboard.".into());
        }
        Ok(()) // the clipboard owns h now
    }
}

/// Changes every time anything is copied.
pub fn sequence() -> u32 {
    unsafe { GetClipboardSequenceNumber() }
}

/// Empties the clipboard, but only if nothing new was copied since `seq`.
pub fn clear_if_unchanged(hwnd: HWND, seq: u32) -> bool {
    if unsafe { GetClipboardSequenceNumber() } != seq {
        return false;
    }
    match open(hwnd) {
        Ok(_open) => unsafe { EmptyClipboard() != 0 },
        Err(_) => false,
    }
}

/// Whether a registered clipboard format is currently present (self-test).
pub fn has_format(hwnd: HWND, name: &str) -> bool {
    let Ok(_open) = open(hwnd) else { return false };
    unsafe {
        let fmt = RegisterClipboardFormatW(wide(name).as_ptr());
        fmt != 0 && IsClipboardFormatAvailable(fmt) != 0
    }
}
