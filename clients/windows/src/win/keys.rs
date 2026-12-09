//! The window the user is working in, and pressing copy/paste in it.

use crate::targets::{self, AppKind, Keys};
use std::{mem, ptr};
use windows_sys::Win32::Foundation::{CloseHandle, HWND, POINT};
use windows_sys::Win32::System::Threading::{
    AttachThreadInput, GetCurrentThreadId, OpenProcess, PROCESS_NAME_WIN32, PROCESS_QUERY_LIMITED_INFORMATION, QueryFullProcessImageNameW,
};
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{
    GetAsyncKeyState, INPUT, INPUT_0, INPUT_KEYBOARD, KEYBDINPUT, KEYEVENTF_EXTENDEDKEY, KEYEVENTF_KEYUP, MAPVK_VK_TO_VSC, MapVirtualKeyW, SendInput,
    VK_CONTROL, VK_INSERT, VK_LWIN, VK_MENU, VK_RWIN, VK_SHIFT,
};
use windows_sys::Win32::UI::WindowsAndMessaging::{
    BringWindowToTop, GA_ROOT, GetAncestor, GetClassNameW, GetForegroundWindow, GetWindowThreadProcessId, IsWindow, SetForegroundWindow, WindowFromPoint,
};

/// A top-level window and how to copy/paste in it.
#[derive(Clone, Copy)]
pub struct Target {
    pub hwnd: HWND,
    pub kind: AppKind,
}

impl Target {
    fn of(hwnd: HWND) -> Option<Target> {
        if hwnd.is_null() {
            return None;
        }
        let root = unsafe { GetAncestor(hwnd, GA_ROOT) };
        let hwnd = if root.is_null() { hwnd } else { root };
        Some(Target { hwnd, kind: targets::classify(&class_name(hwnd), &exe_path(hwnd)) })
    }

    pub fn is_alive(&self) -> bool {
        unsafe { IsWindow(self.hwnd) != 0 }
    }

    pub fn is_foreground(&self) -> bool {
        Target::of(unsafe { GetForegroundWindow() }).is_some_and(|t| t.hwnd == self.hwnd)
    }
}

/// The window that has keyboard focus.
pub fn foreground() -> Option<Target> {
    Target::of(unsafe { GetForegroundWindow() })
}

/// The window under a screen point.
pub fn at(x: i32, y: i32) -> Option<Target> {
    Target::of(unsafe { WindowFromPoint(POINT { x, y }) })
}

fn class_name(hwnd: HWND) -> String {
    let mut buf = [0u16; 256];
    let n = unsafe { GetClassNameW(hwnd, buf.as_mut_ptr(), buf.len() as i32) };
    String::from_utf16_lossy(&buf[..n.max(0) as usize])
}

fn exe_path(hwnd: HWND) -> String {
    let mut pid = 0u32;
    unsafe { GetWindowThreadProcessId(hwnd, &mut pid) };
    if pid == 0 {
        return String::new();
    }
    unsafe {
        let process = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, 0, pid);
        if process.is_null() {
            return String::new();
        }
        let mut buf = [0u16; 1024];
        let mut len = buf.len() as u32;
        let ok = QueryFullProcessImageNameW(process, PROCESS_NAME_WIN32, buf.as_mut_ptr(), &mut len);
        CloseHandle(process);
        if ok == 0 { String::new() } else { String::from_utf16_lossy(&buf[..len as usize]) }
    }
}

/// Whether any modifier key (Shift, Ctrl, Alt, Win) is physically held down.
pub fn modifiers_held() -> bool {
    [VK_SHIFT, VK_CONTROL, VK_MENU, VK_LWIN, VK_RWIN].iter().any(|&vk| unsafe { GetAsyncKeyState(vk as i32) } < 0)
}

/// The non-modifier key that's down right now (a Win32 virtual-key code), for
/// the hotkey boxes: letters and digits whatever the keyboard layout or Shift
/// says they type, F1–F24, and the named keys the app knows.
pub fn pressed_key() -> Option<u32> {
    let named = [0x20, 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x2D, 0x2E, 0x13, 0x91];
    (0x41..=0x5A).chain(0x30..=0x39).chain(0x70..=0x87).chain(named).find(|&vk| unsafe { GetAsyncKeyState(vk) } < 0).map(|vk| vk as u32)
}

/// Presses a shortcut in whatever window has focus. False if Windows refused
/// (e.g. the window belongs to an app running as administrator).
pub fn press(keys: Keys) -> bool {
    let (modifier, key, extended) = match keys {
        Keys::CtrlC => (VK_CONTROL, b'C' as u16, false),
        Keys::CtrlV => (VK_CONTROL, b'V' as u16, false),
        Keys::CtrlInsert => (VK_CONTROL, VK_INSERT, true),
        Keys::ShiftInsert => (VK_SHIFT, VK_INSERT, true),
    };
    let inputs = [input(modifier, false, false), input(key, false, extended), input(key, true, extended), input(modifier, true, false)];
    unsafe { SendInput(inputs.len() as u32, inputs.as_ptr(), mem::size_of::<INPUT>() as i32) == inputs.len() as u32 }
}

fn input(vk: u16, up: bool, extended: bool) -> INPUT {
    let mut flags = if up { KEYEVENTF_KEYUP } else { 0 };
    if extended {
        flags |= KEYEVENTF_EXTENDEDKEY;
    }
    INPUT {
        r#type: INPUT_KEYBOARD,
        Anonymous: INPUT_0 {
            ki: KEYBDINPUT { wVk: vk, wScan: unsafe { MapVirtualKeyW(vk as u32, MAPVK_VK_TO_VSC) } as u16, dwFlags: flags, time: 0, dwExtraInfo: 0 },
        },
    }
}

/// Gives keyboard focus back to `hwnd` (e.g. after our menu took it).
pub fn bring_to_front(hwnd: HWND) {
    unsafe {
        let current = GetForegroundWindow();
        if current == hwnd {
            return;
        }
        // Windows only lets the foreground thread move focus; borrow its input state.
        let theirs = GetWindowThreadProcessId(current, ptr::null_mut());
        let ours = GetCurrentThreadId();
        let attached = theirs != 0 && theirs != ours && AttachThreadInput(ours, theirs, 1) != 0;
        SetForegroundWindow(hwnd);
        BringWindowToTop(hwnd);
        if attached {
            AttachThreadInput(ours, theirs, 0);
        }
    }
}
