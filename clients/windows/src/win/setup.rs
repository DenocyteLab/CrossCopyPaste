//! Locating, creating, loading and saving config.ini (and state.ini, the last
//! clip and the last update notice).

use super::{dpapi, util};
use crate::client::Client;
use crate::cloud::KeptPasskey;
use crate::config::{self, Secret, Settings};
use crate::proto;
use ring::rand::{SecureRandom, SystemRandom};
use std::fs;
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};

pub struct Loaded {
    pub settings: Settings,
    /// None until this PC is set up.
    pub client: Option<Client>,
    pub warnings: Vec<String>,
}

/// `config.ini` next to the exe (portable mode) if present, else
/// %LOCALAPPDATA%\CrossCopyPaste. Not %APPDATA%, which a roaming profile
/// copies to other PCs: this PC's sign-in, and what says which PC it is
/// (`install.key`), stay on it. Never the current folder: settings planted
/// there would be used.
pub fn config_dir() -> Result<PathBuf, String> {
    let exe = util::exe_path();
    if let Some(dir) = exe.parent()
        && dir.join(config::FILE_NAME).is_file()
    {
        return Ok(dir.to_path_buf());
    }
    match std::env::var_os("LOCALAPPDATA").map(PathBuf::from) {
        Some(local) if local.is_absolute() => Ok(local.join(util::APP_NAME)),
        _ => Err("%LOCALAPPDATA% isn't set".into()),
    }
}

/// Writes the commented template if there is no config yet. Returns true if it did.
pub fn ensure_template(dir: &Path) -> std::io::Result<bool> {
    let path = dir.join(config::FILE_NAME);
    if path.exists() {
        return Ok(false);
    }
    fs::create_dir_all(dir)?;
    fs::write(&path, config::TEMPLATE.replace('\n', "\r\n"))?;
    Ok(true)
}

/// Reads config.ini, encrypting a plain-text token or key in place, and
/// builds a client if this PC is set up.
pub fn load(dir: &Path) -> Result<Loaded, String> {
    let path = dir.join(config::FILE_NAME);
    let mut text = fs::read_to_string(&path).map_err(|e| format!("Couldn't read {}: {e}", path.display()))?;
    let settings = config::parse(&text, dir).map_err(|errs| errs.join("\n"))?;
    let mut warnings = settings.warnings.clone();
    let Some(server) = &settings.server else {
        return Ok(Loaded { settings, client: None, warnings });
    };
    let token = reveal(&path, &mut text, "token", &server.token, &mut warnings)?;
    let key = reveal(&path, &mut text, "key", &server.key, &mut warnings)?;
    let key = proto::unb64url(&key).filter(|k| k.len() == proto::KEY_BYTES).ok_or("Its saved sign-in is damaged. Set this PC up again.")?;
    let ca = match &server.ca_file {
        Some(p) => Some(fs::read(p).map_err(|_| format!("The server's certificate file is missing ({}). Set this PC up again.", p.display()))?),
        None => None,
    };
    let client = Client::new(&server.url, &token, &key, ca.as_deref()).map_err(|e| e.message)?;
    Ok(Loaded { settings, client: Some(client), warnings })
}

/// A secret's value; a plain one is encrypted in config.ini on the way.
fn reveal(path: &Path, text: &mut String, name: &str, secret: &Secret, warnings: &mut Vec<String>) -> Result<String, String> {
    match secret {
        Secret::Plain(value) => {
            match protect(value).map(|b64| config::replace_with_protected(text, name, &b64)) {
                Ok(updated) => match write_file(path, updated.as_bytes()) {
                    Ok(()) => *text = updated,
                    Err(e) => warnings.push(format!("Couldn't save the encrypted {name} ({e}). It stays in plain text in config.ini.")),
                },
                Err(e) => warnings.push(format!("{e} The {name} stays in plain text in config.ini.")),
            }
            Ok(value.clone())
        }
        Secret::Protected(blob) => {
            String::from_utf8(dpapi::unprotect(blob)?).map_err(|_| "Its saved sign-in is damaged. Set this PC up again.".to_string())
        }
    }
}

/// DPAPI-encrypts a secret for config.ini, checking it decrypts again.
fn protect(value: &str) -> Result<String, String> {
    let blob = dpapi::protect(value.as_bytes())?;
    if dpapi::unprotect(&blob)? != value.as_bytes() {
        return Err("Encryption didn't round-trip.".into());
    }
    Ok(crate::b64::encode(&blob))
}

/// Saves a completed setup: the server, this PC's own token and the content
/// key (both DPAPI-encrypted), and the server's own CA if it needs one.
/// Leaves every other setting as it was.
pub fn save_setup(dir: &Path, url: &str, token: &str, key: &[u8], ca_pem: Option<&[u8]>) -> Result<(), String> {
    let path = dir.join(config::FILE_NAME);
    let text = fs::read_to_string(&path).unwrap_or_else(|_| config::TEMPLATE.replace('\n', "\r\n"));
    let mut text = config::remove_values(&text, &["token", "key"]);
    if let Some(pem) = ca_pem {
        write_file(&dir.join("ca.crt"), pem).map_err(|e| format!("Couldn't save the server's certificate: {e}"))?;
    }
    for (k, v) in [
        ("server_url", url.to_string()),
        ("token_protected", protect(token)?),
        ("key_protected", protect(&proto::b64url(key))?),
        ("ca_file", if ca_pem.is_some() { "ca.crt".into() } else { String::new() }),
    ] {
        text = config::set_value(&text, k, &v);
    }
    write_file(&path, text.as_bytes()).map_err(|e| format!("Couldn't save {}: {e}", path.display()))
}

/// Forgets this PC's setup (signed out, or the account deleted): the server,
/// its token and key, and the server's own certificate. Every other setting
/// stays.
pub fn forget_setup(dir: &Path) -> Result<(), String> {
    let path = dir.join(config::FILE_NAME);
    let text = fs::read_to_string(&path).map_err(|e| format!("Couldn't read {}: {e}", path.display()))?;
    let mut text = config::remove_values(&text, &["token", "key"]);
    for k in ["server_url", "token_protected", "key_protected", "ca_file"] {
        text = config::set_value(&text, k, "");
    }
    let _ = fs::remove_file(dir.join("ca.crt"));
    write_file(&path, text.as_bytes()).map_err(|e| format!("Couldn't save {}: {e}", path.display()))
}

/// What this PC keeps for passkeys that can't unlock by themselves
/// (`KeptPasskey`), DPAPI-encrypted. It stays after signing out, when the
/// passkey alone signs in again.
const PASSKEYS_FILE: &str = "passkeys.json";

fn passkeys(dir: &Path) -> serde_json::Map<String, serde_json::Value> {
    fs::read(dir.join(PASSKEYS_FILE)).ok().and_then(|b| serde_json::from_slice(&b).ok()).unwrap_or_default()
}

pub fn kept_passkey(dir: &Path, credential_id: &str) -> Option<KeptPasskey> {
    let all = passkeys(dir);
    let k = all.get(credential_id)?;
    let key = dpapi::unprotect(&crate::b64::decode(k["key"].as_str()?)?).ok()?;
    (key.len() == proto::KEY_BYTES).then(|| KeptPasskey { pc: k["pc"].as_str().unwrap_or_default().to_string(), key })
}

pub fn keep_passkey(dir: &Path, credential_id: &str, kept: &KeptPasskey) -> Result<(), String> {
    let mut all = passkeys(dir);
    let key = crate::b64::encode(&dpapi::protect(&kept.key)?);
    all.insert(credential_id.to_string(), serde_json::json!({ "pc": kept.pc, "key": key }));
    let bytes = serde_json::to_vec_pretty(&all).expect("JSON");
    write_file(&dir.join(PASSKEYS_FILE), &bytes).map_err(|e| format!("Couldn't save {PASSKEYS_FILE}: {e}"))
}

/// A passkey was removed from the account: what this PC kept for it goes too.
pub fn forget_passkey(dir: &Path, credential_id: &str) {
    let mut all = passkeys(dir);
    if all.remove(credential_id).is_some() {
        let _ = write_file(&dir.join(PASSKEYS_FILE), &serde_json::to_vec_pretty(&all).expect("JSON"));
    }
}

/// The password was changed: the server forgot the content key it kept
/// wrapped for these passkeys, so what this PC kept opens nothing now.
pub fn forget_passkeys(dir: &Path) {
    let _ = fs::remove_file(dir.join(PASSKEYS_FILE));
}

/// What this PC claims setup codes with (`client::claim_value`): 32 random
/// bytes made the first time, DPAPI-encrypted. Kept, so claiming again after a
/// lost answer sends the same, even after a restart; it stays after signing
/// out, like `PASSKEYS_FILE`. If it can't be kept, a new one each time, which
/// only means that claiming again needs a new setup code.
const CLAIM_KEY_FILE: &str = "claim.key";

pub fn claim_key(dir: &Path) -> Vec<u8> {
    kept_random(dir, CLAIM_KEY_FILE)
}

/// What says which PC this is (`client::install_value`), when it signs in or
/// claims a setup code, so that the account gives it its old place back
/// instead of another one: 32 random bytes made the first time,
/// DPAPI-encrypted. Like `CLAIM_KEY_FILE`, it stays after signing out, and
/// when the app is installed again with its settings kept.
const INSTALL_FILE: &str = "install.key";

pub fn install_key(dir: &Path) -> Vec<u8> {
    kept_random(dir, INSTALL_FILE)
}

/// 32 random bytes kept in `name`, DPAPI-encrypted, made the first time; new
/// ones each time if they can't be kept.
fn kept_random(dir: &Path, name: &str) -> Vec<u8> {
    let path = dir.join(name);
    let kept = fs::read_to_string(&path).ok().and_then(|t| crate::b64::decode(t.trim())).and_then(|blob| dpapi::unprotect(&blob).ok());
    if let Some(bytes) = kept.filter(|b| b.len() == 32) {
        return bytes;
    }
    let mut bytes = vec![0u8; 32];
    SystemRandom::new().fill(&mut bytes).expect("the system's random number generator");
    if let Ok(blob) = dpapi::protect(&bytes) {
        let _ = fs::create_dir_all(dir).and_then(|()| write_file(&path, crate::b64::encode(&blob).as_bytes()));
    }
    bytes
}

/// Changes one setting in config.ini, leaving the rest of the file as it is.
pub fn set_setting(dir: &Path, key: &str, value: &str) -> Result<(), String> {
    let path = dir.join(config::FILE_NAME);
    let text = fs::read_to_string(&path).map_err(|e| format!("Couldn't read {}: {e}", path.display()))?;
    write_file(&path, config::set_value(&text, key, value).as_bytes()).map_err(|e| format!("Couldn't save {}: {e}", path.display()))
}

/// Writes a file in one step (write a temporary file, then rename it over).
pub fn write_file(path: &Path, bytes: &[u8]) -> std::io::Result<()> {
    let name = path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
    let tmp = path.with_file_name(format!("{name}.tmp"));
    fs::write(&tmp, bytes).and_then(|()| fs::rename(&tmp, path)).inspect_err(|_| {
        let _ = fs::remove_file(&tmp);
    })
}

/// The last clip this PC sent or received, for the window. Never the text.
#[derive(Debug, Clone, PartialEq)]
pub struct LastClip {
    pub sent: bool,
    /// The sender (received clips).
    pub from: String,
    /// The sender's app, like "android/0.3.0" (received clips).
    pub app: String,
    pub chars: usize,
    pub at: SystemTime,
}

const STATE_FILE: &str = "state.ini";

pub fn load_last(dir: &Path) -> Option<LastClip> {
    let v = config::values(&fs::read_to_string(dir.join(STATE_FILE)).ok()?);
    Some(LastClip {
        sent: v.get("last_sent")? == "true",
        from: v.get("last_from").cloned().unwrap_or_default(),
        app: v.get("last_app").cloned().unwrap_or_default(),
        chars: v.get("last_chars")?.parse().ok()?,
        at: proto::time(v.get("last_at")?.parse().ok()?),
    })
}

pub fn save_last(dir: &Path, last: &LastClip) {
    let at = last.at.duration_since(UNIX_EPOCH).unwrap_or_default().as_secs();
    let clean = |s: &str| s.replace(['\r', '\n'], " ");
    save_state(
        dir,
        &[
            ("last_sent", last.sent.to_string()),
            ("last_from", clean(&last.from)),
            ("last_app", clean(&last.app)),
            ("last_chars", last.chars.to_string()),
            ("last_at", at.to_string()),
        ],
    );
}

/// The last version an update notice was shown for, so it's shown once per
/// version, even across restarts ("" if none yet).
pub fn update_notified(dir: &Path) -> String {
    let text = fs::read_to_string(dir.join(STATE_FILE)).unwrap_or_default();
    config::values(&text).remove("update_notified").unwrap_or_default()
}

pub fn save_update_notified(dir: &Path, version: &str) {
    save_state(dir, &[("update_notified", version.replace(['\r', '\n'], ""))]);
}

/// The server's last answer to which version is the newest: when (so a
/// restart doesn't ask again sooner than 6 hours after, crate::update::Asking),
/// the version it named ("" for none), so the update stays known meanwhile,
/// and which server answered: another server's answer isn't kept.
pub fn update_answer(dir: &Path) -> (Option<SystemTime>, String, String) {
    let mut v = config::values(&fs::read_to_string(dir.join(STATE_FILE)).unwrap_or_default());
    let at = v.get("update_answered").and_then(|t| t.parse().ok()).map(proto::time);
    (at, v.remove("update_newest").unwrap_or_default(), v.remove("update_server").unwrap_or_default())
}

pub fn save_update_answer(dir: &Path, at: SystemTime, newest: &str, server: &str) {
    let clean = |s: &str| s.replace(['\r', '\n'], "");
    save_state(
        dir,
        &[
            ("update_answered", at.duration_since(UNIX_EPOCH).unwrap_or_default().as_secs().to_string()),
            ("update_newest", clean(newest)),
            ("update_server", clean(server)),
        ],
    );
}

/// Changes values in state.ini, keeping the others.
fn save_state(dir: &Path, values: &[(&str, String)]) {
    let path = dir.join(STATE_FILE);
    let mut text = fs::read_to_string(&path)
        .unwrap_or_else(|_| "; Cross Copy Paste: the last clip, for the window (never its text), and the last update it told you about.\r\n".into());
    for (key, value) in values {
        text = config::set_value(&text, key, value);
    }
    let _ = write_file(&path, text.as_bytes());
}
