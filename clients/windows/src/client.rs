//! HTTPS client for a Cross Copy Paste server, as one device: its own token,
//! and the key clips are encrypted with before they leave.

use crate::cloud::{Account, CLOUD_URL, Limits};
use crate::proto::{self, DecryptError, Sealed};
use serde::Deserialize;
use std::fmt;
use std::time::Duration;
use ureq::tls::{Certificate, RootCerts, TlsConfig};

/// Largest answer we read: the largest clip a server accepts, encrypted.
const MAX_RESPONSE: u64 = 32 << 20;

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
    Other,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Error {
    pub kind: ErrorKind,
    pub message: String,
}

impl Error {
    fn new(kind: ErrorKind, message: impl Into<String>) -> Error {
        Error { kind, message: message.into() }
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        f.write_str(&self.message)
    }
}

impl From<DecryptError> for Error {
    fn from(_: DecryptError) -> Error {
        Error::new(
            ErrorKind::Decrypt,
            "The clip couldn't be decrypted: it was sent with a different secret. If you changed the secret, set the device that sent it up again.",
        )
    }
}

#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
pub struct Device {
    pub id: String,
    pub name: String,
    /// "local" when this PC reaches the server directly on the home network,
    /// "web" through a public address; empty from an older server.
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
        })
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct Received {
    pub text: String,
    /// The sender's name; "Web browser" for the web UI.
    pub from: String,
    /// The sender's app, like "android/0.2.0"; empty for the web UI.
    pub from_app: String,
    /// How long ago it was sent.
    pub age: Duration,
}

#[derive(Clone)]
pub struct Client {
    agent: ureq::Agent,
    base: String,
    host: String,
    token: String,
    key: Vec<u8>,
}

impl Client {
    /// `server_url` is `https://host[:port]`. Without `ca_pem` it trusts
    /// Windows' certificate store (a Cloudflare Tunnel, say); with it, only
    /// the server's own CA (using the server directly on your network).
    pub fn new(server_url: &str, token: &str, key: &[u8], ca_pem: Option<&[u8]>) -> Result<Client, Error> {
        let roots = match ca_pem {
            Some(pem) => RootCerts::new_with_certs(&[Certificate::from_pem(pem)
                .map_err(|_| Error::new(ErrorKind::Other, "The server certificate file isn't a certificate. Use ca.crt from the server's data folder."))?]),
            None => RootCerts::PlatformVerifier,
        };
        let config = ureq::Agent::config_builder()
            .tls_config(TlsConfig::builder().root_certs(roots).build())
            .https_only(true)
            .http_status_as_error(false)
            .proxy(None)
            .max_redirects(0)
            .timeout_connect(Some(Duration::from_secs(8)))
            .timeout_global(Some(Duration::from_secs(30)))
            .user_agent(concat!("CrossCopyPaste-Windows/", env!("CARGO_PKG_VERSION")))
            .build();
        let base = server_url.trim_end_matches('/').to_string();
        let host = base.strip_prefix("https://").unwrap_or(&base).to_string();
        Ok(Client { agent: ureq::Agent::new_with_config(config), base, host, token: token.into(), key: key.to_vec() })
    }

    /// The same client with another token (the one `claim` gave).
    pub fn with_token(&self, token: &str) -> Client {
        Client { token: token.into(), ..self.clone() }
    }

    /// Swaps the setup code's one-time token (this client's) for this PC's
    /// own. Once the PC has used its own token, the setup code is dead.
    pub fn claim(&self) -> Result<(Device, String), Error> {
        #[derive(Deserialize)]
        struct Claimed {
            id: String,
            name: String,
            token: String,
        }
        let c: Claimed = json(self.call("POST", "/device/claim", Some(b"{}".to_vec()))?)?;
        if c.token.is_empty() {
            return Err(Error::new(ErrorKind::Other, "The server didn't give this PC a token. Is the server up to date?"));
        }
        Ok((Device { id: c.id, name: c.name, ..Device::default() }, c.token))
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

    /// Encrypts `text` and sends it.
    pub fn send(&self, text: &str) -> Result<Sealed, Error> {
        let sealed = proto::seal(text, &self.key);
        self.call("PUT", "/clip", Some(serde_json::to_vec(&sealed).expect("JSON")))?;
        Ok(sealed)
    }

    /// Fetches and decrypts the waiting clip; None if nothing is waiting.
    pub fn receive(&self) -> Result<Option<Received>, Error> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Clip {
            iv: String,
            data: String,
            #[serde(default)]
            from: String,
            #[serde(default)]
            from_app: String,
            #[serde(default)]
            age: f64,
        }
        let Some(body) = self.call("GET", "/clip", None)? else { return Ok(None) };
        let c: Clip = json(Some(body))?;
        let text = proto::open(&c.iv, &c.data, &self.key)?;
        Ok(Some(Received { text, from: c.from, from_app: c.from_app, age: proto::age(c.age) }))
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

    /// Deletes the whole Cloud account, with a fresh signature from the
    /// password (`CloudApi::signed_challenge`).
    pub fn delete_account(&self, signed: &serde_json::Value) -> Result<(), Error> {
        let (status, data) = self.request("DELETE", "/device/account", Some(serde_json::to_vec(signed).expect("JSON")))?;
        match status {
            403 => Err(Error::new(ErrorKind::Other, "That isn’t your password.")),
            _ => self.status(status, data).map(drop),
        }
    }

    /// Cross Copy Paste Cloud, rather than your own server.
    pub fn is_cloud(&self) -> bool {
        self.base == CLOUD_URL
    }

    /// Sends a request; its status and body, whatever the status. Without a
    /// token (the Cloud's sign-in), no Authorization is sent.
    pub fn request(&self, method: &str, path: &str, body: Option<Vec<u8>>) -> Result<(u16, Vec<u8>), Error> {
        let url = format!("{}{path}", self.base);
        let auth = format!("Bearer {}", self.token);
        let app = concat!("windows/", env!("CARGO_PKG_VERSION"));
        let authed = !self.token.is_empty();
        let result = match (method, body) {
            ("GET", _) => {
                let req = self.agent.get(&url).header("X-Ccopy-App", app);
                if authed { req.header("Authorization", &auth).call() } else { req.call() }
            }
            ("DELETE", None) => {
                let req = self.agent.delete(&url).header("X-Ccopy-App", app);
                if authed { req.header("Authorization", &auth).call() } else { req.call() }
            }
            (m, body) => {
                let req = match m {
                    "POST" => self.agent.post(&url),
                    "PUT" => self.agent.put(&url),
                    "DELETE" => self.agent.delete(&url).force_send_body(),
                    _ => self.agent.patch(&url),
                };
                let req = req.header("X-Ccopy-App", app).header("Content-Type", "application/json");
                let req = if authed { req.header("Authorization", &auth) } else { req };
                req.send(body.unwrap_or_default())
            }
        };
        let mut resp = result.map_err(|e| self.describe(e))?;
        let status = resp.status().as_u16();
        let data = resp.body_mut().with_config().limit(MAX_RESPONSE).read_to_vec().map_err(|e| self.describe(e))?;
        Ok((status, data))
    }

    /// The body of a 2xx answer (None for 204), or what the status means.
    fn call(&self, method: &str, path: &str, body: Option<Vec<u8>>) -> Result<Option<Vec<u8>>, Error> {
        let (status, data) = self.request(method, path, body)?;
        self.status(status, data)
    }

    fn status(&self, status: u16, data: Vec<u8>) -> Result<Option<Vec<u8>>, Error> {
        match status {
            204 => Ok(None),
            200..=299 => Ok(Some(data)),
            401 if self.is_cloud() => Err(Error::new(
                ErrorKind::Removed,
                "This PC was signed out. It was removed in the web app, or your password was reset: sign in again.",
            )),
            401 => Err(Error::new(ErrorKind::Removed, "This PC was removed. It was revoked in the web UI, or the secret was changed: set it up again.")),
            404 | 405 => Err(Error::new(ErrorKind::Other, "The server doesn't know this request. Update the server.")),
            _ => {
                #[derive(Deserialize)]
                struct ApiError {
                    error: String,
                }
                let msg = serde_json::from_slice::<ApiError>(&data).map(|e| e.error).unwrap_or_default();
                Err(Error::new(ErrorKind::Other, if msg.is_empty() { format!("The server answered with HTTP {status}.") } else { sentence(&msg) }))
            }
        }
    }

    fn describe(&self, err: ureq::Error) -> Error {
        let host = &self.host;
        let msg = err.to_string();
        let lower = msg.to_ascii_lowercase();
        let unreachable = |m: String| Error::new(ErrorKind::Unreachable, m);
        match &err {
            ureq::Error::HostNotFound => unreachable(format!("Can't find {host}. Check this PC's internet connection.")),
            ureq::Error::Timeout(_) => unreachable(format!("{host} didn't answer in time.")),
            ureq::Error::ConnectionFailed => unreachable(format!("Can't connect to {host}. Is the server running?")),
            ureq::Error::Io(e) if e.kind() == std::io::ErrorKind::ConnectionRefused => {
                unreachable(format!("{host} refused the connection. Is the server running on that port?"))
            }
            ureq::Error::BodyExceedsLimit(_) => Error::new(ErrorKind::Other, "The server's answer is larger than this app accepts."),
            _ if lower.contains("notvalidforname") || lower.contains("not valid for name") => {
                Error::new(ErrorKind::Untrusted, format!("The server's certificate doesn't cover {host}. Add it to CCOPY_HOSTS on the server and restart it."))
            }
            _ if lower.contains("expired") && lower.contains("cert") => {
                Error::new(ErrorKind::Untrusted, "The server's certificate has expired. Restart the server to renew it.")
            }
            _ if lower.contains("unknownissuer")
                || lower.contains("unknown issuer")
                || lower.contains("invalidcertificate")
                || lower.contains("certificate") =>
            {
                Error::new(ErrorKind::Untrusted, format!("{host}'s certificate isn't trusted."))
            }
            _ => unreachable(format!("Couldn't talk to {host}: {msg}")),
        }
    }
}

fn json<T: serde::de::DeserializeOwned>(body: Option<Vec<u8>>) -> Result<T, Error> {
    serde_json::from_slice(&body.unwrap_or_default())
        .map_err(|_| Error::new(ErrorKind::Other, "The server's answer wasn't what this app expects. Is the server up to date?"))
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
/// verifying TLS: we don't trust anything yet. The caller must check its
/// fingerprint (the setup code's, or the user with the server log) before using it.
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
    ca_fingerprint(&pem)?; // must at least be a certificate
    Ok(pem)
}

/// SHA-256 of the certificate, as in a setup code.
pub fn ca_sha256(pem_or_der: &[u8]) -> Result<Vec<u8>, String> {
    let der = match Certificate::from_pem(pem_or_der) {
        Ok(c) => c.der().to_vec(),
        Err(_) if pem_or_der.first() == Some(&0x30) => pem_or_der.to_vec(), // DER
        Err(_) => return Err("That file isn't a certificate. Use ca.crt from the server's data folder.".into()),
    };
    Ok(ring::digest::digest(&ring::digest::SHA256, &der).as_ref().to_vec())
}

/// SHA-256 of the certificate as the server logs it: "4B:29:DF:…".
pub fn ca_fingerprint(pem_or_der: &[u8]) -> Result<String, String> {
    Ok(ca_sha256(pem_or_der)?.iter().map(|b| format!("{b:02X}")).collect::<Vec<_>>().join(":"))
}

/// Converts a DER certificate to PEM (so ca.crt is always PEM on disk).
pub fn to_pem(pem_or_der: &[u8]) -> Vec<u8> {
    if Certificate::from_pem(pem_or_der).is_ok() {
        return pem_or_der.to_vec();
    }
    let b64 = crate::b64::encode(pem_or_der);
    let mut out = String::from("-----BEGIN CERTIFICATE-----\n");
    for chunk in b64.as_bytes().chunks(64) {
        out.push_str(std::str::from_utf8(chunk).unwrap());
        out.push('\n');
    }
    out.push_str("-----END CERTIFICATE-----\n");
    out.into_bytes()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::proto::SetupCode;

    #[test]
    fn fingerprints_pem_and_der_alike() {
        let pem = include_bytes!("../tests/other-ca.pem");
        let der = Certificate::from_pem(pem).unwrap().der().to_vec();
        assert_eq!(ca_fingerprint(pem).unwrap(), ca_fingerprint(&der).unwrap());
        assert_eq!(ca_fingerprint(&to_pem(&der)).unwrap(), ca_fingerprint(pem).unwrap());
        assert!(ca_fingerprint(b"hello").is_err());
        assert_eq!(ca_sha256(pem).unwrap().len(), 32);
    }

    #[test]
    fn rejects_non_pem_ca() {
        assert!(Client::new("https://h:1", "t", &[0; 32], Some(b"not a cert")).is_err());
    }

    #[test]
    fn sentences() {
        assert_eq!(sentence("the clip is empty"), "The clip is empty.");
        assert_eq!(sentence("Done."), "Done.");
    }

    /// Runs against a real server when CCOPY_IT_SETUP_CODE (a fresh setup code)
    /// and CCOPY_IT_CA (the server's ca.crt) are set; skipped otherwise.
    #[test]
    fn live_server_round_trip() {
        let (Ok(code), Ok(ca_path)) = (std::env::var("CCOPY_IT_SETUP_CODE"), std::env::var("CCOPY_IT_CA")) else {
            eprintln!("skipping live test: CCOPY_IT_SETUP_CODE/CCOPY_IT_CA not set");
            return;
        };
        let code = SetupCode::parse(&code).unwrap();
        let ca = std::fs::read(ca_path).unwrap();

        // Without the server's CA, its certificate isn't trusted.
        let untrusted = Client::new(&code.url, &code.token, &code.key, None).unwrap();
        assert_eq!(untrusted.claim().unwrap_err().kind, ErrorKind::Untrusted);

        let setup = Client::new(&code.url, &code.token, &code.key, Some(&ca)).unwrap();
        assert_eq!(setup.device().unwrap_err().kind, ErrorKind::Removed, "a setup token isn't a device token");
        let (me, token) = setup.claim().unwrap();
        assert_eq!(me.name, code.name);
        let c = setup.with_token(&token);
        let me = c.device().unwrap();
        assert_eq!(me.name, code.name);
        assert!(me.via == "local" || me.via == "web", "via: {:?}", me.via);
        assert_eq!(setup.claim().unwrap_err().kind, ErrorKind::Removed, "the setup code works once");

        assert_eq!(c.rename("  Test   PC ").unwrap().name, "Test PC");
        c.clear().unwrap();
        assert_eq!(c.receive().unwrap(), None);
        let text = "live test\nünïcödé 🎉\n";
        assert_eq!(c.send(text).unwrap().chars, proto::chars(text));
        let got = c.receive().unwrap().unwrap();
        assert_eq!((got.text.as_str(), got.from.as_str(), got.from_app.as_str()), (text, "Test PC", concat!("windows/", env!("CARGO_PKG_VERSION"))));

        let other_key = Client::new(&code.url, &token, &[1; 32], Some(&ca)).unwrap();
        assert_eq!(other_key.receive().unwrap_err().kind, ErrorKind::Decrypt);
        c.clear().unwrap();

        let revoked = c.with_token("not-a-token");
        assert_eq!(revoked.device().unwrap_err().kind, ErrorKind::Removed);

        // Downloading the CA (trust on first use) gives the same certificate.
        let fetched = fetch_ca(&code.url).unwrap();
        assert_eq!(ca_fingerprint(&fetched).unwrap(), ca_fingerprint(&ca).unwrap());
        let other_ca = include_bytes!("../tests/other-ca.pem");
        let wrong = Client::new(&code.url, &token, &code.key, Some(other_ca)).unwrap();
        assert_eq!(wrong.device().unwrap_err().kind, ErrorKind::Untrusted);
    }
}
