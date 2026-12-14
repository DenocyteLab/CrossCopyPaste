//! Line endings: clips travel with `\n`; Windows apps expect `\r\n`. And the
//! tray icon's hover text, which Windows limits.

/// Text as sent to the server: Windows line endings become `\n`.
pub fn to_wire(s: &str) -> String {
    s.replace("\r\n", "\n")
}

/// Text as put on the Windows clipboard: lone `\n` become `\r\n`.
pub fn to_windows(s: &str) -> String {
    let mut out = String::with_capacity(s.len() + s.len() / 32 + 1);
    let mut prev = '\0';
    for c in s.chars() {
        if c == '\n' && prev != '\r' {
            out.push('\r');
        }
        out.push(c);
        prev = c;
    }
    out
}

/// The tray icon's hover text: `name`, then its status, `before` `host`
/// `after`. Windows keeps 127 UTF-16 units of it, so a long address is cut
/// short, ending in "…"; nothing else is.
#[cfg_attr(not(windows), allow(dead_code))]
pub fn tray_tip(name: &str, before: &str, host: &str, after: &str) -> String {
    const LIMIT: usize = 127;
    let len = |s: &str| s.encode_utf16().count();
    let whole = format!("{name}\n{before}{host}{after}");
    if len(&whole) <= LIMIT {
        return whole;
    }
    let room = LIMIT.saturating_sub(len(&format!("{name}\n{before}…{after}")));
    let mut cut = String::new();
    for c in host.chars() {
        if len(&cut) + c.len_utf16() > room {
            break;
        }
        cut.push(c);
    }
    format!("{name}\n{before}{cut}…{after}")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn wire_uses_lf() {
        assert_eq!(to_wire("a\r\nb\r\n"), "a\nb\n");
        assert_eq!(to_wire("a\nb"), "a\nb");
        assert_eq!(to_wire("lone\rcr"), "lone\rcr");
    }

    #[test]
    fn windows_uses_crlf_without_doubling() {
        assert_eq!(to_windows("a\nb\n"), "a\r\nb\r\n");
        assert_eq!(to_windows("a\r\nb"), "a\r\nb");
        assert_eq!(to_windows("\n\n"), "\r\n\r\n");
        assert_eq!(to_windows("ünï 🎉\n"), "ünï 🎉\r\n");
    }

    #[test]
    fn round_trip() {
        let s = "line 1\r\n\r\nline 3 🎉\r\n";
        assert_eq!(to_windows(&to_wire(s)), s);
    }

    #[test]
    fn hover_text_fits_and_cuts_only_the_address() {
        assert_eq!(tray_tip("Cross Copy Paste", "Ready · ", "crosscopypaste.com", ""), "Cross Copy Paste\nReady · crosscopypaste.com");
        assert_eq!(tray_tip("Cross Copy Paste", "Sending…", "", ""), "Cross Copy Paste\nSending…");
        let long = "clips.".repeat(30) + "example.com";
        let t = tray_tip("Cross Copy Paste", "Connecting to ", &long, "…");
        assert_eq!(t.encode_utf16().count(), 127);
        assert!(t.starts_with("Cross Copy Paste\nConnecting to clips.clips.") && t.ends_with("……"), "{t}");
        // With an update known, its line stays whole: only the address is cut.
        let t = tray_tip("Cross Copy Paste", "Ready · ", &long, "\nUpdate to 0.5.11 is available");
        assert_eq!(t.encode_utf16().count(), 127);
        assert!(t.starts_with("Cross Copy Paste\nReady · clips.") && t.ends_with("…\nUpdate to 0.5.11 is available"), "{t}");
    }
}
