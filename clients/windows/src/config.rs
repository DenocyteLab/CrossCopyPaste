//! config.ini: a flat `key = value` file. The app's window changes it, and
//! it can be edited in Notepad too.

use crate::hotkey::{self, Hotkey};
use std::path::{Path, PathBuf};

pub const FILE_NAME: &str = "config.ini";

pub const TEMPLATE: &str = "\
; Cross Copy Paste for Windows - settings
; The app's window (click its icon in the notification area) changes these;
; you can edit them here too. Saved changes are picked up automatically.
; Help: https://crosscopypaste.com/guides/windows

; Your server, and this PC's own token and the key to your clips: written
; when you set the PC up with a setup code from the web UI. The token and key
; are encrypted for your Windows account (DPAPI).
server_url =
token_protected =
key_protected =
; The server's own certificate, when you use the server directly on your
; network. Empty: Windows' trusted certificates (through a tunnel, say).
ca_file =

; Global hotkeys, e.g. Ctrl+Alt+Shift+C, Win+Alt+V, Ctrl+F12. none = disabled.
; Copy the text selected in the app you're using, and send it:
hotkey_send_selection = Ctrl+Alt+Shift+C
; Receive, and paste straight into the app you're typing in:
hotkey_receive_paste = Ctrl+Alt+Shift+V
; Send the clipboard as it is / put the waiting clip on the clipboard:
hotkey_send = Ctrl+Alt+Shift+S
hotkey_receive = Ctrl+Alt+Shift+R

; Optional: Ctrl+right-click anywhere opens the Cross Copy Paste menu right
; where you clicked. Off by default (Ctrl+right-click then reaches the app as
; usual). ctrl+right-click, alt+right-click or none.
right_click_menu = none

; Show a notification after each send and receive (errors are always shown),
; and hide notifications after 2, 3, 5 or 10 seconds.
notifications = true
hide_notifications_after = 5

; Empty the Windows clipboard this many seconds after receiving. 0 = never.
clear_clipboard_after = 0

; Let received text into Clipboard History (Win+V) and Cloud Clipboard sync.
; Off by default because clips often contain secrets.
allow_clipboard_history = false
";

/// How long notifications stay up, in seconds.
pub const HIDE_AFTER_CHOICES: [u32; 4] = [2, 3, 5, 10];

/// A secret in config.ini: typed in plain (encrypted on the next start) or
/// DPAPI-encrypted.
#[derive(Debug, Clone, PartialEq)]
pub enum Secret {
    Plain(String),
    /// DPAPI-encrypted bytes.
    Protected(Vec<u8>),
}

/// The server this PC is set up with.
#[derive(Debug, Clone, PartialEq)]
pub struct Server {
    pub url: String,
    pub token: Secret,
    /// The content key, base64url when plain.
    pub key: Secret,
    /// The server's own CA; None to trust Windows' certificate store.
    pub ca_file: Option<PathBuf>,
}

/// What opens the Cross Copy Paste menu where you right-click.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum RightClickMenu {
    Off,
    CtrlRightClick,
    AltRightClick,
}

#[derive(Debug, Clone)]
pub struct Settings {
    /// None until this PC is set up.
    pub server: Option<Server>,
    /// Lines that couldn't be used, one message each: their settings are as usual.
    pub warnings: Vec<String>,
    pub hotkey_send: Option<Hotkey>,
    pub hotkey_receive: Option<Hotkey>,
    pub hotkey_send_selection: Option<Hotkey>,
    pub hotkey_receive_paste: Option<Hotkey>,
    pub right_click_menu: RightClickMenu,
    pub notifications: bool,
    pub hide_notifications_after: u32,
    pub clear_clipboard_after: u32,
    pub allow_clipboard_history: bool,
}

/// Parses config text; relative paths resolve against `dir`. A missing server
/// isn't an error (the PC isn't set up yet), and a setting that can't be used is
/// only a warning. Fails when the server, the token or the key can't be read,
/// with every such problem, one message each.
pub fn parse(text: &str, dir: &Path) -> Result<Settings, Vec<String>> {
    let mut errors = Vec::new();
    let mut warnings = Vec::new();
    let mut server_url = None;
    let mut token = None;
    let mut token_protected = None;
    let mut key = None;
    let mut key_protected = None;
    let mut ca_file = String::new();
    let mut hotkey_send = hotkey::parse("Ctrl+Alt+Shift+S").unwrap();
    let mut hotkey_receive = hotkey::parse("Ctrl+Alt+Shift+R").unwrap();
    let mut hotkey_send_selection = hotkey::parse("Ctrl+Alt+Shift+C").unwrap();
    let mut hotkey_receive_paste = hotkey::parse("Ctrl+Alt+Shift+V").unwrap();
    let mut right_click_menu = RightClickMenu::Off;
    let mut notifications = true;
    let mut hide_notifications_after = 5;
    let mut clear_clipboard_after = 0;
    let mut allow_clipboard_history = false;

    for (i, raw) in text.trim_start_matches('\u{feff}').lines().enumerate() {
        let line = raw.trim();
        if line.is_empty() || line.starts_with(';') || line.starts_with('#') || line.starts_with('[') {
            continue;
        }
        let Some((k, value)) = line.split_once('=') else {
            warnings.push(format!("Line {}: expected \"name = value\".", i + 1));
            continue;
        };
        let k = k.trim().to_ascii_lowercase();
        let value = unquote(value.trim());
        let mut err = |msg: String| warnings.push(format!("Line {}: {msg}", i + 1));
        let mut hotkey = |slot: &mut Option<Hotkey>, name: &str| match hotkey::parse(value) {
            Ok(h) => *slot = h,
            Err(e) => err(format!("{name} {e}.")),
        };
        match k.as_str() {
            "server_url" => server_url = Some(value.to_string()),
            "token" => token = Some(value.to_string()),
            "token_protected" => token_protected = Some(value.to_string()),
            "key" => key = Some(value.to_string()),
            "key_protected" => key_protected = Some(value.to_string()),
            "ca_file" => ca_file = value.to_string(),
            "hotkey_send" => hotkey(&mut hotkey_send, "hotkey_send"),
            "hotkey_receive" => hotkey(&mut hotkey_receive, "hotkey_receive"),
            "hotkey_send_selection" => hotkey(&mut hotkey_send_selection, "hotkey_send_selection"),
            "hotkey_receive_paste" => hotkey(&mut hotkey_receive_paste, "hotkey_receive_paste"),
            "right_click_menu" => match value.to_ascii_lowercase().replace([' ', '-', '_'], "").as_str() {
                "ctrl+rightclick" | "control+rightclick" => right_click_menu = RightClickMenu::CtrlRightClick,
                "alt+rightclick" => right_click_menu = RightClickMenu::AltRightClick,
                "none" | "off" | "" => right_click_menu = RightClickMenu::Off,
                _ => err(format!("right_click_menu must be ctrl+right-click, alt+right-click or none, not \"{value}\".")),
            },
            "notifications" => match parse_bool(value) {
                Some(b) => notifications = b,
                None => err(format!("notifications must be true or false, not \"{value}\".")),
            },
            "hide_notifications_after" => match value.trim_end_matches('s').trim().parse::<u32>() {
                Ok(n) if HIDE_AFTER_CHOICES.contains(&n) => hide_notifications_after = n,
                _ => err(format!("hide_notifications_after must be 2, 3, 5 or 10 (seconds), not \"{value}\".")),
            },
            "allow_clipboard_history" => match parse_bool(value) {
                Some(b) => allow_clipboard_history = b,
                None => err(format!("allow_clipboard_history must be true or false, not \"{value}\".")),
            },
            "clear_clipboard_after" => match value.parse::<u32>() {
                Ok(n) if n <= 86_400 => clear_clipboard_after = n,
                _ => err(format!("clear_clipboard_after must be a number of seconds (0-86400), not \"{value}\".")),
            },
            other => err(format!("unknown setting \"{other}\".")),
        }
    }

    let mut secret = |name: &str, plain: Option<String>, protected: Option<String>| match (plain.filter(|t| !t.is_empty()), protected.filter(|t| !t.is_empty()))
    {
        (Some(t), _) => Some(Secret::Plain(t)),
        (None, Some(p)) => match crate::b64::decode(&p) {
            Some(bytes) if !bytes.is_empty() => Some(Secret::Protected(bytes)),
            _ => {
                errors.push(format!("Its saved sign-in is damaged. Set this PC up again. ({name}_protected can't be read.)"));
                None
            }
        },
        (None, None) => None,
    };
    let token = secret("token", token, token_protected);
    let key = secret("key", key, key_protected);
    let url = match server_url.as_deref().map(normalize_url) {
        Some(Ok(u)) => u,
        Some(Err(e)) => {
            errors.push(e);
            None
        }
        None => None,
    };
    let server = match (url, token, key) {
        (Some(url), Some(token), Some(key)) => Some(Server {
            url,
            token,
            key,
            ca_file: (!ca_file.is_empty()).then(|| {
                let p = PathBuf::from(&ca_file);
                if p.is_absolute() { p } else { dir.join(p) }
            }),
        }),
        _ => None,
    };

    let names = ["hotkey_send", "hotkey_receive", "hotkey_send_selection", "hotkey_receive_paste"];
    let mut hotkeys = [hotkey_send, hotkey_receive, hotkey_send_selection, hotkey_receive_paste];
    for i in 0..hotkeys.len() {
        for j in i + 1..hotkeys.len() {
            if let Some(hk) = &hotkeys[i]
                && hotkeys[j].as_ref() == Some(hk)
            {
                warnings.push(format!("{} and {} are both {}; give them different keys.", names[i], names[j], hk.label()));
                hotkeys[j] = None;
            }
        }
    }
    let [hotkey_send, hotkey_receive, hotkey_send_selection, hotkey_receive_paste] = hotkeys;

    if !errors.is_empty() {
        errors.append(&mut warnings);
        return Err(errors);
    }
    Ok(Settings {
        server,
        warnings,
        hotkey_send,
        hotkey_receive,
        hotkey_send_selection,
        hotkey_receive_paste,
        right_click_menu,
        notifications,
        hide_notifications_after,
        clear_clipboard_after,
        allow_clipboard_history,
    })
}

/// `https://host[:port][/]` → `https://host[:port]`; `Ok(None)` if empty.
/// The host must be a hostname, IPv4 or [IPv6] address and the port a number,
/// so typos and pasting accidents are caught instead of saved.
pub fn normalize_url(raw: &str) -> Result<Option<String>, String> {
    let u = raw.trim().trim_end_matches('/');
    if u.is_empty() {
        return Ok(None);
    }
    if u.get(..7).is_some_and(|p| p.eq_ignore_ascii_case("http://")) {
        return Err("The server address must start with https://, not http://.".into());
    }
    let bad = || format!("The server address “{}” should look like https://192.168.1.10:8443", raw.trim());
    match u.get(..8) {
        Some(p) if p.eq_ignore_ascii_case("https://") && valid_authority(&u[8..]) => Ok(Some(format!("https://{}", &u[8..]))),
        _ => Err(bad()),
    }
}

/// `host[:port]`: a DNS name, IPv4 or [IPv6] address, optionally a port 1–65535.
pub fn valid_authority(a: &str) -> bool {
    let (host, port) = if let Some(rest) = a.strip_prefix('[') {
        let Some((ip, after)) = rest.split_once(']') else { return false };
        if ip.parse::<std::net::Ipv6Addr>().is_err() {
            return false;
        }
        match after {
            "" => return true,
            _ => match after.strip_prefix(':') {
                Some(p) => ("v6", Some(p)),
                None => return false,
            },
        }
    } else {
        match a.split_once(':') {
            Some((h, p)) => (h, Some(p)),
            None => (a, None),
        }
    };
    if host != "v6" {
        let label_ok =
            |l: &str| !l.is_empty() && l.len() <= 63 && l.chars().all(|c| c.is_ascii_alphanumeric() || c == '-') && !l.starts_with('-') && !l.ends_with('-');
        if host.is_empty() || host.len() > 253 || !host.split('.').all(label_ok) {
            return false;
        }
    }
    match port {
        None => true,
        Some(p) => !p.is_empty() && p.len() <= 5 && p.chars().all(|c| c.is_ascii_digit()) && matches!(p.parse::<u32>(), Ok(1..=65535)),
    }
}

/// Every `key = value` in config text, keys lowercased, values unquoted.
/// Lenient: used to prefill the Settings window even when the file is incomplete.
pub fn values(text: &str) -> std::collections::HashMap<String, String> {
    text.trim_start_matches('\u{feff}')
        .lines()
        .map(str::trim)
        .filter(|l| !l.is_empty() && !l.starts_with([';', '#', '[']))
        .filter_map(|l| l.split_once('='))
        .map(|(k, v)| (k.trim().to_ascii_lowercase(), unquote(v.trim()).to_string()))
        .collect()
}

/// Rewrites config text so a plain `token` or `key` line becomes
/// `<name>_protected`, keeping everything else (comments, order, line
/// endings) as it was.
pub fn replace_with_protected(text: &str, name: &str, protected_b64: &str) -> String {
    let protected = format!("{name}_protected");
    let mut lines = Vec::new();
    for line in text.lines() {
        let key = line.split_once('=').map(|(k, _)| k.trim().to_ascii_lowercase());
        let comment = line.trim_start().starts_with([';', '#']);
        match key.as_deref() {
            Some(k) if k == name && !comment => lines.push(format!("{protected} = {protected_b64}")),
            Some(k) if k == protected && !comment => {}
            _ => lines.push(line.to_string()),
        }
    }
    join(text, lines)
}

/// Removes settings from config text.
pub fn remove_values(text: &str, keys: &[&str]) -> String {
    let lines = text
        .lines()
        .filter(|line| {
            let t = line.trim_start();
            t.starts_with([';', '#']) || !t.split_once('=').is_some_and(|(k, _)| keys.iter().any(|key| k.trim().eq_ignore_ascii_case(key)))
        })
        .map(str::to_string)
        .collect();
    join(text, lines)
}

fn join(original: &str, lines: Vec<String>) -> String {
    let newline = if original.contains("\r\n") { "\r\n" } else { "\n" };
    let mut s = lines.join(newline);
    if original.ends_with('\n') {
        s.push_str(newline);
    }
    s
}

/// Sets one setting in config text, keeping everything else (comments,
/// order, line endings): replaces its line, or appends one if it's missing.
pub fn set_value(text: &str, key: &str, value: &str) -> String {
    let newline = if text.contains("\r\n") { "\r\n" } else { "\n" };
    let mut lines: Vec<String> = text.lines().map(str::to_string).collect();
    let mut found = false;
    for line in lines.iter_mut() {
        let t = line.trim_start();
        if t.starts_with([';', '#']) {
            continue;
        }
        if t.split_once('=').is_some_and(|(k, _)| k.trim().eq_ignore_ascii_case(key)) {
            *line = format!("{key} = {value}");
            found = true;
        }
    }
    if !found {
        lines.push(format!("{key} = {value}"));
    }
    lines.join(newline) + newline
}

fn unquote(v: &str) -> &str {
    for q in ['"', '\''] {
        if v.len() >= 2 && v.starts_with(q) && v.ends_with(q) {
            return &v[1..v.len() - 1];
        }
    }
    v
}

fn parse_bool(v: &str) -> Option<bool> {
    match v.to_ascii_lowercase().as_str() {
        "true" | "yes" | "on" | "1" => Some(true),
        "false" | "no" | "off" | "0" => Some(false),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn dir() -> PathBuf {
        PathBuf::from(if cfg!(windows) { r"C:\cfg" } else { "/cfg" })
    }

    const MINIMAL: &str = "server_url = https://192.168.1.10:8443/\ntoken = abc\nkey = a2V5\n";

    #[test]
    fn the_template_parses_as_not_set_up() {
        let s = parse(TEMPLATE, &dir()).unwrap();
        assert!(s.server.is_none() && s.warnings.is_empty());
        assert_eq!(s.hotkey_send.unwrap().label(), "Ctrl+Alt+Shift+S");
        assert_eq!(s.hotkey_receive.unwrap().label(), "Ctrl+Alt+Shift+R");
        assert_eq!(s.hotkey_send_selection.unwrap().label(), "Ctrl+Alt+Shift+C");
        assert_eq!(s.hotkey_receive_paste.unwrap().label(), "Ctrl+Alt+Shift+V");
        assert_eq!(s.right_click_menu, RightClickMenu::Off);
        assert!(s.notifications && !s.allow_clipboard_history);
        assert_eq!((s.hide_notifications_after, s.clear_clipboard_after), (5, 0));
    }

    #[test]
    fn a_set_up_pc() {
        let s = parse(MINIMAL, &dir()).unwrap();
        let server = s.server.unwrap();
        assert_eq!(server.url, "https://192.168.1.10:8443");
        assert_eq!((server.token, server.key), (Secret::Plain("abc".into()), Secret::Plain("a2V5".into())));
        assert_eq!(server.ca_file, None, "no ca_file: Windows' certificates");
        let s = parse(&format!("{MINIMAL}ca_file = ca.crt\n"), &dir()).unwrap();
        assert_eq!(s.server.unwrap().ca_file, Some(dir().join("ca.crt")));
    }

    /// A typo, or a setting of another version, doesn't sign the PC out.
    #[test]
    fn one_bad_line_is_only_a_warning() {
        let text = format!("{MINIMAL}hello\nnotifications = maybe\nshiny_new_setting = 1\nhotkey_send = Ctrl+\nclear_clipboard_after = soon\n");
        let s = parse(&text, &dir()).unwrap();
        assert!(s.server.is_some() && s.notifications && s.clear_clipboard_after == 0);
        assert_eq!(s.warnings.len(), 5, "{:?}", s.warnings);
        assert!(s.warnings.iter().any(|w| w.contains("shiny_new_setting")));
        // What it connects with has to be right.
        for bad in ["server_url = http://h\ntoken = a\nkey = b\n", "server_url = https://h\ntoken_protected = !!\nkey = b\n"] {
            assert!(parse(bad, &dir()).is_err(), "{bad}");
        }
    }

    #[test]
    fn url_normalisation() {
        for (raw, want) in [
            ("https://h:8443", "https://h:8443"),
            ("  https://h:8443/ ", "https://h:8443"),
            ("HTTPS://h", "https://h"),
        ] {
            assert_eq!(normalize_url(raw).unwrap().unwrap(), want);
        }
        assert!(normalize_url("http://h:8443").unwrap_err().contains("https://"));
        assert!(normalize_url("192.168.1.10:8443").is_err());
        assert_eq!(normalize_url("").unwrap(), None);
        assert_eq!(normalize_url("https://[fd00::1]:8443").unwrap().unwrap(), "https://[fd00::1]:8443");
        for bad in ["https://h:0", "https://h:99999", "https://h:port", "https://h k", "https://[nope]:1", "https://h/path", "https://h:8443/clip"] {
            assert!(normalize_url(bad).is_err(), "{bad} should be rejected");
        }
    }

    #[test]
    fn options_bom_and_quotes() {
        let text = format!(
            "\u{feff}{MINIMAL}hotkey_send = none\nnotifications = off\nhide_notifications_after = 10\nallow_clipboard_history = yes\nclear_clipboard_after = 30\nca_file = \"C:\\certs\\ca.crt\"\n"
        );
        let s = parse(&text, &dir()).unwrap();
        assert!(s.hotkey_send.is_none());
        assert!(!s.notifications && s.allow_clipboard_history);
        assert_eq!((s.hide_notifications_after, s.clear_clipboard_after), (10, 30));
        if cfg!(windows) {
            assert_eq!(s.server.unwrap().ca_file, Some(PathBuf::from(r"C:\certs\ca.crt")));
        }
    }

    #[test]
    fn plain_secrets_win_over_protected() {
        let text = format!("{MINIMAL}token_protected = YmxvYg==\n");
        assert_eq!(parse(&text, &dir()).unwrap().server.unwrap().token, Secret::Plain("abc".into()));
        let only_protected = "server_url = https://h:1\ntoken_protected = YmxvYg==\nkey_protected = a2V5\n";
        let server = parse(only_protected, &dir()).unwrap().server.unwrap();
        assert_eq!((server.token, server.key), (Secret::Protected(b"blob".to_vec()), Secret::Protected(b"key".to_vec())));
    }

    #[test]
    fn reports_every_problem_with_line_numbers() {
        let text = "server_url = ftp://h\nhotkey_send = Q\nnotifications = maybe\nhide_notifications_after = 4\nclear_clipboard_after = -1\nwhat = ever\njust words\ntoken_protected = !!!\n";
        let all = parse(text, &dir()).unwrap_err().join("\n");
        for want in [
            "Line 2: hotkey_send",
            "Line 3: notifications",
            "Line 4: hide_notifications_after",
            "Line 5: clear_clipboard_after",
            "Line 6: unknown setting \"what\"",
            "Line 7: expected",
            "saved sign-in is damaged. Set this PC up again. (token_protected can't be read.)",
            "should look like",
        ] {
            assert!(all.contains(want), "missing {want:?} in:\n{all}");
        }
    }

    #[test]
    fn same_hotkey_twice_is_a_warning() {
        let text = format!("{MINIMAL}hotkey_send = Ctrl+Alt+X\nhotkey_receive = ctrl+alt+x\n");
        assert!(parse(&text, &dir()).unwrap().warnings[0].contains("different"));
        // Clashing with a default counts too (hotkey_send is Ctrl+Alt+Shift+S).
        let text = format!("{MINIMAL}hotkey_receive_paste = Ctrl+Alt+Shift+S\n");
        let err = parse(&text, &dir()).unwrap().warnings.join("");
        assert!(err.contains("hotkey_send and hotkey_receive_paste"), "{err}");
        // Disabled hotkeys never clash.
        let text = format!("{MINIMAL}hotkey_send_selection = none\nhotkey_receive_paste = none\n");
        assert!(parse(&text, &dir()).unwrap().warnings.is_empty());
    }

    #[test]
    fn right_click_menu_values() {
        for (v, want) in [
            ("ctrl+right-click", RightClickMenu::CtrlRightClick),
            ("Ctrl + Right Click", RightClickMenu::CtrlRightClick),
            ("alt+right-click", RightClickMenu::AltRightClick),
            ("none", RightClickMenu::Off),
        ] {
            assert_eq!(parse(&format!("{MINIMAL}right_click_menu = {v}\n"), &dir()).unwrap().right_click_menu, want, "{v}");
        }
        assert!(parse(&format!("{MINIMAL}right_click_menu = middle-click\n"), &dir()).unwrap().warnings[0].contains("right_click_menu"));
    }

    #[test]
    fn set_value_replaces_or_appends() {
        let text = "; right_click_menu = commented\r\nserver_url = https://h:1\r\nright_click_menu = none\r\n";
        assert_eq!(
            set_value(text, "right_click_menu", "ctrl+right-click"),
            "; right_click_menu = commented\r\nserver_url = https://h:1\r\nright_click_menu = ctrl+right-click\r\n"
        );
        assert_eq!(set_value("server_url = https://h:1", "right_click_menu", "none"), "server_url = https://h:1\nright_click_menu = none\n");
        let on = set_value(TEMPLATE, "right_click_menu", "ctrl+right-click");
        assert_eq!(parse(&on, &dir()).unwrap().right_click_menu, RightClickMenu::CtrlRightClick);
        assert_eq!(on.lines().count(), TEMPLATE.lines().count(), "replaced in place, not appended");
    }

    #[test]
    fn protecting_secrets_keeps_rest_of_file() {
        let text = "; comment with token = in it\r\nserver_url = https://h:1\r\ntoken = abc\r\ntoken_protected = old\r\nkey = a2V5\r\nnotifications = true\r\n";
        let out = replace_with_protected(&replace_with_protected(text, "token", "TkVX"), "key", "S0VZ");
        assert_eq!(
            out,
            "; comment with token = in it\r\nserver_url = https://h:1\r\ntoken_protected = TkVX\r\nkey_protected = S0VZ\r\nnotifications = true\r\n"
        );
        let server = parse(&out, &dir()).unwrap().server.unwrap();
        assert_eq!((server.token, server.key), (Secret::Protected(b"NEW".to_vec()), Secret::Protected(b"KEY".to_vec())));
    }

    #[test]
    fn removing_old_settings() {
        let text = "server_url = https://h\r\n; device_name = kept\r\ndevice_name = Desk\r\ntoken = old\r\n";
        assert_eq!(remove_values(text, &["device_name", "token"]), "server_url = https://h\r\n; device_name = kept\r\n");
    }
}
