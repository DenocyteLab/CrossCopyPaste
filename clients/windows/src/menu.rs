//! The tray icon's menu: its items in order, with their words, their state
//! and their icons, which win/tray.rs turns into the menu Windows shows. The
//! icons are line drawings in the menu's text colour, drawn here at the
//! screen's scale from 24×24 paths (round ends and corners, 1.7 wide).

use crate::config::RightClickMenu;

/// What an item does.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Action {
    SetUp,
    Send,
    Receive,
    Clear,
    Open,
    Check,
    Folder,
    Autostart,
    RightClickMenu,
    /// Update to the newer version (or download it, for a portable copy).
    Update,
    CheckForUpdates,
    About,
    Quit,
}

/// An item's icon.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Glyph {
    None,
    SetUp,
    Send,
    Receive,
    Delete,
    Window,
    Signal,
    Folder,
    Pointer,
    Refresh,
    Info,
    Power,
    /// The update to install: in the app's orange, unless it's greyed out.
    Update,
}

#[derive(Clone, PartialEq, Debug)]
pub struct Item {
    pub action: Action,
    pub text: String,
    pub glyph: Glyph,
    pub greyed: bool,
    /// Windows' own tick shows in place of the icon.
    pub ticked: bool,
    /// Bold: Windows' default item. Only the update to install stands out.
    pub bold: bool,
}

#[derive(Clone, PartialEq, Debug)]
pub enum Entry {
    Item(Item),
    Separator,
}

/// The item above About: what it says about updates.
#[derive(Clone, PartialEq, Debug)]
pub enum UpdateItem {
    /// No newer version known: "Check for updates".
    Check,
    /// "Update to 0.5.11".
    Update(String),
    /// A portable copy: "Download 0.5.11".
    Download(String),
    /// Downloading or installing: "Updating to 0.5.11…", greyed out.
    Updating(String),
}

/// What the menu depends on.
pub struct State<'a> {
    /// This PC is set up.
    pub ready: bool,
    pub send_key: Option<&'a str>,
    pub receive_key: Option<&'a str>,
    pub autostart: bool,
    /// None while config.ini can't be read.
    pub right_click: Option<RightClickMenu>,
    pub update: UpdateItem,
    /// This app's version, for About.
    pub version: &'a str,
}

/// The tray icon's menu, top to bottom.
pub fn tray_menu(s: &State) -> Vec<Entry> {
    let item = |action, text: String, glyph, greyed| Entry::Item(Item { action, text, glyph, greyed, ticked: false, bold: false });
    let keyed = |text: &str, key: Option<&str>| match key {
        Some(k) => format!("{text}\t{k}"),
        None => text.to_string(),
    };
    let mut menu = Vec::new();
    if !s.ready {
        menu.push(item(Action::SetUp, "Set up this PC…".into(), Glyph::SetUp, false));
        menu.push(Entry::Separator);
    }
    menu.push(item(Action::Send, keyed("Send clipboard", s.send_key), Glyph::Send, !s.ready));
    menu.push(item(Action::Receive, keyed("Receive clip", s.receive_key), Glyph::Receive, !s.ready));
    menu.push(item(Action::Clear, "Delete clip from server".into(), Glyph::Delete, !s.ready));
    menu.push(Entry::Separator);
    if s.ready {
        menu.push(item(Action::Open, "Open Cross Copy Paste".into(), Glyph::Window, false));
    }
    menu.push(item(Action::Check, "Check connection".into(), Glyph::Signal, !s.ready));
    menu.push(item(Action::Folder, "Open settings folder".into(), Glyph::Folder, false));
    menu.push(Entry::Item(Item {
        action: Action::Autostart,
        text: "Start with Windows".into(),
        glyph: Glyph::None,
        greyed: false,
        ticked: s.autostart,
        bold: false,
    }));
    let (text, ticked) = match s.right_click {
        Some(RightClickMenu::AltRightClick) => ("Alt+right-click menu", true),
        Some(RightClickMenu::CtrlRightClick) => ("Ctrl+right-click menu", true),
        _ => ("Ctrl+right-click menu", false),
    };
    menu.push(Entry::Item(Item {
        action: Action::RightClickMenu,
        text: text.into(),
        glyph: Glyph::Pointer,
        greyed: s.right_click.is_none(),
        ticked,
        bold: false,
    }));
    menu.push(Entry::Separator);
    menu.push(Entry::Item(match &s.update {
        // The server it's set up with says which version is the newest.
        UpdateItem::Check => {
            Item { action: Action::CheckForUpdates, text: "Check for updates".into(), glyph: Glyph::Refresh, greyed: !s.ready, ticked: false, bold: false }
        }
        UpdateItem::Update(v) => {
            Item { action: Action::Update, text: format!("Update to {v}"), glyph: Glyph::Update, greyed: false, ticked: false, bold: true }
        }
        UpdateItem::Download(v) => {
            Item { action: Action::Update, text: format!("Download {v}"), glyph: Glyph::Update, greyed: false, ticked: false, bold: true }
        }
        UpdateItem::Updating(v) => {
            Item { action: Action::Update, text: format!("Updating to {v}…"), glyph: Glyph::Update, greyed: true, ticked: false, bold: false }
        }
    }));
    menu.push(item(Action::About, format!("About Cross Copy Paste {}", s.version), Glyph::Info, false));
    menu.push(item(Action::Quit, "Quit".into(), Glyph::Power, false));
    menu
}

/// The colour of an item's icon on the dark or light menu: its text's, grey
/// when it's greyed out, and the app's orange for the update to install
/// (darker on the light menu, to stay readable).
pub fn ink(item: &Item, dark: bool) -> [u8; 3] {
    match (item.greyed, item.glyph, dark) {
        (true, _, true) => [0x7A, 0x7A, 0x7A],
        (true, _, false) => [0xA0, 0xA0, 0xA0],
        (false, Glyph::Update, true) => [0xFE, 0xA0, 0x01],
        (false, Glyph::Update, false) => [0xB8, 0x6E, 0x00],
        (false, _, true) => [0xF2, 0xF2, 0xF2],
        (false, _, false) => [0x1F, 0x1F, 0x1F],
    }
}

/// A glyph's lines (SVG path data on a 24×24 grid) and dots (centres).
fn drawing(glyph: Glyph) -> (&'static str, &'static [(f32, f32)]) {
    // A circle is two half arcs: "M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0".
    match glyph {
        Glyph::None => ("", &[]),
        // A gear: its hub, its rim, and eight teeth.
        Glyph::SetUp => (
            concat!(
                "M9.5 12a2.5 2.5 0 1 0 5 0a2.5 2.5 0 1 0-5 0M5.5 12a6.5 6.5 0 1 0 13 0a6.5 6.5 0 1 0-13 0",
                "M18.5 12h3M5.5 12h-3M12 5.5v-3M12 18.5v3M16.6 16.6l2.1 2.1M7.4 7.4L5.3 5.3M16.6 7.4l2.1-2.1M7.4 16.6l-2.1 2.1"
            ),
            &[],
        ),
        Glyph::Send => ("M12 15V3M7 8l5-5 5 5M5 21h14", &[]),
        Glyph::Receive => ("M12 3v12M7 10l5 5 5-5M5 21h14", &[]),
        Glyph::Delete => ("M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3", &[]),
        Glyph::Window => ("M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM3 9h18", &[]),
        Glyph::Signal => ("M5 12.5a10 10 0 0 1 14 0M8.5 16a5 5 0 0 1 7 0", &[(12.0, 19.5)]),
        Glyph::Folder => ("M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z", &[]),
        Glyph::Pointer => ("M5 3l13 7-6 1.5L9 18z", &[]),
        Glyph::Refresh => ("M20 12a8 8 0 1 1-2.3-5.6M20 4v5h-5", &[]),
        Glyph::Info => (concat!("M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0", "M12 11v5"), &[(12.0, 8.0)]),
        Glyph::Power => ("M12 3v8M6.3 6.3a8 8 0 1 0 11.4 0", &[]),
        Glyph::Update => (concat!("M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0", "M12 7.5v8M8.5 12.5L12 16l3.5-3.5"), &[]),
    }
}

/// How wide the lines are, and how big the dots, on the 24×24 grid.
const STROKE: f32 = 1.7;
const DOT: f32 = 1.3;

/// A glyph, `size`×`size`, as premultiplied BGRA (a 32-bit menu bitmap's
/// pixels, top row first), in `rgb`.
pub fn bgra(glyph: Glyph, size: u32, rgb: [u8; 3]) -> Vec<u8> {
    let (d, dots) = drawing(glyph);
    let lines = segments(d);
    let scale = size as f32 / 24.0;
    let mut out = vec![0u8; (size * size * 4) as usize];
    for y in 0..size {
        for x in 0..size {
            // The pixel's centre, on the grid; coverage from how far the
            // nearest line or dot is, in pixels (half a pixel of smoothing).
            let (u, v) = ((x as f32 + 0.5) / scale, (y as f32 + 0.5) / scale);
            let line = lines.iter().map(|s| crate::icon::seg_dist(u, v, s[0], s[1], s[2], s[3]) - STROKE / 2.0).fold(f32::MAX, f32::min);
            let dot = dots.iter().map(|&(cx, cy)| ((u - cx).powi(2) + (v - cy).powi(2)).sqrt() - DOT).fold(f32::MAX, f32::min);
            let cover = (0.5 - line.min(dot) * scale).clamp(0.0, 1.0);
            let a = (cover * 255.0).round() as u32;
            let i = ((y * size + x) * 4) as usize;
            out[i..i + 4].copy_from_slice(&[(rgb[2] as u32 * a / 255) as u8, (rgb[1] as u32 * a / 255) as u8, (rgb[0] as u32 * a / 255) as u8, a as u8]);
        }
    }
    out
}

/// The straight lines of SVG path data (M, L, H, V, A and Z, and their
/// relative forms: all the glyphs use), arcs as short lines.
fn segments(d: &str) -> Vec<[f32; 4]> {
    let mut out = Vec::new();
    let tokens = tokens(d);
    let mut i = 0;
    let (mut cur, mut start) = ((0f32, 0f32), (0f32, 0f32));
    let mut cmd = 'M';
    let line = |out: &mut Vec<[f32; 4]>, a: (f32, f32), b: (f32, f32)| out.push([a.0, a.1, b.0, b.1]);
    while i < tokens.len() {
        if let Token::Command(c) = tokens[i] {
            cmd = c;
            i += 1;
            if c.eq_ignore_ascii_case(&'z') {
                line(&mut out, cur, start);
                cur = start;
            }
            continue;
        }
        let rel = cmd.is_ascii_lowercase();
        let base = if rel { cur } else { (0.0, 0.0) };
        let wanted = match cmd.to_ascii_uppercase() {
            'M' | 'L' => 2,
            'H' | 'V' => 1,
            'A' => 7,
            _ => return out, // not used by any glyph
        };
        let mut n = [0f32; 7];
        for slot in n.iter_mut().take(wanted) {
            match tokens.get(i) {
                Some(Token::Number(v)) => *slot = *v,
                _ => return out,
            }
            i += 1;
        }
        match cmd.to_ascii_uppercase() {
            'M' => {
                cur = (base.0 + n[0], base.1 + n[1]);
                start = cur;
                // More pairs after a move are lines.
                cmd = if rel { 'l' } else { 'L' };
            }
            'L' => {
                let next = (base.0 + n[0], base.1 + n[1]);
                line(&mut out, cur, next);
                cur = next;
            }
            'H' => {
                let next = (if rel { cur.0 + n[0] } else { n[0] }, cur.1);
                line(&mut out, cur, next);
                cur = next;
            }
            'V' => {
                let next = (cur.0, if rel { cur.1 + n[0] } else { n[0] });
                line(&mut out, cur, next);
                cur = next;
            }
            _ => {
                let next = (base.0 + n[5], base.1 + n[6]);
                let points = arc(cur, n[0], n[3] != 0.0, n[4] != 0.0, next);
                let mut from = cur;
                for p in points {
                    line(&mut out, from, p);
                    from = p;
                }
                cur = next;
            }
        }
    }
    out
}

#[derive(Clone, Copy, PartialEq, Debug)]
enum Token {
    Command(char),
    Number(f32),
}

/// Path data's commands and numbers ("1.5L9", "5-5" and "0 1 1" included).
fn tokens(d: &str) -> Vec<Token> {
    let b = d.as_bytes();
    let mut out = Vec::new();
    let mut i = 0;
    while i < b.len() {
        let c = b[i];
        if c.is_ascii_alphabetic() {
            out.push(Token::Command(c as char));
            i += 1;
        } else if c.is_ascii_digit() || c == b'-' || c == b'+' || c == b'.' {
            let begin = i;
            i += 1;
            let mut dot = c == b'.';
            while i < b.len() && (b[i].is_ascii_digit() || (b[i] == b'.' && !dot)) {
                dot |= b[i] == b'.';
                i += 1;
            }
            if let Ok(v) = d[begin..i].parse() {
                out.push(Token::Number(v));
            }
        } else {
            i += 1;
        }
    }
    out
}

/// Points along a circular arc from `from` to `to` (SVG's arc, without
/// rotation: all the glyphs' are circles), ending at `to`.
fn arc(from: (f32, f32), r: f32, large: bool, sweep: bool, to: (f32, f32)) -> Vec<(f32, f32)> {
    use std::f32::consts::PI;
    // From the ends to the centre (SVG 1.1, F.6.5), with the radius grown if
    // it can't reach.
    let (hx, hy) = ((from.0 - to.0) / 2.0, (from.1 - to.1) / 2.0);
    let half = hx * hx + hy * hy;
    if half == 0.0 || r == 0.0 {
        return vec![to];
    }
    let r = r.abs().max(half.sqrt());
    let k = ((r * r - half) / half).max(0.0).sqrt() * if large == sweep { -1.0 } else { 1.0 };
    let (cx, cy) = (k * hy + (from.0 + to.0) / 2.0, -k * hx + (from.1 + to.1) / 2.0);
    let a0 = (from.1 - cy).atan2(from.0 - cx);
    let mut span = (to.1 - cy).atan2(to.0 - cx) - a0;
    if sweep && span < 0.0 {
        span += 2.0 * PI;
    } else if !sweep && span > 0.0 {
        span -= 2.0 * PI;
    }
    let steps = ((span.abs() / (PI / 16.0)).ceil() as usize).max(2);
    let mut points: Vec<(f32, f32)> = (1..steps).map(|s| a0 + span * s as f32 / steps as f32).map(|a| (cx + r * a.cos(), cy + r * a.sin())).collect();
    points.push(to);
    points
}

#[cfg(test)]
mod tests {
    use super::*;

    fn labels(menu: &[Entry]) -> Vec<String> {
        menu.iter()
            .map(|e| match e {
                Entry::Item(i) => i.text.clone(),
                Entry::Separator => "-".into(),
            })
            .collect()
    }

    fn state(update: UpdateItem) -> State<'static> {
        State {
            ready: true,
            send_key: Some("Ctrl+Alt+Shift+S"),
            receive_key: Some("Ctrl+Alt+Shift+R"),
            autostart: true,
            right_click: Some(RightClickMenu::Off),
            update,
            version: "0.5.10",
        }
    }

    fn item(menu: &[Entry], action: Action) -> Item {
        menu.iter()
            .find_map(|e| match e {
                Entry::Item(i) if i.action == action => Some(i.clone()),
                _ => None,
            })
            .unwrap()
    }

    /// The update item sits in the last group, above About, in each of its states.
    #[test]
    fn the_update_item_is_above_about() {
        let menu = tray_menu(&state(UpdateItem::Check));
        assert_eq!(
            labels(&menu),
            [
                "Send clipboard\tCtrl+Alt+Shift+S",
                "Receive clip\tCtrl+Alt+Shift+R",
                "Delete clip from server",
                "-",
                "Open Cross Copy Paste",
                "Check connection",
                "Open settings folder",
                "Start with Windows",
                "Ctrl+right-click menu",
                "-",
                "Check for updates",
                "About Cross Copy Paste 0.5.10",
                "Quit",
            ]
        );
        let check = item(&menu, Action::CheckForUpdates);
        assert!(!check.greyed && !check.bold && check.glyph == Glyph::Refresh);

        for (update, text, greyed, bold) in [
            (UpdateItem::Update("0.5.11".into()), "Update to 0.5.11", false, true),
            (UpdateItem::Download("0.5.11".into()), "Download 0.5.11", false, true),
            (UpdateItem::Updating("0.5.11".into()), "Updating to 0.5.11…", true, false),
        ] {
            let menu = tray_menu(&state(update));
            let labels = labels(&menu);
            assert_eq!(&labels[labels.len() - 4..], ["-", text, "About Cross Copy Paste 0.5.10", "Quit"]);
            let i = item(&menu, Action::Update);
            assert_eq!((i.greyed, i.bold, i.glyph), (greyed, bold, Glyph::Update), "{text}");
            assert_eq!(menu.iter().filter(|e| matches!(e, Entry::Item(i) if i.bold)).count(), bold as usize, "only it stands out");
        }
    }

    /// Before this PC is set up: setting up comes first, what needs a server
    /// is greyed out, and so is checking for updates (there's none to ask).
    #[test]
    fn before_setting_up() {
        let mut s = state(UpdateItem::Check);
        s.ready = false;
        s.send_key = None;
        let menu = tray_menu(&s);
        assert_eq!(&labels(&menu)[..3], ["Set up this PC…", "-", "Send clipboard"]);
        assert!(!labels(&menu).contains(&"Open Cross Copy Paste".to_string()));
        for action in [Action::Send, Action::Receive, Action::Clear, Action::Check, Action::CheckForUpdates] {
            assert!(item(&menu, action).greyed, "{action:?}");
        }
        assert!(!item(&menu, Action::SetUp).greyed);
        assert_eq!(item(&menu, Action::SetUp).glyph, Glyph::SetUp);
    }

    /// Ticks show in place of the icon; Start with Windows has none.
    #[test]
    fn ticks() {
        let mut s = state(UpdateItem::Check);
        let menu = tray_menu(&s);
        let autostart = item(&menu, Action::Autostart);
        assert!(autostart.ticked);
        assert_eq!(autostart.glyph, Glyph::None);
        assert!(!item(&menu, Action::RightClickMenu).ticked);
        s.autostart = false;
        s.right_click = Some(RightClickMenu::AltRightClick);
        let menu = tray_menu(&s);
        assert!(!item(&menu, Action::Autostart).ticked);
        let right_click = item(&menu, Action::RightClickMenu);
        assert_eq!((right_click.text.as_str(), right_click.ticked, right_click.glyph), ("Alt+right-click menu", true, Glyph::Pointer));
        s.right_click = None; // config.ini can't be read
        assert!(item(&tray_menu(&s), Action::RightClickMenu).greyed);
    }

    #[test]
    fn colours() {
        let plain = item(&tray_menu(&state(UpdateItem::Check)), Action::Quit);
        let update = item(&tray_menu(&state(UpdateItem::Update("0.5.11".into()))), Action::Update);
        let updating = item(&tray_menu(&state(UpdateItem::Updating("0.5.11".into()))), Action::Update);
        assert_eq!(ink(&update, true), [0xFE, 0xA0, 0x01]);
        assert_eq!(ink(&update, false), [0xB8, 0x6E, 0x00]);
        assert_eq!(ink(&updating, true), ink(&Item { greyed: true, ..plain.clone() }, true), "grey while it's under way");
        assert!(ink(&plain, true)[0] > 0xE0 && ink(&plain, false)[0] < 0x40, "the menu's text colour");
    }

    #[test]
    fn path_data() {
        assert_eq!(segments("M7 8l5-5 5 5"), [[7.0, 8.0, 12.0, 3.0], [12.0, 3.0, 17.0, 8.0]]);
        assert_eq!(segments("M5 3l13 7-6 1.5L9 18z").len(), 4, "closed");
        assert_eq!(segments("M9 7V4h6v3"), [[9.0, 7.0, 9.0, 4.0], [9.0, 4.0, 15.0, 4.0], [15.0, 4.0, 15.0, 7.0]]);
        // A circle, as two half arcs: it ends where it began, and passes the bottom and the top.
        let circle = segments("M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0");
        let near = |x: f32, y: f32| circle.iter().any(|s| (s[2] - x).abs() < 0.3 && (s[3] - y).abs() < 0.3);
        assert!(near(21.0, 12.0) && near(3.0, 12.0) && near(12.0, 21.0) && near(12.0, 3.0));
        for s in &circle {
            let r = ((s[2] - 12.0).powi(2) + (s[3] - 12.0).powi(2)).sqrt();
            assert!((r - 9.0).abs() < 0.01, "{r}");
        }
        assert_eq!(tokens("1.5L9 .5-2"), [Token::Number(1.5), Token::Command('L'), Token::Number(9.0), Token::Number(0.5), Token::Number(-2.0)]);
    }

    /// Each icon is drawn at the screen's scale, in its colour, with clear
    /// space at the corners, and premultiplied.
    #[test]
    fn icons() {
        for glyph in [
            Glyph::SetUp,
            Glyph::Send,
            Glyph::Receive,
            Glyph::Delete,
            Glyph::Window,
            Glyph::Signal,
            Glyph::Folder,
            Glyph::Pointer,
            Glyph::Refresh,
            Glyph::Info,
            Glyph::Power,
            Glyph::Update,
        ] {
            for size in [16, 20, 24, 32] {
                let px = bgra(glyph, size, [0xFE, 0xA0, 0x01]);
                assert_eq!(px.len(), (size * size * 4) as usize);
                let alpha: u32 = px.chunks(4).map(|p| p[3] as u32).sum();
                assert!(alpha > 255 * size, "{glyph:?} at {size}: something drawn");
                assert!(px.chunks(4).all(|p| p[0] <= p[3] && p[1] <= p[3] && p[2] <= p[3]), "premultiplied");
                assert_eq!(px[3], 0, "{glyph:?} at {size}: the top left corner is clear");
            }
        }
        // The send arrow's shaft, in the middle at the top; nothing under the line at the bottom.
        let send = bgra(Glyph::Send, 24, [255, 255, 255]);
        let at = |x: usize, y: usize| send[(y * 24 + x) * 4 + 3];
        assert!(at(12, 10) > 200 && at(12, 12) > 200);
        assert_eq!(at(12, 23), 0);
        assert!(bgra(Glyph::None, 16, [255, 255, 255]).iter().all(|&b| b == 0));
    }

    /// A picture of every icon, dark and light, at 100%, 150% and 200%, to
    /// look at:  cargo test menu_icons -- --ignored  (in $CCOPY_SNAPSHOT_DIR or target/snapshots)
    #[test]
    #[ignore = "writes a picture: cargo test menu_icons -- --ignored"]
    fn menu_icons() {
        let glyphs = [
            Glyph::SetUp,
            Glyph::Send,
            Glyph::Receive,
            Glyph::Delete,
            Glyph::Window,
            Glyph::Signal,
            Glyph::Folder,
            Glyph::Pointer,
            Glyph::Refresh,
            Glyph::Info,
            Glyph::Power,
            Glyph::Update,
        ];
        let sizes = [16u32, 24, 32];
        let cell = 40u32;
        let (w, h) = (cell * glyphs.len() as u32, cell * sizes.len() as u32 * 2);
        let mut rgb = vec![0u8; (w * h * 3) as usize];
        for (row, (dark, size)) in [true, false].iter().flat_map(|&d| sizes.iter().map(move |&s| (d, s))).enumerate() {
            let back = if dark { [0x2B, 0x2B, 0x2B] } else { [0xF9, 0xF9, 0xF9] };
            for (col, &glyph) in glyphs.iter().enumerate() {
                let it = Item { action: Action::Quit, text: String::new(), glyph, greyed: false, ticked: false, bold: false };
                let px = bgra(glyph, size, ink(&it, dark));
                for y in 0..cell {
                    for x in 0..cell {
                        let (gx, gy) = (x as i32 - ((cell - size) / 2) as i32, y as i32 - ((cell - size) / 2) as i32);
                        let mut c = back;
                        if gx >= 0 && gy >= 0 && (gx as u32) < size && (gy as u32) < size {
                            let p = &px[((gy as u32 * size + gx as u32) * 4) as usize..][..4];
                            let a = p[3] as u32;
                            c = [0, 1, 2].map(|k| (p[2 - k] as u32 + back[k] as u32 * (255 - a) / 255) as u8);
                        }
                        let i = (((row as u32 * cell + y) * w + col as u32 * cell + x) * 3) as usize;
                        rgb[i..i + 3].copy_from_slice(&c);
                    }
                }
            }
        }
        let dir = std::path::PathBuf::from(std::env::var("CCOPY_SNAPSHOT_DIR").unwrap_or_else(|_| "target/snapshots".into()));
        std::fs::create_dir_all(&dir).unwrap();
        let file = std::fs::File::create(dir.join("menu-icons.png")).unwrap();
        let mut png = png::Encoder::new(std::io::BufWriter::new(file), w, h);
        png.set_color(png::ColorType::Rgb);
        png.write_header().unwrap().write_image_data(&rgb).unwrap();
    }
}
