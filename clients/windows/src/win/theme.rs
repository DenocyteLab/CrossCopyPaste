//! Following Windows' light/dark app mode (Settings > Personalization >
//! Colors > "Choose your app mode").
//!
//! The window draws itself in either mode; this gives it the matching title
//! bar (a documented DWM attribute) and lets the tray menus follow too, with
//! uxtheme's (unnamed) preferred-app-mode switch, as Explorer and Notepad do.
//! Each call degrades to the light look if Windows doesn't support it.

use super::util::wide;
use std::ptr;
use windows_sys::Win32::Foundation::{ERROR_SUCCESS, HMODULE, HWND, LPARAM};
use windows_sys::Win32::Graphics::Dwm::DwmSetWindowAttribute;
use windows_sys::Win32::System::LibraryLoader::{GetProcAddress, LOAD_LIBRARY_SEARCH_SYSTEM32, LoadLibraryExW};
use windows_sys::Win32::System::Registry::{HKEY_CURRENT_USER, RRF_RT_REG_DWORD, RegGetValueW};

/// True when Windows is set to dark mode for apps.
pub fn apps_use_dark() -> bool {
    let mut value: u32 = 1;
    let mut size = 4u32;
    let rc = unsafe {
        RegGetValueW(
            HKEY_CURRENT_USER,
            wide(r"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize").as_ptr(),
            wide("AppsUseLightTheme").as_ptr(),
            RRF_RT_REG_DWORD,
            ptr::null_mut(),
            (&mut value as *mut u32).cast(),
            &mut size,
        )
    };
    rc == ERROR_SUCCESS && value == 0
}

/// True if a WM_SETTINGCHANGE means the light/dark mode may have changed.
pub fn is_theme_change(lparam: LPARAM) -> bool {
    if lparam == 0 {
        return false;
    }
    let p = lparam as *const u16;
    let expected: Vec<u16> = "ImmersiveColorSet".encode_utf16().collect();
    (0..=expected.len()).all(|i| {
        let c = unsafe { *p.add(i) };
        if i == expected.len() { c == 0 } else { c == expected[i] }
    })
}

/// Lets this app's context menus (the tray menus) follow dark mode.
/// uxtheme ordinal 135 is SetPreferredAppMode (Windows 10 1903+); 136 is FlushMenuThemes.
pub fn follow_system_for_menus() {
    unsafe {
        let uxtheme = uxtheme();
        if uxtheme.is_null() {
            return;
        }
        if let Some(set_mode) = GetProcAddress(uxtheme, 135usize as *const u8) {
            let set_mode: unsafe extern "system" fn(i32) -> i32 = std::mem::transmute(set_mode);
            set_mode(1); // AllowDark: follow the system setting
        }
    }
    refresh_menus();
}

/// Windows' own uxtheme.dll: from System32 only, never one lying next to the
/// exe (a portable copy may be in the Downloads folder).
fn uxtheme() -> HMODULE {
    unsafe { LoadLibraryExW(wide("uxtheme.dll").as_ptr(), ptr::null_mut(), LOAD_LIBRARY_SEARCH_SYSTEM32) }
}

/// Re-reads the mode for menus after it changed.
pub fn refresh_menus() {
    unsafe {
        let uxtheme = uxtheme();
        if !uxtheme.is_null()
            && let Some(flush) = GetProcAddress(uxtheme, 136usize as *const u8)
        {
            let flush: unsafe extern "system" fn() = std::mem::transmute(flush);
            flush();
        }
    }
}

/// Dark or light title bar (DWMWA_USE_IMMERSIVE_DARK_MODE; 19 on older Windows 10).
pub fn set_title_bar(hwnd: HWND, dark: bool) {
    let value: i32 = dark as i32;
    unsafe {
        if DwmSetWindowAttribute(hwnd, 20, (&value as *const i32).cast(), 4) != 0 {
            DwmSetWindowAttribute(hwnd, 19, (&value as *const i32).cast(), 4);
        }
    }
}
