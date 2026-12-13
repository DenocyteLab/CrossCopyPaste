//! The Cross Copy Paste protocol (docs/protocol.md): clips are encrypted here
//! with AES-256-GCM before they're sent, and decrypted when they arrive; a
//! setup code from the web UI gives this PC its server, and what it gets its
//! token and the key with.

use ring::aead::{AES_256_GCM, Aad, LessSafeKey, NONCE_LEN, Nonce, UnboundKey};
use ring::rand::{SecureRandom, SystemRandom};
use serde::{Deserialize, Serialize};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

pub const KEY_BYTES: usize = 32;
const AAD: &[u8] = b"ccopy v2 clip";
const TAG_BYTES: usize = 16;
/// How much who sent a clip, and when, may take, with the line break after it.
const MAX_HEADER: usize = 256;

/// What a clip says about itself, encrypted with it, so that the server can't
/// change it.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Header {
    /// When it was sent, by the sender's clock (ms since 1970).
    pub at: i64,
    pub from: String,
    /// Like "windows/0.3.0"; empty for the web UI.
    pub app: String,
}

/// A clip, decrypted.
#[derive(Debug, Clone, PartialEq)]
pub struct Opened {
    pub header: Header,
    pub text: String,
}

/// A clip as sent to the server; `chars` is only for the device list.
#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct Sealed {
    pub iv: String,
    pub data: String,
    pub chars: usize,
}

/// Why a clip wasn't opened.
#[derive(Debug, PartialEq)]
pub enum ClipError {
    /// Sealed with another key (the secret was changed), or damaged.
    Decrypt,
    /// From longer ago (or later) than one can wait: the server may have kept it.
    Stale,
}

pub fn seal(text: &str, key: &[u8], header: &Header) -> Sealed {
    let key = LessSafeKey::new(UnboundKey::new(&AES_256_GCM, key).expect("a 32-byte key"));
    let mut iv = [0u8; NONCE_LEN];
    SystemRandom::new().fill(&mut iv).expect("the system's random number generator");
    let mut data = serde_json::to_vec(header).expect("JSON");
    data.push(b'\n');
    data.extend_from_slice(text.as_bytes());
    key.seal_in_place_append_tag(Nonce::assume_unique_for_key(iv), Aad::from(AAD), &mut data).expect("sealing");
    Sealed { iv: b64url(&iv), data: b64url(&data), chars: chars(text) }
}

/// Opens a clip. `max_age` is how far its time may be from `now`.
pub fn open(iv: &str, data: &str, key: &[u8], now: SystemTime, max_age: Duration) -> Result<Opened, ClipError> {
    let opened = decrypt(iv, data, key).ok_or(ClipError::Decrypt)?;
    let now = now.duration_since(UNIX_EPOCH).unwrap_or_default().as_millis() as i64;
    if opened.header.at.abs_diff(now) > max_age.as_millis() as u64 {
        return Err(ClipError::Stale);
    }
    Ok(opened)
}

fn decrypt(iv: &str, data: &str, key: &[u8]) -> Option<Opened> {
    let key = LessSafeKey::new(UnboundKey::new(&AES_256_GCM, key).ok()?);
    let iv: [u8; NONCE_LEN] = unb64url(iv)?.try_into().ok()?;
    let mut data = unb64url(data).filter(|d| d.len() >= TAG_BYTES)?;
    let plain = key.open_in_place(Nonce::assume_unique_for_key(iv), Aad::from(AAD), &mut data).ok()?;
    let end = plain.iter().take(MAX_HEADER).position(|&b| b == b'\n')?;
    let mut header: Header = serde_json::from_slice(&plain[..end]).ok()?;
    header.from = clean_name(&header.from);
    if header.app.len() > 32 || !header.app.bytes().all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b"./_+-".contains(&b)) {
        header.app.clear();
    }
    Some(Opened { header, text: String::from_utf8(plain[end + 1..].to_vec()).ok()? })
}

/// A device's name without characters that don't show, cut after
/// `MAX_NAME` characters (whole ones: never in the middle of one), and
/// without the spaces the cut leaves at its end.
pub fn clean_name(name: &str) -> String {
    let cut: String = name.chars().filter(|&c| !hidden(c)).take(MAX_NAME).collect();
    cut.trim_end().to_string()
}

/// Characters as people count them (Unicode code points), as the other apps do.
pub fn chars(text: &str) -> usize {
    text.chars().count()
}

const URL_ALPHABET: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";

/// Unpadded base64url, as the server and every app write binary values.
pub fn b64url(data: &[u8]) -> String {
    let mut out = String::with_capacity(data.len().div_ceil(3) * 4);
    for chunk in data.chunks(3) {
        let n = (chunk[0] as u32) << 16 | (*chunk.get(1).unwrap_or(&0) as u32) << 8 | *chunk.get(2).unwrap_or(&0) as u32;
        for i in 0..=chunk.len() {
            out.push(URL_ALPHABET[(n >> (18 - 6 * i) & 63) as usize] as char);
        }
    }
    out
}

/// Reads base64url, with or without padding.
pub fn unb64url(s: &str) -> Option<Vec<u8>> {
    let s = s.trim_end_matches('=').as_bytes();
    if s.len() % 4 == 1 {
        return None;
    }
    let mut out = Vec::with_capacity(s.len() * 3 / 4);
    let (mut acc, mut bits) = (0u32, 0);
    for &c in s {
        let v = URL_ALPHABET.iter().position(|&a| a == c)? as u32;
        acc = acc << 6 | v;
        bits += 6;
        if bits >= 8 {
            bits -= 8;
            out.push((acc >> bits) as u8);
        }
    }
    Some(out)
}

/// What the web UI's Add device window gives a new device: its server, a
/// one-time token, a one-time secret, which opens the content key that the
/// server hands out for the token, and its name, as `ccopy2-<base64url JSON>`
/// (possibly inside a link, after `#`).
#[derive(Debug, Clone, PartialEq)]
pub struct SetupCode {
    pub url: String,
    pub token: String,
    /// Opens the content key.
    pub secret: Vec<u8>,
    pub name: String,
    pub expires: SystemTime,
    /// The SHA-256 of the server's own CA certificate, if that's what it uses.
    pub ca_sha256: Option<Vec<u8>>,
}

impl SetupCode {
    pub fn parse(text: &str) -> Result<SetupCode, String> {
        let bad = || "That isn't a setup code. Copy it from the web UI's Add device window: it starts with ccopy2-".to_string();
        let s = text.trim();
        let (link, s) = s.rsplit_once('#').unwrap_or(("", s));
        let raw = s.strip_prefix("ccopy2-").ok_or_else(bad)?;
        let json = unb64url(raw).ok_or_else(bad)?;
        #[derive(Deserialize)]
        struct Payload {
            v: u32,
            u: String,
            t: String,
            k: String,
            n: String,
            e: f64,
            c: Option<String>,
        }
        let p: Payload = serde_json::from_slice(&json).map_err(|_| bad())?;
        let ca_sha256 = match &p.c {
            Some(c) => Some(unb64url(c).filter(|sum| sum.len() == 32).ok_or_else(bad)?),
            None => None,
        };
        let secret = unb64url(&p.k).filter(|k| k.len() == KEY_BYTES);
        match secret {
            Some(secret)
                if p.v == 2
                    && is_server_url(&p.u)
                    && !p.t.is_empty()
                    && p.e > 0.0
                    && p.e <= LATEST
                    && !p.n.chars().any(hidden)
                    // The Cloud's certificate is a public one.
                    && (ca_sha256.is_none() || p.u != crate::cloud::CLOUD_URL)
                    // A link to one server with a code for another: somebody put it together.
                    && (!link.to_ascii_lowercase().starts_with("https:") || link == format!("{}/join", p.u)) =>
            {
                // A longer name (from a server that still allows one) is cut, as the server does.
                Ok(SetupCode { url: p.u, token: p.t, secret, name: clean_name(&p.n), expires: time(p.e as u64), ca_sha256 })
            }
            _ => Err(bad()),
        }
    }

    /// "clips.example.com" or "192.168.1.10:8443".
    pub fn host(&self) -> &str {
        self.url.trim_start_matches("https://")
    }

    /// Time left before it lapses (zero once it has).
    pub fn left(&self, now: SystemTime) -> Duration {
        self.expires.duration_since(now).unwrap_or_default()
    }
}

/// A setup code's last second: the year 9999.
const LATEST: f64 = 253_402_300_799.0;
/// The most characters a device's name has: a longer one is cut, as the
/// server cuts it, rather than refused.
pub const MAX_NAME: usize = 24;

/// Whether `s` is a server's address exactly as a browser writes it:
/// `https://host[:port]`, in lower case, and nothing that could make it read as
/// another one. The Cloud's name (or one under it) only as the Cloud's own
/// address: any other spelling would pass for a server of your own.
fn is_server_url(s: &str) -> bool {
    s.strip_prefix("https://").is_some_and(|rest| {
        let port = rest.rsplit_once(':').map(|(_, p)| p).filter(|p| !p.contains(']'));
        crate::config::valid_authority(rest)
            && !rest.bytes().any(|b| b.is_ascii_uppercase())
            && !port.is_some_and(|p| p == "443" || p.starts_with('0'))
            && (s == crate::cloud::CLOUD_URL || !crate::cloud::is_cloud_host(rest))
    })
}

/// A character that changes how text reads without being seen.
fn hidden(c: char) -> bool {
    c.is_control()
        || matches!(c, '\u{ad}' | '\u{61c}' | '\u{200b}'..='\u{200f}' | '\u{202a}'..='\u{202e}' | '\u{2060}'..='\u{206f}' | '\u{feff}')
}

/// `secs` after 1970; one too far away to be a time is 1970.
pub fn time(secs: u64) -> SystemTime {
    UNIX_EPOCH.checked_add(Duration::from_secs(secs)).unwrap_or(UNIX_EPOCH)
}

/// "1 character", "1,204 characters".
pub fn chars_label(n: usize) -> String {
    if n == 1 {
        return "1 character".into();
    }
    thousands(n as u64) + " characters"
}

/// A clip's limit in bytes, as people think of text: "about 2,500 words" (6
/// bytes a word, rounded down to a round figure), the same in every app.
pub fn clip_words(bytes: u64) -> String {
    format!("about {} words", thousands(round_down(bytes as f64 / 6.0)))
}

/// A clip's limit with what it's like: "about 150,000 words (a whole
/// novel)", as the web app's Go Premium says it.
pub fn clip_size(bytes: u64) -> String {
    let words = round_down(bytes as f64 / 6.0);
    let pages = round_down(words as f64 / 500.0);
    let like = match pages {
        600.. => "several novels".to_string(),
        250.. => "a whole novel".to_string(),
        1 => "around 1 page".to_string(),
        2.. => format!("around {} pages", thousands(pages)),
        0 => "a few paragraphs".to_string(),
    };
    format!("about {} words ({like})", thousands(words))
}

/// The largest round figure (1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5 or 8 times a
/// power of ten) that isn't more than `n`.
fn round_down(n: f64) -> u64 {
    if n < 1.0 {
        return 0;
    }
    let mut magnitude = 1u64;
    while (magnitude * 10) as f64 <= n {
        magnitude *= 10;
    }
    [1.0, 1.5, 2.0, 2.5, 3.0, 4.0, 5.0, 6.0, 7.5, 8.0].iter().map(|f| (f * magnitude as f64) as u64).filter(|&v| v as f64 <= n).max().unwrap_or(0)
}

/// 1234567 → "1,234,567".
fn thousands(n: u64) -> String {
    let digits = n.to_string();
    let mut out = String::new();
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i).is_multiple_of(3) {
            out.push(',');
        }
        out.push(c);
    }
    out
}

/// "windows/0.3.0" → "Windows app", as the web UI words it. Empty for the web UI.
pub fn app_label(app: &str) -> String {
    match app.split('/').next().unwrap_or("") {
        "" => "web UI".into(),
        "android" => "Android app".into(),
        "ios" => "iPhone app".into(),
        "windows" => "Windows app".into(),
        "cli" => "Command line".into(),
        "macos" => "Mac app".into(),
        other => other.into(),
    }
}

/// "Just now", "2 min ago", "3 h ago", "Yesterday", "3 days ago".
pub fn ago(age: Duration) -> String {
    let s = age.as_secs();
    match s {
        0..60 => "Just now".into(),
        60..3600 => format!("{} min ago", s / 60),
        3600..86_400 => format!("{} h ago", s / 3600),
        86_400..172_800 => "Yesterday".into(),
        _ => format!("{} days ago", s / 86_400),
    }
}

/// Time left: "45 s", "8 min".
pub fn left_label(d: Duration) -> String {
    let s = d.as_secs();
    if s < 60 { format!("{s} s") } else { format!("{} min", s.div_ceil(60)) }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn vector_key() -> Vec<u8> {
        unb64url("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA").unwrap()
    }

    const TEXT: &str = "Hello, 世界 👋";
    const MINUTE: Duration = Duration::from_secs(60);

    fn header() -> Header {
        Header { at: 1_796_000_000_000, from: "Pixel 9".into(), app: "android/0.3.0".into() }
    }

    fn sent() -> SystemTime {
        UNIX_EPOCH + Duration::from_millis(header().at as u64)
    }

    #[test]
    fn decrypts_the_protocol_vector() {
        let data = "aqe-gz-d-1h_MN8vl3vllcmJ1PjTNOgdQDFkareOnaUVov9iBh6NniuP558fHRUc5SjaARiNqtgHA3yE1gc048zLfhZKv66PpYNM3-Me4Po8EkTE8i1sfogVVi6aYw";
        assert_eq!(open("AAECAwQFBgcICQoL", data, &vector_key(), sent(), MINUTE), Ok(Opened { header: header(), text: TEXT.into() }));
    }

    #[test]
    fn seals_clips_that_open_again() {
        let a = seal(TEXT, &vector_key(), &header());
        let b = seal(TEXT, &vector_key(), &header());
        assert_ne!(a.iv, b.iv, "a fresh IV every time");
        assert_eq!(a.chars, 11);
        assert_eq!(open(&a.iv, &a.data, &vector_key(), sent(), MINUTE).unwrap().text, TEXT);
        assert_eq!(open(&a.iv, &a.data, &[7; 32], sent(), MINUTE), Err(ClipError::Decrypt));
        let mut data = unb64url(&a.data).unwrap();
        data[0] ^= 1;
        assert_eq!(open(&a.iv, &b64url(&data), &vector_key(), sent(), MINUTE), Err(ClipError::Decrypt));
        assert_eq!(open("!!", &a.data, &vector_key(), sent(), MINUTE), Err(ClipError::Decrypt));
    }

    /// The server may have kept a clip: it's only opened for a while.
    #[test]
    fn old_clips_are_refused() {
        let c = seal(TEXT, &vector_key(), &header());
        let at = |now| open(&c.iv, &c.data, &vector_key(), now, MINUTE).map(|o| o.text);
        for now in [sent(), sent() + MINUTE, sent() - MINUTE] {
            assert_eq!(at(now), Ok(TEXT.into()));
        }
        let over = MINUTE + Duration::from_millis(1);
        for now in [sent() + over, sent() - over, UNIX_EPOCH] {
            assert_eq!(at(now), Err(ClipError::Stale));
        }
    }

    #[test]
    fn the_header_is_checked() {
        let try_open = |plain: &str| {
            let key = LessSafeKey::new(UnboundKey::new(&AES_256_GCM, &vector_key()).unwrap());
            let mut data = plain.as_bytes().to_vec();
            key.seal_in_place_append_tag(Nonce::assume_unique_for_key([0; 12]), Aad::from(AAD), &mut data).unwrap();
            open(&b64url(&[0; 12]), &b64url(&data), &vector_key(), UNIX_EPOCH, MINUTE)
        };
        let long = format!("{}{}", " ".repeat(300), "{\"at\":1,\"from\":\"x\",\"app\":\"\"}\nhi");
        for bad in ["hi", "\nhi", "{}\nhi", "{\"at\":\"1\",\"from\":\"x\",\"app\":\"\"}\nhi", "{\"at\":1.5,\"from\":\"x\",\"app\":\"\"}\nhi", long.as_str()] {
            assert_eq!(try_open(bad), Err(ClipError::Decrypt), "{bad}");
        }
        let got = try_open(&format!("{{\"at\":1,\"from\":\"a\\u202eb\\u0007{}\",\"app\":\"Bad App\"}}\nline 1\nline 2", "c".repeat(60))).unwrap();
        assert_eq!(got, Opened { header: Header { at: 1, from: format!("ab{}", "c".repeat(22)), app: String::new() }, text: "line 1\nline 2".into() });
    }

    /// Names are cut after 24 characters, whole ones, without the spaces the
    /// cut leaves at the end.
    #[test]
    fn names_are_cut() {
        assert_eq!(clean_name("Work laptop"), "Work laptop");
        assert_eq!(clean_name(&"x".repeat(24)), "x".repeat(24));
        assert_eq!(clean_name(&"x".repeat(41)), "x".repeat(24));
        assert_eq!(clean_name(&"é".repeat(30)), "é".repeat(24), "characters, not bytes");
        assert_eq!(clean_name(&"🖥️".repeat(20)).chars().count(), 24);
        assert_eq!(clean_name("Ana's very long laptop name here"), "Ana's very long laptop n");
        assert_eq!(clean_name("The office desktop       by the window"), "The office desktop", "spaces before the cut");
        assert_eq!(clean_name("Ana\u{202e}'s PC "), "Ana's PC");
        assert_eq!(MAX_NAME, 24);
    }

    #[test]
    fn links_are_for_their_own_server() {
        let code = code(|_| {});
        assert!(SetupCode::parse(&format!("https://clips.example.com/join#{code}")).is_ok());
        for link in ["https://crosscopypaste.com/join#", "https://clips.example.com/other#", "https://clips.example.com.evil.example/join#", "HTTPS://evil.example/join#"] {
            assert!(SetupCode::parse(&format!("{link}{code}")).is_err(), "{link}");
        }
    }

    #[test]
    fn base64url() {
        for data in [&b""[..], b"\0", b"\0\x01", b"\0\x01\x02", b"\xfb\xff\xfe\x10"] {
            assert_eq!(unb64url(&b64url(data)).unwrap(), data);
        }
        assert_eq!(b64url(&[0xfb, 0xff]), "-_8");
        assert_eq!(unb64url("AAE=").unwrap(), [0, 1]);
        assert!(unb64url("AA+E").is_none());
    }

    fn code(edit: impl FnOnce(&mut serde_json::Value)) -> String {
        let mut v = serde_json::json!({"v": 2, "u": "https://clips.example.com", "t": "tok-ABC_123", "k": "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", "n": "Work laptop", "e": 1_800_000_000});
        edit(&mut v);
        format!("ccopy2-{}", b64url(v.to_string().as_bytes()))
    }

    #[test]
    fn reads_setup_codes_and_links() {
        let c = code(|_| {});
        for text in [c.clone(), format!("  {c}\r\n"), format!("ccopy://setup#{c}"), format!("https://clips.example.com/join#{c}")] {
            let s = SetupCode::parse(&text).unwrap();
            assert_eq!(
                (s.url.as_str(), s.host(), s.token.as_str(), s.name.as_str()),
                ("https://clips.example.com", "clips.example.com", "tok-ABC_123", "Work laptop")
            );
            assert_eq!(s.secret.len(), 32);
            assert_eq!(s.expires, UNIX_EPOCH + Duration::from_secs(1_800_000_000));
        }
    }

    /// Only an address exactly as a browser writes it: the same list in every app.
    #[test]
    fn server_addresses() {
        for u in ["https://crosscopypaste.com", "https://192.168.1.10:8443", "https://tower.local:8443", "https://nas", "https://[fd00::10]:8443", "https://xn--caf-dma.example", "https://xcrosscopypaste.com", "https://crosscopypaste.com.example", "https://crosscopypaste.co", "https://mycrosscopypaste.com"] {
            assert!(is_server_url(u), "{u}");
        }
        for u in ["https://crosscopypaste.com@evil.example", "https://crosscopypaste.com\\@evil.example", "https://CrossCopyPaste.com", "https://crosscopypaste.com.", "https://crosscopypaste.com:443", "https://h:0443", "https://h:99999", "https://h:", "https://a b", "https://-h", "https://h_x", "https://h/", "https://h?x", "https://%68", "https://", "HTTPS://h", "https://h..x", "https://h\n", "https://caf\u{e9}.example", "https://crosscopypaste.com:8443", "https://www.crosscopypaste.com", "https://www.crosscopypaste.com:8443", "https://a.b.crosscopypaste.com", "https://clips.crosscopypaste.com:8443"] {
            assert!(!is_server_url(u), "{u}");
        }
    }

    /// Numbers from a code, a file or a server can't stop the app.
    #[test]
    fn numbers_out_of_range() {
        assert_eq!(time(u64::MAX), UNIX_EPOCH);
    }

    /// A code with a longer name (from a server that still allows one) works:
    /// the name is cut.
    #[test]
    fn long_names_in_setup_codes_are_cut() {
        let s = SetupCode::parse(&code(|v| v["n"] = "The long name of this office desktop".into())).unwrap();
        assert_eq!(s.name, "The long name of this of");
    }

    #[test]
    fn carries_the_servers_own_certificate() {
        assert!(SetupCode::parse(&code(|_| {})).unwrap().ca_sha256.is_none());
        let own = code(|v| v["c"] = v["k"].clone());
        assert_eq!(SetupCode::parse(&own).unwrap().ca_sha256.unwrap().len(), 32);
    }

    #[test]
    fn rejects_what_isnt_a_setup_code() {
        let bad = [
            String::new(),
            "hello".into(),
            "ccopy2-".into(),
            "ccopy2-not base64!".into(),
            code(|_| {}).replace("ccopy2-", "ccopy1-"),
            code(|v| v["v"] = 1.into()),
            code(|v| v["u"] = "http://insecure.example".into()),
            code(|v| v["u"] = "https://h/path".into()),
            code(|v| v["k"] = "c2hvcnQ".into()),
            code(|v| v["t"] = "".into()),
            code(|v| v["c"] = "c2hvcnQ".into()),
            code(|v| v["e"] = 1e30.into()),
            code(|v| v["n"] = "a\u{202e}b".into()),
            code(|v| {
                v["c"] = v["k"].clone();
                v["u"] = crate::cloud::CLOUD_URL.into();
            }),
            // Another spelling of the Cloud's address, with a certificate of its own or not.
            code(|v| v["u"] = "https://www.crosscopypaste.com".into()),
            code(|v| {
                v["c"] = v["k"].clone();
                v["u"] = "https://crosscopypaste.com:8443".into();
            }),
            code(|v| drop(v.as_object_mut().unwrap().remove("n"))),
        ];
        for text in bad {
            assert!(SetupCode::parse(&text).is_err(), "{text}");
        }
    }

    #[test]
    fn wording() {
        assert_eq!(chars_label(1), "1 character");
        assert_eq!(chars_label(87), "87 characters");
        assert_eq!(chars_label(1204), "1,204 characters");
        assert_eq!(chars_label(1_234_567), "1,234,567 characters");
        // As the other apps say a clip's limit.
        assert_eq!(clip_words(16 << 10), "about 2,500 words");
        assert_eq!(clip_words(32 << 10), "about 5,000 words");
        assert_eq!(clip_words(1 << 20), "about 150,000 words");
        assert_eq!(clip_words(16 << 20), "about 2,500,000 words");
        assert_eq!(clip_words(100), "about 15 words");
        // With what it's like, as the web app's Go Premium says it.
        assert_eq!(clip_size(1 << 20), "about 150,000 words (a whole novel)");
        assert_eq!(clip_size(16 << 10), "about 2,500 words (around 5 pages)");
        assert_eq!(clip_size(16 << 20), "about 2,500,000 words (several novels)");
        assert_eq!(clip_size(3500), "about 500 words (around 1 page)");
        assert_eq!(clip_size(600), "about 100 words (a few paragraphs)");
        assert_eq!(app_label("android/0.3.0"), "Android app");
        assert_eq!(app_label(""), "web UI");
        assert_eq!(ago(Duration::from_secs(20)), "Just now");
        assert_eq!(ago(Duration::from_secs(125)), "2 min ago");
        assert_eq!(ago(Duration::from_secs(3 * 3600)), "3 h ago");
        assert_eq!(left_label(Duration::from_secs(45)), "45 s");
        assert_eq!(left_label(Duration::from_secs(481)), "9 min");
    }
}
