//! Windows' toast notifications, under the app's own name and icon, so the
//! app can hide them after the time chosen in the window (2–10 seconds) and
//! clear them from the notification center. Tray balloons, the fallback,
//! stay as long as Windows decides.

use super::util::{DISPLAY_NAME, wide};
use std::path::Path;
use std::ptr;
use windows::Data::Xml::Dom::XmlDocument;
use windows::UI::Notifications::{ToastNotification, ToastNotificationManager, ToastNotifier};
use windows::core::HSTRING;
use windows_sys::Win32::System::Registry::{HKEY, HKEY_CURRENT_USER, KEY_SET_VALUE, REG_SZ, RegCloseKey, RegCreateKeyExW, RegSetValueExW};
use windows_sys::Win32::UI::Shell::SetCurrentProcessExplicitAppUserModelID;

/// The app's identity for notifications (registered under HKCU, no installer needed).
const AUMID: &str = "com.crosscopypaste";

pub struct Toasts {
    notifier: Option<ToastNotifier>,
    current: Option<ToastNotification>,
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
        Toasts { notifier, current: None }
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
        let shown = (|| -> windows::core::Result<ToastNotification> {
            let doc = XmlDocument::new()?;
            doc.LoadXml(&HSTRING::from(xml))?;
            let toast = ToastNotification::CreateToastNotification(&doc)?;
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

    /// Hides the current notification and clears ours from the notification
    /// center: clips' notifications aren't worth keeping.
    pub fn hide(&mut self) {
        if let (Some(notifier), Some(toast)) = (&self.notifier, self.current.take()) {
            let _ = notifier.Hide(&toast);
            if let Ok(history) = ToastNotificationManager::History() {
                let _ = history.ClearWithId(&HSTRING::from(AUMID));
            }
        }
    }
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
