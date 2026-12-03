//! The Cross Copy Paste protocol (docs/protocol.md): clips are encrypted here
//! with AES-256-GCM before they're sent, and decrypted when they arrive; a
//! setup code from the web UI gives this PC its server, token and key.

use ring::aead::{AES_256_GCM, Aad, LessSafeKey, NONCE_LEN, Nonce, UnboundKey};
use ring::rand::{SecureRandom, SystemRandom};
use serde::{Deserialize, Serialize};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

pub const KEY_BYTES: usize = 32;
const AAD: &[u8] = b"ccopy v1 clip";
const TAG_BYTES: usize = 16;

/// A clip as sent to the server; `chars` is only for the device list.
#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct Sealed {
    pub iv: String,
    pub data: String,
    pub chars: usize,
}

/// The clip was sealed with another key (the secret was changed), or damaged.
#[derive(Debug, PartialEq)]
pub struct DecryptError;

pub fn seal(text: &str, key: &[u8]) -> Sealed {
    let key = LessSafeKey::new(UnboundKey::new(&AES_256_GCM, key).expect("a 32-byte key"));
    let mut iv = [0u8; NONCE_LEN];
    SystemRandom::new().fill(&mut iv).expect("the system's random number generator");
    let mut data = text.as_bytes().to_vec();
    key.seal_in_place_append_tag(Nonce::assume_unique_for_key(iv), Aad::from(AAD), &mut data).expect("sealing");
    Sealed { iv: b64url(&iv), data: b64url(&data), chars: chars(text) }
}

pub fn open(iv: &str, data: &str, key: &[u8]) -> Result<String, DecryptError> {
    let key = LessSafeKey::new(UnboundKey::new(&AES_256_GCM, key).map_err(|_| DecryptError)?);
    let iv: [u8; NONCE_LEN] = unb64url(iv).and_then(|v| v.try_into().ok()).ok_or(DecryptError)?;
    let mut data = unb64url(data).filter(|d| d.len() >= TAG_BYTES).ok_or(DecryptError)?;
    let plain = key.open_in_place(Nonce::assume_unique_for_key(iv), Aad::from(AAD), &mut data).map_err(|_| DecryptError)?;
    String::from_utf8(plain.to_vec()).map_err(|_| DecryptError)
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
/// one-time setup token, the content key and its name, as
/// `ccopy1-<base64url JSON>` (possibly inside a link, after `#`).
#[derive(Debug, Clone, PartialEq)]
pub struct SetupCode {
    pub url: String,
    pub token: String,
    pub key: Vec<u8>,
    pub name: String,
    pub expires: SystemTime,
    /// The SHA-256 of the server's own CA certificate, if that's what it uses.
    pub ca_sha256: Option<Vec<u8>>,
}

impl SetupCode {
    pub fn parse(text: &str) -> Result<SetupCode, String> {
        let bad = || "That isn't a setup code. Copy it from the web UI's Add device window: it starts with ccopy1-".to_string();
        let mut s = text.trim();
        if let Some(i) = s.rfind('#') {
            s = &s[i + 1..];
        }
        let raw = s.strip_prefix("ccopy1-").ok_or_else(bad)?;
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
        let key = unb64url(&p.k).filter(|k| k.len() == KEY_BYTES);
        match key {
            Some(key)
                if p.v == 1
                    && is_server_url(&p.u)
                    && !p.t.is_empty()
                    && p.e > 0.0
                    && p.e <= LATEST
                    && p.n.chars().count() <= MAX_NAME
                    && !p.n.chars().any(hidden)
                    // The Cloud's certificate is a public one.
                    && (ca_sha256.is_none() || p.u != crate::cloud::CLOUD_URL) =>
            {
                Ok(SetupCode { url: p.u, token: p.t, key, name: p.n, expires: time(p.e as u64), ca_sha256 })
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
const MAX_NAME: usize = 40;

/// Whether `s` is a server's address exactly as a browser writes it:
/// `https://host[:port]`, in lower case, and nothing that could make it read as
/// another one.
fn is_server_url(s: &str) -> bool {
    s.strip_prefix("https://").is_some_and(|rest| {
        let port = rest.rsplit_once(':').map(|(_, p)| p).filter(|p| !p.contains(']'));
        crate::config::valid_authority(rest)
            && !rest.bytes().any(|b| b.is_ascii_uppercase())
            && !port.is_some_and(|p| p == "443" || p.starts_with('0'))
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

/// How long ago a clip was sent, from the server's `age`: nothing that isn't a
/// time, and at most ten years.
pub fn age(secs: f64) -> Duration {
    Duration::try_from_secs_f64(secs).unwrap_or_default().min(Duration::from_secs(10 * 365 * 86_400))
}

/// "1 character", "1,204 characters".
pub fn chars_label(n: usize) -> String {
    if n == 1 {
        return "1 character".into();
    }
    let digits = n.to_string();
    let mut out = String::new();
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i).is_multiple_of(3) {
            out.push(',');
        }
        out.push(c);
    }
    out + " characters"
}

/// "windows/0.2.0" → "Windows app", as the web UI words it. Empty for the web UI.
pub fn app_label(app: &str) -> String {
    match app.split('/').next().unwrap_or("") {
        "" => "web UI".into(),
        "android" => "Android app".into(),
        "ios" => "iPhone app".into(),
        "windows" => "Windows app".into(),
        "ccopy" | "linux" => "Linux app".into(),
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

    #[test]
    fn decrypts_the_protocol_vector() {
        assert_eq!(open("AAECAwQFBgcICQoL", "WeCzm3KL6ov-kAiKK2slOmgyniQACCDvJXfkxio2yWov9A", &vector_key()).unwrap(), "Hello, 世界 👋");
    }

    #[test]
    fn seals_clips_that_open_again() {
        let key = vector_key();
        let a = seal("Hello, 世界 👋", &key);
        let b = seal("Hello, 世界 👋", &key);
        assert_ne!(a.iv, b.iv, "a fresh IV every time");
        assert_eq!(unb64url(&a.iv).unwrap().len(), 12);
        assert_eq!(a.chars, 11);
        assert_eq!(open(&a.iv, &a.data, &key).unwrap(), "Hello, 世界 👋");
        assert_eq!(open(&a.iv, &a.data, &[7; 32]), Err(DecryptError));
        let mut tampered = unb64url(&a.data).unwrap();
        tampered[0] ^= 1;
        assert_eq!(open(&a.iv, &b64url(&tampered), &key), Err(DecryptError));
        assert_eq!(open("!!", &a.data, &key), Err(DecryptError));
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
        let mut v = serde_json::json!({"v": 1, "u": "https://clips.example.com", "t": "tok-ABC_123", "k": "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", "n": "Work laptop", "e": 1_800_000_000});
        edit(&mut v);
        format!("ccopy1-{}", b64url(v.to_string().as_bytes()))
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
            assert_eq!(s.key.len(), 32);
            assert_eq!(s.expires, UNIX_EPOCH + Duration::from_secs(1_800_000_000));
        }
    }

    /// Only an address exactly as a browser writes it: the same list in every app.
    #[test]
    fn server_addresses() {
        for u in ["https://crosscopypaste.com", "https://192.168.1.10:8443", "https://tower.local:8443", "https://nas", "https://[fd00::10]:8443", "https://xn--caf-dma.example"] {
            assert!(is_server_url(u), "{u}");
        }
        for u in ["https://crosscopypaste.com@evil.example", "https://crosscopypaste.com\\@evil.example", "https://CrossCopyPaste.com", "https://crosscopypaste.com.", "https://crosscopypaste.com:443", "https://h:0443", "https://h:99999", "https://h:", "https://a b", "https://-h", "https://h_x", "https://h/", "https://h?x", "https://%68", "https://", "HTTPS://h", "https://h..x", "https://h\n", "https://caf\u{e9}.example"] {
            assert!(!is_server_url(u), "{u}");
        }
    }

    /// Numbers from a code, a file or a server can't stop the app.
    #[test]
    fn numbers_out_of_range() {
        assert_eq!(time(u64::MAX), UNIX_EPOCH);
        assert_eq!(age(f64::NAN), Duration::ZERO);
        assert_eq!(age(-1.0), Duration::ZERO);
        assert_eq!(age(1e300), Duration::ZERO);
        assert!(SystemTime::now().checked_sub(age(1e12)).is_some());
        assert_eq!(age(120.0), Duration::from_secs(120));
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
            "ccopy1-".into(),
            "ccopy1-not base64!".into(),
            code(|_| {}).replace("ccopy1-", "ccopy2-"),
            code(|v| v["v"] = 2.into()),
            code(|v| v["u"] = "http://insecure.example".into()),
            code(|v| v["u"] = "https://h/path".into()),
            code(|v| v["k"] = "c2hvcnQ".into()),
            code(|v| v["t"] = "".into()),
            code(|v| v["c"] = "c2hvcnQ".into()),
            code(|v| v["e"] = 1e30.into()),
            code(|v| v["n"] = "x".repeat(41).into()),
            code(|v| v["n"] = "a\u{202e}b".into()),
            code(|v| {
                v["c"] = v["k"].clone();
                v["u"] = crate::cloud::CLOUD_URL.into();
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
        assert_eq!(app_label("android/0.2.0"), "Android app");
        assert_eq!(app_label(""), "web UI");
        assert_eq!(ago(Duration::from_secs(20)), "Just now");
        assert_eq!(ago(Duration::from_secs(125)), "2 min ago");
        assert_eq!(ago(Duration::from_secs(3 * 3600)), "3 h ago");
        assert_eq!(left_label(Duration::from_secs(45)), "45 s");
        assert_eq!(left_label(Duration::from_secs(481)), "9 min");
    }
}
