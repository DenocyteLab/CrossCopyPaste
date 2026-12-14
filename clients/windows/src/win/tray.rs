//! The tray app: a hidden window owning the notification-area icon, the
//! global hotkeys and a few timers, plus the app's window (window.rs) when
//! it's open. Network calls run on worker threads; the clipboard and the
//! window stay on the UI thread, which runs Slint's event loop (it delivers
//! the hidden window's messages too).

use super::keys::{self, Target};
use super::setup::{self, LastClip};
use super::toast::{self, Toasts};
use super::update as install;
use super::util::{APP_NAME, DISPLAY_NAME, REPO_URL, copy_wide, edit_in_notepad, message_box, shell_open, wide};
use super::window::{self, Command, DialogFields, View};
use super::{autostart, clipboard, pointer, theme, webauthn};
use crate::account::{self, PasskeyList, Promo, Proof, Purpose};
use crate::client::{self, Client, Device, Error, ErrorKind, Received};
use crate::cloud::{self, Account, CLOUD_URL, CloudApi, CloudError, Keys, NewDevice, NewKeys, PasskeySignIn, PendingUnlock, Session};
use crate::config::{self, RightClickMenu, Settings};
use crate::hotkey;
use crate::icon::{self, Badge};
use crate::menu;
use crate::proto::{self, SetupCode};
use crate::text;
use crate::ui::{Dialog as DialogKind, Screen, UpdateState};
use crate::update;
use std::cell::RefCell;
use std::ffi::c_void;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU32, Ordering};
use std::sync::{Arc, mpsc};
use std::time::{Duration, Instant, SystemTime};
use std::{fs, mem, ptr, thread};
use windows_sys::Win32::Foundation::{ERROR_ALREADY_EXISTS, GetLastError, HWND, LPARAM, LRESULT, POINT, WPARAM};
use windows_sys::Win32::Graphics::Gdi::{
    BI_BITFIELDS, BI_RGB, BITMAPINFO, BITMAPINFOHEADER, BITMAPV5HEADER, CreateBitmap, CreateDIBSection, DIB_RGB_COLORS, DeleteObject, GetDC, HBITMAP, ReleaseDC,
};
use windows_sys::Win32::System::LibraryLoader::GetModuleHandleW;
use windows_sys::Win32::System::Threading::CreateMutexW;
use windows_sys::Win32::UI::HiDpi::{GetDpiForWindow, GetSystemMetricsForDpi};
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{MOD_ALT, MOD_CONTROL, MOD_NOREPEAT, MOD_SHIFT, MOD_WIN, RegisterHotKey, UnregisterHotKey};
use windows_sys::Win32::UI::Shell::{
    NIF_ICON, NIF_INFO, NIF_MESSAGE, NIF_SHOWTIP, NIF_TIP, NIIF_ERROR, NIIF_INFO, NIIF_NOSOUND, NIIF_RESPECT_QUIET_TIME, NIIF_WARNING, NIM_ADD, NIM_DELETE,
    NIM_MODIFY, NIM_SETVERSION, NIN_BALLOONHIDE, NIN_BALLOONSHOW, NIN_BALLOONTIMEOUT, NIN_BALLOONUSERCLICK, NIN_SELECT, NOTIFYICON_VERSION_4, NOTIFYICONDATAW,
    Shell_NotifyIconW,
};
use windows_sys::Win32::UI::WindowsAndMessaging::{
    AppendMenuW, CreateIconIndirect, CreatePopupMenu, CreateWindowExW, DefWindowProcW, DestroyIcon, DestroyMenu, DestroyWindow, FindWindowW, GetCursorPos,
    GetSystemMetrics, HICON, ICONINFO, InsertMenuItemW, KillTimer, MENUINFO, MENUITEMINFOW, MF_SEPARATOR, MF_STRING, MFS_CHECKED, MFS_DEFAULT, MFS_GRAYED,
    MFT_SEPARATOR, MFT_STRING, MIIM_BITMAP, MIIM_FTYPE, MIIM_ID, MIIM_STATE, MIIM_STRING, MIM_STYLE, MNS_CHECKORBMP, PBT_APMRESUMEAUTOMATIC,
    PBT_APMRESUMESUSPEND, PostMessageW, RegisterClassW, RegisterWindowMessageW, SM_CXSMICON, SetForegroundWindow, SetMenuInfo, SetTimer, TPM_BOTTOMALIGN,
    TPM_NONOTIFY, TPM_RETURNCMD, TPM_RIGHTBUTTON, TrackPopupMenu, WM_APP, WM_CONTEXTMENU, WM_DESTROY, WM_ENDSESSION, WM_HOTKEY, WM_NULL, WM_POWERBROADCAST,
    WM_SETTINGCHANGE, WM_TIMER, WNDCLASSW, WS_OVERLAPPED,
};

const WM_TRAY: u32 = WM_APP + 1;
const WM_JOB_DONE: u32 = WM_APP + 2;
/// Posted by a second copy of the app: open the window.
const WM_OPEN_WINDOW: u32 = WM_APP + 7;
/// Posted while an update downloads: how far it's got (wParam, in percent).
const WM_UPDATE_PROGRESS: u32 = WM_APP + 8;
/// Posted when the update notice is clicked (wParam: toast::CLICKED_UPDATE
/// for its button, toast::CLICKED_NOTICE for the notice).
const WM_UPDATE_CLICKED: u32 = WM_APP + 9;
const TRAY_CLASS: &str = "CrossCopyPasteTray";
const NIN_KEYSELECT: u32 = NIN_SELECT | 1;
const TRAY_UID: u32 = 1;
const HK_SEND: i32 = 1;
const HK_RECEIVE: i32 = 2;
const HK_SEND_SELECTION: i32 = 3;
const HK_RECEIVE_PASTE: i32 = 4;
const TIMER_ICON: usize = 1;
const TIMER_WATCH: usize = 2;
const TIMER_CLEAR: usize = 3;
const TIMER_KEYS: usize = 4;
const TIMER_TOAST: usize = 5;
const TIMER_REFRESH: usize = 6;
/// While the server can't be reached, or (on the Cloud) its certificate isn't
/// trusted: look again each minute, so the tray icon's dot or ! goes as soon as
/// it's back.
const TIMER_RECHECK: usize = 7;
/// When it's time to ask the server for the newest version again (6 hours
/// after its last answer, an hour after a failed ask), and a minute after
/// waking from sleep: it asks if it's due (`update::Asking`).
const TIMER_UPDATES: usize = 8;
/// Two minutes after the update's installer started: by then it has closed
/// this app, so if it's still running, the installer didn't finish.
const TIMER_INSTALLING: usize = 9;
const KEY_POLL_MS: u32 = 25;
/// How long to wait for the user to let go of a hotkey before pressing keys for them.
const RELEASE_WAIT: Duration = Duration::from_secs(3);
/// How long an app gets to put the selection on the clipboard.
const COPY_WAIT: Duration = Duration::from_millis(1200);
/// More than any setup code (or link with one) takes: a clipboard holding
/// more isn't read for one.
const SETUP_CODE_MAX: u64 = 64 * 1024;

const CMD_SEND: usize = 100;
const CMD_RECEIVE: usize = 101;
const CMD_CLEAR: usize = 102;
const CMD_CHECK: usize = 103;
const CMD_OPEN: usize = 104;
const CMD_FOLDER: usize = 105;
const CMD_AUTOSTART: usize = 106;
const CMD_ABOUT: usize = 107;
const CMD_QUIT: usize = 108;
const CMD_SEND_SELECTION: usize = 109;
const CMD_RECEIVE_PASTE: usize = 110;
const CMD_RIGHT_CLICK_MENU: usize = 111;
const CMD_UPDATE: usize = 112;
const CMD_CHECK_UPDATES: usize = 113;

/// The hotkeys in the window's order, with their config.ini keys and ids.
const HOTKEYS: [(&str, i32); 4] =
    [("hotkey_send_selection", HK_SEND_SELECTION), ("hotkey_receive_paste", HK_RECEIVE_PASTE), ("hotkey_send", HK_SEND), ("hotkey_receive", HK_RECEIVE)];

static TASKBAR_CREATED: AtomicU32 = AtomicU32::new(0);

enum Job {
    /// The text as sent, and the largest clip the server takes (0: not known yet).
    Send {
        text: String,
        clip_bytes: u64,
    },
    Receive,
    Clear,
    /// Checks the connection (and picks up a rename); `quiet`: no notification when it works.
    Check {
        quiet: bool,
    },
    Rename(String),
    /// Claims this PC's own token with a setup code.
    Setup(SetupCode),
    // Cross Copy Paste Cloud.
    SignIn {
        email: String,
        password: String,
    },
    SendCode {
        email: String,
        /// Asking for a new code: the attempt it joins. None for the first.
        attempt: Option<String>,
    },
    CreateAccount {
        email: String,
        /// The request that asked for the code (`CloudApi::start_sign_up`).
        attempt: String,
        code: String,
        password: String,
    },
    SignOut,
    /// Windows' passkey window, owned by this window (an HWND).
    SignInPasskey {
        owner: isize,
    },
    /// The password, after a passkey that can't unlock.
    Unlock {
        pending: Arc<PendingUnlock>,
        password: String,
    },
    // The Account page (the Cloud): `email` is the account's.
    /// What GET /device says, and the passkeys.
    AccountLoad,
    /// "Confirm it's you", before changing the email address.
    ConfirmEmail {
        email: String,
        how: How,
    },
    AddPasskey {
        email: String,
        how: How,
        owner: isize,
    },
    RemovePasskey {
        id: String,
        credential_id: String,
    },
    ChangePassword {
        email: String,
        how: How,
        new: String,
    },
    ChangeEmail {
        email: String,
        confirmed: Confirmed,
        new: String,
        owner: isize,
    },
    EmailAgain,
    EmailCancel,
    DeleteAccount {
        email: String,
        how: How,
    },
    /// A promo code: Premium at once if it covers the whole price.
    Promo {
        code: String,
    },
    /// The newest version, from the server's status. `first`: the first
    /// time since the app started, when what earlier updates left goes.
    Status {
        first: bool,
    },
    /// Downloads this version, checks it and starts its installer.
    Update {
        version: String,
    },
}

/// How a change is confirmed: the password, or a passkey in Windows'
/// window, owned by this window (an HWND).
enum How {
    Password(String),
    Passkey(isize),
}

/// "Confirm it's you" before changing the email address: the keys the
/// password made (checked already), or a passkey's answer for that change.
/// An answer works once: None after it was sent, and the passkey is asked
/// again if the address is sent again (a typo, or the answer expired).
#[derive(Clone)]
enum Confirmed {
    Password(Arc<Keys>),
    Passkey(Option<serde_json::Value>),
}

#[derive(Clone, Copy, PartialEq)]
enum JobKind {
    Send,
    Receive,
    Clear,
    Check { quiet: bool },
    Rename,
    Setup,
    SignIn,
    SendCode,
    CreateAccount,
    SignOut,
    SignInPasskey,
    Unlock,
    AccountLoad,
    ConfirmEmail,
    AddPasskey,
    RemovePasskey,
    ChangePassword,
    ChangeEmail,
    EmailAgain,
    EmailCancel,
    DeleteAccount,
    Promo,
    Status,
    Update,
}

impl JobKind {
    /// The Account page's: they run beside the others (one at a time), so
    /// Send and Receive go on while Windows' passkey window is open.
    fn is_account(self) -> bool {
        matches!(
            self,
            JobKind::AccountLoad
                | JobKind::ConfirmEmail
                | JobKind::AddPasskey
                | JobKind::RemovePasskey
                | JobKind::ChangePassword
                | JobKind::ChangeEmail
                | JobKind::EmailAgain
                | JobKind::EmailCancel
                | JobKind::DeleteAccount
                | JobKind::Promo
        )
    }

    /// Signing in or creating an account: the window's Cloud card shows how it went.
    fn is_cloud_setup(self) -> bool {
        matches!(self, JobKind::SignIn | JobKind::SendCode | JobKind::CreateAccount | JobKind::SignInPasskey | JobKind::Unlock)
    }

    /// Asking for the newest version, and installing it: each runs beside
    /// the others (one at a time), and neither says anything about the
    /// connection to the server.
    fn is_update(self) -> bool {
        matches!(self, JobKind::Status | JobKind::Update)
    }

    /// Jobs that need this PC set up already.
    fn needs_client(self) -> bool {
        !self.is_cloud_setup() && !matches!(self, JobKind::Setup | JobKind::Update)
    }
}

enum Outcome {
    Sent(usize),
    Received(Option<Received>),
    Cleared,
    Checked(Device),
    Renamed(Device),
    SetUp(Joining),
    SignedIn {
        session: Session,
        email: String,
        device: Option<Device>,
    },
    /// The code is on its way to the address; the attempt goes with it.
    CodeSent {
        email: String,
        attempt: String,
    },
    /// Signing in or creating an account needs the person: a full plan, a
    /// wrong code, an address that has an account.
    CloudProblem(CloudError),
    SignedOut,
    AccountDeleted,
    /// Signed in with a passkey that can't unlock: the password has to.
    NeedsUnlock(PendingUnlock),
    /// Windows' passkey window was closed: nothing to say.
    PasskeyCancelled,
    // The Account page; `device` is GET /device after the change (if it could be asked).
    AccountLoaded {
        device: Device,
        passkeys: Option<PasskeyList>,
    },
    Confirmed(Confirmed),
    PasskeyAdded(Option<PasskeyList>),
    PasskeyRemoved(Option<PasskeyList>),
    PasswordChanged(Option<Device>),
    EmailChanged {
        device: Option<Device>,
        again: bool,
    },
    /// A code for part of the price: paying opens soon.
    PromoPart(Promo),
    PremiumNow(Option<Device>),
    /// This app's newest version, as the server says it (None: it said none,
    /// or couldn't be asked).
    Newest(Option<String>),
    /// The update's installer is running: it closes this app soon.
    InstallerStarted,
}

/// The Account page's dialogs.
#[derive(Clone, PartialEq)]
enum Dialog {
    None,
    /// "Confirm it's you", before changing the email or adding a passkey.
    Confirm(Purpose),
    Password,
    Email,
    Remove {
        id: String,
        name: String,
        credential_id: String,
    },
    Delete,
    Premium,
}

impl Dialog {
    /// The job its button starts.
    fn job(&self) -> Option<JobKind> {
        match self {
            Dialog::None => None,
            Dialog::Confirm(Purpose::ChangeEmail) => Some(JobKind::ConfirmEmail),
            Dialog::Confirm(_) => Some(JobKind::AddPasskey),
            Dialog::Password => Some(JobKind::ChangePassword),
            Dialog::Email => Some(JobKind::ChangeEmail),
            Dialog::Remove { .. } => Some(JobKind::RemovePasskey),
            Dialog::Delete => Some(JobKind::DeleteAccount),
            Dialog::Premium => Some(JobKind::Promo),
        }
    }
}

/// Connected with a setup code, but not saved yet. A code can be somebody
/// else's, who could then read what this PC sends, so whose account it is gets
/// confirmed first.
struct Joining {
    code: SetupCode,
    token: String,
    key: Vec<u8>,
    ca: Option<Vec<u8>>,
    name: String,
    via: String,
    /// The largest clip the server takes (`Limits::clip_bytes`).
    clip_bytes: u64,
    /// A setup code made on the Cloud: the account it's for.
    account: Option<Account>,
    /// Another certificate at the address this PC is on (`cloud::certificate_changed`).
    certificate_changed: bool,
}

impl Joining {
    fn email(&self) -> &str {
        self.account.as_ref().map_or("", |a| a.email.as_str())
    }

    /// Not joining after all: this PC's place on the account is free again.
    fn release(self) -> thread::JoinHandle<()> {
        thread::spawn(move || {
            let c = Client::new(&self.code.url, &self.token, &self.key, self.ca.as_deref());
            let _ = c.and_then(|c| c.sign_out());
        })
    }
}

struct Done {
    job: JobKind,
    result: Result<Outcome, Error>,
}

/// Says that a job is over when it goes, even if the job panicked.
struct Over {
    tx: mpsc::Sender<Done>,
    hwnd: isize,
    job: JobKind,
    result: Option<Result<Outcome, Error>>,
}

impl Drop for Over {
    fn drop(&mut self) {
        let result = self.result.take().unwrap_or_else(|| Err(Error { kind: ErrorKind::Other, message: "Something went wrong. Try again.".into() }));
        let _ = self.tx.send(Done { job: self.job, result });
        unsafe { PostMessageW(self.hwnd as HWND, WM_JOB_DONE, 0, 0) };
    }
}

/// Keystrokes we're about to press in another app, driven by TIMER_KEYS.
enum Pending {
    /// Copy & send: waiting for the hotkey's keys to be released, then press copy.
    Copy { target: Target, since: Instant },
    /// Copy was pressed: waiting for the clipboard to change.
    Copied { seq: u32, since: Instant },
    /// Receive & paste: the clip is on the clipboard; press paste.
    Paste { target: Target, message: String, since: Instant },
}

#[derive(Clone, Copy, PartialEq)]
enum Kind {
    Info,
    Warning,
    Error,
}

#[derive(Clone, Copy, PartialEq)]
enum Reason {
    Startup,
    FileChanged,
    /// We changed config.ini ourselves (from the window): no notification.
    OwnChange,
}

/// Whether the server can be reached, as the window shows it.
#[derive(Clone, PartialEq)]
enum Status {
    Unknown,
    Ready,
    Unreachable,
    /// The Cloud answered with a certificate that isn't trusted: most likely
    /// this network answering in its place (a Wi-Fi sign-in page), or this
    /// PC's clock. The sign-in still works once that's over, so it's kept.
    Untrusted,
    /// Shown instead of Send and Receive, with "Set up again".
    Problem(String, String),
    /// The server needs a newer version of this app (what it said): shown
    /// like a problem, with "Download update".
    TooOld(String),
}

/// Updating this app (the installed copy), as the window's version line says it.
#[derive(Clone, Copy, PartialEq)]
enum Updating {
    No,
    /// How far, in percent.
    Downloading(u8),
    /// Its installer is running.
    Started,
    /// It couldn't be installed: nothing was changed.
    Failed,
}

struct Icons {
    normal: HICON,
    ok: HICON,
    error: HICON,
    sending: HICON,
    receiving: HICON,
    offline: HICON,
    update: HICON,
}

struct App {
    hwnd: HWND,
    icons: Icons,
    toasts: Toasts,
    dir: PathBuf,
    settings: Option<Settings>,
    client: Option<Arc<Client>>,
    /// config.ini can't be read: what's wrong.
    problem: Option<String>,
    stamps: Vec<Option<SystemTime>>,
    busy: Option<JobKind>,
    /// A ✓ or ! is on the tray icon for a moment.
    flashing: bool,
    /// The Cloud said the account is suspended, and hasn't worked since.
    suspended: bool,
    tx: mpsc::Sender<Done>,
    rx: mpsc::Receiver<Done>,
    clear_seq: Option<u32>,
    /// Labels of the registered hotkeys: send, receive, send selection, receive & paste.
    hotkeys: [Option<String>; 4],
    pending: Option<Pending>,
    /// Where to paste the clip that's being received, for receive & paste.
    paste_target: Option<Target>,
    // What the window shows.
    status: Status,
    device_name: String,
    /// How this PC reaches the server, as it last said: "local", "web" or "".
    via: String,
    /// The largest clip the server takes, as it last said (0: not yet).
    clip_bytes: u64,
    last: Option<LastClip>,
    /// "Set up again" was chosen: show the setup screen although set up.
    setting_up_again: bool,
    joining: Option<Joining>,
    setup_hint: Option<(String, bool)>,
    /// The hotkey box that has focus (its hotkeys are paused meanwhile).
    capturing: Option<usize>,
    hotkey_hint: Option<String>,
    // Cross Copy Paste Cloud.
    /// "Use your own server" was chosen: the setup code instead of signing in.
    own_server: bool,
    /// 0 signing in; creating an account: 1 the email, 2 the code, 3 a password.
    cloud_step: usize,
    cloud_email: String,
    cloud_code: String,
    /// What the codes are tied to, sent with a new one and with the code (`CloudApi::start_sign_up`).
    cloud_attempt: String,
    cloud_error: Option<String>,
    /// Signing in on a full plan: what to do, and whether it's Premium.
    plan_full: Option<(String, bool)>,
    /// When the last code was sent (a new one may be asked for a minute later).
    code_sent: Option<Instant>,
    /// The Cloud account, as the server last said.
    account: Option<Account>,
    /// The Account page is showing (the Cloud).
    account_page: bool,
    /// Its job, which runs beside the others (`JobKind::is_account`).
    account_busy: Option<JobKind>,
    passkey_list: Option<PasskeyList>,
    dialog: Dialog,
    dialog_error: Option<String>,
    /// The error is about what was typed: its field turns red.
    dialog_field_error: bool,
    /// "Use a passkey instead" was chosen.
    dialog_passkey: bool,
    /// "Confirm it's you" is done: for the Change email dialog.
    confirmed: Option<Confirmed>,
    /// "Password changed.", "Passkey added. …", until the page is left.
    password_note: bool,
    passkey_note: bool,
    /// Go Premium: "Have a promo code?" was chosen; a code for part of the
    /// price; Premium now.
    promo_entering: bool,
    promo_part: Option<Promo>,
    premium_done: bool,
    /// The window refreshes every second while the code's countdown runs.
    fast_refresh: bool,
    /// Signed in with a passkey that can't unlock: waiting for the password.
    unlocking: Option<Arc<PendingUnlock>>,
    // Updates (docs/protocol.md, Update notices).
    /// This app's newest version, while it's newer than this one.
    newest: Option<String>,
    /// This copy is the installed one, which the installer updates; a
    /// portable one is updated by hand.
    installed: bool,
    updating: Updating,
    /// When to ask the server for the newest version.
    asking: update::Asking,
    /// What earlier updates left in %TEMP% was looked for (with the first ask).
    leftovers_checked: bool,
    /// The update jobs (`JobKind::is_update`), each beside the others.
    status_busy: Option<JobKind>,
    update_busy: Option<JobKind>,
    /// Where toasts aren't available: whether the balloon on screen is the
    /// update notice, which updates when it's clicked.
    update_balloon: update::UpdateBalloon,
    /// "Check for updates" was chosen: a notification says what the server answers.
    update_check: bool,
    /// The update under way was started outside the window (the tray menu,
    /// the notice), which nothing else shows: its version, for the
    /// notification if it fails.
    update_outside: Option<String>,
}

thread_local! {
    static APP: RefCell<Option<App>> = const { RefCell::new(None) };
}

/// Runs `f` on the app state. Returns None if it is already borrowed (a
/// re-entrant message), so callers never panic.
fn with_app<R>(f: impl FnOnce(&mut App) -> R) -> Option<R> {
    APP.with(|cell| match cell.try_borrow_mut() {
        Ok(mut guard) => guard.as_mut().map(f),
        Err(_) => None,
    })
}

pub fn run() {
    let _mutex = unsafe { CreateMutexW(ptr::null(), 1, wide("Local\\com.crosscopypaste").as_ptr()) };
    if unsafe { GetLastError() } == ERROR_ALREADY_EXISTS {
        // Started again (e.g. from the Start menu): show the running copy's window.
        let running = unsafe { FindWindowW(wide(TRAY_CLASS).as_ptr(), ptr::null()) };
        if running.is_null() || unsafe { PostMessageW(running, WM_OPEN_WINDOW, 0, 0) } == 0 {
            message_box("Cross Copy Paste is already running. Look for its icon in the notification area (click ^ next to the clock).", false);
        }
        return;
    }
    theme::follow_system_for_menus(); // tray menus follow Windows' light/dark mode
    let hwnd = match create_window() {
        Ok(h) => h,
        Err(e) => return message_box(&e, true),
    };
    TASKBAR_CREATED.store(unsafe { RegisterWindowMessageW(wide("TaskbarCreated").as_ptr()) }, Ordering::Relaxed);

    let dir = match setup::config_dir() {
        Ok(dir) => dir,
        Err(e) => return message_box(&format!("Couldn't create the settings file: {e}."), true),
    };
    if let Err(e) = setup::ensure_template(&dir) {
        return message_box(&format!("Couldn't create the settings file in {}: {e}", dir.display()), true);
    }
    let size = unsafe { GetSystemMetrics(SM_CXSMICON) }.clamp(16, 256) as u32;
    let (tx, rx) = mpsc::channel();
    // The server's last answer, if the app ran in the last 6 hours: it's
    // asked again only after that, and the update it named stays known.
    let (answered, known_newest) = setup::update_answer(&dir);
    let app = App {
        hwnd,
        icons: Icons {
            normal: make_icon(size, Badge::None),
            ok: make_icon(size, Badge::Ok),
            error: make_icon(size, Badge::Error),
            sending: make_icon(size, Badge::Sending),
            receiving: make_icon(size, Badge::Receiving),
            offline: make_icon(size, Badge::Offline),
            update: make_icon(size, Badge::Update),
        },
        toasts: Toasts::new(&dir),
        last: setup::load_last(&dir),
        dir,
        settings: None,
        client: None,
        problem: None,
        stamps: Vec::new(),
        busy: None,
        flashing: false,
        suspended: false,
        tx,
        rx,
        clear_seq: None,
        hotkeys: [None, None, None, None],
        pending: None,
        paste_target: None,
        status: Status::Unknown,
        device_name: String::new(),
        via: String::new(),
        clip_bytes: 0,
        setting_up_again: false,
        joining: None,
        setup_hint: None,
        capturing: None,
        hotkey_hint: None,
        own_server: false,
        cloud_step: 0,
        cloud_email: String::new(),
        cloud_code: String::new(),
        cloud_attempt: String::new(),
        cloud_error: None,
        plan_full: None,
        code_sent: None,
        account: None,
        account_page: false,
        account_busy: None,
        passkey_list: None,
        dialog: Dialog::None,
        dialog_error: None,
        dialog_field_error: false,
        dialog_passkey: false,
        confirmed: None,
        password_note: false,
        passkey_note: false,
        promo_entering: false,
        promo_part: None,
        premium_done: false,
        fast_refresh: false,
        unlocking: None,
        newest: Some(known_newest).filter(|v| update::newer(v, env!("CARGO_PKG_VERSION"))),
        installed: install::is_installed(),
        updating: Updating::No,
        asking: update::Asking::new(answered),
        leftovers_checked: false,
        status_busy: None,
        update_busy: None,
        update_balloon: update::UpdateBalloon::default(),
        update_check: false,
        update_outside: None,
    };
    APP.with(|cell| *cell.borrow_mut() = Some(app));

    let set_up = with_app(|a| {
        a.add_tray_icon();
        a.reload(Reason::Startup);
        a.client.is_some()
    });
    // Not set up yet: the window shows how.
    if set_up == Some(false) {
        open_window();
    }
    unsafe { SetTimer(hwnd, TIMER_WATCH, 2000, None) };
    // The newest version is asked for after the first connection check, just
    // above, if it's due; if not, when it is.
    with_app(|a| {
        if !a.asking.due(SystemTime::now()) {
            a.arm_updates();
        }
    });

    if let Err(e) = slint::run_event_loop_until_quit() {
        message_box(&format!("Cross Copy Paste stopped: {e}"), true);
    }
}

fn create_window() -> Result<HWND, String> {
    unsafe {
        let hinstance = GetModuleHandleW(ptr::null());
        let class = wide(TRAY_CLASS);
        let wc = WNDCLASSW {
            style: 0,
            lpfnWndProc: Some(wndproc),
            cbClsExtra: 0,
            cbWndExtra: 0,
            hInstance: hinstance,
            hIcon: ptr::null_mut(),
            hCursor: ptr::null_mut(),
            hbrBackground: ptr::null_mut(),
            lpszMenuName: ptr::null(),
            lpszClassName: class.as_ptr(),
        };
        if RegisterClassW(&wc) == 0 {
            return Err("Couldn't register the tray window class.".into());
        }
        // A hidden top-level window (not message-only, so it hears "TaskbarCreated").
        let hwnd =
            CreateWindowExW(0, class.as_ptr(), wide(APP_NAME).as_ptr(), WS_OVERLAPPED, 0, 0, 0, 0, ptr::null_mut(), ptr::null_mut(), hinstance, ptr::null());
        if hwnd.is_null() { Err("Couldn't create the tray window.".into()) } else { Ok(hwnd) }
    }
}

unsafe extern "system" fn wndproc(hwnd: HWND, msg: u32, wp: WPARAM, lp: LPARAM) -> LRESULT {
    match msg {
        WM_TRAY => {
            match (lp as u32) & 0xFFFF {
                WM_CONTEXTMENU => show_menu(hwnd),
                NIN_SELECT | NIN_KEYSELECT => open_window(),
                NIN_BALLOONSHOW => drop(with_app(|a| a.update_balloon.shown())),
                NIN_BALLOONUSERCLICK => drop(with_app(App::balloon_clicked)),
                NIN_BALLOONTIMEOUT | NIN_BALLOONHIDE => drop(with_app(|a| a.update_balloon.hidden())),
                _ => {}
            }
            0
        }
        WM_HOTKEY => {
            match wp as i32 {
                HK_SEND => drop(with_app(App::start_send)),
                HK_RECEIVE => drop(with_app(App::start_receive)),
                HK_SEND_SELECTION => {
                    let target = keys::foreground();
                    with_app(|a| a.begin_send_selection(target));
                }
                HK_RECEIVE_PASTE => {
                    let target = keys::foreground();
                    with_app(|a| a.begin_receive_paste(target));
                }
                _ => {}
            }
            0
        }
        WM_SETTINGCHANGE if theme::is_theme_change(lp) => {
            theme::refresh_menus();
            window::set_dark(theme::apps_use_dark());
            0
        }
        WM_OPEN_WINDOW => {
            open_window();
            0
        }
        WM_UPDATE_CLICKED => {
            if wp == toast::CLICKED_UPDATE {
                if with_app(|a| a.start_update(true)).is_none() {
                    unsafe { PostMessageW(hwnd, WM_UPDATE_CLICKED, wp, lp) }; // state busy: try again shortly
                }
            } else {
                open_window(); // the version line has the update
            }
            0
        }
        WM_UPDATE_PROGRESS => {
            with_app(|a| a.update_progress(wp.min(100) as u8));
            0
        }
        WM_POWERBROADCAST => {
            // Back from sleep: in a minute (the network may not be back yet),
            // ask for the newest version if it's due.
            if matches!(wp as u32, PBT_APMRESUMEAUTOMATIC | PBT_APMRESUMESUSPEND) {
                unsafe { SetTimer(hwnd, TIMER_UPDATES, 60_000, None) };
            }
            1
        }
        pointer::WM_POINTER_MENU => {
            show_pointer_menu(hwnd, wp as isize as i32, lp as i32);
            0
        }
        WM_JOB_DONE => {
            if with_app(App::finish_jobs).is_none() {
                unsafe { PostMessageW(hwnd, WM_JOB_DONE, 0, 0) }; // state busy: try again shortly
            }
            0
        }
        WM_TIMER => {
            with_app(|a| a.on_timer(wp));
            0
        }
        // Windows is restarting or signing out, which can end the app without
        // WM_DESTROY: the update notice goes, as its buttons would reach nothing.
        WM_ENDSESSION if wp != 0 => {
            with_app(|a| a.toasts.hide_update());
            0
        }
        WM_DESTROY => {
            with_app(App::shutdown);
            let _ = slint::quit_event_loop();
            0
        }
        _ if msg != 0 && msg == TASKBAR_CREATED.load(Ordering::Relaxed) => {
            with_app(App::add_tray_icon); // Explorer restarted
            0
        }
        _ => unsafe { DefWindowProcW(hwnd, msg, wp, lp) },
    }
}

/// Opens the window (outside any borrow of the app state: it may call back).
fn open_window() {
    let Some(view) = with_app(|a| {
        // Opened anew: it starts at home, without a dialog.
        if !window::is_open() {
            a.leave_account_page();
        }
        if a.client.is_some() && !a.busy.is_some_and(|j| matches!(j, JobKind::Check { .. })) {
            a.start(Job::Check { quiet: true }); // freshen the status and the name
        }
        unsafe { SetTimer(a.hwnd, TIMER_REFRESH, 30_000, None) };
        a.view()
    }) else {
        return;
    };
    window::open(&view, on_command);
}

/// What the window asks for.
fn on_command(cmd: Command) {
    // The file dialog and notepad run outside the app state.
    match cmd {
        Command::EditConfig => {
            if let Some(path) = with_app(|a| a.config_path()) {
                edit_in_notepad(&path);
            }
        }
        Command::OpenLink(url) if url.starts_with("https://") => shell_open(&url),
        Command::OpenLink(_) => {}
        // Signed in to the Cloud: the Go Premium dialog (it takes promo
        // codes). Not yet (a full plan, signing in): how it will be.
        Command::GoPremium => {
            if with_app(App::open_premium) != Some(true) {
                message_box(
                    "Buying Premium in the app opens soon. It's a one-time payment, with no subscription, and one purchase covers all your devices.",
                    false,
                );
            }
        }
        cmd => drop(with_app(|a| a.on_command(cmd))),
    }
}

/// Shown outside any borrow of the app state: TrackPopupMenu runs its own
/// message loop. Each item has its icon (crate::menu), drawn for the menu's
/// light or dark look at the screen's scale; a ticked item shows Windows'
/// tick in its place.
fn show_menu(hwnd: HWND) {
    let autostart_on = autostart::is_enabled();
    let Some(entries) = with_app(|a| {
        menu::tray_menu(&menu::State {
            ready: a.client.is_some(),
            send_key: a.hotkeys[0].as_deref(),
            receive_key: a.hotkeys[1].as_deref(),
            autostart: autostart_on,
            right_click: a.settings.as_ref().map(|s| s.right_click_menu),
            update: a.update_item(),
            version: env!("CARGO_PKG_VERSION"),
        })
    }) else {
        return;
    };
    let dark = theme::apps_use_dark();
    // 16 pixels at 100%.
    let size = unsafe {
        match GetDpiForWindow(hwnd) {
            0 => GetSystemMetrics(SM_CXSMICON),
            dpi => GetSystemMetricsForDpi(SM_CXSMICON, dpi),
        }
    }
    .clamp(16, 64) as u32;
    unsafe {
        let popup = CreatePopupMenu();
        let style = MENUINFO { cbSize: mem::size_of::<MENUINFO>() as u32, fMask: MIM_STYLE, dwStyle: MNS_CHECKORBMP, ..mem::zeroed() };
        SetMenuInfo(popup, &style);
        let mut bitmaps = Vec::new();
        for (position, entry) in entries.iter().enumerate() {
            let mut info: MENUITEMINFOW = mem::zeroed();
            info.cbSize = mem::size_of::<MENUITEMINFOW>() as u32;
            // Copied by InsertMenuItemW.
            let mut text = match entry {
                menu::Entry::Item(item) => wide(&item.text),
                menu::Entry::Separator => Vec::new(),
            };
            match entry {
                menu::Entry::Separator => {
                    info.fMask = MIIM_FTYPE;
                    info.fType = MFT_SEPARATOR;
                }
                menu::Entry::Item(item) => {
                    let bitmap = glyph_bitmap(item.glyph, size, menu::ink(item, dark));
                    if !bitmap.is_null() {
                        bitmaps.push(bitmap);
                    }
                    info.fMask = MIIM_FTYPE | MIIM_ID | MIIM_STRING | MIIM_STATE | MIIM_BITMAP;
                    info.fType = MFT_STRING;
                    // Bold is Windows' default item: only the update to install.
                    for (on, state) in [(item.greyed, MFS_GRAYED), (item.ticked, MFS_CHECKED), (item.bold, MFS_DEFAULT)] {
                        if on {
                            info.fState |= state;
                        }
                    }
                    info.wID = command(item.action) as u32;
                    info.dwTypeData = text.as_mut_ptr();
                    info.hbmpItem = bitmap;
                }
            }
            InsertMenuItemW(popup, position as u32, 1, &info);
        }

        let mut pt = POINT { x: 0, y: 0 };
        GetCursorPos(&mut pt);
        SetForegroundWindow(hwnd);
        let cmd = TrackPopupMenu(popup, TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON | TPM_BOTTOMALIGN, pt.x, pt.y, 0, hwnd, ptr::null());
        PostMessageW(hwnd, WM_NULL, 0, 0);
        DestroyMenu(popup);
        for bitmap in bitmaps {
            DeleteObject(bitmap);
        }
        if cmd > 0 {
            run_command(hwnd, cmd as usize, autostart_on);
        }
    }
}

/// The command a tray menu item gives.
fn command(action: menu::Action) -> usize {
    use menu::Action as A;
    match action {
        A::SetUp | A::Open => CMD_OPEN,
        A::Send => CMD_SEND,
        A::Receive => CMD_RECEIVE,
        A::Clear => CMD_CLEAR,
        A::Check => CMD_CHECK,
        A::Folder => CMD_FOLDER,
        A::Autostart => CMD_AUTOSTART,
        A::RightClickMenu => CMD_RIGHT_CLICK_MENU,
        A::Update => CMD_UPDATE,
        A::CheckForUpdates => CMD_CHECK_UPDATES,
        A::About => CMD_ABOUT,
        A::Quit => CMD_QUIT,
    }
}

/// A menu item's icon: a 32-bit bitmap with premultiplied alpha, which
/// MENUITEMINFO's hbmpItem draws as it is; null for none. The caller frees it
/// once the menu is gone.
unsafe fn glyph_bitmap(glyph: menu::Glyph, size: u32, rgb: [u8; 3]) -> HBITMAP {
    if glyph == menu::Glyph::None {
        return ptr::null_mut();
    }
    let px = menu::bgra(glyph, size, rgb);
    unsafe {
        let mut info: BITMAPINFO = mem::zeroed();
        info.bmiHeader.biSize = mem::size_of::<BITMAPINFOHEADER>() as u32;
        info.bmiHeader.biWidth = size as i32;
        info.bmiHeader.biHeight = -(size as i32); // top-down
        info.bmiHeader.biPlanes = 1;
        info.bmiHeader.biBitCount = 32;
        info.bmiHeader.biCompression = BI_RGB;
        let mut bits: *mut c_void = ptr::null_mut();
        let bitmap = CreateDIBSection(ptr::null_mut(), &info, DIB_RGB_COLORS, &mut bits, ptr::null_mut(), 0);
        if bitmap.is_null() || bits.is_null() {
            if !bitmap.is_null() {
                DeleteObject(bitmap);
            }
            return ptr::null_mut();
        }
        ptr::copy_nonoverlapping(px.as_ptr(), bits.cast::<u8>(), px.len());
        bitmap
    }
}

/// The Ctrl+right-click menu, opened at the pointer over any app.
fn show_pointer_menu(hwnd: HWND, x: i32, y: i32) {
    let target = keys::at(x, y).filter(|t| t.hwnd != hwnd);
    let Some((ready, hk)) = with_app(|a| (a.client.is_some(), a.hotkeys.clone())) else {
        return;
    };
    let label = |text: &str, key: &Option<String>| match key {
        Some(k) => format!("{text}\t{k}"),
        None => text.to_string(),
    };
    unsafe {
        let menu = CreatePopupMenu();
        let item = |id: usize, text: &str| {
            AppendMenuW(menu, MF_STRING, id, wide(text).as_ptr());
        };
        if ready {
            item(CMD_SEND_SELECTION, &label("Send selection", &hk[2]));
            item(CMD_RECEIVE_PASTE, &label("Receive and paste", &hk[3]));
            AppendMenuW(menu, MF_SEPARATOR, 0, ptr::null());
            item(CMD_SEND, &label("Send clipboard", &hk[0]));
            item(CMD_RECEIVE, &label("Receive to clipboard", &hk[1]));
        } else {
            item(CMD_OPEN, "Cross Copy Paste needs setup: open it…");
        }
        // The menu needs focus to close properly; the app gets it back below.
        keys::bring_to_front(hwnd);
        let cmd = TrackPopupMenu(menu, TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON, x, y, 0, hwnd, ptr::null());
        PostMessageW(hwnd, WM_NULL, 0, 0);
        DestroyMenu(menu);
        if let Some(t) = &target
            && cmd as usize != CMD_OPEN
        {
            keys::bring_to_front(t.hwnd);
        }
        match cmd as usize {
            0 => {}
            CMD_SEND_SELECTION => drop(with_app(|a| a.begin_send_selection(target))),
            CMD_RECEIVE_PASTE => drop(with_app(|a| a.begin_receive_paste(target))),
            other => run_command(hwnd, other, false),
        }
    }
}

fn run_command(hwnd: HWND, cmd: usize, autostart_on: bool) {
    match cmd {
        CMD_SEND => drop(with_app(App::start_send)),
        CMD_RECEIVE => drop(with_app(App::start_receive)),
        CMD_CLEAR => drop(with_app(|a| a.start(Job::Clear))),
        CMD_CHECK => drop(with_app(|a| a.start(Job::Check { quiet: false }))),
        CMD_OPEN => open_window(),
        CMD_FOLDER => {
            if let Some(dir) = with_app(|a| a.dir.clone()) {
                shell_open(&dir.display().to_string());
            }
        }
        CMD_AUTOSTART => {
            if let Err(e) = autostart::set(!autostart_on) {
                with_app(|a| a.notify("Start with Windows", &e, Kind::Error, true));
            }
            with_app(App::refresh_window);
        }
        CMD_RIGHT_CLICK_MENU => drop(with_app(App::toggle_right_click_menu)),
        CMD_UPDATE => drop(with_app(|a| a.start_update(true))),
        CMD_CHECK_UPDATES => drop(with_app(App::check_for_updates)),
        CMD_ABOUT => shell_open(REPO_URL),
        CMD_QUIT => unsafe {
            DestroyWindow(hwnd);
        },
        _ => {}
    }
}

impl App {
    fn config_path(&self) -> PathBuf {
        self.dir.join(config::FILE_NAME)
    }

    fn start_send(&mut self) {
        if !self.ready_or_explain() || self.busy.is_some() {
            return;
        }
        match self.clipboard_to_send() {
            Ok(Some(t)) if !t.is_empty() => self.send_text(&t),
            Ok(_) => self.notify("Nothing to send", "The clipboard doesn't contain any text.", Kind::Warning, true),
            Err(e) => self.notify("Couldn't send", &e, Kind::Error, true),
        }
    }

    /// The clipboard's text, to send: text far longer than any clip may be
    /// isn't even read. (Not the plan's limit as last known: it may have grown
    /// since, which the send job asks about.)
    fn clipboard_to_send(&self) -> Result<Option<String>, String> {
        let limit = client::max_clip(self.clip_bytes);
        clipboard::get_text(self.hwnd, client::MAX_CLIP, || self.client.as_ref().map(|c| c.too_large(limit).message).unwrap_or_default())
    }

    /// Sends `t`, from the clipboard. One longer than the server takes isn't
    /// encrypted or sent (the job checks, asking the server first if need be).
    fn send_text(&mut self, t: &str) {
        self.start(Job::Send { text: text::to_wire(t), clip_bytes: self.clip_bytes });
    }

    fn start_receive(&mut self) {
        if self.ready_or_explain() && self.busy.is_none() {
            self.start(Job::Receive);
        }
    }

    /// Copy & send: once the hotkey's keys are released, press copy in
    /// `target`, then send whatever it puts on the clipboard.
    fn begin_send_selection(&mut self, target: Option<Target>) {
        if !self.ready_or_explain() || self.busy.is_some() || self.pending.is_some() {
            return;
        }
        let Some(target) = target.filter(|t| t.hwnd != self.hwnd) else {
            self.notify("Nothing to copy from", "Click into the app with the text you selected, then try again.", Kind::Warning, true);
            return;
        };
        self.set_pending(Pending::Copy { target, since: Instant::now() });
    }

    /// Receive & paste: fetch the clip, then paste it into `target`.
    fn begin_receive_paste(&mut self, target: Option<Target>) {
        if !self.ready_or_explain() || self.busy.is_some() || self.pending.is_some() {
            return;
        }
        self.paste_target = target.filter(|t| t.hwnd != self.hwnd);
        self.start(Job::Receive);
    }

    fn set_pending(&mut self, pending: Pending) {
        self.pending = Some(pending);
        unsafe { SetTimer(self.hwnd, TIMER_KEYS, KEY_POLL_MS, None) };
    }

    fn clear_pending(&mut self) {
        self.pending = None;
        unsafe { KillTimer(self.hwnd, TIMER_KEYS) };
    }

    fn on_keys_tick(&mut self) {
        let Some(pending) = self.pending.take() else { return self.clear_pending() };
        match pending {
            Pending::Copy { target, since } => {
                if keys::modifiers_held() {
                    if since.elapsed() < RELEASE_WAIT {
                        self.pending = Some(Pending::Copy { target, since });
                    } else {
                        self.clear_pending();
                        self.notify("Let go of the keys", "Release the hotkey and Cross Copy Paste copies your selection.", Kind::Warning, true);
                    }
                    return;
                }
                if !target.is_alive() {
                    return self.clear_pending();
                }
                if !target.is_foreground() {
                    keys::bring_to_front(target.hwnd);
                }
                // Only into the app it was asked for: if Windows didn't give it
                // the keyboard, copy would reach whatever has it.
                let seq = clipboard::sequence();
                if target.is_foreground() && keys::press(target.kind.copy_keys()) {
                    self.pending = Some(Pending::Copied { seq, since: Instant::now() });
                } else {
                    self.clear_pending();
                    self.notify("Couldn't copy", "Windows didn't accept the copy keystroke. Copy normally, then use Send clipboard.", Kind::Warning, true);
                }
            }
            Pending::Copied { seq, since } => {
                if clipboard::sequence() != seq {
                    self.clear_pending();
                    match self.clipboard_to_send() {
                        Ok(Some(t)) if !t.is_empty() => self.send_text(&t),
                        Ok(_) => self.notify("Nothing to send", "What you selected isn't text.", Kind::Warning, true),
                        Err(e) => self.notify("Couldn't send", &e, Kind::Error, true),
                    }
                } else if since.elapsed() < COPY_WAIT {
                    self.pending = Some(Pending::Copied { seq, since });
                } else {
                    self.clear_pending();
                    self.notify(
                        "Nothing was copied",
                        "Select some text first, then try again. (Windows doesn't let apps press keys in programs running as administrator.)",
                        Kind::Warning,
                        true,
                    );
                }
            }
            Pending::Paste { target, message, since } => {
                if keys::modifiers_held() && since.elapsed() < RELEASE_WAIT {
                    self.pending = Some(Pending::Paste { target, message, since });
                    return;
                }
                self.clear_pending();
                // Paste only into the app it was asked for: if the user moved
                // on to another window meanwhile, leave the clip on the clipboard.
                let ours = keys::foreground().is_none_or(|t| t.hwnd == self.hwnd);
                if target.is_alive() && (target.is_foreground() || ours) && !keys::modifiers_held() {
                    if !target.is_foreground() {
                        keys::bring_to_front(target.hwnd);
                    }
                    if target.is_foreground() && keys::press(target.kind.paste_keys()) {
                        self.notify("Pasted", &message, Kind::Info, false);
                        return;
                    }
                }
                self.notify("Received", &format!("{message} It's on the clipboard: paste with Ctrl+V."), Kind::Info, true);
            }
        }
    }

    /// Turns the right-click menu on or off (from the tray menu).
    fn toggle_right_click_menu(&mut self) {
        let Some(current) = self.settings.as_ref().map(|s| s.right_click_menu) else { return };
        let turn_on = current == RightClickMenu::Off;
        self.set_setting("right_click_menu", if turn_on { "ctrl+right-click" } else { "none" });
        if turn_on {
            self.notify("Right-click menu on", "Ctrl+right-click anywhere to open the Cross Copy Paste menu.", Kind::Info, true);
        } else {
            self.notify("Right-click menu off", "Ctrl+right-click works as usual in every app again.", Kind::Info, true);
        }
    }

    fn set_setting(&mut self, key: &str, value: &str) {
        if let Err(e) = setup::set_setting(&self.dir, key, value) {
            self.notify("Couldn't change the setting", &e, Kind::Error, true);
        }
        self.reload(Reason::OwnChange);
    }

    fn ready_or_explain(&mut self) -> bool {
        if self.client.is_some() {
            return true;
        }
        match self.problem.clone() {
            Some(problem) => self.notify("Settings need attention", &problem, Kind::Error, true),
            None => {
                self.notify("Set this PC up first", "Open Cross Copy Paste to sign in, or to connect your own server.", Kind::Warning, true);
                unsafe { PostMessageW(self.hwnd, WM_OPEN_WINDOW, 0, 0) };
            }
        }
        false
    }

    fn start(&mut self, job: Job) {
        let kind = match &job {
            Job::Send { .. } => JobKind::Send,
            Job::Receive => JobKind::Receive,
            Job::Clear => JobKind::Clear,
            Job::Check { quiet } => JobKind::Check { quiet: *quiet },
            Job::Rename(_) => JobKind::Rename,
            Job::Setup(_) => JobKind::Setup,
            Job::SignIn { .. } => JobKind::SignIn,
            Job::SendCode { .. } => JobKind::SendCode,
            Job::CreateAccount { .. } => JobKind::CreateAccount,
            Job::SignOut => JobKind::SignOut,
            Job::SignInPasskey { .. } => JobKind::SignInPasskey,
            Job::Unlock { .. } => JobKind::Unlock,
            Job::AccountLoad => JobKind::AccountLoad,
            Job::ConfirmEmail { .. } => JobKind::ConfirmEmail,
            Job::AddPasskey { .. } => JobKind::AddPasskey,
            Job::RemovePasskey { .. } => JobKind::RemovePasskey,
            Job::ChangePassword { .. } => JobKind::ChangePassword,
            Job::ChangeEmail { .. } => JobKind::ChangeEmail,
            Job::EmailAgain => JobKind::EmailAgain,
            Job::EmailCancel => JobKind::EmailCancel,
            Job::DeleteAccount { .. } => JobKind::DeleteAccount,
            Job::Promo { .. } => JobKind::Promo,
            Job::Status { .. } => JobKind::Status,
            Job::Update { .. } => JobKind::Update,
        };
        if self.slot(kind).is_some() {
            return;
        }
        let client = self.client.clone();
        if client.is_none() && kind.needs_client() {
            return;
        }
        *self.slot(kind) = Some(kind);
        // A clip on its way: the tray icon says so until it's done.
        match kind {
            JobKind::Send | JobKind::Receive => {
                unsafe { KillTimer(self.hwnd, TIMER_ICON) };
                self.flashing = false; // the arrow takes the ✓ or !'s place
                self.set_icon(if kind == JobKind::Send { self.icons.sending } else { self.icons.receiving });
            }
            _ => {}
        }
        self.refresh_window();
        let tx = self.tx.clone();
        let hwnd = self.hwnd as isize;
        let dir = self.dir.clone();
        let name = self.device_name.clone();
        thread::spawn(move || {
            // If the work below panics, this still says it's over: otherwise
            // everything after would wait for it.
            let mut over = Over { tx, hwnd, job: kind, result: None };
            let result = match (job, client) {
                (Job::Setup(code), _) => run_setup(code, None, &setup::claim_key(&dir), &setup::install_key(&dir)),
                (Job::SignIn { email, password }, _) => {
                    cloud_job(|api| Ok(signed_in(api.sign_in(&email, &password, &this_pc(&dir))?, email.clone())))
                }
                (Job::SendCode { email, attempt }, _) => {
                    cloud_job(|api| api.start_sign_up(&email, attempt.as_deref()).map(|attempt| Outcome::CodeSent { email: email.clone(), attempt }))
                }
                (Job::CreateAccount { email, attempt, code, password }, _) => {
                    cloud_job(|api| Ok(signed_in(api.finish_sign_up(&email, &attempt, &code, &password, &this_pc(&dir))?, email.clone())))
                }
                (Job::SignInPasskey { owner }, _) => cloud_job(|api| {
                    let req = api.passkey_request()?;
                    match webauthn::get(owner as HWND, &req, api.origin()) {
                        Ok(answer) => {
                            let kept = setup::kept_passkey(&dir, &proto::b64url(&answer.credential_id));
                            match api.passkey_sign_in(&answer, &this_pc(&dir), kept.as_ref())? {
                                PasskeySignIn::Done(session, email) => Ok(signed_in(session, email)),
                                PasskeySignIn::Unlock(pending) => Ok(Outcome::NeedsUnlock(pending)),
                            }
                        }
                        Err(webauthn::Failure::Cancelled) => Ok(Outcome::PasskeyCancelled),
                        Err(webauthn::Failure::NotFound) => Err(NO_PASSKEY.to_string().into()),
                        Err(webauthn::Failure::Failed(m)) => Err(m.into()),
                    }
                }),
                (Job::Unlock { pending, password }, _) => cloud_job(|api| {
                    let session = api.unlock(&pending, &password)?;
                    remember_passkey(&dir, &pending.credential_id, &session);
                    Ok(signed_in(session, pending.email.clone()))
                }),
                (Job::Update { version }, _) => install_update(&version, hwnd),
                (_, None) => Err(Error { kind: ErrorKind::Other, message: "Not set up.".into() }),
                (Job::Status { first }, Some(c)) => {
                    if first {
                        install::remove_leftovers();
                    }
                    c.newest_version().map(Outcome::Newest)
                }
                (Job::SignOut, Some(c)) => match c.sign_out() {
                    // Removed already: forgetting it is all that's left.
                    Ok(()) => Ok(Outcome::SignedOut),
                    Err(e) if e.kind == ErrorKind::Removed => Ok(Outcome::SignedOut),
                    Err(e) => Err(e),
                },
                (
                    job @ (Job::AccountLoad
                    | Job::ConfirmEmail { .. }
                    | Job::AddPasskey { .. }
                    | Job::RemovePasskey { .. }
                    | Job::ChangePassword { .. }
                    | Job::ChangeEmail { .. }
                    | Job::EmailAgain
                    | Job::EmailCancel
                    | Job::DeleteAccount { .. }
                    | Job::Promo { .. }),
                    Some(c),
                ) => run_account(job, &c, &dir),
                (Job::Send { text, clip_bytes }, Some(c)) => {
                    // Not asked yet (the PC just started): the server says this
                    // PC's name, which the clip says it's from, and how long a
                    // clip may be.
                    let asked = name.is_empty() || clip_bytes == 0;
                    let me = if asked { c.device().map(Some) } else { Ok(None) };
                    me.and_then(|me| {
                        let (name, mut clip_bytes) = me.map_or((name, clip_bytes), |d| (d.name, d.limits.clip_bytes));
                        // Over a limit known from before: the plan may have
                        // changed since, so the server is asked once.
                        if !asked && c.fits(&text, clip_bytes).is_err() {
                            clip_bytes = c.device()?.limits.clip_bytes;
                        }
                        c.fits(&text, clip_bytes)?;
                        c.send(&text, &name)
                    })
                    .map(|s| Outcome::Sent(s.chars))
                }
                (Job::Receive, Some(c)) => c.receive().map(Outcome::Received),
                (Job::Clear, Some(c)) => c.clear().map(|()| Outcome::Cleared),
                (Job::Check { .. }, Some(c)) => c.device().map(Outcome::Checked),
                (Job::Rename(name), Some(c)) => c.rename(&name).map(Outcome::Renamed),
            };
            over.result = Some(result);
        });
    }

    /// Where a job of `kind` says it's running: one of each at a time.
    fn slot(&mut self, kind: JobKind) -> &mut Option<JobKind> {
        match kind {
            JobKind::Status => &mut self.status_busy,
            JobKind::Update => &mut self.update_busy,
            k if k.is_account() => &mut self.account_busy,
            _ => &mut self.busy,
        }
    }

    fn finish_jobs(&mut self) {
        while let Ok(done) = self.rx.try_recv() {
            *self.slot(done.job) = None;
            match done.result {
                Ok(outcome) => self.succeeded(done.job, outcome),
                Err(e) => self.fail(done.job, e),
            }
            self.show_lasting(); // unless a ✓ or ! is showing for a moment
            self.refresh_window();
        }
    }

    fn succeeded(&mut self, job: JobKind, outcome: Outcome) {
        if job != JobKind::Setup && !job.is_update() {
            self.status = Status::Ready;
            self.suspended = false;
            self.asking.not_too_old();
        }
        match outcome {
            Outcome::Sent(chars) => {
                self.flash(Badge::Ok);
                self.remember(LastClip { sent: true, from: String::new(), app: String::new(), chars, at: SystemTime::now() });
                self.notify("Sent", &format!("{} ready to receive on your other devices.", proto::chars_label(chars)), Kind::Info, false);
            }
            Outcome::Received(Some(Received { text: t, from, from_app, at })) => {
                let private = !self.settings.as_ref().is_some_and(|s| s.allow_clipboard_history);
                match clipboard::set_text(self.hwnd, &text::to_windows(&t), private) {
                    Ok(seq) => {
                        self.flash(Badge::Ok);
                        self.schedule_clear(seq);
                        let chars = proto::chars(&t);
                        self.remember(LastClip { sent: false, from: from.clone(), app: from_app, chars, at });
                        let from = if from.is_empty() { String::new() } else { format!(" from {from}") };
                        let label = proto::chars_label(chars);
                        match self.paste_target.take() {
                            Some(target) if target.kind.may_auto_paste(&t) => {
                                self.set_pending(Pending::Paste { target, message: format!("{label}{from}."), since: Instant::now() })
                            }
                            Some(_) => self.notify(
                                "Copied, not pasted",
                                &format!(
                                    "{label}{from} copied. It has line breaks, and pasting into a terminal would run it, so paste it yourself if you mean to."
                                ),
                                Kind::Warning,
                                true,
                            ),
                            None => self.notify("Received", &format!("{label}{from} copied. Paste with Ctrl+V."), Kind::Info, false),
                        }
                    }
                    Err(e) => {
                        if let Some(c) = self.client.clone() {
                            thread::spawn(move || crate::reports::send(&c, "clipboard-failed"));
                        }
                        self.notify("Couldn't receive", &e, Kind::Error, true)
                    }
                }
            }
            Outcome::Received(None) => {
                self.paste_target = None;
                self.notify("Nothing to receive", "No clip is waiting on the server. It may have expired.", Kind::Warning, true);
            }
            Outcome::Cleared => {
                self.flash(Badge::Ok);
                self.notify("Deleted", "The clip was removed from the server.", Kind::Info, true);
            }
            Outcome::Checked(device) => {
                self.apply_device(device);
                self.ask_if_due();
                if job == (JobKind::Check { quiet: false }) {
                    self.flash(Badge::Ok);
                    self.notify("Connection works", &format!("Connected to the server as {}.", self.device_name), Kind::Info, true);
                }
            }
            Outcome::Renamed(device) => {
                self.device_name = device.name;
                if !device.via.is_empty() {
                    self.via = device.via;
                }
                window::rename_done();
            }
            Outcome::SetUp(mut j) => {
                self.setup_hint = None;
                let server = self.settings.as_ref().and_then(|s| s.server.as_ref());
                let email = self.account.as_ref().map_or("", |a| a.email.as_str());
                // The certificate this PC trusts there now (one it can't read
                // counts as another), and the one the code brings.
                let trusted =
                    server.and_then(|s| s.ca_file.as_ref()).map(|p| fs::read(p).ok().and_then(|pem| client::ca_sha256(&pem).ok()).unwrap_or_default());
                let brings = j.ca.as_deref().map(|pem| client::ca_sha256(pem).unwrap_or_default());
                let now = server.map(|s| (s.url.as_str(), email, trusted.as_deref()));
                if cloud::stays(now, &j.code.url, j.email(), brings.as_deref()) {
                    self.join(j);
                } else {
                    j.certificate_changed = cloud::certificate_changed(now, &j.code.url, brings.as_deref());
                    self.joining = Some(j);
                }
            }
            Outcome::SignedIn { session, email, device } => {
                let old = self.client.clone();
                let clip_bytes = device.as_ref().map_or(0, |d| d.limits.clip_bytes);
                match setup::save_setup(&self.dir, CLOUD_URL, &session.token, &session.key, None) {
                    Ok(()) => {
                        self.unlocking = None;
                        self.device_name = device.as_ref().map(|d| d.name.clone()).filter(|n| !n.is_empty()).unwrap_or(session.name);
                        self.via = String::new();
                        self.account = device.and_then(|d| d.account()).or(Some(Account { email, ..Account::default() }));
                        self.setting_up_again = false;
                        self.own_server = false;
                        self.cloud_step = 0;
                        self.cloud_error = None;
                        self.plan_full = None;
                        self.status = Status::Ready;
                        self.reload(Reason::OwnChange);
                        self.clip_bytes = clip_bytes;
                        leave(old);
                        window::clear_secrets();
                        if self.client.is_none() {
                            return; // the window says why
                        }
                        let receive = self.hotkeys[1].clone().map(|k| format!(", then press {k}")).unwrap_or_default();
                        self.notify("This PC is signed in", &format!("Try it: copy something on another device{receive}."), Kind::Info, true);
                    }
                    Err(e) => {
                        // Not kept, so its place on the account is freed again.
                        // After a passkey's password step, that's the place the
                        // passkey took: back to the start, as when it's given up.
                        if self.unlocking.take().is_some() {
                            self.cloud_step = 0;
                        }
                        leave(Client::new(CLOUD_URL, &session.token, &session.key, None).ok().map(Arc::new));
                        self.cloud_error = Some(e);
                    }
                }
            }
            Outcome::CodeSent { email, attempt } => {
                self.cloud_email = email;
                self.cloud_attempt = attempt;
                self.cloud_code.clear();
                self.code_sent = Some(Instant::now());
                self.cloud_step = 2;
                self.cloud_error = None;
                self.start_fast_refresh();
            }
            Outcome::CloudProblem(problem) => match problem {
                CloudError::PlanFull { ref plan, .. } => {
                    self.plan_full = Some((problem.message(), plan == "premium"));
                    self.cloud_error = None;
                }
                CloudError::BadCode(m) => {
                    self.cloud_step = 2;
                    self.cloud_error = Some(m);
                }
                CloudError::Exists(m) => {
                    self.cloud_step = 1;
                    self.cloud_error = Some(m);
                }
                CloudError::Other(e) => self.cloud_error = Some(e.message),
            },
            Outcome::SignedOut => {
                self.forget_setup();
                self.notify("Signed out", "This PC's place on your plan is free.", Kind::Info, true);
            }
            Outcome::AccountDeleted => {
                self.forget_setup();
                self.notify("Your account was deleted", "Cross Copy Paste on this PC is signed out.", Kind::Info, true);
            }
            Outcome::NeedsUnlock(pending) => {
                self.unlocking = Some(Arc::new(pending));
                self.cloud_step = 4;
                self.cloud_error = None;
                window::clear_secrets();
            }
            Outcome::PasskeyCancelled => {}
            Outcome::AccountLoaded { device, passkeys } => {
                self.apply_device(device);
                self.passkey_list = passkeys;
            }
            Outcome::Confirmed(confirmed) => {
                if self.dialog == Dialog::Confirm(Purpose::ChangeEmail) {
                    self.open_dialog(Dialog::Email);
                    self.confirmed = Some(confirmed);
                }
            }
            Outcome::PasskeyAdded(passkeys) => {
                self.close_dialog_of(job);
                self.passkey_note = true;
                self.passkey_list = passkeys.or(self.passkey_list.take());
            }
            Outcome::PasskeyRemoved(passkeys) => {
                self.close_dialog_of(job);
                self.passkey_note = false;
                self.passkey_list = passkeys.or(self.passkey_list.take());
            }
            Outcome::PasswordChanged(device) => {
                self.close_dialog_of(job);
                self.password_note = true;
                if let Some(d) = device {
                    self.apply_device(d);
                }
            }
            Outcome::EmailChanged { device, again } => {
                self.close_dialog_of(job);
                if let Some(d) = device {
                    self.apply_device(d);
                }
                if again {
                    self.notify("Sent again", "Check that inbox for the new link.", Kind::Info, true);
                }
            }
            Outcome::PromoPart(promo) => {
                if self.dialog == Dialog::Premium {
                    self.dialog_error = None;
                    self.dialog_field_error = false;
                    self.promo_part = Some(promo);
                }
            }
            Outcome::PremiumNow(device) => {
                match device {
                    Some(d) => self.apply_device(d),
                    None => {
                        if let Some(a) = self.account.as_mut() {
                            a.plan = "premium".into();
                            a.limits = a.premium.unwrap_or(a.limits);
                        }
                    }
                }
                if self.dialog == Dialog::Premium {
                    self.premium_done = true;
                    self.dialog_error = None;
                }
            }
            Outcome::Newest(newest) => {
                // Asked again 6 hours from now, even if the app restarts meanwhile.
                let now = SystemTime::now();
                self.asking.answered(now);
                setup::save_update_answer(&self.dir, now, newest.as_deref().unwrap_or(""));
                self.arm_updates();
                // "Check for updates" was chosen: it says how it went.
                let asked = mem::take(&mut self.update_check);
                match newest {
                    Some(version) if update::newer(&version, env!("CARGO_PKG_VERSION")) => {
                        // A newer one than the one that didn't install: a fresh start.
                        if self.newest.as_ref() != Some(&version) && self.updating == Updating::Failed {
                            self.updating = Updating::No;
                        }
                        self.newest = Some(version.clone());
                        if asked || setup::update_notified(&self.dir) != version {
                            setup::save_update_notified(&self.dir, &version);
                            self.notify_update(&version);
                        }
                    }
                    // This is the newest version.
                    Some(_) => {
                        self.newest = None;
                        if asked {
                            let body = format!("You have the newest version, {}.", env!("CARGO_PKG_VERSION"));
                            self.notify(&format!("{DISPLAY_NAME} is up to date"), &body, Kind::Info, true);
                        }
                    }
                    // The server says none (a server built from source): nothing is known.
                    None if asked => self.notify("Couldn't check for updates", "The server doesn't say which version is the newest.", Kind::Warning, true),
                    None => {}
                }
            }
            Outcome::InstallerStarted => {
                self.updating = Updating::Started;
                unsafe { SetTimer(self.hwnd, TIMER_INSTALLING, 120_000, None) };
            }
        }
    }

    /// What GET /device says: this PC's name, how it reaches the server, its
    /// plan's limits, and on the Cloud the account.
    fn apply_device(&mut self, device: Device) {
        crate::reports::allowed(device.reports);
        if let Some(account) = device.account() {
            self.account = Some(account);
        }
        self.clip_bytes = device.limits.clip_bytes;
        self.device_name = device.name;
        self.via = device.via;
    }

    /// Signed in to the Cloud, and set up as it is (not setting up again).
    fn on_cloud(&self) -> bool {
        self.is_cloud() && !self.setting_up_again && self.joining.is_none() && self.account.is_some()
    }

    fn open_dialog(&mut self, dialog: Dialog) {
        self.dialog = dialog;
        self.dialog_error = None;
        self.dialog_field_error = false;
        self.dialog_passkey = false;
        self.confirmed = None;
        self.promo_entering = false;
        self.promo_part = None;
        self.premium_done = false;
        window::clear_dialog();
    }

    /// A job is done: its dialog closes (if it's still the one open).
    fn close_dialog_of(&mut self, job: JobKind) {
        if self.dialog.job() == Some(job) {
            self.open_dialog(Dialog::None);
        }
    }

    /// Go Premium: the dialog, if this PC is signed in to the Cloud.
    fn open_premium(&mut self) -> bool {
        if !self.on_cloud() || self.client.is_none() {
            return false;
        }
        self.open_dialog(Dialog::Premium);
        self.refresh_window();
        true
    }

    /// Back home: the page's notes and any dialog go.
    fn leave_account_page(&mut self) {
        self.account_page = false;
        self.password_note = false;
        self.passkey_note = false;
        self.open_dialog(Dialog::None);
    }

    /// The account has passkeys, and this Windows can use them: "Use a passkey instead".
    fn can_use_passkey(&self) -> bool {
        webauthn::available() && self.passkey_list.as_ref().is_some_and(|l| !l.passkeys.is_empty())
    }

    /// The account's address, for a fresh proof from the password.
    fn account_email(&self) -> String {
        self.account.as_ref().map(|a| a.email.clone()).unwrap_or_default()
    }

    /// How the open dialog is confirmed: a passkey, or the password typed.
    fn how(&self, password: String) -> Result<How, &'static str> {
        if self.dialog_passkey {
            Ok(How::Passkey(window::owner()))
        } else if password.is_empty() {
            Err("Enter your password.")
        } else {
            Ok(How::Password(password))
        }
    }

    /// The open dialog's button.
    fn submit_dialog(&mut self, f: DialogFields) {
        self.dialog_error = None;
        self.dialog_field_error = false;
        let email = self.account_email();
        let job = match self.dialog.clone() {
            Dialog::None => return,
            _ if email.is_empty() => Err("This PC doesn't know the account's address yet. Try again in a moment."),
            Dialog::Confirm(Purpose::ChangeEmail) => self.how(f.password).map(|how| Job::ConfirmEmail { email, how }),
            Dialog::Confirm(_) => self.how(f.password).map(|how| Job::AddPasskey { email, how, owner: window::owner() }),
            Dialog::Password => match account::new_password_problem(&f.new_password, &f.repeat) {
                _ if !self.dialog_passkey && f.password.is_empty() => Err("Enter your current password."),
                Some(problem) => Err(problem),
                None => self.how(f.password).map(|how| Job::ChangePassword { email, how, new: f.new_password }),
            },
            Dialog::Email => match self.confirmed.clone() {
                _ if !f.email.contains('@') => Err("Enter the new address."),
                _ if f.email.eq_ignore_ascii_case(&email) => Err("That’s the address your account already uses."),
                Some(confirmed) => {
                    if let Confirmed::Passkey(answer) = self.confirmed.as_mut().expect("confirmed") {
                        *answer = None; // sent now: it works once
                    }
                    Ok(Job::ChangeEmail { email, confirmed, new: f.email, owner: window::owner() })
                }
                None => {
                    // Confirmed so long ago it was forgotten: again.
                    self.open_dialog(Dialog::Confirm(Purpose::ChangeEmail));
                    return;
                }
            },
            Dialog::Remove { id, credential_id, .. } => Ok(Job::RemovePasskey { id, credential_id }),
            Dialog::Delete => self.how(f.password).map(|how| Job::DeleteAccount { email, how }),
            Dialog::Premium if f.code.is_empty() => Err("Enter your promo code."),
            Dialog::Premium => Ok(Job::Promo { code: f.code }),
        };
        match job {
            Ok(job) => self.start(job),
            Err(problem) => self.dialog_error = Some(problem.into()),
        }
    }

    /// Signed out, or the account was deleted: back to the welcome.
    /// Saves a setup that was confirmed, in place of any earlier one.
    fn join(&mut self, j: Joining) {
        let old = self.client.clone();
        match setup::save_setup(&self.dir, &j.code.url, &j.token, &j.key, j.ca.as_deref()) {
            Ok(()) => {
                self.device_name = j.name;
                self.via = j.via;
                self.account = j.account;
                self.setting_up_again = false;
                self.own_server = false;
                self.setup_hint = None;
                self.status = Status::Ready;
                self.asking.not_too_old();
                self.reload(Reason::OwnChange);
                self.clip_bytes = j.clip_bytes;
                leave(old);
                if self.client.is_none() {
                    return; // the window says why
                }
                let receive = self.hotkeys[1].clone().map(|k| format!(", then press {k}")).unwrap_or_default();
                self.notify("This PC is set up", &format!("Try it: copy something on another device{receive}."), Kind::Info, true);
            }
            Err(e) => {
                j.release();
                self.setup_hint = Some((e, true));
            }
        }
    }

    fn cancel_join(&mut self) {
        if let Some(j) = self.joining.take() {
            j.release();
        }
    }

    fn forget_setup(&mut self) {
        if let Err(e) = setup::forget_setup(&self.dir) {
            self.notify("Couldn't forget this PC's setup", &e, Kind::Error, true);
        }
        self.account = None;
        self.passkey_list = None;
        self.leave_account_page();
        self.device_name.clear();
        self.via.clear();
        self.status = Status::Unknown;
        self.asking.not_too_old();
        self.own_server = false;
        self.setting_up_again = false;
        self.cloud_step = 0;
        self.reload(Reason::OwnChange);
        window::clear_secrets();
    }

    /// While the code's "send a new one in 0:42" counts down, the window refreshes every second.
    fn start_fast_refresh(&mut self) {
        if window::is_open() {
            self.fast_refresh = true;
            unsafe { SetTimer(self.hwnd, TIMER_REFRESH, 1_000, None) };
        }
    }

    fn is_cloud(&self) -> bool {
        self.client.as_ref().is_some_and(|c| c.is_cloud())
    }

    fn fail(&mut self, job: JobKind, e: Error) {
        match job {
            // No answer: nothing changes, and it's asked again in an hour.
            JobKind::Status => {
                self.asking.unanswered(SystemTime::now());
                self.arm_updates();
                if mem::take(&mut self.update_check) {
                    self.notify("Couldn't check for updates", &e.message, Kind::Error, true);
                }
                return;
            }
            // In the window, its version line says so; else a notification.
            JobKind::Update => {
                self.updating = Updating::Failed;
                if let Some(version) = self.update_outside.take() {
                    self.notify(&format!("Couldn't update to {version}"), &format!("{} Try again from the tray menu.", e.message), Kind::Error, true);
                }
                return;
            }
            _ => {}
        }
        self.paste_target = None;
        if job == JobKind::Setup {
            self.setup_hint = Some((e.message, true));
            return;
        }
        if job.is_cloud_setup() {
            self.cloud_error = Some(e.message);
            return;
        }
        match e.kind {
            ErrorKind::Removed if self.is_cloud() => {
                self.status = Status::Problem(
                    "This PC was signed out".into(),
                    "It was removed in the web app, or your password was reset. Sign in again to keep using it.".into(),
                )
            }
            ErrorKind::Removed => {
                self.status = Status::Problem(
                    "This PC was removed".into(),
                    "It was revoked in the web UI, or the secret was changed. Set it up again to keep using it.".into(),
                )
            }
            // Often a Wi-Fi sign-in page: checked again every minute, like
            // a server that can't be reached, so the card goes by itself.
            ErrorKind::Untrusted if self.is_cloud() => {
                self.status = Status::Untrusted;
                unsafe { SetTimer(self.hwnd, TIMER_RECHECK, 60_000, None) };
            }
            ErrorKind::Untrusted => {
                self.status = Status::Problem(
                    "The server's certificate isn't trusted".into(),
                    format!("{} Set this PC up again, with a new setup code.", e.message),
                )
            }
            ErrorKind::Unreachable => {
                self.status = Status::Unreachable;
                unsafe { SetTimer(self.hwnd, TIMER_RECHECK, 60_000, None) };
            }
            ErrorKind::Suspended => self.suspended = true,
            ErrorKind::TooOld => {
                self.status = Status::TooOld(e.message.clone());
                // The server was reached, and the update fixes this: ask for
                // it at once if no newer version is known, else when it's due.
                if self.asking.too_old(self.newest.is_some()) || self.asking.due(SystemTime::now()) {
                    self.ask_for_update();
                }
            }
            ErrorKind::Decrypt | ErrorKind::Invalid | ErrorKind::Other => {}
        }
        if job == (JobKind::Check { quiet: true }) {
            return; // the window shows it
        }
        if job.is_account() {
            // This PC can't go on (signed out elsewhere, too old): home says why.
            if matches!(self.status, Status::Problem(..) | Status::TooOld(_)) {
                self.leave_account_page();
                return;
            }
            // In its dialog, if it's open; the page's own buttons, as a notification.
            if self.dialog.job() == Some(job) {
                self.dialog_field_error = e.kind == ErrorKind::Invalid;
                if matches!(job, JobKind::ConfirmEmail | JobKind::AddPasskey | JobKind::DeleteAccount | JobKind::ChangePassword) && !self.dialog_passkey {
                    window::clear_dialog_password();
                }
                self.dialog_error = Some(e.message);
                return;
            }
            if job == JobKind::AccountLoad && e.kind == ErrorKind::Unreachable {
                return; // the status says so
            }
            let title = match job {
                JobKind::AccountLoad => "Couldn't load your account",
                JobKind::EmailAgain => "Couldn't send the link again",
                JobKind::EmailCancel => "Couldn't cancel the change",
                _ => "Couldn't change your account",
            };
            self.notify(title, &e.message, Kind::Error, true);
            return;
        }
        self.flash(Badge::Error);
        let title = match job {
            JobKind::Send => "Couldn't send",
            JobKind::Receive => "Couldn't receive",
            JobKind::Clear => "Couldn't delete the clip",
            JobKind::Rename => "Couldn't rename this PC",
            JobKind::SignOut => "Couldn't sign out",
            _ => "Connection failed",
        };
        self.notify(title, &e.message, Kind::Error, true);
    }

    fn remember(&mut self, last: LastClip) {
        setup::save_last(&self.dir, &last);
        self.last = Some(last);
    }

    fn on_command(&mut self, cmd: Command) {
        match cmd {
            Command::Send => self.start_send(),
            Command::Receive => self.start_receive(),
            Command::PasteCode => {
                if let Ok(Some(t)) = clipboard::get_text(self.hwnd, SETUP_CODE_MAX, String::new) {
                    let t = t.trim().to_string();
                    window::set_setup_code(&t);
                    self.setup_hint = Some(match SetupCode::parse(&t) {
                        Ok(c) => (format!("For {} on {} · {} left", c.name, c.host(), proto::left_label(c.left(SystemTime::now()))), false),
                        Err(e) => (e, true),
                    });
                } else {
                    self.setup_hint = Some(("The clipboard doesn't contain a setup code. Copy it from the web UI's Add device window.".into(), true));
                }
            }
            Command::Connect(text) => match SetupCode::parse(&text) {
                Err(e) => self.setup_hint = Some((e, true)),
                Ok(c) if c.left(SystemTime::now()).is_zero() => {
                    self.setup_hint = Some(("This setup code expired. Setup codes work for 10 minutes: add the PC again in the web UI.".into(), true))
                }
                Ok(c) => {
                    self.setup_hint = Some((format!("Connecting to {}…", c.host()), false));
                    self.start(Job::Setup(c));
                }
            },
            Command::Join => {
                if let Some(j) = self.joining.take() {
                    self.join(j);
                }
            }
            Command::JoinCancel => self.cancel_join(),
            Command::Rename(name) => {
                // As the server keeps it: cut to a name's length.
                let name = proto::clean_name(name.trim());
                if !name.is_empty() && name != self.device_name {
                    self.start(Job::Rename(name));
                } else {
                    window::rename_done();
                }
            }
            Command::Retry => self.start(Job::Check { quiet: false }),
            // Too old for the server: the update, if this copy can install it.
            Command::ProblemAction if matches!(self.status, Status::TooOld(_)) => {
                if self.installed && self.newest.is_some() {
                    self.start_update(false);
                } else {
                    shell_open(client::DOWNLOAD_PAGE);
                }
            }
            Command::SetUpAgain | Command::ProblemAction if self.is_cloud() => {
                // Signed out elsewhere: forget this PC's setup and sign in again.
                self.forget_setup();
            }
            Command::SetUpAgain | Command::ProblemAction => {
                self.setting_up_again = true;
                self.own_server = true;
                self.setup_hint = None;
            }
            // Set up with a server of one's own: the Cloud's sign-in, with
            // Cancel. As after "Set up again" and "Use Cross Copy Paste
            // Cloud", this setup stays until a sign-in works; then it's
            // replaced, and the server is told (`Outcome::SignedIn`).
            Command::SignInToCloud if self.client.is_some() && !self.is_cloud() => {
                self.setting_up_again = true;
                self.own_server = false;
                self.setup_hint = None;
                self.cloud_step = 0;
                self.cloud_error = None;
                self.plan_full = None;
            }
            Command::SignInToCloud => {}
            Command::CancelSetup => {
                self.setting_up_again = false;
                self.own_server = false;
                self.setup_hint = None;
                self.cloud_step = 0;
                self.cloud_error = None;
                self.plan_full = None;
                window::clear_secrets();
            }
            Command::SignIn { email, password } => {
                if email.is_empty() || password.is_empty() {
                    self.cloud_error = Some("Enter your email address and your password.".into());
                } else {
                    self.cloud_error = None;
                    self.plan_full = None;
                    self.cloud_email = email.clone();
                    self.start(Job::SignIn { email, password });
                }
            }
            Command::SignInPasskey => {
                self.cloud_error = None;
                self.plan_full = None;
                self.start(Job::SignInPasskey { owner: window::owner() });
            }
            Command::Unlock(password) => match (&self.unlocking, password.is_empty()) {
                (None, _) => self.cloud_step = 0,
                (Some(_), true) => self.cloud_error = Some("Enter your password.".into()),
                (Some(pending), false) => {
                    self.cloud_error = None;
                    let pending = pending.clone();
                    self.start(Job::Unlock { pending, password });
                }
            },
            Command::UnlockSignOut => {
                if let Some(pending) = self.unlocking.take() {
                    give_up_unlock(&pending);
                }
                self.cloud_step = 0;
                self.cloud_error = None;
                window::clear_secrets();
            }
            Command::CloudGo(step) => {
                self.cloud_step = step.min(3);
                self.cloud_error = None;
                self.plan_full = None;
            }
            Command::SendCode(email) => {
                if email.contains('@') {
                    self.cloud_error = None;
                    self.start(Job::SendCode { email, attempt: None });
                } else {
                    self.cloud_error = Some("Enter your email address.".into());
                }
            }
            Command::CheckCode(code) => {
                let digits: String = code.chars().filter(char::is_ascii_digit).collect();
                if digits.len() == 6 {
                    self.cloud_code = digits;
                    self.cloud_step = 3;
                    self.cloud_error = None;
                } else {
                    self.cloud_error = Some("Enter all 6 digits from the email.".into());
                }
            }
            Command::ResendCode => {
                if !self.cloud_email.is_empty() {
                    // The same attempt, so the code from an earlier email still works.
                    self.start(Job::SendCode { email: self.cloud_email.clone(), attempt: Some(self.cloud_attempt.clone()) });
                }
            }
            Command::CreateAccount(password) => {
                if cloud::Rules::check(&password).ok() {
                    self.cloud_error = None;
                    let (email, attempt, code) = (self.cloud_email.clone(), self.cloud_attempt.clone(), self.cloud_code.clone());
                    self.start(Job::CreateAccount { email, attempt, code, password });
                } else {
                    self.cloud_error = Some("Your password needs all four of the above.".into());
                }
            }
            Command::UseOwnServer(on) => {
                self.own_server = on;
                self.setup_hint = None;
                self.cloud_error = None;
                self.plan_full = None;
            }
            Command::SignOut => self.start(Job::SignOut),
            // The Account page: only on the Cloud (a server of your own has none).
            Command::OpenAccount if self.on_cloud() => {
                self.leave_account_page();
                self.account_page = true;
                self.start(Job::AccountLoad);
            }
            Command::OpenAccount => {}
            Command::CloseAccount => self.leave_account_page(),
            Command::ChangeEmail => self.open_dialog(Dialog::Confirm(Purpose::ChangeEmail)),
            Command::AddPasskey => {
                self.passkey_note = false;
                self.open_dialog(Dialog::Confirm(Purpose::AddPasskey));
            }
            Command::ChangePassword => {
                self.password_note = false;
                self.open_dialog(Dialog::Password);
            }
            Command::RemovePasskey(i) => {
                if let Some(p) = self.passkey_list.as_ref().and_then(|l| l.passkeys.get(i)) {
                    let dialog = Dialog::Remove { id: p.id.clone(), name: p.name.clone(), credential_id: p.credential_id.clone() };
                    self.open_dialog(dialog);
                }
            }
            Command::DeleteAccount => self.open_dialog(Dialog::Delete),
            Command::EmailAgain => self.start(Job::EmailAgain),
            Command::EmailCancel => self.start(Job::EmailCancel),
            // A job under way finishes; what it was for is dropped.
            Command::DialogCancel => self.open_dialog(Dialog::None),
            Command::DialogUsePasskey(on) => {
                self.dialog_passkey = on && self.can_use_passkey();
                self.dialog_error = None;
            }
            Command::DialogSubmit(fields) => {
                if self.account_busy.is_none() {
                    self.submit_dialog(fields);
                }
            }
            Command::PromoLink => self.promo_entering = true,
            Command::GoPremium => {}
            Command::Setting(key, value) => {
                let value = if key == "right_click_menu" && value == "on" {
                    // Keep Alt+right-click if that's what config.ini says.
                    let alt = self.settings.as_ref().is_some_and(|s| s.right_click_menu == RightClickMenu::AltRightClick);
                    if alt { "alt+right-click" } else { "ctrl+right-click" }.to_string()
                } else {
                    value
                };
                self.set_setting(key, &value);
            }
            Command::Autostart(on) => {
                if let Err(e) = autostart::set(on) {
                    self.notify("Start with Windows", &e, Kind::Error, true);
                }
            }
            Command::HotkeyFocus(i, true) => {
                self.capturing = Some(i);
                self.unregister_hotkeys(); // so the box hears the keys
            }
            Command::HotkeyFocus(_, false) => {
                self.capturing = None;
                self.hotkey_hint = None;
                self.reload(Reason::OwnChange);
            }
            Command::HotkeyKey { index, text, ctrl, alt, shift, win } => self.capture_hotkey(index, &text, ctrl, alt, shift, win),
            Command::Update => self.start_update(false),
            // It couldn't be installed: its installer, to run by hand.
            Command::UpdateDownload => {
                if let Some(version) = &self.newest {
                    shell_open(&update::file_url(version, &update::installer_name(version)));
                }
            }
            Command::EditConfig | Command::OpenLink(_) => {}
        }
        self.refresh_window();
    }

    /// A key pressed in a hotkey box: Backspace or Delete turns it off; a
    /// combination with Ctrl, Alt or Win becomes the new hotkey.
    fn capture_hotkey(&mut self, index: usize, text: &str, ctrl: bool, alt: bool, shift: bool, win: bool) {
        let Some((key, _)) = HOTKEYS.get(index) else { return };
        if text == "\u{8}" || text == "\u{7f}" {
            self.hotkey_hint = None;
            return self.set_setting(key, "none");
        }
        let Some(vk) = keys::pressed_key() else { return }; // only modifiers so far
        let Some(label) = hotkey::format(ctrl, alt, shift, win, vk) else { return };
        if let Err(e) = hotkey::parse(&label) {
            self.hotkey_hint = Some(format!("{label}: {}.", e.split_once(": ").map_or(e.as_str(), |(_, m)| m).trim_start_matches(&format!("\"{label}\" "))));
            return;
        }
        let taken = self.settings.as_ref().and_then(|s| {
            let current = [&s.hotkey_send_selection, &s.hotkey_receive_paste, &s.hotkey_send, &s.hotkey_receive];
            current.iter().enumerate().find(|(i, h)| *i != index && h.as_ref().is_some_and(|h| h.label() == label)).map(|(i, _)| i)
        });
        if let Some(other) = taken {
            self.hotkey_hint = Some(format!("{label} is already {}.", crate::ui::HOTKEY_ROWS[other].0));
            return;
        }
        self.hotkey_hint = None;
        self.set_setting(key, &label);
    }

    fn view(&self) -> View {
        let s = self.settings.as_ref();
        let screen = if self.joining.is_some() {
            Screen::Join
        } else if self.client.is_none() || self.setting_up_again {
            Screen::Setup
        } else if self.account_page && self.on_cloud() && !matches!(self.status, Status::Problem(..) | Status::TooOld(_)) {
            Screen::Account
        } else {
            Screen::Home
        };
        let account = self.account.as_ref();
        let dialog_busy = self.account_busy.is_some() && self.account_busy == self.dialog.job();
        let (premium_words, premium_devices) =
            account.and_then(|a| Some(account::premium_lines(a.premium?, (!self.premium_done && a.plan != "premium").then_some(a.limits)))).unwrap_or_default();
        let list = self.passkey_list.as_ref();
        let cloud = self.is_cloud();
        let host = self.host();
        let (setup_hint, setup_hint_is_error) = self.setup_hint.clone().unwrap_or_default();
        let setup_notice = self.problem.clone().unwrap_or_default();
        let join_certificate_changed = self.joining.as_ref().is_some_and(|j| j.certificate_changed);
        let last = self.last.as_ref().map(|l| {
            let age = SystemTime::now().duration_since(l.at).unwrap_or_default();
            let detail = format!("{} · {}", proto::ago(age), proto::chars_label(l.chars));
            if l.sent {
                (true, "Sent from this PC".to_string(), String::new(), detail)
            } else {
                let name = if l.from.is_empty() { "Web browser".to_string() } else { l.from.clone() };
                (false, name, proto::app_label(&l.app), detail)
            }
        });
        let labels = |h: &Option<crate::hotkey::Hotkey>| h.as_ref().map(|h| h.label());
        View {
            screen,
            setup_hint,
            setup_hint_is_error,
            setup_notice,
            connecting: self.busy == Some(JobKind::Setup),
            join_account: self.joining.as_ref().map(|j| cloud::account_name(&j.code.url, j.email())).unwrap_or_default(),
            join_host: self.joining.as_ref().map(|j| j.code.host().to_string()).unwrap_or_default(),
            join_leaves: match (&self.client, &self.account) {
                (None, _) => String::new(),
                _ if join_certificate_changed => String::new(), // the same address: it says why instead
                (Some(_), Some(a)) if cloud && !a.email.is_empty() => a.email.clone(),
                _ => host.clone(),
            },
            join_certificate_changed,
            ready: self.status != Status::Unreachable,
            cert_warning: self.status == Status::Untrusted,
            status_text: match self.status {
                Status::Unreachable => "Can't reach".into(),
                Status::Unknown => "Connecting to".into(),
                Status::Untrusted => "Can’t connect ·".into(),
                _ => "Ready ·".into(),
            },
            host,
            problem: match &self.status {
                Status::Problem(t, d) => Some((t.clone(), d.clone())),
                Status::TooOld(d) => Some(("Update Cross Copy Paste".into(), d.clone())),
                _ => None,
            },
            send_hotkey: self.hotkeys[0].clone().unwrap_or_default(),
            receive_hotkey: self.hotkeys[1].clone().unwrap_or_default(),
            sending: self.busy == Some(JobKind::Send),
            receiving: self.busy == Some(JobKind::Receive),
            device_name: if self.device_name.is_empty() { "This PC".into() } else { self.device_name.clone() },
            via: if cloud { String::new() } else { self.via.clone() },
            last,
            notify: s.is_none_or(|s| s.notifications),
            hide_after: s.map_or(5, |s| s.hide_notifications_after),
            right_click_menu: s.is_some_and(|s| s.right_click_menu != RightClickMenu::Off),
            right_click_label: if s.is_some_and(|s| s.right_click_menu == RightClickMenu::AltRightClick) {
                "Alt+right-click menu"
            } else {
                "Ctrl+right-click menu"
            }
            .into(),
            autostart: autostart::is_enabled(),
            history: s.is_some_and(|s| s.allow_clipboard_history),
            clear_after: s.map_or(0, |s| s.clear_clipboard_after),
            hotkeys: s.map_or([None, None, None, None], |s| {
                [labels(&s.hotkey_send_selection), labels(&s.hotkey_receive_paste), labels(&s.hotkey_send), labels(&s.hotkey_receive)]
            }),
            hotkey_hint: self.hotkey_hint.clone(),
            own_server: self.own_server,
            can_cancel: self.setting_up_again && self.client.is_some(),
            cloud_step: self.cloud_step as i32,
            cloud_error: self.cloud_error.clone().unwrap_or_default(),
            plan_full: self.plan_full.as_ref().map(|(m, _)| m.clone()).unwrap_or_default(),
            plan_full_premium: self.plan_full.as_ref().is_some_and(|(_, p)| *p),
            cloud_busy: self.busy.is_some_and(JobKind::is_cloud_setup),
            resend_wait: match self.code_sent.map(|t| t.elapsed()) {
                Some(d) if d < Duration::from_secs(60) => format!("No email? Send a new one in 0:{:02}", 60 - d.as_secs()),
                _ => String::new(),
            },
            cloud,
            account_email: self.account.as_ref().map(|a| a.email.clone()).unwrap_or_default(),
            account_plan: self.account.as_ref().filter(|a| !a.plan.is_empty()).map(Account::plan_line).unwrap_or_default(),
            premium_offer: self.account.as_ref().is_some_and(|a| a.plan == "free"),
            premium: self.account.as_ref().is_some_and(|a| a.plan == "premium"),
            page_plan: account.map(Account::page_plan_line).unwrap_or_default(),
            password_date: account.and_then(|a| a.password_changed).map(account::day).unwrap_or_default(),
            password_note: self.password_note,
            email_waiting: account.and_then(|a| a.email_change.as_ref()).map(|c| c.email.clone()).unwrap_or_default(),
            // Kept together on one line: "9 January 2027".
            email_next: account
                .and_then(|a| a.email_change_after)
                .filter(|&t| t > account::now())
                .map(|t| account::long_day(t).replace(' ', "\u{a0}"))
                .unwrap_or_default(),
            email_busy: matches!(self.account_busy, Some(JobKind::EmailAgain | JobKind::EmailCancel)),
            passkeys_on: account.is_some_and(|a| a.passkeys),
            passkey_rows: list.map(|l| l.passkeys.iter().map(|p| (p.name.clone(), account::passkey_line(p, l.now), p.unlocks)).collect()).unwrap_or_default(),
            can_add_passkey: list.is_some() && webauthn::available(),
            passkey_note: self.passkey_note,
            dialog: match self.dialog {
                Dialog::None => DialogKind::None,
                Dialog::Confirm(_) => DialogKind::Confirm,
                Dialog::Password => DialogKind::Password,
                Dialog::Email => DialogKind::Email,
                Dialog::Remove { .. } => DialogKind::Remove,
                Dialog::Delete => DialogKind::Delete,
                Dialog::Premium => DialogKind::Premium,
            },
            dialog_error: self.dialog_error.clone().unwrap_or_default(),
            dialog_field_error: self.dialog_field_error,
            dialog_busy,
            dialog_passkey: self.dialog_passkey,
            can_use_passkey: self.can_use_passkey(),
            confirm_email: self.dialog == Dialog::Confirm(Purpose::ChangeEmail),
            remove_name: match &self.dialog {
                Dialog::Remove { name, .. } => name.clone(),
                _ => String::new(),
            },
            premium_price: account.map(|a| a.price.clone()).unwrap_or_default(),
            promo_price: self.promo_part.as_ref().map(|p| p.price.clone()).unwrap_or_default(),
            premium_words,
            premium_devices,
            promo_entering: self.promo_entering,
            premium_done: self.premium_done,
            premium_note: if self.promo_part.is_some() { "Paying opens soon. Keep this code: it will work then." } else { "Paying opens soon." }.into(),
            passkeys: webauthn::available(),
            passkey_busy: self.busy == Some(JobKind::SignInPasskey),
            unlock_email: self.unlocking.as_ref().map(|p| p.email.clone()).unwrap_or_default(),
            problem_action: match (&self.status, &self.newest) {
                (Status::TooOld(_), Some(_)) if self.installed && self.update_running() => "Updating…".into(),
                (Status::TooOld(_), Some(version)) if self.installed => format!("Update to {version}"),
                (Status::TooOld(_), _) => "Download update".into(),
                _ if cloud => "Sign in again".into(),
                _ => "Set up again".into(),
            },
            // The update is under way: the version line says how it's going.
            problem_busy: matches!(self.status, Status::TooOld(_)) && self.installed && self.update_running(),
            update: match (&self.newest, self.updating) {
                (None, _) => UpdateState::None,
                (Some(_), _) if !self.installed => UpdateState::Portable,
                (Some(_), Updating::Downloading(_)) => UpdateState::Downloading,
                (Some(_), Updating::Started) => UpdateState::Installing,
                (Some(_), Updating::Failed) => UpdateState::Failed,
                (Some(_), Updating::No) => UpdateState::Available,
            },
            update_version: self.newest.clone().unwrap_or_default(),
            update_percent: match self.updating {
                Updating::Downloading(percent) => percent.into(),
                _ => 0,
            },
        }
    }

    fn refresh_window(&mut self) {
        if window::is_open() {
            window::refresh(&self.view());
        }
        self.update_tooltip();
    }

    /// Where clips go: crosscopypaste.com, or your own server's address.
    fn host(&self) -> String {
        if self.is_cloud() {
            return CLOUD_URL.trim_start_matches("https://").to_string();
        }
        self.settings.as_ref().and_then(|s| s.server.as_ref()).map(|srv| srv.url.trim_start_matches("https://").to_string()).unwrap_or_default()
    }

    fn flash(&mut self, badge: Badge) {
        let icon = match badge {
            Badge::Ok => self.icons.ok,
            Badge::Error => self.icons.error,
            Badge::None => self.icons.normal,
            Badge::Sending => self.icons.sending,
            Badge::Receiving => self.icons.receiving,
            Badge::Offline => self.icons.offline,
            Badge::Update => self.icons.update,
        };
        self.set_icon(icon);
        self.flashing = true;
        unsafe { SetTimer(self.hwnd, TIMER_ICON, if badge == Badge::Error { 3000 } else { 2000 }, None) };
    }

    /// The badge that stays on the tray icon: a red ! while something needs
    /// you (this PC was removed or signed out, the server's certificate isn't
    /// trusted, the account is suspended, config.ini can't be read), an orange
    /// dot while the server can't be reached, a small orange dot at the top
    /// right while a newer version is known (downloading or installing
    /// included), else none.
    fn lasting_icon(&self) -> HICON {
        if self.problem.is_some() || self.suspended || matches!(self.status, Status::Problem(..) | Status::TooOld(_) | Status::Untrusted) {
            self.icons.error
        } else if matches!(self.status, Status::Unreachable) {
            self.icons.offline
        } else if self.newest.is_some() {
            self.icons.update
        } else {
            self.icons.normal
        }
    }

    /// Puts the lasting badge on the tray icon, unless a clip is on its way or
    /// a ✓ or ! is showing for a moment (it comes back when that's over).
    fn show_lasting(&mut self) {
        if self.busy.is_none() && !self.flashing {
            self.set_icon(self.lasting_icon());
        }
    }

    fn schedule_clear(&mut self, seq: u32) {
        let secs = self.settings.as_ref().map_or(0, |s| s.clear_clipboard_after);
        self.clear_seq = (secs > 0).then_some(seq);
        unsafe {
            if secs > 0 {
                SetTimer(self.hwnd, TIMER_CLEAR, secs * 1000, None);
            } else {
                KillTimer(self.hwnd, TIMER_CLEAR);
            }
        }
    }

    fn on_timer(&mut self, id: usize) {
        match id {
            TIMER_ICON => {
                unsafe { KillTimer(self.hwnd, TIMER_ICON) };
                self.flashing = false;
                self.show_lasting();
            }
            TIMER_CLEAR => {
                unsafe { KillTimer(self.hwnd, TIMER_CLEAR) };
                if let Some(seq) = self.clear_seq.take() {
                    clipboard::clear_if_unchanged(self.hwnd, seq);
                }
            }
            TIMER_KEYS => self.on_keys_tick(),
            TIMER_TOAST => {
                unsafe { KillTimer(self.hwnd, TIMER_TOAST) };
                self.toasts.hide();
            }
            TIMER_RECHECK => {
                if !matches!(self.status, Status::Unreachable | Status::Untrusted) || self.client.is_none() {
                    unsafe { KillTimer(self.hwnd, TIMER_RECHECK) };
                } else if self.busy.is_none() {
                    self.start(Job::Check { quiet: true });
                }
            }
            TIMER_REFRESH => {
                if window::is_open() {
                    self.refresh_window(); // "2 min ago", or the code's countdown
                    if self.fast_refresh && self.code_sent.is_none_or(|t| t.elapsed() > Duration::from_secs(61)) {
                        self.fast_refresh = false;
                        unsafe { SetTimer(self.hwnd, TIMER_REFRESH, 30_000, None) };
                    }
                } else {
                    self.fast_refresh = false;
                    unsafe { KillTimer(self.hwnd, TIMER_REFRESH) };
                }
            }
            TIMER_UPDATES => {
                // Once: the answer (or its failure) arms it again; so does
                // this, if it isn't due yet (after a wake, say).
                unsafe { KillTimer(self.hwnd, TIMER_UPDATES) };
                if self.client.is_none() {
                    // Nothing to ask; once set up, the first check asks.
                } else if self.asking.due(SystemTime::now()) {
                    self.ask_for_update();
                } else {
                    self.arm_updates();
                }
            }
            TIMER_INSTALLING => {
                unsafe { KillTimer(self.hwnd, TIMER_INSTALLING) };
                if self.updating == Updating::Started {
                    self.updating = Updating::Failed;
                    if let Some(version) = self.update_outside.take() {
                        self.notify(&format!("Couldn't update to {version}"), "The installer didn't finish. Try again from the tray menu.", Kind::Error, true);
                    }
                    self.refresh_window();
                }
            }
            TIMER_WATCH if self.busy.is_none() && self.capturing.is_none() && self.current_stamps() != self.stamps => {
                self.reload(Reason::FileChanged);
                self.refresh_window();
            }
            _ => {}
        }
    }

    /// Modification times of config.ini and the server's CA, to notice edits.
    fn current_stamps(&self) -> Vec<Option<SystemTime>> {
        let ca = self.settings.as_ref().and_then(|s| s.server.as_ref()).and_then(|s| s.ca_file.clone()).unwrap_or_else(|| self.dir.join("ca.crt"));
        [self.config_path(), ca].iter().map(|p| fs::metadata(p).and_then(|m| m.modified()).ok()).collect()
    }

    fn reload(&mut self, reason: Reason) {
        self.unregister_hotkeys();
        let had_client = self.client.is_some();
        let server_url = |s: &Option<Settings>| s.as_ref().and_then(|s| s.server.as_ref()).map(|s| s.url.clone());
        let was = server_url(&self.settings);
        self.client = None;
        match setup::load(&self.dir) {
            Ok(loaded) => {
                // The file's are said when it's read, not after each change made here.
                let mut warnings = if reason == Reason::OwnChange { Vec::new() } else { loaded.warnings };
                if self.capturing.is_none() {
                    warnings.extend(self.register_hotkeys(&loaded.settings));
                }
                if let Err(e) = pointer::install(self.hwnd, loaded.settings.right_click_menu) {
                    warnings.push(e);
                }
                self.client = loaded.client.map(Arc::new);
                self.settings = Some(loaded.settings);
                self.problem = None;
                if !warnings.is_empty() {
                    self.notify("Settings loaded, with warnings", &warnings.join("\n"), Kind::Warning, true);
                } else if reason == Reason::FileChanged {
                    self.notify("Settings updated", "Cross Copy Paste is ready.", Kind::Info, true);
                }
            }
            Err(problem) => {
                pointer::uninstall();
                self.settings = None;
                if reason != Reason::OwnChange {
                    self.notify("Settings need attention", &problem, Kind::Error, true);
                }
                self.problem = Some(problem);
            }
        }
        // Another server (or none): how large a clip it takes isn't known yet.
        if server_url(&self.settings) != was {
            self.clip_bytes = 0;
        }
        // Check a server we haven't talked to yet: the window shows how it went.
        if self.client.is_some() && (!had_client || reason == Reason::FileChanged) && self.status != Status::Ready {
            self.start(Job::Check { quiet: true });
        }
        // After loading: encrypting a token rewrites config.ini.
        self.stamps = self.current_stamps();
        self.update_tooltip();
        self.show_lasting();
    }

    fn register_hotkeys(&mut self, s: &Settings) -> Vec<String> {
        let mut warnings = Vec::new();
        for (slot, id, hotkey, name) in [
            (0, HK_SEND, &s.hotkey_send, "Send clipboard"),
            (1, HK_RECEIVE, &s.hotkey_receive, "Receive"),
            (2, HK_SEND_SELECTION, &s.hotkey_send_selection, "Send selection"),
            (3, HK_RECEIVE_PASTE, &s.hotkey_receive_paste, "Receive and paste"),
        ] {
            let Some(hk) = hotkey else { continue };
            let mut mods = MOD_NOREPEAT;
            for (on, m) in [(hk.ctrl, MOD_CONTROL), (hk.alt, MOD_ALT), (hk.shift, MOD_SHIFT), (hk.win, MOD_WIN)] {
                if on {
                    mods |= m;
                }
            }
            if unsafe { RegisterHotKey(self.hwnd, id, mods, hk.vk) } != 0 {
                self.hotkeys[slot] = Some(hk.label());
            } else {
                warnings.push(format!("{} is already taken by another app. Choose a different key for {name} in the window.", hk.label()));
            }
        }
        warnings
    }

    fn unregister_hotkeys(&mut self) {
        for (slot, id) in [(0, HK_SEND), (1, HK_RECEIVE), (2, HK_SEND_SELECTION), (3, HK_RECEIVE_PASTE)] {
            if self.hotkeys[slot].take().is_some() {
                unsafe { UnregisterHotKey(self.hwnd, id) };
            }
        }
    }

    fn icon_data(&self) -> NOTIFYICONDATAW {
        let mut n: NOTIFYICONDATAW = unsafe { mem::zeroed() };
        n.cbSize = mem::size_of::<NOTIFYICONDATAW>() as u32;
        n.hWnd = self.hwnd;
        n.uID = TRAY_UID;
        n
    }

    fn add_tray_icon(&mut self) {
        let mut n = self.icon_data();
        n.uFlags = NIF_ICON | NIF_MESSAGE | NIF_TIP | NIF_SHOWTIP;
        n.uCallbackMessage = WM_TRAY;
        n.hIcon = self.lasting_icon();
        copy_wide(&mut n.szTip, &self.tooltip());
        unsafe { Shell_NotifyIconW(NIM_ADD, &n) };
        n.Anonymous.uVersion = NOTIFYICON_VERSION_4;
        unsafe { Shell_NotifyIconW(NIM_SETVERSION, &n) };
    }

    fn set_icon(&self, icon: HICON) {
        let mut n = self.icon_data();
        n.uFlags = NIF_ICON;
        n.hIcon = icon;
        unsafe { Shell_NotifyIconW(NIM_MODIFY, &n) };
    }

    /// The hover text: the app's name, then what it's doing or how it's
    /// connected ("Sending…", "Ready · crosscopypaste.com"), then, while a
    /// newer version is known, "Update to 0.5.11 is available".
    fn tooltip(&self) -> String {
        let update = match self.update_item() {
            menu::UpdateItem::Check => String::new(),
            menu::UpdateItem::Update(v) | menu::UpdateItem::Download(v) => format!("\nUpdate to {v} is available"),
            menu::UpdateItem::Updating(v) => format!("\nUpdating to {v}…"),
        };
        let tip = |before: &str, host: &str, after: &str| text::tray_tip(DISPLAY_NAME, before, host, &format!("{after}{update}"));
        if self.client.is_none() {
            return tip("Click to set this PC up", "", "");
        }
        let host = self.host();
        match (self.busy, &self.status) {
            (Some(JobKind::Send), _) => tip("Sending…", "", ""),
            (Some(JobKind::Receive), _) => tip("Receiving…", "", ""),
            (_, Status::Problem(title, _)) => tip(title, "", ""),
            (_, Status::TooOld(_)) => tip("Update Cross Copy Paste", "", ""),
            (_, Status::Unreachable) => tip("Can't reach ", &host, ""),
            (_, Status::Untrusted) => tip("Can’t connect · ", &host, ""),
            (_, Status::Unknown) => tip("Connecting to ", &host, "…"),
            (_, Status::Ready) => tip("Ready · ", &host, ""),
        }
    }

    fn update_tooltip(&self) {
        let mut n = self.icon_data();
        n.uFlags = NIF_TIP | NIF_SHOWTIP;
        copy_wide(&mut n.szTip, &self.tooltip());
        unsafe { Shell_NotifyIconW(NIM_MODIFY, &n) };
    }

    /// Shows a notification. Routine ones (`always == false`) respect the
    /// `notifications` setting; errors and answers to explicit actions don't.
    /// They're hidden after the chosen time; warnings and errors stay at
    /// least 10 seconds.
    fn notify(&mut self, title: &str, body: &str, kind: Kind, always: bool) {
        if !always && self.settings.as_ref().is_some_and(|s| !s.notifications) {
            return;
        }
        let chosen = self.settings.as_ref().map_or(5, |s| s.hide_notifications_after);
        let secs = if kind == Kind::Info { chosen } else { chosen.max(10) };
        if self.toasts.show(title, body, secs > 5) {
            unsafe { SetTimer(self.hwnd, TIMER_TOAST, secs * 1000, None) };
            return;
        }
        self.balloon(title, body, kind, false);
    }

    /// A tray balloon, where toasts aren't available: `update` for the update notice.
    fn balloon(&mut self, title: &str, body: &str, kind: Kind, update: bool) {
        let mut n = self.icon_data();
        n.uFlags = NIF_INFO;
        copy_wide(&mut n.szInfoTitle, title);
        copy_wide(&mut n.szInfo, body);
        n.dwInfoFlags = NIIF_RESPECT_QUIET_TIME
            | match kind {
                Kind::Info => NIIF_INFO | NIIF_NOSOUND,
                Kind::Warning => NIIF_WARNING,
                Kind::Error => NIIF_ERROR,
            };
        if unsafe { Shell_NotifyIconW(NIM_MODIFY, &n) } != 0 {
            self.update_balloon.queued(update);
        }
    }

    /// The connection check just reached the server: ask for this app's
    /// newest version if it's due (`update::Asking`).
    fn ask_if_due(&mut self) {
        if self.asking.due(SystemTime::now()) {
            self.ask_for_update();
        }
    }

    /// Asks the server for this app's newest version (docs/protocol.md,
    /// Update notices), unless that's under way.
    fn ask_for_update(&mut self) {
        if self.client.is_none() || self.status_busy.is_some() {
            return;
        }
        let first = !mem::replace(&mut self.leftovers_checked, true);
        self.start(Job::Status { first });
    }

    /// Wakes the app when the newest version is next due to be asked for.
    fn arm_updates(&mut self) {
        let left = self.asking.due_in(SystemTime::now()).max(Duration::from_secs(60));
        unsafe { SetTimer(self.hwnd, TIMER_UPDATES, left.as_millis().min(u32::MAX as u128) as u32, None) };
    }

    /// The update notice, once per version: a notification with Update and
    /// Not now or, where toasts aren't available, a balloon that updates when
    /// it's clicked. A portable copy's offers the new file instead.
    fn notify_update(&mut self, version: &str) {
        let title = format!("{DISPLAY_NAME} {version} is available");
        let (body, button) = if self.installed {
            ("Update now: it restarts in a few seconds and keeps your settings.", "Update")
        } else {
            ("Download it, and use it in place of this copy: your settings stay.", "Download")
        };
        if !self.toasts.show_update(&title, body, button, self.hwnd as isize, WM_UPDATE_CLICKED) {
            self.balloon(&title, body, Kind::Info, true);
        }
    }

    /// The tray menu's item above About: checking for updates, the update
    /// to install (or download, for a portable copy), or the one under way.
    fn update_item(&self) -> menu::UpdateItem {
        match &self.newest {
            None => menu::UpdateItem::Check,
            Some(v) if !self.installed => menu::UpdateItem::Download(v.clone()),
            Some(v) if self.update_running() => menu::UpdateItem::Updating(v.clone()),
            Some(v) => menu::UpdateItem::Update(v.clone()),
        }
    }

    /// "Check for updates" in the tray menu: asks the server now, without
    /// waiting for the 6 hours, and says how it went.
    fn check_for_updates(&mut self) {
        self.update_check = true;
        self.ask_for_update();
    }

    /// The update is downloading, or its installer is running.
    fn update_running(&self) -> bool {
        matches!(self.updating, Updating::Downloading(_) | Updating::Started)
    }

    /// Update, from the notice, the tray menu or the window: the installed
    /// copy downloads the new version, checks it, and has its installer put
    /// it in place, which restarts the app with its settings. A portable copy
    /// opens the new file's download instead. `outside`: not from the window,
    /// whose version line shows how it goes, so notifications say instead.
    fn start_update(&mut self, outside: bool) {
        let Some(version) = self.newest.clone() else { return };
        if !self.installed {
            return shell_open(&update::file_url(&version, update::PORTABLE));
        }
        if self.update_running() || self.update_busy.is_some() {
            return;
        }
        self.toasts.hide_update();
        self.updating = Updating::Downloading(0);
        self.update_outside = outside.then(|| version.clone());
        if outside {
            self.notify(&format!("Updating to {version}"), "Cross Copy Paste restarts by itself in a moment, with your settings.", Kind::Info, true);
        }
        self.start(Job::Update { version });
    }

    fn update_progress(&mut self, percent: u8) {
        if let Updating::Downloading(shown) = &mut self.updating {
            *shown = percent;
            if window::is_open() {
                window::refresh(&self.view());
            }
        }
    }

    /// A click on a balloon: the update notice's updates.
    fn balloon_clicked(&mut self) {
        if self.update_balloon.clicked() {
            self.start_update(true);
        }
    }

    fn shutdown(&mut self) {
        // A place on the account taken for a step that was left open ("Join
        // this account?", a passkey's password step) is freed: a few seconds
        // at most, then the app goes anyway.
        let mut freeing: Vec<thread::JoinHandle<()>> = Vec::new();
        freeing.extend(self.joining.take().map(Joining::release));
        freeing.extend(self.unlocking.take().map(|p| give_up_unlock(&p)));
        let until = Instant::now() + Duration::from_secs(3);
        while freeing.iter().any(|t| !t.is_finished()) && Instant::now() < until {
            thread::sleep(Duration::from_millis(50));
        }
        pointer::uninstall();
        self.unregister_hotkeys();
        self.toasts.hide();
        self.toasts.hide_update();
        let n = self.icon_data();
        unsafe {
            Shell_NotifyIconW(NIM_DELETE, &n);
            for t in [TIMER_ICON, TIMER_WATCH, TIMER_CLEAR, TIMER_KEYS, TIMER_TOAST, TIMER_REFRESH, TIMER_RECHECK, TIMER_UPDATES, TIMER_INSTALLING] {
                KillTimer(self.hwnd, t);
            }
            for icon in [self.icons.normal, self.icons.ok, self.icons.error, self.icons.sending, self.icons.receiving, self.icons.offline, self.icons.update] {
                DestroyIcon(icon);
            }
        }
    }
}

/// On a worker thread: a passkey's password step given up. This PC became a
/// device when the passkey signed in: its place is free again.
fn give_up_unlock(pending: &PendingUnlock) -> thread::JoinHandle<()> {
    let token = pending.token().to_string();
    thread::spawn(move || {
        if let Ok(c) = Client::new(CLOUD_URL, &token, &[0; proto::KEY_BYTES], None) {
            let _ = c.sign_out();
        }
    })
}

/// On a worker thread: gives up this PC's place where it was set up before, best
/// effort: its owner sees it, and can remove it.
fn leave(old: Option<Arc<Client>>) {
    if let Some(c) = old {
        thread::spawn(move || drop(c.sign_out()));
    }
}

/// On a worker thread: swaps the setup code's token for this PC's own and the
/// content key, and connects once with it (whose account it is gets confirmed
/// next). Directly on your network, the server's own certificate isn't trusted
/// yet: the setup code says which it is. `claim_key` is what this PC claims
/// codes with (`setup::claim_key`), `install_key` what says which PC it is
/// (`setup::install_key`).
fn run_setup(code: SetupCode, ca: Option<Vec<u8>>, claim_key: &[u8], install_key: &[u8]) -> Result<Outcome, Error> {
    let c = Client::new(&code.url, &code.token, &[0; proto::KEY_BYTES], ca.as_deref())?;
    match c.claim(claim_key, install_key) {
        Ok((_, token, wrapped)) => {
            let key = cloud::setup_key(&code.secret, &wrapped).map_err(|message| Error { kind: ErrorKind::Other, message })?;
            let me = Client::new(&code.url, &token, &key, ca.as_deref())?.device()?;
            let account = me.account();
            Ok(Outcome::SetUp(Joining {
                code,
                token,
                key,
                ca,
                name: me.name,
                via: me.via,
                clip_bytes: me.limits.clip_bytes,
                account,
                certificate_changed: false,
            }))
        }
        Err(e) if e.kind == ErrorKind::Untrusted && ca.is_none() && code.ca_sha256.is_some() => {
            let pem = client::fetch_ca(&code.url).map_err(|m| Error { kind: ErrorKind::Untrusted, message: format!("{} {m}", e.message) })?;
            if client::ca_sha256(&pem).ok() == code.ca_sha256 {
                return run_setup(code, Some(pem), claim_key, install_key);
            }
            Err(Error {
                kind: ErrorKind::Other,
                message: format!("The certificate at {} isn't your server's: something else may be answering there. Nothing was set up.", code.host()),
            })
        }
        Err(e) if e.kind == ErrorKind::Removed => Err(Error {
            kind: ErrorKind::Other,
            message: "The server doesn't know this setup code. It was used already, or it expired: add the PC again in the web UI.".into(),
        }),
        Err(e) => Err(e),
    }
}

/// On a worker thread: downloads the update into a new folder of its own,
/// checks it, and starts its installer, which closes this app and starts the
/// new one. If anything goes wrong, the download goes, and nothing changed.
fn install_update(version: &str, hwnd: isize) -> Result<Outcome, Error> {
    let folder = install::fresh_folder().map_err(other)?;
    let progress = |percent: u8| {
        unsafe { PostMessageW(hwnd as HWND, WM_UPDATE_PROGRESS, percent.into(), 0) };
    };
    let started = update::download_installer(version, &folder, progress).and_then(|installer| install::run_installer(&installer));
    if let Err(e) = started {
        install::remove_folder(&folder);
        return Err(other(e));
    }
    Ok(Outcome::InstallerStarted)
}

/// Runs a Cloud sign-in job: problems the person can do something about
/// (a full plan, a wrong code) come back as an outcome for the window.
fn cloud_job(f: impl FnOnce(&CloudApi) -> Result<Outcome, CloudError>) -> Result<Outcome, Error> {
    let api = CloudApi::new(CLOUD_URL)?;
    match f(&api) {
        Ok(outcome) => Ok(outcome),
        Err(CloudError::Other(e)) => Err(e),
        Err(problem) => Ok(Outcome::CloudProblem(problem)),
    }
}

/// Signing in with a passkey this PC (or what was chosen) doesn't have.
const NO_PASSKEY: &str = "There’s no passkey for Cross Copy Paste on this PC, or on what you chose. Sign in with your password, then add one in Account.";

/// So that the passkey is enough on this PC from now on. Best effort: without
/// it, the password is asked again.
fn remember_passkey(dir: &Path, credential_id: &str, session: &Session) {
    if let Ok(c) = Client::new(CLOUD_URL, &session.token, &session.key, None) {
        keep_for_passkey(dir, &c, credential_id);
    }
}

/// For a passkey that can't unlock by itself: the server keeps the content key
/// wrapped with a key this PC keeps (`cloud::KeptPasskey`), so signing in with
/// it here needs no password. Best effort.
fn keep_for_passkey(dir: &Path, c: &Client, credential_id: &str) {
    let kept = cloud::KeptPasskey::new_random();
    if c.remember_passkey(credential_id, &kept.pc, &kept.wrap(c.content_key())).is_ok() {
        let _ = setup::keep_passkey(dir, credential_id, &kept);
    }
}

/// On a worker thread: the Account page's jobs, as this PC (`c`).
fn run_account(job: Job, c: &Client, dir: &Path) -> Result<Outcome, Error> {
    match job {
        Job::AccountLoad => {
            let device = c.device()?;
            let passkeys = if device.passkeys { Some(c.account_passkeys()?) } else { None };
            Ok(Outcome::AccountLoaded { device, passkeys })
        }
        Job::ConfirmEmail { email, how } => match how {
            // The password is checked at once, and its keys kept for the
            // change's own proof, made when the new address is sent.
            How::Password(password) => {
                let keys = CloudApi::new(CLOUD_URL)?.check_password(c, &email, &password).map_err(cloud_error)?;
                Ok(Outcome::Confirmed(Confirmed::Password(Arc::new(keys))))
            }
            How::Passkey(owner) => Ok(match passkey_proof(c, owner, Purpose::ChangeEmail)? {
                Some(answer) => Outcome::Confirmed(Confirmed::Passkey(Some(answer))),
                None => Outcome::PasskeyCancelled,
            }),
        },
        Job::AddPasskey { email, how, owner } => {
            let Some(proof) = proof(c, &email, how, Purpose::AddPasskey)? else { return Ok(Outcome::PasskeyCancelled) };
            let creation = c.add_passkey_start(&proof)?;
            let made = match webauthn::create(owner as HWND, &creation, CLOUD_URL) {
                Ok(made) => made,
                Err(webauthn::Failure::Cancelled) => return Ok(Outcome::PasskeyCancelled),
                Err(webauthn::Failure::NotFound) => return Err(other("Windows couldn’t make the passkey. Try again.")),
                Err(webauthn::Failure::Failed(m)) => return Err(other(m)),
            };
            // Some passkeys give PRF only when signing: asked once more (its
            // own challenge, which the server never sees). If not, the
            // passkey signs in and the password unlocks.
            let prf = match &made.prf {
                Some(prf) => Some(prf.clone()),
                None if made.prf_enabled => webauthn::prf_of(owner as HWND, &creation.rp_id, &made.credential_id, CLOUD_URL).ok().flatten(),
                None => None,
            };
            let wrapped = prf.map(|prf| cloud::wrap(c.content_key(), &cloud::passkey_wrap_key(&prf), None));
            let added = c.add_passkey(&made, wrapped.as_deref())?;
            if !added.unlocks {
                keep_for_passkey(dir, c, &added.credential_id);
            }
            Ok(Outcome::PasskeyAdded(c.account_passkeys().ok()))
        }
        Job::RemovePasskey { id, credential_id } => {
            c.remove_passkey(&id)?;
            setup::forget_passkey(dir, &credential_id);
            Ok(Outcome::PasskeyRemoved(c.account_passkeys().ok()))
        }
        Job::ChangePassword { email, how, new } => {
            let keys = NewKeys::new(&new, c.content_key()).map_err(other)?;
            let Some(proof) = proof(c, &email, how, Purpose::ChangePassword)? else { return Ok(Outcome::PasskeyCancelled) };
            c.change_password(&proof, &keys)?;
            // The server forgot the keys this PC kept for passkeys that can't
            // unlock (as for every browser): so does this PC. Its token and
            // the content key stay as they are.
            setup::forget_passkeys(dir);
            Ok(Outcome::PasswordChanged(c.device().ok()))
        }
        Job::ChangeEmail { email, confirmed, new, owner } => {
            let proof = match confirmed {
                Confirmed::Password(keys) => {
                    Proof::Signed(CloudApi::new(CLOUD_URL)?.signed_with(&email, &keys, Purpose::ChangeEmail.word()).map_err(cloud_error)?)
                }
                Confirmed::Passkey(Some(answer)) => Proof::Passkey(answer),
                Confirmed::Passkey(None) => match passkey_proof(c, owner, Purpose::ChangeEmail)? {
                    Some(answer) => Proof::Passkey(answer),
                    None => return Ok(Outcome::PasskeyCancelled),
                },
            };
            c.change_email(&proof, &new)?;
            Ok(Outcome::EmailChanged { device: c.device().ok(), again: false })
        }
        Job::EmailAgain => {
            c.email_again()?;
            Ok(Outcome::EmailChanged { device: c.device().ok(), again: true })
        }
        Job::EmailCancel => {
            c.cancel_email_change()?;
            Ok(Outcome::EmailChanged { device: c.device().ok(), again: false })
        }
        Job::DeleteAccount { email, how } => {
            let Some(proof) = proof(c, &email, how, Purpose::DeleteAccount)? else { return Ok(Outcome::PasskeyCancelled) };
            c.delete_account(&proof)?;
            Ok(Outcome::AccountDeleted)
        }
        Job::Promo { code } => {
            let promo = c.check_promo(&code)?;
            if !promo.free() {
                return Ok(Outcome::PromoPart(promo));
            }
            c.premium_with(&promo.code)?;
            Ok(Outcome::PremiumNow(c.device().ok()))
        }
        _ => Err(other("Something went wrong. Try again.")),
    }
}

/// A fresh proof for `purpose`: a signature from the password, or a
/// passkey's answer. None: Windows' passkey window was closed.
fn proof(c: &Client, email: &str, how: How, purpose: Purpose) -> Result<Option<Proof>, Error> {
    match how {
        How::Password(password) => {
            let signed = CloudApi::new(CLOUD_URL)?.signed(email, &password, purpose.word()).map_err(cloud_error)?;
            Ok(Some(Proof::Signed(signed)))
        }
        How::Passkey(owner) => Ok(passkey_proof(c, owner, purpose)?.map(Proof::Passkey)),
    }
}

/// One of the account's passkeys, in Windows' window, confirming `purpose`:
/// its answer, or None if the window was closed.
fn passkey_proof(c: &Client, owner: isize, purpose: Purpose) -> Result<Option<serde_json::Value>, Error> {
    let req = c.passkey_to_confirm(purpose)?;
    match webauthn::get(owner as HWND, &req, CLOUD_URL) {
        Ok(answer) => Ok(Some(answer.to_json())),
        Err(webauthn::Failure::Cancelled) => Ok(None),
        Err(webauthn::Failure::NotFound) => Err(other("None of your passkeys is on this PC, or on what you chose. Use your password instead.")),
        Err(webauthn::Failure::Failed(m)) => Err(other(m)),
    }
}

fn cloud_error(e: CloudError) -> Error {
    match e {
        CloudError::Other(e) => e,
        e => other(e.message()),
    }
}

fn other(message: impl Into<String>) -> Error {
    Error { kind: ErrorKind::Other, message: message.into() }
}

/// Signed in: and what the account is (best effort; checking later asks again).
fn signed_in(session: Session, email: String) -> Outcome {
    let device = Client::new(CLOUD_URL, &session.token, &session.key, None).ok().and_then(|c| c.device().ok());
    Outcome::SignedIn { session, email, device }
}

/// This PC, as it signs in to the Cloud: its name, and which PC it is.
fn this_pc(dir: &Path) -> NewDevice {
    NewDevice { name: device_name(), install: client::install_value(&setup::install_key(dir), CLOUD_URL) }
}

/// This PC's name in the account's device list: its computer name, unless
/// Windows made that up ("DESKTOP-4F2K1Q8"), cut to a name's length.
fn device_name() -> String {
    let name = std::env::var("COMPUTERNAME").unwrap_or_default();
    let upper = name.to_ascii_uppercase();
    if name.is_empty() || upper.starts_with("DESKTOP-") || upper.starts_with("LAPTOP-") || upper.starts_with("WIN-") {
        "Windows PC".into()
    } else {
        proto::clean_name(&name)
    }
}

/// Builds an HICON from the code-drawn artwork, with real alpha.
fn make_icon(size: u32, badge: Badge) -> HICON {
    let px = icon::rgba(size, badge);
    unsafe {
        let mut h: BITMAPV5HEADER = mem::zeroed();
        h.bV5Size = mem::size_of::<BITMAPV5HEADER>() as u32;
        h.bV5Width = size as i32;
        h.bV5Height = -(size as i32); // top-down
        h.bV5Planes = 1;
        h.bV5BitCount = 32;
        h.bV5Compression = BI_BITFIELDS;
        h.bV5RedMask = 0x00FF_0000;
        h.bV5GreenMask = 0x0000_FF00;
        h.bV5BlueMask = 0x0000_00FF;
        h.bV5AlphaMask = 0xFF00_0000;

        let dc = GetDC(ptr::null_mut());
        let mut bits: *mut c_void = ptr::null_mut();
        let color = CreateDIBSection(dc, &h as *const BITMAPV5HEADER as *const BITMAPINFO, DIB_RGB_COLORS, &mut bits, ptr::null_mut(), 0);
        ReleaseDC(ptr::null_mut(), dc);
        if color.is_null() || bits.is_null() {
            return ptr::null_mut();
        }
        let dst = std::slice::from_raw_parts_mut(bits as *mut u8, px.len());
        for (d, s) in dst.as_chunks_mut::<4>().0.iter_mut().zip(px.as_chunks::<4>().0) {
            *d = [s[2], s[1], s[0], s[3]]; // RGBA -> BGRA
        }
        let mask_bits = vec![0u8; (size.div_ceil(16) * 2 * size) as usize];
        let mask = CreateBitmap(size as i32, size as i32, 1, 1, mask_bits.as_ptr().cast());
        let info = ICONINFO { fIcon: 1, xHotspot: 0, yHotspot: 0, hbmMask: mask, hbmColor: color };
        let icon = CreateIconIndirect(&info);
        DeleteObject(color);
        DeleteObject(mask);
        icon
    }
}
