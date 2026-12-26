//! The tray icon's menu: its items in order, with their words and state, and
//! how its rows look. win/owner_menu.rs shows it as Windows' own menu with
//! rows it draws itself (owner-drawn), so they can be 36 px tall at 100%,
//! for touch. Here, with no Windows APIs: the rows' sizes at a screen's
//! scale, their colours in light and dark mode, and their painting (the
//! background, the highlight, a separator's line, and the mark before an
//! item). Windows draws the words, in the menu's font.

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

/// What's drawn before an item's words, where it says something; most items
/// have nothing.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Mark {
    None,
    /// A setting that's on.
    Tick,
    /// The update to install: the app's orange, grey while it's under way.
    Update,
}

#[derive(Clone, PartialEq, Debug)]
pub struct Item {
    pub action: Action,
    /// The words, then a tab and the shortcut, if it has one.
    pub text: String,
    pub mark: Mark,
    pub greyed: bool,
    /// Only the update to install stands out.
    pub bold: bool,
}

impl Item {
    /// The words, and the shortcut after them.
    pub fn words(&self) -> (&str, Option<&str>) {
        match self.text.split_once('\t') {
            Some((words, shortcut)) => (words, Some(shortcut)),
            None => (&self.text, None),
        }
    }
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
    let item = |action, text: String, greyed| Entry::Item(Item { action, text, mark: Mark::None, greyed, bold: false });
    let keyed = |text: &str, key: Option<&str>| match key {
        Some(k) => format!("{text}\t{k}"),
        None => text.to_string(),
    };
    let tick = |on: bool| if on { Mark::Tick } else { Mark::None };
    let mut menu = Vec::new();
    if !s.ready {
        menu.push(item(Action::SetUp, "Set up this PC…".into(), false));
        menu.push(Entry::Separator);
    }
    menu.push(item(Action::Send, keyed("Send clipboard", s.send_key), !s.ready));
    menu.push(item(Action::Receive, keyed("Receive clip", s.receive_key), !s.ready));
    menu.push(item(Action::Clear, "Delete clip from server".into(), !s.ready));
    menu.push(Entry::Separator);
    if s.ready {
        menu.push(item(Action::Open, "Open Cross Copy Paste".into(), false));
    }
    menu.push(item(Action::Check, "Check connection".into(), !s.ready));
    menu.push(item(Action::Folder, "Open settings folder".into(), false));
    menu.push(Entry::Item(Item { action: Action::Autostart, text: "Start with Windows".into(), mark: tick(s.autostart), greyed: false, bold: false }));
    let (text, on) = match s.right_click {
        Some(RightClickMenu::AltRightClick) => ("Alt+right-click menu", true),
        Some(RightClickMenu::CtrlRightClick) => ("Ctrl+right-click menu", true),
        _ => ("Ctrl+right-click menu", false),
    };
    menu.push(Entry::Item(Item { action: Action::RightClickMenu, text: text.into(), mark: tick(on), greyed: s.right_click.is_none(), bold: false }));
    menu.push(Entry::Separator);
    let update = |text: String, greyed: bool| Item { action: Action::Update, text, mark: Mark::Update, greyed, bold: !greyed };
    menu.push(Entry::Item(match &s.update {
        // The server it's set up with says which version is the newest.
        UpdateItem::Check => Item { action: Action::CheckForUpdates, text: "Check for updates".into(), mark: Mark::None, greyed: !s.ready, bold: false },
        UpdateItem::Update(v) => update(format!("Update to {v}"), false),
        UpdateItem::Download(v) => update(format!("Download {v}"), false),
        UpdateItem::Updating(v) => update(format!("Updating to {v}…"), true),
    }));
    menu.push(item(Action::About, format!("About Cross Copy Paste {}", s.version), false));
    menu.push(item(Action::Quit, "Quit".into(), false));
    menu
}

/// A row's sizes, in pixels on a screen of `dpi` (96 is 100%).
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub struct Metrics {
    /// An item's height.
    pub row: i32,
    /// A separator's height: its line, with room above and below.
    pub separator: i32,
    pub line: i32,
    /// Before the mark, the mark's column, and between it and the words.
    pub before: i32,
    pub mark: i32,
    pub gap: i32,
    /// Between the words and the shortcut, and after the shortcut (or words).
    pub shortcut_gap: i32,
    pub after: i32,
    /// The font sizes: the words, and the shortcut.
    pub text: i32,
    pub shortcut: i32,
    /// The highlight under the pointer: its corners, and how far it's in from
    /// the row's sides and from its top and bottom; and in High Contrast, the
    /// width of the outline on a greyed-out item.
    pub radius: i32,
    pub inset_x: i32,
    pub inset_y: i32,
    pub outline: i32,
}

impl Metrics {
    /// On a screen of `dpi`, with Windows' menu font `font` px tall there (its
    /// own size: 12 px at 100%, more if Accessibility › Text size enlarges
    /// it). The words are 14/12 of it (14 px at the default text size), the
    /// shortcut keeps its size to them, and the rows grow to hold them.
    pub fn at(dpi: u32, font: i32) -> Metrics {
        let px = |v: i32| (v * dpi.max(1) as i32 + 48) / 96;
        let normal = px(12);
        let grow = |v: i32| (px(v) * font.max(normal) + normal / 2) / normal;
        let text = grow(14);
        Metrics {
            // A line of words (about 4/3 of the font size) with room above and below.
            row: px(36).max(text * 4 / 3 + px(16)),
            separator: px(5) + px(1) + px(5),
            line: px(1),
            before: px(12),
            mark: px(16),
            gap: px(12),
            shortcut_gap: px(32),
            after: px(14),
            text,
            shortcut: grow(13),
            radius: px(4),
            inset_x: px(4),
            inset_y: px(2),
            outline: px(2),
        }
    }

    /// Where the words start.
    pub fn words_x(&self) -> i32 {
        self.before + self.mark + self.gap
    }

    /// An item's width, from how wide its words and shortcut are.
    pub fn width(&self, words: i32, shortcut: Option<i32>) -> i32 {
        self.words_x() + words + shortcut.map_or(0, |s| self.shortcut_gap + s) + self.after
    }
}

/// The menu's colours, as RGB, following Windows' light or dark mode, or
/// High Contrast's.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub struct Palette {
    /// The menu's own background, which every row paints.
    pub back: [u8; 3],
    pub text: [u8; 3],
    pub shortcut: [u8; 3],
    /// A greyed-out item: its words, shortcut and mark.
    pub grey: [u8; 3],
    pub highlight: [u8; 3],
    /// The words, shortcut and mark on the highlight.
    pub on_highlight: [u8; 3],
    /// The highlight on a greyed-out item, which the keyboard still stops
    /// on: fainter.
    pub faint: [u8; 3],
    pub line: [u8; 3],
    pub update: [u8; 3],
    /// High Contrast: Windows' colours, and a greyed-out item's highlight is
    /// an outline (a fill would hide its grey words).
    pub contrast: bool,
}

/// How a row is drawn: its highlight, and its words', shortcut's and mark's
/// colours.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub struct Look {
    pub highlight: Highlight,
    pub words: [u8; 3],
    pub shortcut: [u8; 3],
    pub mark: [u8; 3],
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Highlight {
    None,
    Fill([u8; 3]),
    Outline([u8; 3]),
}

impl Palette {
    pub fn new(dark: bool) -> Palette {
        // Over the background, at `alpha`.
        let over = |back: [u8; 3], c: u8, alpha: f32| back.map(|b| (b as f32 + (c as f32 - b as f32) * alpha).round() as u8);
        if dark {
            let back = [0x2C; 3];
            Palette {
                back,
                text: [0xF3; 3],
                shortcut: [0xA8; 3],
                grey: [0x78; 3],
                highlight: over(back, 0xFF, 0.08),
                on_highlight: [0xF3; 3],
                faint: over(back, 0xFF, 0.04),
                line: over(back, 0xFF, 0.10),
                update: [0xFE, 0xA0, 0x01],
                contrast: false,
            }
        } else {
            let back = [0xF9; 3];
            Palette {
                back,
                text: [0x1B; 3],
                shortcut: [0x6B; 3],
                grey: [0xA0; 3],
                highlight: over(back, 0x00, 0.05),
                on_highlight: [0x1B; 3],
                faint: over(back, 0x00, 0.025),
                line: over(back, 0x00, 0.09),
                update: [0xB8, 0x6E, 0x00],
                contrast: false,
            }
        }
    }

    /// High Contrast: Windows' own colours (COLOR_MENU, COLOR_MENUTEXT,
    /// COLOR_HIGHLIGHT, COLOR_HIGHLIGHTTEXT, COLOR_GRAYTEXT), and no orange.
    pub fn high_contrast(menu: [u8; 3], text: [u8; 3], highlight: [u8; 3], on_highlight: [u8; 3], grey: [u8; 3]) -> Palette {
        Palette { back: menu, text, shortcut: text, grey, highlight, on_highlight, faint: highlight, line: text, update: text, contrast: true }
    }

    /// How an item's row is drawn, under the pointer or keyboard focus
    /// (`selected`) or not.
    pub fn look(&self, item: &Item, selected: bool) -> Look {
        let mark = if item.mark == Mark::Update { self.update } else { self.text };
        match (item.greyed, selected) {
            (true, false) => Look { highlight: Highlight::None, words: self.grey, shortcut: self.grey, mark: self.grey },
            (true, true) => {
                let highlight = if self.contrast { Highlight::Outline(self.highlight) } else { Highlight::Fill(self.faint) };
                Look { highlight, words: self.grey, shortcut: self.grey, mark: self.grey }
            }
            (false, false) => Look { highlight: Highlight::None, words: self.text, shortcut: self.shortcut, mark },
            (false, true) => Look {
                highlight: Highlight::Fill(self.highlight),
                words: self.on_highlight,
                shortcut: if self.contrast { self.on_highlight } else { self.shortcut },
                mark: if self.contrast { self.on_highlight } else { mark },
            },
        }
    }
}

/// A row as the menu shows it, but for its words: `w`×`h` opaque BGRA
/// pixels, top row first (a 32-bit top-down DIB's). The menu's background;
/// under the pointer (or keyboard focus) a rounded highlight (`Palette::look`);
/// a separator's line; and the item's mark.
pub fn paint(entry: &Entry, selected: bool, palette: &Palette, m: &Metrics, w: i32, h: i32) -> Vec<u8> {
    let (w, h) = (w.max(0), h.max(0));
    let mut px = vec![0u8; (w * h * 4) as usize];
    let look = match entry {
        Entry::Item(item) => Some((item.mark, palette.look(item, selected))),
        Entry::Separator => None,
    };
    let mark = look.filter(|(kind, _)| *kind != Mark::None).map(|(kind, look)| (kind, look.mark));
    let highlight = look.map_or(Highlight::None, |(_, look)| look.highlight);
    // The mark's box, and its scale from the 24-unit grid it's drawn on.
    let (mx, my) = (m.before as f32, ((h - m.mark) / 2) as f32);
    let unit = m.mark as f32 / 24.0;
    let line_y = (h - m.line) / 2;
    for y in 0..h {
        for x in 0..w {
            let (cx, cy) = (x as f32 + 0.5, y as f32 + 0.5);
            let mut c = palette.back.map(|v| v as f32);
            let mut blend = |rgb: [u8; 3], cover: f32| {
                for (v, n) in c.iter_mut().zip(rgb) {
                    *v += (n as f32 - *v) * cover.clamp(0.0, 1.0);
                }
            };
            if matches!(entry, Entry::Separator) && (line_y..line_y + m.line).contains(&y) && (m.inset_x..w - m.inset_x).contains(&x) {
                blend(palette.line, 1.0);
            }
            if highlight != Highlight::None {
                let r = m.radius as f32;
                let (x0, y0, x1, y1) = (m.inset_x as f32, m.inset_y as f32, (w - m.inset_x) as f32, (h - m.inset_y) as f32);
                // How far outside the rounded box: negative inside.
                let (dx, dy) = ((x0 + r - cx).max(cx - (x1 - r)), (y0 + r - cy).max(cy - (y1 - r)));
                let outside = (dx.max(0.0).powi(2) + dy.max(0.0).powi(2)).sqrt() + dx.max(dy).min(0.0) - r;
                match highlight {
                    Highlight::Fill(rgb) => blend(rgb, 0.5 - outside),
                    // Only its edge, `outline` wide.
                    Highlight::Outline(rgb) => blend(rgb, (0.5 - outside).min(0.5 + outside + m.outline as f32)),
                    Highlight::None => {}
                }
            }
            if let Some((kind, rgb)) = mark {
                let (u, v) = ((cx - mx) / unit, (cy - my) / unit);
                if (-2.0..26.0).contains(&u) && (-2.0..26.0).contains(&v) {
                    // How far from its lines, in pixels; half a pixel of smoothing.
                    blend(rgb, 0.5 - mark_distance(kind, u, v) * unit);
                }
            }
            let i = ((y * w + x) * 4) as usize;
            px[i..i + 4].copy_from_slice(&[c[2].round() as u8, c[1].round() as u8, c[0].round() as u8, 255]);
        }
    }
    px
}

/// How far (u, v), on the 24-unit grid, is from a mark's lines: a tick, or the
/// update's circle with its down arrow.
fn mark_distance(mark: Mark, u: f32, v: f32) -> f32 {
    let lines = |points: &[(f32, f32, f32, f32)], width: f32| {
        points.iter().map(|&(ax, ay, bx, by)| crate::icon::seg_dist(u, v, ax, ay, bx, by)).fold(f32::MAX, f32::min) - width / 2.0
    };
    match mark {
        Mark::None => f32::MAX,
        Mark::Tick => lines(&[(4.5, 12.5, 9.5, 17.5), (9.5, 17.5, 19.5, 7.0)], 2.0),
        Mark::Update => {
            let circle = (((u - 12.0).powi(2) + (v - 12.0).powi(2)).sqrt() - 9.0).abs() - 0.85;
            circle.min(lines(&[(12.0, 7.5, 12.0, 16.0), (8.5, 12.5, 12.0, 16.0), (12.0, 16.0, 15.5, 12.5)], 1.7))
        }
    }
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

    fn marked(menu: &[Entry]) -> Vec<(Action, Mark)> {
        menu.iter()
            .filter_map(|e| match e {
                Entry::Item(i) if i.mark != Mark::None => Some((i.action, i.mark)),
                _ => None,
            })
            .collect()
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
        assert!(!check.greyed && !check.bold && check.mark == Mark::None);
        assert_eq!(item(&menu, Action::Send).words(), ("Send clipboard", Some("Ctrl+Alt+Shift+S")));
        assert_eq!(item(&menu, Action::Quit).words(), ("Quit", None));

        for (update, text, greyed, bold) in [
            (UpdateItem::Update("0.5.11".into()), "Update to 0.5.11", false, true),
            (UpdateItem::Download("0.5.11".into()), "Download 0.5.11", false, true),
            (UpdateItem::Updating("0.5.11".into()), "Updating to 0.5.11…", true, false),
        ] {
            let menu = tray_menu(&state(update));
            let labels = labels(&menu);
            assert_eq!(&labels[labels.len() - 4..], ["-", text, "About Cross Copy Paste 0.5.10", "Quit"]);
            let i = item(&menu, Action::Update);
            assert_eq!((i.greyed, i.bold, i.mark), (greyed, bold, Mark::Update), "{text}");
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
    }

    /// Marks only where they say something: a ✓ on a setting that's on, and
    /// the update's icon; nothing on any other item, or on a setting that's off.
    #[test]
    fn marks() {
        let mut s = state(UpdateItem::Check);
        assert_eq!(marked(&tray_menu(&s)), [(Action::Autostart, Mark::Tick)]);
        s.autostart = false;
        assert_eq!(marked(&tray_menu(&s)), []);
        s.right_click = Some(RightClickMenu::AltRightClick);
        let menu = tray_menu(&s);
        assert_eq!(marked(&menu), [(Action::RightClickMenu, Mark::Tick)]);
        assert_eq!(item(&menu, Action::RightClickMenu).text, "Alt+right-click menu");
        s.right_click = None; // config.ini can't be read
        let right_click = item(&tray_menu(&s), Action::RightClickMenu);
        assert!(right_click.greyed && right_click.mark == Mark::None);
        s.autostart = true;
        s.update = UpdateItem::Update("0.5.11".into());
        assert_eq!(marked(&tray_menu(&s)), [(Action::Autostart, Mark::Tick), (Action::Update, Mark::Update)]);
        s.ready = false;
        s.update = UpdateItem::Check;
        assert_eq!(marked(&tray_menu(&s)), [(Action::Autostart, Mark::Tick)], "setting up has no mark");
    }

    /// 36 px rows at 100%, and the rest of the row, at 150% and 200% too;
    /// bigger words and rows with a bigger Text size.
    #[test]
    fn sizes() {
        let at = |dpi, font| {
            let m = Metrics::at(dpi, font);
            (m.row, m.separator, m.line, m.before, m.mark, m.gap, m.after, m.text, m.shortcut, m.radius, m.inset_x, m.outline)
        };
        // Windows' menu font with the default Text size: 12 px at 100%.
        assert_eq!(at(96, 12), (36, 11, 1, 12, 16, 12, 14, 14, 13, 4, 4, 2));
        assert_eq!(at(144, 18), (54, 18, 2, 18, 24, 18, 21, 21, 20, 6, 6, 3));
        assert_eq!(at(192, 24), (72, 22, 2, 24, 32, 24, 28, 28, 26, 8, 8, 4));
        let m = Metrics::at(96, 12);
        assert_eq!(m.words_x(), 40);
        assert_eq!(m.width(100, None), 40 + 100 + 14);
        assert_eq!(m.width(100, Some(60)), 40 + 100 + 32 + 60 + 14);

        // Text size 150% and 225%: the words grow with the menu font, the
        // shortcut keeps its size to them, and the rows hold them.
        let text = |dpi, font| {
            let m = Metrics::at(dpi, font);
            (m.text, m.shortcut, m.row)
        };
        assert_eq!(text(96, 18), (21, 20, 44));
        assert_eq!(text(96, 27), (32, 29, 58));
        assert_eq!(text(144, 27), (32, 30, 66), "at 150% scale, Text size 150%");
        assert_eq!(Metrics::at(96, 9), Metrics::at(96, 12), "never smaller than the design");
    }

    #[test]
    fn colours() {
        let (dark, light) = (Palette::new(true), Palette::new(false));
        assert_eq!(dark.highlight, [0x3D; 3], "white at 8% over #2C2C2C");
        assert_eq!(light.highlight, [0xED; 3], "black at 5% over #F9F9F9");
        assert_eq!((dark.faint, light.faint), ([0x34; 3], [0xF3; 3]), "half as strong");
        assert_eq!((dark.line, light.line), ([0x41; 3], [0xE3; 3]));
        let menu = tray_menu(&state(UpdateItem::Update("0.5.11".into())));
        let update = item(&menu, Action::Update);
        assert_eq!((dark.look(&update, false).mark, light.look(&update, false).mark), ([0xFE, 0xA0, 0x01], [0xB8, 0x6E, 0x00]));
        let updating = Item { greyed: true, ..update.clone() };
        assert_eq!(dark.look(&updating, false).mark, dark.grey);
        let send = item(&menu, Action::Send);
        let greyed = Item { greyed: true, ..send.clone() };
        let words = |look: Look| (look.words, look.shortcut);
        assert_eq!(words(light.look(&send, false)), (light.text, light.shortcut));
        assert_eq!(words(light.look(&greyed, false)), (light.grey, light.grey));

        // Under the pointer or keyboard focus: the highlight; a fainter one on
        // a greyed-out item, which the arrow keys still stop on.
        assert_eq!(dark.look(&send, true).highlight, Highlight::Fill(dark.highlight));
        assert_eq!(dark.look(&greyed, true).highlight, Highlight::Fill(dark.faint));
        assert_eq!(dark.look(&greyed, false).highlight, Highlight::None);
        assert_eq!(dark.look(&update, true).mark, dark.update, "the orange stays");

        // High Contrast: Windows' colours, no orange, the highlight's own text
        // colour on it, and an outline on a greyed-out item.
        let (hl, grey) = ([0x1A, 0xEB, 0xFF], [0x3F, 0xF2, 0x3F]);
        let hc = Palette::high_contrast([0x00; 3], [0xFF; 3], hl, [0x00; 3], grey);
        assert_eq!(hc.look(&update, false).mark, [0xFF; 3]);
        assert_eq!(hc.look(&item(&menu, Action::Autostart), false).mark, [0xFF; 3]);
        assert_eq!(hc.look(&update, true), Look { highlight: Highlight::Fill(hl), words: [0; 3], shortcut: [0; 3], mark: [0; 3] });
        assert_eq!(hc.look(&greyed, true), Look { highlight: Highlight::Outline(hl), words: grey, shortcut: grey, mark: grey });
    }

    /// What a row's pixels are: background, highlight, line and marks.
    #[test]
    fn painting() {
        let p = Palette::new(true);
        let m = Metrics::at(96, 12);
        let (w, h) = (240, m.row);
        let at = |px: &[u8], x: i32, y: i32| {
            let i = ((y * w + x) * 4) as usize;
            [px[i + 2], px[i + 1], px[i], px[i + 3]]
        };
        let rgba = |c: [u8; 3]| [c[0], c[1], c[2], 255];
        let menu = tray_menu(&state(UpdateItem::Update("0.5.11".into())));
        let send = Entry::Item(item(&menu, Action::Send));

        let plain = paint(&send, false, &p, &m, w, h);
        assert!(plain.chunks(4).all(|c| c == [0x2C, 0x2C, 0x2C, 255]), "no mark, no highlight: the background only");
        let selected = paint(&send, true, &p, &m, w, h);
        assert_eq!(at(&selected, w / 2, h / 2), rgba(p.highlight));
        assert_eq!(at(&selected, 1, h / 2), rgba(p.back), "in from the sides");
        assert_eq!(at(&selected, w / 2, 0), rgba(p.back), "and from the top");
        assert_eq!(at(&selected, m.inset_x, m.inset_y), rgba(p.back), "rounded corners");
        let greyed = Entry::Item(Item { greyed: true, ..item(&menu, Action::Send) });
        assert_eq!(at(&paint(&greyed, true, &p, &m, w, h), w / 2, h / 2), rgba(p.faint), "greyed out: fainter");
        assert_eq!(paint(&greyed, false, &p, &m, w, h), plain);

        // High Contrast, greyed out: an outline, 2 px at 100%, and the
        // background inside it.
        let hc = Palette::high_contrast([0x00; 3], [0xFF; 3], [0x1A, 0xEB, 0xFF], [0x00; 3], [0x3F, 0xF2, 0x3F]);
        let outlined = paint(&greyed, true, &hc, &m, w, h);
        let row: Vec<[u8; 4]> = (0..8).map(|x| at(&outlined, x, h / 2)).collect();
        let (edge, back) = (rgba(hc.highlight), rgba(hc.back));
        assert_eq!(row, [back, back, back, back, edge, edge, back, back]);
        assert_eq!(at(&outlined, w / 2, h / 2), back);

        // The ✓ in the mark's column, in the words' colour; the update's icon in orange.
        let tick = paint(&Entry::Item(item(&menu, Action::Autostart)), false, &p, &m, w, h);
        let in_column = |px: &[u8], rgb: [u8; 3]| (0..h).any(|y| (m.before..m.before + m.mark).any(|x| at(px, x, y) == rgba(rgb)));
        assert!(in_column(&tick, p.text));
        assert!((0..h).all(|y| (m.words_x()..w).all(|x| at(&tick, x, y) == rgba(p.back))), "nothing past the column");
        assert!(in_column(&paint(&Entry::Item(item(&menu, Action::Update)), false, &p, &m, w, h), p.update));
        assert!(in_column(&paint(&Entry::Item(item(&menu, Action::Update)), true, &hc, &m, w, h), hc.on_highlight), "High Contrast: on the highlight");

        let separator = paint(&Entry::Separator, false, &p, &m, w, m.separator);
        let line = |y: i32| at(&separator, w / 2, y);
        assert_eq!((line(4), line(5), line(6)), (rgba(p.back), rgba(p.line), rgba(p.back)));
        assert_eq!(at(&separator, 1, 5), rgba(p.back), "in from the sides");
    }

    /// The tray menu, to look at:  cargo test menu_preview -- --ignored  (in
    /// $CCOPY_SNAPSHOT_DIR or target/snapshots): dark and light at 100% and
    /// 150% with "Open Cross Copy Paste" under the pointer; with Text size
    /// at 150%; before setup with the greyed-out "Send clipboard" under
    /// keyboard focus; and in a High Contrast theme (Windows' "High Contrast
    /// Black" colours). Windows draws the words, so they aren't in the
    /// picture: menu-*.txt lists them (left or right edge, row top and
    /// bottom, font size, weight and colour).
    #[test]
    #[ignore = "writes pictures: cargo test menu_preview -- --ignored"]
    fn menu_preview() {
        let ready = tray_menu(&state(UpdateItem::Update("0.5.11".into())));
        let mut not_ready = state(UpdateItem::Check);
        (not_ready.ready, not_ready.send_key, not_ready.receive_key) = (false, None, None);
        let setup = tray_menu(&not_ready);
        let (dark, light) = (Palette::new(true), Palette::new(false));
        let contrast = Palette::high_contrast([0x00; 3], [0xFF; 3], [0x1A, 0xEB, 0xFF], [0x00; 3], [0x3F, 0xF2, 0x3F]);
        let dir = std::path::PathBuf::from(std::env::var("CCOPY_SNAPSHOT_DIR").unwrap_or_else(|_| "target/snapshots".into()));
        std::fs::create_dir_all(&dir).unwrap();
        for (name, p, dpi, font, menu, selected) in [
            ("menu-dark-100", dark, 96, 12, &ready, Action::Open),
            ("menu-dark-150", dark, 144, 18, &ready, Action::Open),
            ("menu-light-100", light, 96, 12, &ready, Action::Open),
            ("menu-light-150", light, 144, 18, &ready, Action::Open),
            ("menu-dark-100-text150", dark, 96, 18, &ready, Action::Open),
            ("menu-dark-100-greyed", dark, 96, 12, &setup, Action::Send),
            ("menu-light-100-greyed", light, 96, 12, &setup, Action::Send),
            ("menu-contrast-100", contrast, 96, 12, &ready, Action::Open),
            ("menu-contrast-100-greyed", contrast, 96, 12, &setup, Action::Send),
        ] {
            let m = Metrics::at(dpi, font);
            // Words about 0.5 em wide a character, as Segoe UI's are.
            let guess = |s: &str, px: i32| s.chars().count() as i32 * px / 2;
            let w = menu
                .iter()
                .map(|e| match e {
                    Entry::Item(i) => m.width(guess(i.words().0, m.text), i.words().1.map(|s| guess(s, m.shortcut))),
                    Entry::Separator => 0,
                })
                .max()
                .unwrap();
            let (mut rows, mut words, mut top) = (Vec::new(), String::new(), 0);
            for entry in menu {
                let h = if matches!(entry, Entry::Item(_)) { m.row } else { m.separator };
                let under = matches!(entry, Entry::Item(i) if i.action == selected);
                rows.extend(paint(entry, under, &p, &m, w, h));
                if let Entry::Item(i) = entry {
                    let hex = |c: [u8; 3]| format!("#{:02X}{:02X}{:02X}", c[0], c[1], c[2]);
                    let look = p.look(i, under);
                    let weight = if i.bold { 600 } else { 400 };
                    let (label, key) = i.words();
                    words += &format!("left\t{}\t{top}\t{}\t{}\t{weight}\t{}\t{label}\n", m.words_x(), top + h, m.text, hex(look.words));
                    if let Some(key) = key {
                        words += &format!("right\t{}\t{top}\t{}\t{}\t400\t{}\t{key}\n", w - m.after, top + h, m.shortcut, hex(look.shortcut));
                    }
                }
                top += h;
            }
            let rgb: Vec<u8> = rows.chunks(4).flat_map(|c| [c[2], c[1], c[0]]).collect();
            let file = std::fs::File::create(dir.join(format!("{name}.png"))).unwrap();
            let mut png = png::Encoder::new(std::io::BufWriter::new(file), w as u32, top as u32);
            png.set_color(png::ColorType::Rgb);
            png.write_header().unwrap().write_image_data(&rgb).unwrap();
            std::fs::write(dir.join(format!("{name}.txt")), words).unwrap();
        }
    }
}
