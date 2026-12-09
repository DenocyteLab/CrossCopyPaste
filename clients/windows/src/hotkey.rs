//! Parsing hotkey strings like "Ctrl+Alt+Shift+C" into Win32 terms.

#[derive(Debug, Clone, PartialEq, Eq, Default)]
pub struct Hotkey {
    pub ctrl: bool,
    pub alt: bool,
    pub shift: bool,
    pub win: bool,
    /// Win32 virtual-key code.
    pub vk: u32,
    key: String,
}

impl Hotkey {
    /// Canonical label, e.g. "Ctrl+Alt+Shift+C".
    pub fn label(&self) -> String {
        let mut parts = Vec::new();
        if self.ctrl {
            parts.push("Ctrl");
        }
        if self.alt {
            parts.push("Alt");
        }
        if self.shift {
            parts.push("Shift");
        }
        if self.win {
            parts.push("Win");
        }
        parts.push(&self.key);
        parts.join("+")
    }
}

/// Parses a hotkey. Empty, "none" or "off" mean no hotkey.
pub fn parse(s: &str) -> Result<Option<Hotkey>, String> {
    let s = s.trim();
    if s.is_empty() || s.eq_ignore_ascii_case("none") || s.eq_ignore_ascii_case("off") {
        return Ok(None);
    }
    let mut hk = Hotkey::default();
    let mut key: Option<(u32, String)> = None;
    for part in s.split('+').map(str::trim) {
        match part.to_ascii_lowercase().as_str() {
            "ctrl" | "control" => hk.ctrl = true,
            "alt" => hk.alt = true,
            "shift" => hk.shift = true,
            "win" | "windows" | "super" | "meta" => hk.win = true,
            "" => return Err(format!("\"{s}\" has an empty part")),
            name => {
                if key.is_some() {
                    return Err(format!("\"{s}\" names more than one key"));
                }
                key = Some(virtual_key(name).ok_or_else(|| format!("\"{s}\": unknown key \"{part}\""))?);
            }
        }
    }
    let (vk, name) = key.ok_or_else(|| format!("\"{s}\" has no key, only modifiers"))?;
    let is_rare_function_key = (0x7C..=0x87).contains(&vk); // F13–F24
    if !(hk.ctrl || hk.alt || hk.win || is_rare_function_key) {
        return Err(format!("\"{s}\" needs Ctrl, Alt or Win, or it would block normal typing"));
    }
    hk.vk = vk;
    hk.key = name;
    Ok(Some(hk))
}

/// The label for a key combination (from the hotkey box), e.g. "Ctrl+Alt+Shift+C",
/// or None if the key isn't one CrossCopyPaste knows.
pub fn format(ctrl: bool, alt: bool, shift: bool, win: bool, vk: u32) -> Option<String> {
    let key = match vk {
        0x41..=0x5A | 0x30..=0x39 => (vk as u8 as char).to_string(),
        0x70..=0x87 => format!("F{}", vk - 0x70 + 1),
        _ => NAMED.iter().find(|(v, _)| *v == vk).map(|(_, n)| n.to_string())?,
    };
    let hk = Hotkey { ctrl, alt, shift, win, vk, key };
    Some(hk.label())
}

const NAMED: &[(u32, &str)] = &[
    (0x20, "Space"),
    (0x21, "PageUp"),
    (0x22, "PageDown"),
    (0x23, "End"),
    (0x24, "Home"),
    (0x25, "Left"),
    (0x26, "Up"),
    (0x27, "Right"),
    (0x28, "Down"),
    (0x2D, "Insert"),
    (0x2E, "Delete"),
    (0x13, "Pause"),
    (0x91, "ScrollLock"),
];

fn virtual_key(name: &str) -> Option<(u32, String)> {
    let b = name.as_bytes();
    if b.len() == 1 && b[0].is_ascii_alphanumeric() {
        let c = b[0].to_ascii_uppercase();
        return Some((c as u32, (c as char).to_string())); // VK for A–Z / 0–9 is the ASCII code
    }
    if let Some(n) = name.strip_prefix('f').and_then(|n| n.parse::<u32>().ok())
        && (1..=24).contains(&n)
    {
        return Some((0x70 + n - 1, format!("F{n}")));
    }
    let (vk, label) = match name {
        "space" => (0x20, "Space"),
        "pageup" | "pgup" => (0x21, "PageUp"),
        "pagedown" | "pgdn" => (0x22, "PageDown"),
        "end" => (0x23, "End"),
        "home" => (0x24, "Home"),
        "left" => (0x25, "Left"),
        "up" => (0x26, "Up"),
        "right" => (0x27, "Right"),
        "down" => (0x28, "Down"),
        "insert" | "ins" => (0x2D, "Insert"),
        "delete" | "del" => (0x2E, "Delete"),
        "pause" => (0x13, "Pause"),
        "scrolllock" => (0x91, "ScrollLock"),
        _ => return None,
    };
    Some((vk, label.to_string()))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn ok(s: &str) -> Hotkey {
        parse(s).unwrap().unwrap()
    }

    #[test]
    fn parses_common_hotkeys() {
        let h = ok("Ctrl+Alt+Shift+C");
        assert!(h.ctrl && h.alt && h.shift && !h.win);
        assert_eq!(h.vk, 0x43);
        assert_eq!(h.label(), "Ctrl+Alt+Shift+C");

        assert_eq!(ok(" win + shift + v ").label(), "Shift+Win+V");
        assert_eq!(ok("ctrl+f12").vk, 0x7B);
        assert_eq!(ok("Alt+9").vk, 0x39);
        assert_eq!(ok("Ctrl+Alt+PgDn").label(), "Ctrl+Alt+PageDown");
        assert_eq!(ok("F13").vk, 0x7C);
    }

    #[test]
    fn format_round_trips_through_parse() {
        assert_eq!(format(true, true, true, false, 0x43).unwrap(), "Ctrl+Alt+Shift+C");
        assert_eq!(format(true, false, false, false, 0x7B).unwrap(), "Ctrl+F12");
        assert_eq!(format(false, true, false, true, 0x2E).unwrap(), "Alt+Win+Delete");
        assert_eq!(format(true, true, false, false, 0xBA), None, "OEM keys aren't supported");
        for s in ["Ctrl+Alt+Shift+S", "Alt+9", "Ctrl+Alt+PageDown", "Shift+Win+V"] {
            let h = ok(s);
            assert_eq!(format(h.ctrl, h.alt, h.shift, h.win, h.vk).unwrap(), h.label());
        }
    }

    #[test]
    fn none_disables() {
        assert_eq!(parse("").unwrap(), None);
        assert_eq!(parse("None").unwrap(), None);
        assert_eq!(parse("off").unwrap(), None);
    }

    #[test]
    fn rejects_bad_hotkeys() {
        for bad in ["C", "Shift+C", "Ctrl+Alt", "Ctrl+C+V", "Ctrl+Banana", "Ctrl++C", "F12", "Ctrl+F25"] {
            assert!(parse(bad).is_err(), "{bad} should be rejected");
        }
    }
}
