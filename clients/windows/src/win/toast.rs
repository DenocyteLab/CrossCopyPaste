//! Windows' toast notifications, under the app's own name and icon, so the
//! app can hide them after the time chosen in the window (2–10 seconds) and
//! clear them from the notification center. Tray balloons, the fallback,
//! stay as long as Windows decides. The update notice is apart: it has
//! buttons, and stays until it's used.

use super::util::{DISPLAY_NAME, wide};
use std::path::Path;
use std::ptr;
use windows::Data::Xml::Dom::XmlDocument;
use windows::Foundation::TypedEventHandler;
use windows::UI::Notifications::{ToastActivatedEventArgs, ToastNotification, ToastNotificationManager, ToastNotifier};
use windows::core::{HSTRING, IInspectable, Interface};
use windows_sys::Win32::System::Registry::{HKEY, HKEY_CURRENT_USER, KEY_SET_VALUE, REG_SZ, RegCloseKey, RegCreateKeyExW, RegSetValueExW};
use windows_sys::Win32::UI::Shell::SetCurrentProcessExplicitAppUserModelID;
use windows_sys::Win32::UI::WindowsAndMessaging::PostMessageW;

/// The app's identity for notifications (registered under HKCU, no installer needed).
const AUMID: &str = "com.crosscopypaste";
/// The notification center's groups: the clips' notifications, cleared once
/// hidden, and the update notice, which isn't.
const CLIPS: &str = "clips";
const UPDATE: &str = "update";

/// What a click on the update notice posts to the tray window, as its wParam.
pub const CLICKED_UPDATE: usize = 1;
pub const CLICKED_NOTICE: usize = 0;

pub struct Toasts {
    notifier: Option<ToastNotifier>,
    current: Option<ToastNotification>,
    /// Numbers the clips' notifications, each with a tag of its own.
    shown: u32,
    /// Kept while it's up, so that a click on it still reaches the app.
    update: Option<ToastNotification>,
}

impl Toasts {
    /// Registers the app for notifications, with its icon written to `dir`.
    pub fn new(dir: &Path) -> Toasts {
        let icon = dir.join("icon.png");
        if !icon.exists() {
            let _ = std::fs::write(&icon, crate::icon::png_file(64));
        }
        register(&icon);
        unsafe { SetCurrentProcessExplicitAppUserModelID(wide(AUMID).as_ptr()) };
        let notifier = ToastNotificationManager::CreateToastNotifierWithId(&HSTRING::from(AUMID)).ok();
        // An update notice an earlier run left (Windows was restarted, or the
        // update was installed): its buttons would reach nothing now.
        if notifier.is_some() {
            remove_group(UPDATE);
        }
        Toasts { notifier, current: None, shown: 0, update: None }
    }

    /// Shows a notification; false if toasts aren't available (use a balloon).
    /// `long` keeps it up past Windows' usual few seconds, until it's hidden.
    pub fn show(&mut self, title: &str, body: &str, long: bool) -> bool {
        let Some(notifier) = &self.notifier else { return false };
        let xml = format!(
            r#"<toast duration="{}"><visual><binding template="ToastGeneric"><text>{}</text><text>{}</text></binding></visual><audio silent="true"/></toast>"#,
            if long { "long" } else { "short" },
            escape(title),
            escape(body)
        );
        self.shown = self.shown.wrapping_add(1);
        let tag = format!("clip{}", self.shown);
        let shown = (|| -> windows::core::Result<ToastNotification> {
            let toast = toast(&xml)?;
            toast.SetTag(&HSTRING::from(tag))?;
            toast.SetGroup(&HSTRING::from(CLIPS))?;
            notifier.Show(&toast)?;
            Ok(toast)
        })();
        match shown {
            Ok(toast) => {
                if let Some(previous) = self.current.replace(toast) {
                    let _ = notifier.Hide(&previous);
                }
                true
            }
            Err(_) => false,
        }
    }

    /// Hides the current notification and clears the clips' from the
    /// notification center: they aren't worth keeping.
    pub fn hide(&mut self) {
        if let (Some(notifier), Some(toast)) = (&self.notifier, self.current.take()) {
            let _ = notifier.Hide(&toast);
            remove_group(CLIPS);
        }
    }

    /// Shows the update notice, with `button` ("Update") and "Not now"; false
    /// if toasts aren't available. Windows says a click on it, while the app
    /// runs, with an event: the button posts `message` to `hwnd` with
    /// CLICKED_UPDATE, the notice itself with CLICKED_NOTICE, and "Not now"
    /// only closes it. It replaces an earlier notice, and the clips'
    /// notifications neither hide nor clear it.
    pub fn show_update(&mut self, title: &str, body: &str, button: &str, hwnd: isize, message: u32) -> bool {
        self.hide_update();
        let Some(notifier) = &self.notifier else { return false };
        let xml = format!(
            concat!(
                r#"<toast duration="long" launch="notice"><visual><binding template="ToastGeneric"><text>{}</text><text>{}</text></binding></visual>"#,
                r#"<actions><action content="{}" arguments="update" activationType="foreground"/><action content="Not now" arguments="later" activationType="foreground"/></actions>"#,
                r#"<audio silent="true"/></toast>"#
            ),
            escape(title),
            escape(body),
            escape(button)
        );
        let shown = (|| -> windows::core::Result<ToastNotification> {
            let toast = toast(&xml)?;
            toast.SetTag(&HSTRING::from(UPDATE))?;
            toast.SetGroup(&HSTRING::from(UPDATE))?;
            // On one of Windows' threads: the tray window does the rest.
            toast.Activated(&TypedEventHandler::<ToastNotification, IInspectable>::new(move |_, args| {
                let clicked = args.as_ref().and_then(|a| a.cast::<ToastActivatedEventArgs>().ok()).and_then(|a| a.Arguments().ok()).unwrap_or_default();
                let wparam = match clicked.to_string().as_str() {
                    "update" => CLICKED_UPDATE,
                    "later" => return Ok(()),
                    _ => CLICKED_NOTICE,
                };
                unsafe { PostMessageW(hwnd as _, message, wparam, 0) };
                Ok(())
            }))?;
            notifier.Show(&toast)?;
            Ok(toast)
        })();
        match shown {
            Ok(toast) => {
                self.update = Some(toast);
                true
            }
            Err(_) => false,
        }
    }

    /// Hides the update notice, and takes it out of the notification center:
    /// the update started, or the app is quitting (or Windows is ending),
    /// after which a click on it would reach nothing.
    pub fn hide_update(&mut self) {
        let Some(notifier) = &self.notifier else { return };
        if let Some(toast) = self.update.take() {
            let _ = notifier.Hide(&toast);
        }
        remove_group(UPDATE);
    }
}

/// Takes the app's notifications in `group` out of the notification center.
fn remove_group(group: &str) {
    if let Ok(history) = ToastNotificationManager::History() {
        let _ = history.RemoveGroupWithId(&HSTRING::from(group), &HSTRING::from(AUMID));
    }
}

fn toast(xml: &str) -> windows::core::Result<ToastNotification> {
    let doc = XmlDocument::new()?;
    doc.LoadXml(&HSTRING::from(xml))?;
    ToastNotification::CreateToastNotification(&doc)
}

/// HKCU\Software\Classes\AppUserModelId\<AUMID>: the name and icon Windows
/// shows on the notifications. The uninstaller removes it.
fn register(icon: &Path) {
    let key_path = wide(&format!(r"Software\Classes\AppUserModelId\{AUMID}"));
    let mut key: HKEY = ptr::null_mut();
    unsafe {
        if RegCreateKeyExW(HKEY_CURRENT_USER, key_path.as_ptr(), 0, ptr::null(), 0, KEY_SET_VALUE, ptr::null(), &mut key, ptr::null_mut()) != 0 {
            return;
        }
        for (name, value) in [("DisplayName", DISPLAY_NAME.to_string()), ("IconUri", icon.display().to_string())] {
            let v = wide(&value);
            RegSetValueExW(key, wide(name).as_ptr(), 0, REG_SZ, v.as_ptr().cast(), (v.len() * 2) as u32);
        }
        RegCloseKey(key);
    }
}

fn escape(s: &str) -> String {
    s.replace('&', "&amp;").replace('<', "&lt;").replace('>', "&gt;").replace('"', "&quot;")
}
