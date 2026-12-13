//! HTTPS client for a Cross Copy Paste server, as one device: its own token,
//! and the key clips are encrypted with before they leave.

use crate::cloud::{Account, CLOUD_URL, EmailChange, Limits};
use crate::proto::{self, ClipError, Header, Sealed};
use serde::Deserialize;
use std::fmt;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use ureq::tls::{Certificate, RootCerts, TlsConfig};

/// Largest answer we read: the largest clip a server accepts, encrypted.
const MAX_RESPONSE: u64 = 32 << 20;
/// The largest clip any server takes (a server of your own's CCOPY_MAX_BYTES
/// can't be set higher): what a clip is held to before the server has said.
pub const MAX_CLIP: u64 = 16 << 20;

/// The most bytes of text a clip may have: `known`, the plan's `clipBytes`
/// from GET /device (0 until the server has said), within `MAX_CLIP`.
pub fn max_clip(known: u64) -> u64 {
    if known == 0 { MAX_CLIP } else { known.min(MAX_CLIP) }
}

/// What went wrong, so the window can say what to do about it.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum ErrorKind {
    /// No connection to the server.
    Unreachable,
    /// This PC was revoked in the web UI, or the secret was changed.
    Removed,
    /// The server's certificate isn't trusted (its own CA, used directly).
    Untrusted,
    /// A clip was encrypted with a different secret.
    Decrypt,
    /// The account is suspended (the Cloud): nothing works until it's lifted.
    Suspended,
    /// The server needs a newer version of this app.
    TooOld,
    /// What was typed was refused (an address that can't receive email, a
    /// promo code that isn't right): the Account page marks the field.
    Invalid,
    Other,
}

/// Where the apps are downloaded, for updating one that's too old.
pub const DOWNLOAD_PAGE: &str = "https://crosscopypaste.com/download";

/// A 426 answer: the server needs a newer version of this app, `min` or newer
/// if it says (docs/protocol.md, Apps too old for the server).
pub(crate) fn too_old(data: &[u8]) -> Error {
    #[derive(Deserialize)]
    struct TooOld {
        #[serde(default)]
        min: String,
    }
    let min = serde_json::from_slice::<TooOld>(data).map(|t| t.min).unwrap_or_default();
    let needs = if min.is_empty() { String::new() } else { format!(", which needs {min} or newer") };
    Error::new(ErrorKind::TooOld, format!("This version is too old for the server{needs}. Update it to keep sending and receiving."))
}

#[derive(Debug, Clone, PartialEq)]
pub struct Error {
    pub kind: ErrorKind,
    pub message: String,
}

impl Error {
    pub fn new(kind: ErrorKind, message: impl Into<String>) -> Error {
        Error { kind, message: message.into() }
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        f.write_str(&self.message)
    }
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
pub struct Device {
    pub id: String,
    pub name: String,
    /// "local" when this PC reaches its own server directly on the home network,
    /// "web" through a public address; empty on the Cloud.
    #[serde(default)]
    pub via: String,
    // On Cross Copy Paste Cloud: the account.
    #[serde(default)]
    pub email: String,
    #[serde(default)]
    pub plan: String,
    #[serde(default)]
    pub limits: Limits,
    #[serde(default, rename = "deviceCount")]
    pub device_count: u32,
    #[serde(default)]
    pub premium: Option<Limits>,
    /// Whether the account's apps send problem reports (reports.rs).
    #[serde(default = "yes")]
    pub reports: bool,
    // For the Account page (the Cloud): times as RFC 3339.
    #[serde(default, rename = "passwordChanged")]
    pub password_changed: String,
    #[serde(default, rename = "emailChange")]
    pub email_change: Option<EmailChangeJson>,
    #[serde(default, rename = "emailChangeAfter")]
    pub email_change_after: String,
    #[serde(default)]
    pub price: String,
    #[serde(default)]
    pub passkeys: bool,
}

/// A change of address waiting for its link, as GET /device says it.
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
pub struct EmailChangeJson {
    #[serde(default)]
    pub email: String,
    #[serde(default)]
    pub expires: String,
}

impl Device {
    /// The Cloud account, if this is the Cloud.
    pub fn account(&self) -> Option<Account> {
        (!self.email.is_empty()).then(|| Account {
            email: self.email.clone(),
            plan: self.plan.clone(),
            limits: self.limits,
            device_count: self.device_count,
            premium: self.premium,
            password_changed: crate::account::parse_time(&self.password_changed),
            email_change: self
                .email_change
                .as_ref()
                .filter(|c| !c.email.is_empty())
                .map(|c| EmailChange { email: c.email.clone(), expires: crate::account::parse_time(&c.expires) }),
            email_change_after: crate::account::parse_time(&self.email_change_after),
            price: self.price.clone(),
            passkeys: self.passkeys,
        })
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct Received {
    pub text: String,
    /// The sender's name; "Web browser" for the web UI.
    pub from: String,
    /// The sender's app, like "android/0.3.0"; empty for the web UI.
    pub from_app: String,
    /// When it was sent, by the sender's clock.
    pub at: SystemTime,
}

/// Sent as X-Ccopy-App, for the web UI's device list, and with clips.
const APP: &str = concat!("windows/", env!("CARGO_PKG_VERSION"));

/// In tests, a stand-in for the server: (method, path, token, body) → (status,
/// body). The Cloud's answers can then be checked without the Cloud.
#[cfg(test)]
pub type Fake = std::sync::Arc<dyn Fn(&str, &str, &str, &[u8]) -> (u16, Vec<u8>) + Send + Sync>;

#[derive(Clone)]
pub struct Client {
    agent: ureq::Agent,
    /// For sending and receiving a clip, which may take longer: 30 seconds.
    clip_agent: ureq::Agent,
    base: String,
    host: String,
    token: String,
    key: Vec<u8>,
    #[cfg(test)]
    fake: Option<Fake>,
}

/// What this app claims a setup code with: HMAC-SHA256 of the setup token,
/// keyed with 32 random bytes this installation made once and keeps. It comes
/// out the same each time, so claiming again after a lost answer works, even
/// after a restart; somebody who copied the code can't make it, so the server
/// turns this PC away (409) instead of nobody noticing (docs/protocol.md, Devices).
pub fn claim_value(app_key: &[u8], setup_token: &str) -> String {
    let key = ring::hmac::Key::new(ring::hmac::HMAC_SHA256, app_key);
    proto::b64url(ring::hmac::sign(&key, setup_token.as_bytes()).as_ref())
}

/// Which PC this is, to the server at `server_url` (docs/protocol.md, "Apps
/// sign in as a device"): HMAC-SHA256 of its address, keyed with 32 random
/// bytes this installation made once and keeps (`setup::install_key`). The
/// same each time, so the account gives this PC its old place back instead of
/// another one; different for each server, so two servers can't tell they
/// have the same PC.
pub fn install_value(install_key: &[u8], server_url: &str) -> Vec<u8> {
    let key = ring::hmac::Key::new(ring::hmac::HMAC_SHA256, install_key);
    ring::hmac::sign(&key, server_url.as_bytes()).as_ref().to_vec()
}

impl Client {
    /// `server_url` is `https://host[:port]`. Without `ca_pem` it trusts
    /// Windows' certificate store (a Cloudflare Tunnel, say); with it, only
    /// the server's own CA (using the server directly on your network).
    pub fn new(server_url: &str, token: &str, key: &[u8], ca_pem: Option<&[u8]>) -> Result<Client, Error> {
        let roots = match ca_pem {
            Some(pem) => RootCerts::new_with_certs(&[Certificate::from_pem(pem)
                .map_err(|_| Error::new(ErrorKind::Other, "The server's certificate file is damaged. Set this PC up again."))?]),
            None => RootCerts::PlatformVerifier,
        };
        // Every request is small and answered at once: 8 seconds to connect,
        // 15 in all (30 to send or receive a clip), then the server counts
        // as out of reach.
        let tls = TlsConfig::builder().root_certs(roots).build();
        let agent = |whole: u64| {
            ureq::Agent::new_with_config(
                ureq::Agent::config_builder()
                    .tls_config(tls.clone())
                    .https_only(true)
                    .http_status_as_error(false)
                    .proxy(None)
                    .max_redirects(0)
                    .timeout_connect(Some(Duration::from_secs(8)))
                    .timeout_global(Some(Duration::from_secs(whole)))
                    .user_agent(concat!("CrossCopyPaste-Windows/", env!("CARGO_PKG_VERSION")))
                    .build(),
            )
        };
        let base = server_url.trim_end_matches('/').to_string();
        let host = base.strip_prefix("https://").unwrap_or(&base).to_string();
        Ok(Client {
            agent: agent(15),
            clip_agent: agent(30),
            base,
            host,
            token: token.into(),
            key: key.to_vec(),
            #[cfg(test)]
            fake: None,
        })
    }

    /// A client whose server is `fake`.
    #[cfg(test)]
    pub fn faked(server_url: &str, token: &str, fake: Fake) -> Client {
        Client { fake: Some(fake), ..Client::new(server_url, token, &[0; proto::KEY_BYTES], None).unwrap() }
    }

    /// The same server, as the device with `token`: a Cloud sign-in that goes
    /// on as the device it just made (`CloudApi::unlock`).
    pub fn with_token(&self, token: &str) -> Client {
        Client { token: token.into(), ..self.clone() }
    }

    /// Swaps the setup code's one-time token (this client's) for this PC's own,
    /// and the content key, wrapped with the setup code's secret. Once the PC has
    /// used its own token, the setup code is dead. `app_key` is what this PC
    /// claims codes with (`claim_value`); `install_key` says which PC it is
    /// (`install_value`), so a place it had on the account goes.
    pub fn claim(&self, app_key: &[u8], install_key: &[u8]) -> Result<(Device, String, Vec<u8>), Error> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Claimed {
            id: String,
            name: String,
            token: String,
            wrapped_key: String,
        }
        let body = serde_json::to_vec(&serde_json::json!({ "claim": claim_value(app_key, &self.token), "install": proto::b64url(&install_value(install_key, &self.base)) })).expect("JSON");
        let c: Claimed = json(self.call("POST", "/device/claim", Some(body))?)?;
        if c.token.is_empty() {
            return Err(Error::new(ErrorKind::Other, "The server didn't give this PC a token."));
        }
        let wrapped = proto::unb64url(&c.wrapped_key).unwrap_or_default();
        Ok((Device { id: c.id, name: c.name, ..Device::default() }, c.token, wrapped))
    }

    /// This PC's id and name; also checks the connection and that it's still allowed in.
    pub fn device(&self) -> Result<Device, Error> {
        json(self.call("GET", "/device", None)?)
    }

    /// Renames this PC; returns the name the server keeps (tidied up).
    pub fn rename(&self, name: &str) -> Result<Device, Error> {
        let body = serde_json::to_vec(&serde_json::json!({ "name": name })).expect("JSON");
        json(self.call("PATCH", "/device", Some(body))?)
    }

    /// Encrypts `text` and sends it. `name` is this PC's, which it says it's from.
    pub fn send(&self, text: &str, name: &str) -> Result<Sealed, Error> {
        let at = SystemTime::now().duration_since(UNIX_EPOCH).unwrap_or_default().as_millis() as i64;
        let header = Header { at, from: proto::clean_name(name), app: APP.into() };
        let sealed = proto::seal(text, &self.key, &header);
        self.call("PUT", "/clip", Some(serde_json::to_vec(&sealed).expect("JSON")))?;
        Ok(sealed)
    }

    /// Tells the server what kind of problem happened here (reports.rs):
    /// never what was copied.
    pub fn report(&self, kind: &str, system: &str) -> Result<(), Error> {
        let body = serde_json::to_vec(&serde_json::json!({ "kind": kind, "os": system })).expect("JSON");
        self.call("POST", "/device/report", Some(body)).map(drop)
    }

    /// Fetches and decrypts the waiting clip; None if nothing is waiting.
    pub fn receive(&self) -> Result<Option<Received>, Error> {
        #[derive(Deserialize)]
        struct Clip {
            iv: String,
            data: String,
        }
        let Some(body) = self.call("GET", "/clip", None)? else { return Ok(None) };
        let c: Clip = json(Some(body))?;
        // Clips wait a day at most, on the Cloud or a server of your own. The
        // rest is for clocks that are off.
        let max_age = Duration::from_secs(25 * 3600);
        let now = SystemTime::now();
        let proto::Opened { header, text } = match proto::open(&c.iv, &c.data, &self.key, now, max_age) {
            Ok(opened) => opened,
            Err(e) => {
                // A clock that's off isn't a problem to report: a clip that won't open is.
                if e == ClipError::Decrypt {
                    crate::reports::send(self, "decrypt-failed");
                }
                return Err(self.clip_error(e));
            }
        };
        let at = UNIX_EPOCH + Duration::from_millis(header.at.max(0) as u64);
        Ok(Some(Received { text, from: header.from, from_app: header.app, at: at.min(now) }))
    }

    /// This app's newest version, as the server's GET /api/status says it
    /// ("apps": docs/protocol.md, Update notices); None if it says none. An
    /// error if it didn't answer with its status. Asked without this PC's
    /// token, which the status doesn't need.
    pub fn newest_version(&self) -> Result<Option<String>, Error> {
        let (status, body) = self.with_token("").request("GET", "/api/status", None)?;
        match crate::update::newest_in_status(&body, "windows") {
            Some(newest) if status == 200 => Ok(newest),
            _ => Err(Error::new(ErrorKind::Other, "The server's status wasn't what this app expects.")),
        }
    }

    /// Deletes the clip from the server.
    pub fn clear(&self) -> Result<(), Error> {
        self.call("DELETE", "/clip", None).map(drop)
    }

    /// Removes this PC: signing out of the Cloud, which frees its place on the plan.
    pub fn sign_out(&self) -> Result<(), Error> {
        self.call("DELETE", "/device", None).map(drop)
    }

    /// Has the server keep the content key wrapped for a passkey used on this PC (`cloud::KeptPasskey`).
    pub fn remember_passkey(&self, credential_id: &str, pc: &str, wrapped: &[u8]) -> Result<(), Error> {
        let body = serde_json::json!({ "credentialId": credential_id, "browser": pc, "wrappedKey": proto::b64url(wrapped) });
        self.call("POST", "/device/passkey", Some(serde_json::to_vec(&body).expect("JSON"))).map(drop)
    }

    /// The key clips are encrypted with: a new password or passkey wraps it.
    pub fn content_key(&self) -> &[u8] {
        &self.key
    }

    /// Cross Copy Paste Cloud, rather than your own server.
    pub fn is_cloud(&self) -> bool {
        self.base == CLOUD_URL
    }

    /// Whether `text`, as sent, fits in the plan (`max_clip`): checked before
    /// it's encrypted, so a clip that's too long never leaves.
    pub fn fits(&self, text: &str, known: u64) -> Result<(), Error> {
        let limit = max_clip(known);
        if text.len() as u64 <= limit { Ok(()) } else { Err(self.too_large(limit)) }
    }

    /// A clip over `limit` bytes, as every app says it.
    pub fn too_large(&self, limit: u64) -> Error {
        let whose = if self.is_cloud() { "plan" } else { "server" };
        Error::new(ErrorKind::Other, format!("This clip is too long for your {whose}, which takes clips of up to {}.", proto::clip_words(limit)))
    }

    /// Why a clip wasn't opened.
    fn clip_error(&self, e: ClipError) -> Error {
        let message = match e {
            ClipError::Decrypt if self.is_cloud() => {
                "The clip couldn't be decrypted: it was sent with a different key. If your password was reset, sign in again on the device that sent it."
            }
            ClipError::Decrypt => "The clip couldn't be decrypted: it was sent with a different secret. If you changed the secret, set the device that sent it up again.",
            ClipError::Stale => "The clip was too old, so it wasn't used. If you just sent it, check the date and time on both devices.",
        };
        Error::new(ErrorKind::Decrypt, message)
    }

    /// Sends a request; its status and body, whatever the status. Without a
    /// token (the Cloud's sign-in), no Authorization is sent.
    pub fn request(&self, method: &str, path: &str, body: Option<Vec<u8>>) -> Result<(u16, Vec<u8>), Error> {
        #[cfg(test)]
        if let Some(fake) = &self.fake {
            return Ok(fake(method, path, &self.token, &body.unwrap_or_default()));
        }
        let url = format!("{}{path}", self.base);
        let auth = format!("Bearer {}", self.token);
        let authed = !self.token.is_empty();
        let agent = if path.starts_with("/clip") { &self.clip_agent } else { &self.agent };
        let send = |body: Option<Vec<u8>>| match (method, body) {
            ("GET", _) => {
                let req = agent.get(&url).header("X-Ccopy-App", APP);
                if authed { req.header("Authorization", &auth).call() } else { req.call() }
            }
            ("DELETE", None) => {
                let req = agent.delete(&url).header("X-Ccopy-App", APP);
                if authed { req.header("Authorization", &auth).call() } else { req.call() }
            }
            (m, body) => {
                let req = match m {
                    "POST" => agent.post(&url),
                    "PUT" => agent.put(&url),
                    "DELETE" => agent.delete(&url).force_send_body(),
                    _ => agent.patch(&url),
                };
                let req = req.header("X-Ccopy-App", APP).header("Content-Type", "application/json");
                let req = if authed { req.header("Authorization", &auth) } else { req };
                req.send(body.unwrap_or_default())
            }
        };
        let mut result = send(body);
        // A dropped connection (one reused after it went stale): a GET is
        // safe to repeat, so it goes once more, at once.
        if method == "GET" && matches!(&result, Err(e) if dropped(e)) {
            result = send(None);
        }
        let mut resp = match result {
            Ok(resp) => resp,
            Err(e) => {
                let err = self.describe(e);
                if err.kind == ErrorKind::Unreachable && authed {
                    crate::reports::reached(false);
                }
                return Err(err);
            }
        };
        let status = resp.status().as_u16();
        let data = resp.body_mut().with_config().limit(MAX_RESPONSE).read_to_vec().map_err(|e| self.describe(e))?;
        // Back after a spell without the server: say so.
        if authed && crate::reports::reached(true) {
            crate::reports::send(self, "offline");
        }
        Ok((status, data))
    }

    /// The body of a 2xx answer (None for 204), or what the status means.
    fn call(&self, method: &str, path: &str, body: Option<Vec<u8>>) -> Result<Option<Vec<u8>>, Error> {
        let (status, data) = self.request(method, path, body)?;
        self.status(status, data)
    }

    fn status(&self, status: u16, data: Vec<u8>) -> Result<Option<Vec<u8>>, Error> {
        #[derive(Deserialize)]
        struct TooLong {
            limit: u64,
        }
        // A clip over the plan's limit (the server says which): as every app says it.
        if status == 413
            && let Ok(TooLong { limit }) = serde_json::from_slice(&data)
            && limit > 0
        {
            return Err(self.too_large(limit));
        }
        match status {
            204 => Ok(None),
            200..=299 => Ok(Some(data)),
            401 if self.is_cloud() => Err(Error::new(
                ErrorKind::Removed,
                "This PC was signed out. It was removed in the web app, or your password was reset: sign in again.",
            )),
            401 => Err(Error::new(ErrorKind::Removed, "This PC was removed. It was revoked in the web UI, or the secret was changed: set it up again.")),
            404 | 405 => Err(Error::new(ErrorKind::Other, "The server doesn't know this request. Update this app and the server.")),
            426 => Err(too_old(&data)),
            _ => {
                #[derive(Deserialize)]
                struct ApiError {
                    error: String,
                    /// The Cloud says so when the account is suspended.
                    #[serde(default)]
                    suspended: bool,
                }
                let (msg, suspended) = serde_json::from_slice::<ApiError>(&data).map(|e| (e.error, e.suspended)).unwrap_or_default();
                let kind = if suspended { ErrorKind::Suspended } else { ErrorKind::Other };
                Err(Error::new(kind, if msg.is_empty() { format!("The server answered with HTTP {status}.") } else { sentence(&msg) }))
            }
        }
    }

    fn describe(&self, err: ureq::Error) -> Error {
        let host = &self.host;
        let msg = err.to_string();
        let lower = msg.to_ascii_lowercase();
        let unreachable = |m: String| Error::new(ErrorKind::Unreachable, m);
        // On the Cloud, what fixes a server of your own doesn't apply: most
        // likely the network answered in its place (window: the amber card).
        let untrusted = |m: String| Error::new(ErrorKind::Untrusted, if self.is_cloud() { format!("Can’t connect safely to {host}.") } else { m });
        match &err {
            ureq::Error::HostNotFound => unreachable(format!("Can't find {host}. Check this PC's internet connection.")),
            ureq::Error::Timeout(_) => unreachable(format!("{host} didn't answer in time.")),
            ureq::Error::ConnectionFailed => unreachable(format!("Can't connect to {host}. Is the server running?")),
            ureq::Error::Io(e) if e.kind() == std::io::ErrorKind::ConnectionRefused => {
                unreachable(format!("{host} refused the connection. Is the server running on that port?"))
            }
            ureq::Error::BodyExceedsLimit(_) => Error::new(ErrorKind::Other, "The server's answer is larger than this app accepts."),
            _ if lower.contains("notvalidforname") || lower.contains("not valid for name") => {
                untrusted(format!("The server's certificate doesn't cover {host}. Add it to CCOPY_HOSTS on the server and restart it."))
            }
            _ if lower.contains("expired") && lower.contains("cert") => untrusted("The server's certificate has expired. Restart the server to renew it.".into()),
            _ if lower.contains("unknownissuer")
                || lower.contains("unknown issuer")
                || lower.contains("invalidcertificate")
                || lower.contains("certificate") =>
            {
                untrusted(format!("{host}'s certificate isn't trusted."))
            }
            _ => unreachable(format!("Couldn't talk to {host}: {msg}")),
        }
    }
}

/// Whether a request failed because its connection dropped (reset, closed or
/// cut short), as one reused after it went stale does: then one more try at
/// once can work. Not a timeout or a refused connection.
fn dropped(e: &ureq::Error) -> bool {
    use std::io::ErrorKind as K;
    matches!(e, ureq::Error::Io(io) if matches!(io.kind(), K::ConnectionReset | K::ConnectionAborted | K::UnexpectedEof | K::BrokenPipe))
}

fn yes() -> bool {
    true
}

fn json<T: serde::de::DeserializeOwned>(body: Option<Vec<u8>>) -> Result<T, Error> {
    serde_json::from_slice(&body.unwrap_or_default())
        .map_err(|_| Error::new(ErrorKind::Other, "The server's answer wasn't what this app expects."))
}

/// "the clip is empty" → "The clip is empty."
pub fn sentence(s: &str) -> String {
    let mut out: String = s.chars().take(1).flat_map(char::to_uppercase).chain(s.chars().skip(1)).collect();
    if !out.ends_with('.') {
        out.push('.');
    }
    out
}

/// Downloads the server's CA certificate from `server_url/ca.crt` *without*
/// verifying TLS: we don't trust anything yet. The caller must check it against
/// the setup code's fingerprint before using it.
pub fn fetch_ca(server_url: &str) -> Result<Vec<u8>, String> {
    let base = server_url.trim_end_matches('/');
    let host = base.strip_prefix("https://").unwrap_or(base).to_string();
    let config = ureq::Agent::config_builder()
        .tls_config(TlsConfig::builder().disable_verification(true).build())
        .https_only(true)
        .http_status_as_error(false)
        .proxy(None)
        .max_redirects(0)
        .timeout_connect(Some(Duration::from_secs(8)))
        .timeout_global(Some(Duration::from_secs(15)))
        .build();
    let agent = ureq::Agent::new_with_config(config);
    let mut resp = agent.get(format!("{base}/ca.crt")).call().map_err(|e| match e {
        ureq::Error::HostNotFound => format!("Can't find {host}."),
        ureq::Error::Timeout(_) => format!("{host} didn't answer in time."),
        _ => format!("Can't reach {host}: {e}"),
    })?;
    if resp.status().as_u16() != 200 {
        return Err(format!("{host} didn't offer its certificate (HTTP {}). Is it a Cross Copy Paste server?", resp.status().as_u16()));
    }
    let pem = resp.body_mut().with_config().limit(64 * 1024).read_to_vec().map_err(|e| format!("Couldn't download the certificate: {e}"))?;
    ca_sha256(&pem)?; // must at least be a certificate
    Ok(pem)
}

/// SHA-256 of a PEM certificate, as in a setup code.
pub fn ca_sha256(pem: &[u8]) -> Result<Vec<u8>, String> {
    let cert = Certificate::from_pem(pem).map_err(|_| "That isn't a certificate.".to_string())?;
    Ok(ring::digest::digest(&ring::digest::SHA256, cert.der()).as_ref().to_vec())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::proto::SetupCode;

    #[test]
    fn sums_certificates() {
        assert_eq!(ca_sha256(include_bytes!("../tests/other-ca.pem")).unwrap().len(), 32);
        assert!(ca_sha256(b"hello").is_err());
    }

    #[test]
    fn rejects_non_pem_ca() {
        assert!(Client::new("https://h:1", "t", &[0; 32], Some(b"not a cert")).is_err());
    }

    /// A server that finds this app too old says which version it needs.
    #[test]
    fn too_old_for_the_server() {
        let client = Client::new("https://clips.example.com", "t", &[0; 32], None).unwrap();
        let e = client.status(426, br#"{"error": "too old", "update": true, "min": "9.9.9"}"#.to_vec()).unwrap_err();
        assert_eq!(e.kind, ErrorKind::TooOld);
        assert_eq!(e.message, "This version is too old for the server, which needs 9.9.9 or newer. Update it to keep sending and receiving.");
        assert_eq!(too_old(b"").message, "This version is too old for the server. Update it to keep sending and receiving.");
    }

    /// The newest version comes from the status, which is asked without the
    /// token; an answer that isn't the status isn't an answer.
    #[test]
    fn newest_version_from_the_status() {
        use std::sync::Arc;
        let fake: Fake = Arc::new(|method: &str, path: &str, token: &str, _: &[u8]| {
            assert_eq!((method, path, token), ("GET", "/api/status", ""));
            (200, br#"{"mode":"cloud","apps":{"android":"0.6.1","windows":"0.6.0"}}"#.to_vec())
        });
        assert_eq!(Client::faked(CLOUD_URL, "device-token", fake).newest_version(), Ok(Some("0.6.0".into())));
        let none: Fake = Arc::new(|_: &str, _: &str, _: &str, _: &[u8]| (200, br#"{"mode":"self-hosted","version":"dev"}"#.to_vec()));
        assert_eq!(Client::faked(CLOUD_URL, "device-token", none).newest_version(), Ok(None), "an answer that says none");
        let failing: Fake = Arc::new(|_: &str, _: &str, _: &str, _: &[u8]| (503, br#"{"apps":{"windows":"0.6.0"}}"#.to_vec()));
        assert!(Client::faked(CLOUD_URL, "device-token", failing).newest_version().is_err(), "not an answer");
    }

    /// Claiming again (the answer got lost, perhaps the app was restarted)
    /// sends the same value; another app's, from somebody who copied the
    /// code, is turned away, and the server's reason is what this PC shows.
    #[test]
    fn claims_a_setup_code_as_this_pc() {
        use std::sync::{Arc, Mutex};
        let app_key: Vec<u8> = (0..32).collect();
        // HMAC-SHA256, as Python's hmac module makes it.
        assert_eq!(claim_value(&app_key, "setup-token"), "_Zf2Sp55_2ODQLwnYQuQhiEMJXb5onhiBpH08EaHyWk");
        assert_ne!(claim_value(&app_key, "other-token"), claim_value(&app_key, "setup-token"));

        let first = Arc::new(Mutex::new(None::<String>));
        let fake: Fake = Arc::new(move |method: &str, path: &str, token: &str, body: &[u8]| {
            assert_eq!((method, path, token), ("POST", "/device/claim", "setup-token"));
            let body: serde_json::Value = serde_json::from_slice(body).unwrap();
            let claim = body["claim"].as_str().unwrap().to_string();
            assert_eq!(proto::unb64url(&claim).unwrap().len(), 32);
            // Which PC it is, so a place it had on the account goes.
            assert_eq!(body["install"], proto::b64url(&install_value(&[9; 32], "https://clips.example.com")));
            if *first.lock().unwrap().get_or_insert(claim.clone()) != claim {
                let refused = r#"{"error": "this setup code was already used by another app: if that wasn't you, remove that device and change your password or secret"}"#;
                return (409, refused.as_bytes().to_vec());
            }
            (200, br#"{"id": "d1", "name": "Office PC", "token": "own-token", "wrappedKey": "AAEC"}"#.to_vec())
        });
        let claim = |key: &[u8]| Client::faked("https://clips.example.com", "setup-token", fake.clone()).claim(key, &[9; 32]);
        let (me, token, wrapped) = claim(&app_key).unwrap();
        assert_eq!((me.id.as_str(), me.name.as_str(), token.as_str(), wrapped), ("d1", "Office PC", "own-token", vec![0, 1, 2]));
        // A new client (the app was restarted) with the key it kept.
        assert_eq!(claim(&app_key).unwrap().1, "own-token");
        let e = claim(&[7; 32]).unwrap_err();
        assert_eq!(e.kind, ErrorKind::Other);
        assert_eq!(e.message, "This setup code was already used by another app: if that wasn't you, remove that device and change your password or secret.");
    }

    /// A clip larger than the plan allows isn't encrypted or sent; until the
    /// server says, nothing larger than any server takes. It's said the same
    /// in every app, and when the server refuses one.
    #[test]
    fn clips_over_the_limit() {
        let cloud = Client::new(CLOUD_URL, "t", &[0; 32], None).unwrap();
        let own = Client::new("https://clips.example.com", "t", &[0; 32], None).unwrap();
        assert!(cloud.fits(&"a".repeat(16384), 16384).is_ok());
        let e = cloud.fits(&"a".repeat(16385), 16384).unwrap_err();
        assert_eq!((e.kind, e.message.as_str()), (ErrorKind::Other, "This clip is too long for your plan, which takes clips of up to about 2,500 words."));
        assert!(cloud.fits(&"ä".repeat(8193), 16384).is_err(), "bytes of UTF-8, not characters");
        assert!(own.fits(&"a".repeat(1 << 20), 0).is_ok());
        assert!(own.fits(&"a".repeat((16 << 20) + 1), 0).is_err());
        assert_eq!(own.too_large(1 << 20).message, "This clip is too long for your server, which takes clips of up to about 150,000 words.");
        let refused = own.status(413, br#"{"error":"the clip is too large (max 1048576 bytes)","limit":1048576}"#.to_vec()).unwrap_err();
        assert_eq!(refused.message, "This clip is too long for your server, which takes clips of up to about 150,000 words.");
        assert_eq!(own.status(413, b"{}".to_vec()).unwrap_err().message, "The server answered with HTTP 413.");
        assert_eq!((max_clip(0), max_clip(1 << 20), max_clip(1 << 30)), (MAX_CLIP, 1 << 20, MAX_CLIP));
        // What GET /device says the plan takes.
        let me: Device = serde_json::from_str(r#"{"id":"d1","name":"PC","plan":"free","limits":{"clipBytes":16384,"devices":3}}"#).unwrap();
        assert_eq!((me.limits.clip_bytes, me.limits.devices), (16384, 3));
    }

    /// Which PC this is: the same each time for a server, another for another server.
    #[test]
    fn which_pc_this_is() {
        let key: Vec<u8> = (0..32).collect();
        let cloud = install_value(&key, CLOUD_URL);
        assert_eq!(cloud.len(), 32);
        assert_eq!(install_value(&key, CLOUD_URL), cloud);
        assert_ne!(install_value(&key, "https://clips.example.com"), cloud);
        assert_ne!(install_value(&[1; 32], CLOUD_URL), cloud);
    }

    /// A certificate that isn't trusted: on the Cloud, most likely the network
    /// answering in its place, so nothing about a server of one's own is said.
    #[test]
    fn certificates_that_arent_trusted() {
        let cloud = Client::new(CLOUD_URL, "t", &[0; 32], None).unwrap();
        let own = Client::new("https://192.168.1.10:8443", "t", &[0; 32], None).unwrap();
        let tls = |m: &str| ureq::Error::Io(std::io::Error::other(m.to_string()));
        for m in ["invalid peer certificate: NotValidForName", "invalid peer certificate: UnknownIssuer", "invalid peer certificate: Expired certificate"] {
            let e = cloud.describe(tls(m));
            assert_eq!((e.kind, e.message.as_str()), (ErrorKind::Untrusted, "Can’t connect safely to crosscopypaste.com."), "{m}");
            assert_eq!(own.describe(tls(m)).kind, ErrorKind::Untrusted, "{m}");
        }
        assert!(own.describe(tls("invalid peer certificate: NotValidForName")).message.contains("CCOPY_HOSTS"));
        assert_eq!(own.describe(tls("invalid peer certificate: UnknownIssuer")).message, "192.168.1.10:8443's certificate isn't trusted.");
        assert_eq!(cloud.describe(ureq::Error::HostNotFound).kind, ErrorKind::Unreachable, "no network isn't a certificate");
    }

    /// A clip that won't open: the Cloud's has no secret to speak of.
    #[test]
    fn clips_that_wont_open() {
        let cloud = Client::new(CLOUD_URL, "t", &[0; 32], None).unwrap();
        let own = Client::new("https://clips.example.com", "t", &[0; 32], None).unwrap();
        assert_eq!(
            cloud.clip_error(ClipError::Decrypt).message,
            "The clip couldn't be decrypted: it was sent with a different key. If your password was reset, sign in again on the device that sent it."
        );
        assert!(own.clip_error(ClipError::Decrypt).message.contains("different secret"));
        assert_eq!(cloud.clip_error(ClipError::Stale).kind, ErrorKind::Decrypt);
    }

    #[test]
    fn sentences() {
        assert_eq!(sentence("the clip is empty"), "The clip is empty.");
        assert_eq!(sentence("Done."), "Done.");
    }

    /// Runs against a real server when CCOPY_IT_SETUP_CODE (a fresh setup code,
    /// made at the server's own address) is set; skipped otherwise.
    #[test]
    fn live_server_round_trip() {
        let Ok(code) = std::env::var("CCOPY_IT_SETUP_CODE") else {
            eprintln!("skipping live test: CCOPY_IT_SETUP_CODE not set");
            return;
        };
        let code = SetupCode::parse(&code).unwrap();
        let none = [0; proto::KEY_BYTES];
        let app_key = [5; 32];
        let install_key = [8; 32];

        // Without the server's CA, its certificate isn't trusted.
        let untrusted = Client::new(&code.url, &code.token, &none, None).unwrap();
        assert_eq!(untrusted.claim(&app_key, &install_key).unwrap_err().kind, ErrorKind::Untrusted);
        let ca = fetch_ca(&code.url).unwrap();
        assert_eq!(Some(ca_sha256(&ca).unwrap()), code.ca_sha256);

        let setup = Client::new(&code.url, &code.token, &none, Some(&ca)).unwrap();
        assert_eq!(setup.device().unwrap_err().kind, ErrorKind::Removed, "a setup token isn't a device token");
        let (me, _, _) = setup.claim(&app_key, &install_key).unwrap();
        assert_eq!(me.name, code.name);
        assert!(setup.claim(&[6; 32], &install_key).unwrap_err().message.contains("another app"), "somebody else's claim");
        let (_, token, wrapped) = setup.claim(&app_key, &install_key).unwrap(); // as if the first answer got lost
        let key = crate::cloud::setup_key(&code.secret, &wrapped).unwrap();
        let c = Client::new(&code.url, &token, &key, Some(&ca)).unwrap();
        let me = c.device().unwrap();
        assert_eq!(me.name, code.name);
        assert!(me.via == "local" || me.via == "web", "via: {:?}", me.via);
        assert_eq!(setup.claim(&app_key, &install_key).unwrap_err().kind, ErrorKind::Removed, "the setup code works once");

        assert_eq!(c.rename("  Test   PC ").unwrap().name, "Test PC");
        c.clear().unwrap();
        assert_eq!(c.receive().unwrap(), None);
        let text = "live test\nünïcödé 🎉\n";
        assert_eq!(c.send(text, "Test PC").unwrap().chars, proto::chars(text));
        let got = c.receive().unwrap().unwrap();
        assert_eq!((got.text.as_str(), got.from.as_str(), got.from_app.as_str()), (text, "Test PC", APP));

        let other_key = Client::new(&code.url, &token, &[1; 32], Some(&ca)).unwrap();
        assert_eq!(other_key.receive().unwrap_err().kind, ErrorKind::Decrypt);
        c.clear().unwrap();

        let revoked = Client::new(&code.url, "not-a-token", &key, Some(&ca)).unwrap();
        assert_eq!(revoked.device().unwrap_err().kind, ErrorKind::Removed);
        let other_ca = include_bytes!("../tests/other-ca.pem");
        let wrong = Client::new(&code.url, &token, &key, Some(other_ca)).unwrap();
        assert_eq!(wrong.device().unwrap_err().kind, ErrorKind::Untrusted);
    }
}