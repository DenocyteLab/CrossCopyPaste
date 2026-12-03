//! The app's window (ui/app.slint): created when it's opened and dropped when
//! it's closed, so it costs nothing while it isn't on screen. It shows a
//! `View` the tray app builds, and sends every click back as a `Command`.

use super::util::wide;
use super::{keys, theme};
use crate::config::HIDE_AFTER_CHOICES;
use crate::ui::{self, AppWindow, Screen, Theme};
use raw_window_handle::{HasWindowHandle, RawWindowHandle};
use slint::{CloseRequestResponse, ComponentHandle, SharedString};
use std::cell::RefCell;
use std::mem;
use std::path::PathBuf;
use windows_sys::Win32::Foundation::HWND;
use windows_sys::Win32::UI::Controls::Dialogs::{GetOpenFileNameW, OFN_FILEMUSTEXIST, OFN_NOCHANGEDIR, OFN_PATHMUSTEXIST, OPENFILENAMEW};

/// What the window asks the app to do.
pub enum Command {
    Send,
    Receive,
    PasteCode,
    Connect(String),
    Trust,
    ChooseCa(PathBuf),
    TrustBack,
    /// "Join this account", or not.
    Join,
    JoinCancel,
    Rename(String),
    Retry,
    SetUpAgain,
    /// A setting changed: its config.ini key and new value.
    Setting(&'static str, String),
    Autostart(bool),
    HotkeyFocus(usize, bool),
    HotkeyKey {
        index: usize,
        text: String,
        ctrl: bool,
        alt: bool,
        shift: bool,
        win: bool,
    },
    EditConfig,
    OpenLink(String),
    // Cross Copy Paste Cloud.
    SignIn {
        email: String,
        password: String,
    },
    /// To a step: 0 signing in; 1 the email, 2 the code, 3 a password.
    CloudGo(usize),
    SendCode(String),
    CheckCode(String),
    ResendCode,
    CreateAccount(String),
    /// "Use your own server" (true), or the Cloud (false).
    UseOwnServer(bool),
    /// Setting up again: leave it as it is.
    CancelSetup,
    GoPremium,
    ManageAccount,
    SignOut,
    DeleteAccount(String),
    /// "Sign in with a passkey".
    SignInPasskey,
    /// After a passkey that can't unlock: the password.
    Unlock(String),
    /// Giving up on unlocking: sign this PC out again.
    UnlockSignOut,
}

/// What the window shows.
#[derive(Default)]
pub struct View {
    pub screen: Screen,
    pub setup_hint: String,
    pub setup_hint_is_error: bool,
    pub setup_notice: String,
    pub connecting: bool,
    pub join_account: String,
    pub join_host: String,
    /// What this PC leaves by joining; empty if it isn't set up.
    pub join_leaves: String,
    pub trust_host: String,
    pub fingerprint: String,
    pub ready: bool,
    pub status_text: String,
    pub host: String,
    /// Shown instead of Send and Receive: title and detail.
    pub problem: Option<(String, String)>,
    pub send_hotkey: String,
    pub receive_hotkey: String,
    pub sending: bool,
    pub receiving: bool,
    pub device_name: String,
    /// "local", "web" or "" (not known yet).
    pub via: String,
    /// The last clip: sent, name, app, "2 min ago · 87 characters".
    pub last: Option<(bool, String, String, String)>,
    pub notify: bool,
    pub hide_after: u32,
    pub right_click_menu: bool,
    pub right_click_label: String,
    pub autostart: bool,
    pub history: bool,
    pub clear_after: u32,
    /// Send selection, receive and paste, send clipboard, receive.
    pub hotkeys: [Option<String>; 4],
    pub hotkey_hint: Option<String>,
    // Cross Copy Paste Cloud.
    /// The setup screen shows the setup code (your own server), not the Cloud.
    pub own_server: bool,
    /// Setting up again: there's something to go back to.
    pub can_cancel: bool,
    /// 0 signing in; creating an account: 1 the email, 2 the code, 3 a password.
    pub cloud_step: i32,
    pub cloud_error: String,
    /// Signing in on a full plan: what to do; and whether it's Premium that's full.
    pub plan_full: String,
    pub plan_full_premium: bool,
    pub cloud_busy: bool,
    /// "No email? Send a new one in 0:42", or "" once it may be asked for.
    pub resend_wait: String,
    /// Signed in to the Cloud: the account section.
    pub cloud: bool,
    pub account_email: String,
    pub account_plan: String,
    pub premium_offer: bool,
    /// On Premium: its badge.
    pub premium: bool,
    pub delete_error: String,
    pub delete_busy: bool,
    /// The problem card's button ("Set up again", "Sign in again").
    pub problem_action: String,
    /// Windows can sign in with a passkey (and asked for one now).
    pub passkeys: bool,
    pub passkey_busy: bool,
    /// After a passkey that can't unlock: the address it signed in to.
    pub unlock_email: String,
}

thread_local! {
    static WINDOW: RefCell<Option<AppWindow>> = const { RefCell::new(None) };
}

fn with_window<R>(f: impl FnOnce(&AppWindow) -> R) -> Option<R> {
    WINDOW.with(|w| w.try_borrow().ok().and_then(|w| w.as_ref().map(f)))
}

pub fn is_open() -> bool {
    with_window(|_| ()).is_some()
}

/// Opens the window (or brings it to the front) showing `view`.
pub fn open(view: &View, on_command: fn(Command)) {
    if !is_open() {
        match create(on_command) {
            Ok(w) => WINDOW.with(|cell| *cell.borrow_mut() = Some(w)),
            Err(e) => return super::util::message_box(&format!("Couldn't open the window: {e}"), true),
        }
        refresh(view);
        with_window(|w| {
            w.set_setup_code(SharedString::new());
            let _ = w.show();
        });
    } else {
        refresh(view);
    }
    if let Some(hwnd) = hwnd() {
        theme::set_title_bar(hwnd, theme::apps_use_dark());
        keys::bring_to_front(hwnd);
    }
}

fn create(on_command: fn(Command)) -> Result<AppWindow, slint::PlatformError> {
    let w = AppWindow::new()?;
    let theme = w.global::<Theme>();
    theme.set_dark(theme::apps_use_dark());
    let fonts = PathBuf::from(std::env::var_os("WINDIR").unwrap_or_else(|| "C:\\Windows".into())).join("Fonts");
    theme.set_font(if fonts.join("SegUIVar.ttf").exists() { "Segoe UI Variable Text" } else { "Segoe UI" }.into());
    theme.set_mono(if fonts.join("CascadiaMono.ttf").exists() { "Cascadia Mono" } else { "Consolas" }.into());
    w.set_logo(ui::logo(88));
    w.set_version(env!("CARGO_PKG_VERSION").into());

    let weak = w.as_weak();
    w.on_send(move || on_command(Command::Send));
    w.on_receive(move || on_command(Command::Receive));
    w.on_paste_code(move || on_command(Command::PasteCode));
    let code = weak.clone();
    w.on_connect(move || {
        if let Some(w) = code.upgrade() {
            on_command(Command::Connect(w.get_setup_code().to_string()));
        }
    });
    w.on_trust(move || on_command(Command::Trust));
    let owner = weak.clone();
    w.on_choose_ca(move || {
        if let Some(path) = owner.upgrade().and_then(|_| hwnd()).and_then(choose_ca) {
            on_command(Command::ChooseCa(path));
        }
    });
    w.on_trust_back(move || on_command(Command::TrustBack));
    w.on_join(move || on_command(Command::Join));
    w.on_join_cancel(move || on_command(Command::JoinCancel));
    w.on_rename(move |name| on_command(Command::Rename(name.to_string())));
    w.on_retry(move || on_command(Command::Retry));
    w.on_set_up_again(move || on_command(Command::SetUpAgain));
    w.on_problem_clicked(move || on_command(Command::SetUpAgain));
    let opts = weak.clone();
    w.on_option_changed(move |key| {
        let Some(w) = opts.upgrade() else { return };
        let on_off = |b: bool| if b { "true" } else { "false" }.to_string();
        let cmd = match key.as_str() {
            "notifications" => Command::Setting("notifications", on_off(w.get_notify())),
            "hide_notifications_after" => {
                Command::Setting("hide_notifications_after", HIDE_AFTER_CHOICES.get(w.get_hide_after() as usize).copied().unwrap_or(5).to_string())
            }
            "right_click_menu" => Command::Setting("right_click_menu", if w.get_right_click_menu() { "on" } else { "none" }.into()),
            "allow_clipboard_history" => Command::Setting("allow_clipboard_history", on_off(w.get_history())),
            "clear_clipboard_after" => {
                let i = w.get_clear_after() as usize;
                match ui::CLEAR_AFTER.get(i) {
                    Some(s) => Command::Setting("clear_clipboard_after", s.to_string()),
                    None => return, // the custom value from config.ini: unchanged
                }
            }
            "autostart" => Command::Autostart(w.get_autostart()),
            _ => return,
        };
        on_command(cmd);
    });
    w.on_hotkey_focus(move |i, focused| on_command(Command::HotkeyFocus(i as usize, focused)));
    w.on_hotkey_key(move |i, text, ctrl, alt, shift, win| {
        on_command(Command::HotkeyKey { index: i as usize, text: text.to_string(), ctrl, alt, shift, win });
    });
    w.on_edit_config(move || on_command(Command::EditConfig));
    w.on_open_link(move |url| on_command(Command::OpenLink(url.to_string())));

    // Cross Copy Paste Cloud.
    let cloud = weak.clone();
    w.on_sign_in(move || {
        if let Some(w) = cloud.upgrade() {
            on_command(Command::SignIn { email: w.get_email().trim().to_string(), password: w.get_password().to_string() });
        }
    });
    w.on_cloud_go(move |step| on_command(Command::CloudGo(step.max(0) as usize)));
    let cloud = weak.clone();
    w.on_send_code(move || {
        if let Some(w) = cloud.upgrade() {
            on_command(Command::SendCode(w.get_email().trim().to_string()));
        }
    });
    let cloud = weak.clone();
    w.on_check_code(move || {
        if let Some(w) = cloud.upgrade() {
            on_command(Command::CheckCode(w.get_code().trim().to_string()));
        }
    });
    w.on_resend_code(move || on_command(Command::ResendCode));
    let cloud = weak.clone();
    w.on_create_account(move || {
        if let Some(w) = cloud.upgrade() {
            on_command(Command::CreateAccount(w.get_new_password().to_string()));
        }
    });
    let rules = weak.clone();
    w.on_password_edited(move |text| {
        if let Some(w) = rules.upgrade() {
            let r = crate::cloud::Rules::check(&text);
            w.set_rule_length(r.length);
            w.set_rule_upper(r.upper);
            w.set_rule_lower(r.lower);
            w.set_rule_digit(r.digit);
            w.set_rules_met(r.met() as i32);
        }
    });
    w.on_use_own_server(move |on| on_command(Command::UseOwnServer(on)));
    w.on_cancel_setup(move || on_command(Command::CancelSetup));
    w.on_go_premium(move || on_command(Command::GoPremium));
    w.on_manage_account(move || on_command(Command::ManageAccount));
    w.on_sign_out(move || on_command(Command::SignOut));
    w.on_delete_account(move |password| on_command(Command::DeleteAccount(password.to_string())));
    w.on_sign_in_passkey(move || on_command(Command::SignInPasskey));
    let cloud = weak.clone();
    w.on_unlock(move || {
        if let Some(w) = cloud.upgrade() {
            on_command(Command::Unlock(w.get_password().to_string()));
        }
    });
    w.on_unlock_sign_out(move || on_command(Command::UnlockSignOut));
    w.window().on_close_requested(|| {
        // Drop the window once Slint is done with it: its memory goes too.
        slint::Timer::single_shot(std::time::Duration::ZERO, || WINDOW.with(|cell| drop(cell.borrow_mut().take())));
        CloseRequestResponse::HideWindow
    });
    Ok(w)
}

/// Shows `view` in the window, if it's open. The text being typed (the setup
/// code, a new name) is left alone.
pub fn refresh(view: &View) {
    with_window(|w| {
        w.set_screen(view.screen);
        w.set_setup_hint(view.setup_hint.as_str().into());
        w.set_setup_hint_is_error(view.setup_hint_is_error);
        w.set_setup_notice(view.setup_notice.as_str().into());
        w.set_connecting(view.connecting);
        w.set_join_account(view.join_account.as_str().into());
        w.set_join_host(view.join_host.as_str().into());
        w.set_join_leaves(view.join_leaves.as_str().into());
        w.set_trust_host(view.trust_host.as_str().into());
        w.set_fingerprint(ui::fingerprint_lines(&view.fingerprint).into());
        w.set_ready(view.ready);
        w.set_status_text(view.status_text.as_str().into());
        w.set_host(view.host.as_str().into());
        let (title, detail) = view.problem.clone().unwrap_or_default();
        w.set_problem_action(if title.is_empty() { "" } else { view.problem_action.as_str() }.into());
        w.set_problem_title(title.into());
        w.set_problem_detail(detail.into());
        w.set_send_hotkey(view.send_hotkey.as_str().into());
        w.set_receive_hotkey(view.receive_hotkey.as_str().into());
        w.set_sending(view.sending);
        w.set_receiving(view.receiving);
        w.set_device_name(view.device_name.as_str().into());
        w.set_via(view.via.as_str().into());
        let (sent, name, app, detail) = view.last.clone().unwrap_or_default();
        w.set_has_last(view.last.is_some());
        w.set_last_sent(sent);
        w.set_last_name(name.into());
        w.set_last_app(app.into());
        w.set_last_detail(detail.into());
        w.set_notify(view.notify);
        w.set_hide_after(HIDE_AFTER_CHOICES.iter().position(|&s| s == view.hide_after).unwrap_or(2) as i32);
        w.set_right_click_menu(view.right_click_menu);
        w.set_right_click_label(view.right_click_label.as_str().into());
        w.set_autostart(view.autostart);
        w.set_history(view.history);
        let (options, index) = ui::clear_after_choice(view.clear_after);
        w.set_clear_after_options(options);
        w.set_clear_after(index);
        w.set_hotkeys(ui::hotkey_rows(&view.hotkeys));
        w.set_hotkey_hint(view.hotkey_hint.clone().unwrap_or_else(|| "Click a box and press the keys you want. Backspace turns it off.".into()).into());
        w.set_own_server(view.own_server);
        w.set_can_cancel(view.can_cancel);
        w.set_cloud_step(view.cloud_step);
        w.set_cloud_error(view.cloud_error.as_str().into());
        w.set_plan_full(view.plan_full.as_str().into());
        w.set_plan_full_premium(view.plan_full_premium);
        w.set_cloud_busy(view.cloud_busy);
        w.set_resend_wait(view.resend_wait.as_str().into());
        w.set_cloud(view.cloud);
        w.set_account_email(view.account_email.as_str().into());
        w.set_account_initial(view.account_email.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_default().into());
        w.set_account_plan(view.account_plan.as_str().into());
        w.set_premium_offer(view.premium_offer);
        w.set_premium(view.premium);
        w.set_delete_error(view.delete_error.as_str().into());
        w.set_delete_busy(view.delete_busy);
        w.set_passkeys(view.passkeys);
        w.set_passkey_busy(view.passkey_busy);
        w.set_unlock_email(view.unlock_email.as_str().into());
    });
}

/// The window, to own Windows' passkey window (0 if it isn't open).
pub fn owner() -> isize {
    hwnd().map_or(0, |h| h as isize)
}

/// Signed in (or the account was made): forget what was typed in the secret fields.
pub fn clear_secrets() {
    with_window(|w| {
        w.set_password(SharedString::new());
        w.set_new_password(SharedString::new());
        w.set_code(SharedString::new());
        w.set_delete_password(SharedString::new());
        w.set_deleting(false);
    });
}

/// Puts text in the setup code box (pasted from the clipboard).
pub fn set_setup_code(code: &str) {
    with_window(|w| w.set_setup_code(code.into()));
}

/// The rename worked: back to showing the name.
pub fn rename_done() {
    with_window(|w| w.set_renaming(false));
}

/// Follows Windows' light/dark mode.
pub fn set_dark(dark: bool) {
    with_window(|w| w.global::<Theme>().set_dark(dark));
    if let Some(hwnd) = hwnd() {
        theme::set_title_bar(hwnd, dark);
    }
}

fn hwnd() -> Option<HWND> {
    with_window(|w| match w.window().window_handle().window_handle().map(|h| h.as_raw()) {
        Ok(RawWindowHandle::Win32(h)) => Some(h.hwnd.get() as HWND),
        _ => None,
    })
    .flatten()
}

/// The "Choose ca.crt…" file dialog.
fn choose_ca(owner: HWND) -> Option<PathBuf> {
    let mut file = vec![0u16; 1024];
    let filter: Vec<u16> = "Certificates (*.crt, *.pem, *.cer)\0*.crt;*.pem;*.cer\0All files\0*.*\0\0".encode_utf16().collect();
    let title = wide("Choose the server's ca.crt");
    let mut ofn: OPENFILENAMEW = unsafe { mem::zeroed() };
    ofn.lStructSize = mem::size_of::<OPENFILENAMEW>() as u32;
    ofn.hwndOwner = owner;
    ofn.lpstrFilter = filter.as_ptr();
    ofn.lpstrFile = file.as_mut_ptr();
    ofn.nMaxFile = file.len() as u32;
    ofn.lpstrTitle = title.as_ptr();
    ofn.Flags = OFN_FILEMUSTEXIST | OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR;
    if unsafe { GetOpenFileNameW(&mut ofn) } == 0 {
        return None;
    }
    let len = file.iter().position(|&c| c == 0).unwrap_or(file.len());
    Some(PathBuf::from(String::from_utf16_lossy(&file[..len])))
}
