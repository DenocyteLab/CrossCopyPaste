//! The app's window (ui/app.slint): created when it's opened and dropped when
//! it's closed, so it costs nothing while it isn't on screen. It shows a
//! `View` the tray app builds, and sends every click back as a `Command`.

use super::{keys, theme};
use crate::config::HIDE_AFTER_CHOICES;
use crate::ui::{self, AppWindow, Dialog, PasskeyRow, Screen, Theme, UpdateState};
use raw_window_handle::{HasWindowHandle, RawWindowHandle};
use slint::{CloseRequestResponse, ComponentHandle, ModelRc, SharedString, VecModel};
use std::cell::{Cell, RefCell};
use std::path::PathBuf;
use std::{mem, ptr};
use windows_sys::Win32::Foundation::{HWND, LPARAM, LRESULT, POINT, RECT, WPARAM};
use windows_sys::Win32::Graphics::Dwm::{DWMWA_EXTENDED_FRAME_BOUNDS, DwmGetWindowAttribute};
use windows_sys::Win32::Graphics::Gdi::{
    GetMonitorInfoW, MONITOR_DEFAULTTONEAREST, MONITOR_DEFAULTTOPRIMARY, MONITORINFO, MonitorFromPoint, MonitorFromWindow,
};
use windows_sys::Win32::UI::HiDpi::{AdjustWindowRectExForDpi, GetDpiForMonitor, MDT_EFFECTIVE_DPI};
use windows_sys::Win32::UI::Shell::{DefSubclassProc, RemoveWindowSubclass, SetWindowSubclass};
use windows_sys::Win32::UI::WindowsAndMessaging::{
    GetClientRect, GetWindowRect, IsIconic, IsZoomed, SWP_NOACTIVATE, SWP_NOZORDER, SetWindowPos, WM_DPICHANGED, WM_ENTERSIZEMOVE, WM_EXITSIZEMOVE,
    WM_NCDESTROY, WS_OVERLAPPEDWINDOW,
};

/// What the window asks the app to do.
pub enum Command {
    Send,
    Receive,
    PasteCode,
    Connect(String),
    /// "Join this account", or not.
    Join,
    JoinCancel,
    Rename(String),
    Retry,
    SetUpAgain,
    /// The button on a problem: set up (or sign in) again, or download an update.
    ProblemAction,
    /// Set up with a server of one's own: "Sign in" to the Cloud instead.
    SignInToCloud,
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
    SignOut,
    // The Account page.
    OpenAccount,
    CloseAccount,
    ChangeEmail,
    EmailAgain,
    EmailCancel,
    ChangePassword,
    AddPasskey,
    /// Remove: which of the page's passkeys.
    RemovePasskey(usize),
    DeleteAccount,
    DialogCancel,
    /// "Use a passkey instead" (true), or the password.
    DialogUsePasskey(bool),
    /// The dialog's button: what its fields hold.
    DialogSubmit(DialogFields),
    /// "Have a promo code?"
    PromoLink,
    /// "Sign in with a passkey".
    SignInPasskey,
    /// After a passkey that can't unlock: the password.
    Unlock(String),
    /// Giving up on unlocking: sign this PC out again.
    UnlockSignOut,
    /// The update: update (or try again), or download the portable file.
    Update,
    /// It couldn't be installed: "Download instead" (its installer).
    UpdateDownload,
}

/// What a dialog's fields hold when its button is clicked.
#[derive(Default)]
pub struct DialogFields {
    pub password: String,
    pub new_password: String,
    pub repeat: String,
    pub email: String,
    pub code: String,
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
    /// What this PC leaves by joining; empty if it isn't set up, or if it
    /// stays at the same address, where the certificate changed.
    pub join_leaves: String,
    /// The setup code brings another certificate at the address this PC is on.
    pub join_certificate_changed: bool,
    pub ready: bool,
    /// On the Cloud, a certificate that isn't trusted: the amber card, above
    /// Send and Receive (the sign-in is kept).
    pub cert_warning: bool,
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
    // The Account page.
    pub page_plan: String,
    pub password_date: String,
    pub password_note: bool,
    pub email_waiting: String,
    pub email_next: String,
    pub email_busy: bool,
    pub passkeys_on: bool,
    /// Name, "Added … · Used …", and whether it unlocks by itself.
    pub passkey_rows: Vec<(String, String, bool)>,
    pub can_add_passkey: bool,
    pub passkey_note: bool,
    // Its dialogs.
    pub dialog: Dialog,
    pub dialog_error: String,
    pub dialog_field_error: bool,
    pub dialog_busy: bool,
    pub dialog_passkey: bool,
    pub can_use_passkey: bool,
    pub confirm_email: bool,
    pub remove_name: String,
    pub premium_price: String,
    pub promo_price: String,
    pub premium_words: String,
    pub premium_devices: String,
    pub promo_entering: bool,
    pub premium_done: bool,
    pub premium_note: String,
    /// The problem card's button ("Set up again", "Sign in again").
    pub problem_action: String,
    /// Its button can't be clicked: the update it offers is under way.
    pub problem_busy: bool,
    /// Windows can sign in with a passkey (and asked for one now).
    pub passkeys: bool,
    pub passkey_busy: bool,
    /// After a passkey that can't unlock: the address it signed in to.
    pub unlock_email: String,
    /// The version line's update: what it says, for which version, and how
    /// far its download is (in percent).
    pub update: UpdateState,
    pub update_version: String,
    pub update_percent: i32,
}

thread_local! {
    static WINDOW: RefCell<Option<AppWindow>> = const { RefCell::new(None) };
    /// The window's width (logical pixels, so the same on screens of other
    /// scales) and its page's height when `fit` last looked: 0 when it has
    /// just opened.
    static FIT_SEEN: Cell<(u32, f32)> = const { Cell::new((0, 0.0)) };
    /// The screen it was last fitted on, and the window's top and bottom as
    /// `fit` left them (so a snapped window can be told from one fitted to
    /// the screen's height).
    static FIT_SCREEN: Cell<isize> = const { Cell::new(0) };
    static FIT_EDGES: Cell<(i32, i32)> = const { Cell::new((0, 0)) };
    /// The user is moving or resizing the window.
    static MOVING: Cell<bool> = const { Cell::new(false) };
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
            if let Some(limit) = opening_limit() {
                w.set_fit_limit(limit);
            }
            let _ = w.show();
        });
        FIT_SEEN.set((0, 0.0));
        if let Some(hwnd) = hwnd() {
            // To fit it again on another screen, or at another scale.
            unsafe { SetWindowSubclass(hwnd, Some(watch), 1, 0) };
        }
        slint::Timer::single_shot(std::time::Duration::ZERO, || fit(false));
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
    w.on_join(move || on_command(Command::Join));
    w.on_join_cancel(move || on_command(Command::JoinCancel));
    w.on_rename(move |name| on_command(Command::Rename(name.to_string())));
    // At most a name's length (proto::MAX_NAME characters), as the server keeps
    // it: what's typed past that is cut at once.
    let draft = weak.clone();
    w.on_name_edited(move |text| {
        if text.chars().count() > crate::proto::MAX_NAME
            && let Some(w) = draft.upgrade()
        {
            w.set_name_draft(text.chars().take(crate::proto::MAX_NAME).collect::<String>().into());
        }
    });
    w.on_retry(move || on_command(Command::Retry));
    w.on_set_up_again(move || on_command(Command::SetUpAgain));
    w.on_sign_in_to_cloud(move || on_command(Command::SignInToCloud));
    w.on_problem_clicked(move || on_command(Command::ProblemAction));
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
    w.on_sign_out(move || on_command(Command::SignOut));
    // The Account page.
    w.on_open_account(move || on_command(Command::OpenAccount));
    w.on_close_account(move || on_command(Command::CloseAccount));
    w.on_change_email(move || on_command(Command::ChangeEmail));
    w.on_email_again(move || on_command(Command::EmailAgain));
    w.on_email_cancel(move || on_command(Command::EmailCancel));
    w.on_change_password(move || on_command(Command::ChangePassword));
    w.on_add_passkey(move || on_command(Command::AddPasskey));
    w.on_remove_passkey(move |i| on_command(Command::RemovePasskey(i.max(0) as usize)));
    w.on_delete_account(move || on_command(Command::DeleteAccount));
    w.on_dialog_cancel(move || on_command(Command::DialogCancel));
    w.on_dialog_use_passkey(move |on| on_command(Command::DialogUsePasskey(on)));
    w.on_promo_link(move || on_command(Command::PromoLink));
    let fields = weak.clone();
    w.on_dialog_submit(move || {
        if let Some(w) = fields.upgrade() {
            on_command(Command::DialogSubmit(DialogFields {
                password: w.get_dialog_password().to_string(),
                new_password: w.get_new_password().to_string(),
                repeat: w.get_repeat_password().to_string(),
                email: w.get_new_email().trim().to_string(),
                code: w.get_promo_code().trim().to_string(),
            }));
        }
    });
    w.on_sign_in_passkey(move || on_command(Command::SignInPasskey));
    let cloud = weak.clone();
    w.on_unlock(move || {
        if let Some(w) = cloud.upgrade() {
            on_command(Command::Unlock(w.get_password().to_string()));
        }
    });
    w.on_unlock_sign_out(move || on_command(Command::UnlockSignOut));
    w.on_update_clicked(move || on_command(Command::Update));
    w.on_update_download(move || on_command(Command::UpdateDownload));
    // Not while Slint is working out the change: once it's done.
    w.on_fit(|| slint::Timer::single_shot(std::time::Duration::ZERO, || fit(false)));
    w.window().on_close_requested(|| {
        // Drop the window once Slint is done with it: its memory goes too.
        slint::Timer::single_shot(std::time::Duration::ZERO, || WINDOW.with(|cell| drop(cell.borrow_mut().take())));
        CloseRequestResponse::HideWindow
    });
    Ok(w)
}

/// The tallest the window opens (logical pixels): the work area of the main
/// screen, where Windows usually puts a new window, less a title bar and
/// borders. `fit` then fits it to the screen it's on.
fn opening_limit() -> Option<f32> {
    unsafe {
        let monitor = MonitorFromPoint(POINT { x: 0, y: 0 }, MONITOR_DEFAULTTOPRIMARY);
        let mut info: MONITORINFO = mem::zeroed();
        info.cbSize = mem::size_of::<MONITORINFO>() as u32;
        if GetMonitorInfoW(monitor, &mut info) == 0 {
            return None;
        }
        let (mut dpi, mut dpi_y) = (96u32, 96u32);
        GetDpiForMonitor(monitor, MDT_EFFECTIVE_DPI, &mut dpi, &mut dpi_y);
        let mut frame = RECT { left: 0, top: 0, right: 0, bottom: 0 };
        AdjustWindowRectExForDpi(&mut frame, WS_OVERLAPPEDWINDOW, 0, 0, dpi);
        let room = (info.rcWork.bottom - info.rcWork.top) - (frame.bottom - frame.top);
        (room > 0).then(|| room as f32 * 96.0 / dpi.max(1) as f32)
    }
}

/// The window's own messages, watched: moved to another screen (once the
/// move is over), or put at another scale (by Windows, or in Settings), it's
/// fitted again, to that screen's work area.
unsafe extern "system" fn watch(hwnd: HWND, msg: u32, wp: WPARAM, lp: LPARAM, _: usize, _: usize) -> LRESULT {
    let refit = || slint::Timer::single_shot(std::time::Duration::ZERO, || fit(true));
    match msg {
        WM_ENTERSIZEMOVE => MOVING.set(true),
        WM_EXITSIZEMOVE => {
            MOVING.set(false);
            if unsafe { MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST) } as isize != FIT_SCREEN.get() {
                refit();
            }
        }
        // Once Windows has resized it for the new scale (below).
        WM_DPICHANGED if !MOVING.get() => refit(),
        WM_NCDESTROY => unsafe {
            RemoveWindowSubclass(hwnd, Some(watch), 1);
        },
        _ => {}
    }
    unsafe { DefSubclassProc(hwnd, msg, wp, lp) }
}

/// Fits the window's height to its content: as tall as the page wants
/// (Slint's layout), up to the work area of the screen it's on (above the
/// taskbar, at that screen's scale), past which the page scrolls. Its top
/// edge stays where it is, unless its bottom would go below the work area:
/// then it moves up. Its width is left alone, and so is a height the user
/// chose, until the content changes: a width the user changed reflows the
/// page, which isn't fitted. Not while it's maximized, minimized or snapped
/// to a side of the screen. `again`: on another screen or at another scale,
/// whatever changed.
fn fit(again: bool) {
    let Some((hwnd, content, scale, width)) = with_window(|w| {
        let scale = w.window().scale_factor();
        Some((hwnd()?, w.get_content_height(), scale, w.window().size().to_logical(scale).width.round() as u32))
    })
    .flatten() else {
        return;
    };
    // Only the content changing is fitted: a new width is the user resizing
    // it, and the page's new height then is its reflow (both are seen in the
    // same frame, in either order). Their size stays until the content changes.
    let (last_width, last_content) = FIT_SEEN.replace((width, content));
    if !again && last_width != 0 && (width != last_width || content == last_content) {
        return;
    }
    unsafe {
        if IsZoomed(hwnd) != 0 || IsIconic(hwnd) != 0 {
            return;
        }
        let zero = RECT { left: 0, top: 0, right: 0, bottom: 0 };
        let (mut outer, mut client, mut seen) = (zero, zero, zero);
        if GetWindowRect(hwnd, &mut outer) == 0 || GetClientRect(hwnd, &mut client) == 0 {
            return;
        }
        // The window as it's seen: without the invisible borders it's resized by.
        let size = mem::size_of::<RECT>() as u32;
        if DwmGetWindowAttribute(hwnd, DWMWA_EXTENDED_FRAME_BOUNDS as u32, (&mut seen as *mut RECT).cast(), size) != 0 {
            seen = outer;
        }
        let mut info: MONITORINFO = mem::zeroed();
        info.cbSize = mem::size_of::<MONITORINFO>() as u32;
        if GetMonitorInfoW(MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST), &mut info) == 0 {
            return;
        }
        let work = info.rcWork;
        // Snapped to a side of the screen (as tall as its work area, but not
        // by `fit`): as the user put it.
        if last_width != 0 && (seen.top, seen.bottom) == (work.top, work.bottom) && (outer.top, outer.bottom) != FIT_EDGES.get() {
            return;
        }
        FIT_SCREEN.set(MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST) as isize);
        FIT_EDGES.set((outer.top, outer.bottom));
        // The title bar and borders, around the page.
        let frame = (seen.bottom - seen.top) - (client.bottom - client.top);
        let height = ((content * scale).ceil() as i32 + frame).min(work.bottom - work.top);
        let top = if seen.top + height > work.bottom { (work.bottom - height).max(work.top) } else { seen.top };
        let (above, below) = (seen.top - outer.top, outer.bottom - seen.bottom);
        let (y, h) = (top - above, height + above + below);
        if (y, h) != (outer.top, outer.bottom - outer.top) {
            SetWindowPos(hwnd, ptr::null_mut(), outer.left, y, outer.right - outer.left, h, SWP_NOZORDER | SWP_NOACTIVATE);
            FIT_EDGES.set((y, y + h));
        }
    }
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
        w.set_join_certificate_changed(view.join_certificate_changed);
        w.set_ready(view.ready);
        w.set_cert_warning(view.cert_warning);
        w.set_status_text(view.status_text.as_str().into());
        w.set_host(view.host.as_str().into());
        let (title, detail) = view.problem.clone().unwrap_or_default();
        w.set_problem_action(if title.is_empty() { "" } else { view.problem_action.as_str() }.into());
        w.set_problem_busy(view.problem_busy);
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
        w.set_page_plan(view.page_plan.as_str().into());
        w.set_password_date(view.password_date.as_str().into());
        w.set_password_note(view.password_note);
        w.set_email_waiting(view.email_waiting.as_str().into());
        w.set_email_next(view.email_next.as_str().into());
        w.set_email_busy(view.email_busy);
        w.set_passkeys_on(view.passkeys_on);
        let rows: Vec<PasskeyRow> =
            view.passkey_rows.iter().map(|(name, detail, unlocks)| PasskeyRow { name: name.into(), detail: detail.into(), unlocks: *unlocks }).collect();
        w.set_passkey_rows(ModelRc::new(VecModel::from(rows)));
        w.set_can_add_passkey(view.can_add_passkey);
        w.set_passkey_note(view.passkey_note);
        w.set_dialog(view.dialog);
        w.set_dialog_error(view.dialog_error.as_str().into());
        w.set_dialog_field_error(view.dialog_field_error);
        w.set_dialog_busy(view.dialog_busy);
        w.set_dialog_passkey(view.dialog_passkey);
        w.set_can_use_passkey(view.can_use_passkey);
        w.set_confirm_email(view.confirm_email);
        w.set_remove_name(view.remove_name.as_str().into());
        w.set_premium_price(view.premium_price.as_str().into());
        w.set_promo_price(view.promo_price.as_str().into());
        w.set_premium_words(view.premium_words.as_str().into());
        w.set_premium_devices(view.premium_devices.as_str().into());
        w.set_promo_entering(view.promo_entering);
        w.set_premium_done(view.premium_done);
        w.set_premium_note(view.premium_note.as_str().into());
        w.set_passkeys(view.passkeys);
        w.set_passkey_busy(view.passkey_busy);
        w.set_unlock_email(view.unlock_email.as_str().into());
        w.set_update_state(view.update);
        w.set_update_version(view.update_version.as_str().into());
        w.set_update_percent(view.update_percent);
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
    });
    clear_dialog();
}

/// A dialog opened or closed: its fields start empty, and so do the rules ticked off.
pub fn clear_dialog() {
    with_window(|w| {
        for set in
            [AppWindow::set_dialog_password, AppWindow::set_new_password, AppWindow::set_repeat_password, AppWindow::set_new_email, AppWindow::set_promo_code]
        {
            set(w, SharedString::new());
        }
        w.set_rule_length(false);
        w.set_rule_upper(false);
        w.set_rule_lower(false);
        w.set_rule_digit(false);
        w.set_rules_met(0);
    });
}

/// The fields a wrong password or code was typed in, emptied for another try.
pub fn clear_dialog_password() {
    with_window(|w| w.set_dialog_password(SharedString::new()));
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
