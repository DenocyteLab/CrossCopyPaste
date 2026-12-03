//! Opens the CrossCopyPaste menu on Ctrl+right-click (or Alt+right-click)
//! anywhere. A low-level mouse hook on its own thread watches for the
//! combination, swallows that click so the app underneath doesn't show its
//! own menu, and tells the tray window where to open ours. Every other click
//! passes straight through. The hook gets its own thread so that nothing the
//! tray app does can make the mouse stutter.

use crate::config::RightClickMenu;
use std::sync::Mutex;
use std::sync::atomic::{AtomicBool, AtomicIsize, AtomicU8, Ordering};
use std::sync::mpsc;
use std::thread::{self, JoinHandle};
use std::{mem, ptr};
use windows_sys::Win32::Foundation::{HWND, LPARAM, LRESULT, WPARAM};
use windows_sys::Win32::System::LibraryLoader::GetModuleHandleW;
use windows_sys::Win32::System::Threading::GetCurrentThreadId;
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{GetAsyncKeyState, VK_CONTROL, VK_LWIN, VK_MENU, VK_RWIN, VK_SHIFT};
use windows_sys::Win32::UI::WindowsAndMessaging::{
    CallNextHookEx, GetMessageW, HC_ACTION, MSG, MSLLHOOKSTRUCT, PM_NOREMOVE, PeekMessageW, PostMessageW, PostThreadMessageW, SetWindowsHookExW,
    UnhookWindowsHookEx, WH_MOUSE_LL, WM_APP, WM_QUIT, WM_RBUTTONDOWN, WM_RBUTTONUP, WM_USER,
};

/// Posted to the tray window: wParam = x, lParam = y (screen coordinates).
pub const WM_POINTER_MENU: u32 = WM_APP + 3;

static NOTIFY: AtomicIsize = AtomicIsize::new(0);
static TRIGGER: AtomicU8 = AtomicU8::new(0);
static SWALLOW_UP: AtomicBool = AtomicBool::new(false);
static THREAD: Mutex<Option<(u32, JoinHandle<()>)>> = Mutex::new(None);

pub fn install(notify: HWND, menu: RightClickMenu) -> Result<(), String> {
    uninstall();
    let trigger = match menu {
        RightClickMenu::Off => return Ok(()),
        RightClickMenu::CtrlRightClick => 1,
        RightClickMenu::AltRightClick => 2,
    };
    NOTIFY.store(notify as isize, Ordering::SeqCst);
    TRIGGER.store(trigger, Ordering::SeqCst);

    let (tx, rx) = mpsc::channel();
    let handle = thread::spawn(move || unsafe {
        let mut msg: MSG = mem::zeroed();
        PeekMessageW(&mut msg, ptr::null_mut(), WM_USER, WM_USER, PM_NOREMOVE); // create the message queue
        let hook = SetWindowsHookExW(WH_MOUSE_LL, Some(mouse_proc), GetModuleHandleW(ptr::null()), 0);
        let _ = tx.send((GetCurrentThreadId(), !hook.is_null()));
        if hook.is_null() {
            return;
        }
        while GetMessageW(&mut msg, ptr::null_mut(), 0, 0) > 0 {} // hooks run inside GetMessage
        UnhookWindowsHookEx(hook);
    });
    match rx.recv() {
        Ok((tid, true)) => {
            *THREAD.lock().unwrap() = Some((tid, handle));
            Ok(())
        }
        _ => {
            let _ = handle.join();
            Err("Couldn't watch the mouse, so the pointer menu is off.".into())
        }
    }
}

pub fn uninstall() {
    if let Some((tid, handle)) = THREAD.lock().unwrap().take() {
        unsafe { PostThreadMessageW(tid, WM_QUIT, 0, 0) };
        let _ = handle.join();
    }
    SWALLOW_UP.store(false, Ordering::SeqCst);
}

fn held(vk: u16) -> bool {
    unsafe { GetAsyncKeyState(vk as i32) < 0 }
}

fn trigger_held() -> bool {
    let (ctrl, alt) = (held(VK_CONTROL), held(VK_MENU));
    let others = held(VK_SHIFT) || held(VK_LWIN) || held(VK_RWIN);
    match TRIGGER.load(Ordering::Relaxed) {
        1 => ctrl && !alt && !others,
        2 => alt && !ctrl && !others,
        _ => false,
    }
}

unsafe extern "system" fn mouse_proc(code: i32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
    if code == HC_ACTION as i32 {
        match wparam as u32 {
            WM_RBUTTONDOWN if trigger_held() => {
                let info = unsafe { &*(lparam as *const MSLLHOOKSTRUCT) };
                SWALLOW_UP.store(true, Ordering::SeqCst);
                let hwnd = NOTIFY.load(Ordering::SeqCst) as HWND;
                unsafe { PostMessageW(hwnd, WM_POINTER_MENU, info.pt.x as isize as WPARAM, info.pt.y as LPARAM) };
                return 1; // swallowed: the app underneath never sees it
            }
            WM_RBUTTONUP if SWALLOW_UP.swap(false, Ordering::SeqCst) => return 1,
            _ => {}
        }
    }
    unsafe { CallNextHookEx(ptr::null_mut(), code, wparam, lparam) }
}
