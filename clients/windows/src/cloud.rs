//! Cross Copy Paste Cloud (docs/protocol.md, "Keys at a glance"): the
//! password makes the unlock key here, with Argon2id; from it come the
//! sign-in key (Ed25519, whose public half the server keeps) and the wrap key,
//! which opens the content key the server keeps wrapped. The password never
//! leaves this PC.

use crate::argon2::argon2id;
use crate::client::{Client, Error, ErrorKind};
use crate::proto::{self, KEY_BYTES};
use ring::aead::{AES_256_GCM, Aad, LessSafeKey, Nonce, UnboundKey};
use ring::hkdf;
use ring::rand::{SecureRandom, SystemRandom};
use ring::signature::{Ed25519KeyPair, KeyPair};
use serde::{Deserialize, Serialize};

pub const CLOUD_URL: &str = "https://crosscopypaste.com";
/// The Cloud's name: the site its passkeys are for, too.
pub const CLOUD_HOST: &str = "crosscopypaste.com";
const HKDF_SALT: &[u8] = b"CrossCopyPaste";
const WRAP_AAD: &[u8] = b"ccopy v2 wrap";
/// What passkeys are asked to evaluate with PRF, and the HKDF info that
/// turns the result into the passkey's wrap key (docs/protocol.md, Passkeys).
pub const PASSKEY_PRF_INPUT: &[u8] = b"ccopy v2 passkey";
const PASSKEY_INFO: &str = "ccopy v2 passkey";

/// An account's password hashing: Argon2id with its salt and costs.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Kdf {
    #[serde(rename = "type")]
    pub kind: String,
    pub salt: String,
    pub m: u32,
    pub t: u32,
    pub p: u32,
}

impl Kdf {
    /// A new account's: 16 random bytes of salt, 64 MiB, 3 passes, 4 lanes.
    pub fn new_random() -> Kdf {
        let mut salt = [0u8; 16];
        SystemRandom::new().fill(&mut salt).expect("the system's random number generator");
        Kdf { kind: "argon2id".into(), salt: proto::b64url(&salt), m: 65536, t: 3, p: 4 }
    }

    /// The salt, if the parameters are within the protocol's bounds, so a
    /// server can't weaken the key or stall this PC.
    pub fn checked(&self) -> Result<Vec<u8>, String> {
        if self.kind != "argon2id" {
            return Err("This server signs in a way this app doesn't know. Update Cross Copy Paste.".into());
        }
        match proto::unb64url(&self.salt) {
            Some(salt)
                if (16..=64).contains(&salt.len())
                    && (65536..=262_144).contains(&self.m)
                    && (3..=4).contains(&self.t)
                    && (4..=16).contains(&self.p) =>
            {
                Ok(salt)
            }
            _ => Err("The server asked for weaker (or far slower) password hashing than Cross Copy Paste uses, so the app stopped.".into()),
        }
    }
}

/// Argon2id of the password in Unicode NFC, so any keyboard gives the same key.
pub fn unlock_key(password: &str, kdf: &Kdf) -> Result<[u8; 32], String> {
    let salt = kdf.checked()?;
    let mut out = [0u8; 32];
    argon2id(nfc(password).as_bytes(), &salt, &[], &[], kdf.t, kdf.m, kdf.p, &mut out).ok_or("The password couldn't be checked.")?;
    Ok(out)
}

/// The keys that come from the unlock key.
pub struct Keys {
    signing: Ed25519KeyPair,
    pub wrap_key: [u8; 32],
}

impl Keys {
    pub fn new(unlock: &[u8]) -> Keys {
        let seed = hkdf32(unlock, "ccopy v2 login");
        let signing = Ed25519KeyPair::from_seed_unchecked(&seed).expect("a 32-byte seed");
        Keys { signing, wrap_key: hkdf32(unlock, "ccopy v2 wrap") }
    }

    pub fn public_key(&self) -> Vec<u8> {
        self.signing.public_key().as_ref().to_vec()
    }

    /// Signs a challenge from /api/login/start, for one purpose: "login",
    /// "get-key", or a fresh proof for the Account page ("change-password",
    /// "change-email", "add-passkey", "delete-account").
    pub fn sign(&self, purpose: &str, challenge: &str) -> Vec<u8> {
        self.signing.sign(format!("ccopy v2 {purpose}:{challenge}").as_bytes()).as_ref().to_vec()
    }
}

struct Len32;

impl hkdf::KeyType for Len32 {
    fn len(&self) -> usize {
        32
    }
}

fn hkdf32(unlock: &[u8], info: &str) -> [u8; 32] {
    let prk = hkdf::Salt::new(hkdf::HKDF_SHA256, HKDF_SALT).extract(unlock);
    let info = [info.as_bytes()];
    let okm = prk.expand(&info, Len32).expect("32 bytes of HKDF output");
    let mut out = [0u8; 32];
    okm.fill(&mut out).expect("32 bytes of HKDF output");
    out
}

/// The key a passkey's PRF output makes, which unwraps the content key.
pub fn passkey_wrap_key(prf: &[u8]) -> [u8; 32] {
    hkdf32(prf, PASSKEY_INFO)
}

/// The authenticator's hmac-secret salt for a PRF input, as WebAuthn makes
/// it: SHA-256("WebAuthn PRF" ‖ 0x00 ‖ input). Given to Windows as it is, a
/// passkey gives the same output as in a browser.
pub fn prf_salt(input: &[u8]) -> [u8; 32] {
    let mut ctx = ring::digest::Context::new(&ring::digest::SHA256);
    ctx.update(b"WebAuthn PRF\0");
    ctx.update(input);
    ctx.finish().as_ref().try_into().expect("32 bytes")
}

/// The content key that comes with this PC's token, opened with the setup
/// code's secret.
pub fn setup_key(secret: &[u8], wrapped: &[u8]) -> Result<Vec<u8>, String> {
    unwrap(wrapped, &hkdf32(secret, "ccopy v2 setup"))
        .map_err(|_| "The setup code didn't open the key to your clips. Add this PC again in the web UI.".into())
}

/// IV (12 random bytes) ‖ AES-256-GCM(wrap key, content key), "ccopy v2 wrap" as additional data.
pub fn wrap(content: &[u8], wrap_key: &[u8], iv: Option<[u8; 12]>) -> Vec<u8> {
    let iv = iv.unwrap_or_else(|| {
        let mut iv = [0u8; 12];
        SystemRandom::new().fill(&mut iv).expect("the system's random number generator");
        iv
    });
    let key = LessSafeKey::new(UnboundKey::new(&AES_256_GCM, wrap_key).expect("a 32-byte key"));
    let mut data = content.to_vec();
    key.seal_in_place_append_tag(Nonce::assume_unique_for_key(iv), Aad::from(WRAP_AAD), &mut data).expect("sealing");
    [iv.to_vec(), data].concat()
}

pub fn unwrap(wrapped: &[u8], wrap_key: &[u8]) -> Result<Vec<u8>, String> {
    if wrapped.len() != 12 + KEY_BYTES + 16 {
        return Err("The server's wrapped key isn't one.".into());
    }
    let key = LessSafeKey::new(UnboundKey::new(&AES_256_GCM, wrap_key).expect("a 32-byte key"));
    let iv: [u8; 12] = wrapped[..12].try_into().expect("12 bytes");
    let mut data = wrapped[12..].to_vec();
    key.open_in_place(Nonce::assume_unique_for_key(iv), Aad::from(WRAP_AAD), &mut data)
        .map(|plain| plain.to_vec())
        .map_err(|_| "Your password didn't open the key to your clips. If you just reset it, try again.".into())
}

/// A password in Unicode NFC (Windows normalises it; elsewhere, for tests,
/// it's left as typed).
#[cfg(windows)]
fn nfc(password: &str) -> String {
    use windows_sys::Win32::Globalization::{NormalizationC, NormalizeString};
    let wide: Vec<u16> = password.encode_utf16().collect();
    if wide.is_empty() {
        return String::new();
    }
    // NFC is never more than three times as long.
    let mut out = vec![0u16; wide.len() * 3 + 16];
    let n = unsafe { NormalizeString(NormalizationC, wide.as_ptr(), wide.len() as i32, out.as_mut_ptr(), out.len() as i32) };
    if n <= 0 {
        return password.to_string();
    }
    String::from_utf16_lossy(&out[..n as usize])
}

#[cfg(not(windows))]
fn nfc(password: &str) -> String {
    password.to_string()
}

/// A new password's rules, as on the web: at least 10 characters, an
/// uppercase letter, a lowercase letter and a number.
#[derive(Debug, Clone, Copy, PartialEq, Default)]
pub struct Rules {
    pub length: bool,
    pub upper: bool,
    pub lower: bool,
    pub digit: bool,
}

impl Rules {
    pub fn check(password: &str) -> Rules {
        Rules {
            length: password.chars().count() >= 10,
            upper: password.chars().any(char::is_uppercase),
            lower: password.chars().any(char::is_lowercase),
            digit: password.chars().any(|c| c.is_numeric()),
        }
    }

    pub fn met(&self) -> usize {
        [self.length, self.upper, self.lower, self.digit].iter().filter(|&&b| b).count()
    }

    pub fn ok(&self) -> bool {
        self.met() == 4
    }
}

/// What a plan gives.
#[derive(Debug, Clone, Copy, PartialEq, Default, Deserialize)]
pub struct Limits {
    /// 0: no limit (a self-hosted server can have none).
    #[serde(default)]
    pub devices: u32,
    /// The largest clip, in bytes of text; 0 if the server didn't say.
    #[serde(default, rename = "clipBytes")]
    pub clip_bytes: u64,
}

/// A Cloud account, as this PC sees it (GET /device).
#[derive(Debug, Clone, PartialEq, Default)]
pub struct Account {
    pub email: String,
    pub plan: String,
    pub limits: Limits,
    pub device_count: u32,
    pub premium: Option<Limits>,
    // For the Account page.
    /// When the password was last set (seconds since 1970).
    pub password_changed: Option<i64>,
    /// A new address waiting for its link to be opened.
    pub email_change: Option<EmailChange>,
    /// The address can't change again until then (once a month).
    pub email_change_after: Option<i64>,
    /// Premium's one-time price, like "$4.99".
    pub price: String,
    /// Whether the Cloud has passkeys turned on.
    pub passkeys: bool,
}

/// A change of address, waiting for the link sent to `email`.
#[derive(Debug, Clone, PartialEq, Default)]
pub struct EmailChange {
    pub email: String,
    /// When the link stops working (seconds since 1970).
    pub expires: Option<i64>,
}

/// Whether a setup code leaves this PC where it is: on the same server of its
/// own, with the same certificate, or the same Cloud account. `now` is its
/// server, account and the SHA-256 of the certificate it trusts there (None:
/// Windows' own); `ca` is the one the code brings. Another certificate at the
/// same address may be somebody else answering there, so it's asked about.
pub fn stays(now: Option<(&str, &str, Option<&[u8]>)>, url: &str, email: &str, ca: Option<&[u8]>) -> bool {
    now.is_some_and(|(at, account, trusted)| at == url && trusted == ca && (url != CLOUD_URL || account == email))
}

/// Whether a setup code (`stays`' arguments) brings another certificate at the
/// address this PC is on now: the question then says so, in place of the same
/// address twice.
pub fn certificate_changed(now: Option<(&str, &str, Option<&[u8]>)>, url: &str, ca: Option<&[u8]>) -> bool {
    now.is_some_and(|(at, _, trusted)| at == url && trusted != ca)
}

/// Whether `authority` (`host[:port]`) is the Cloud's name, or a name under it,
/// on any port: only the Cloud's own address may be used for it.
pub fn is_cloud_host(authority: &str) -> bool {
    let host = if authority.starts_with('[') { authority } else { authority.split(':').next().unwrap_or(authority) };
    let host = host.to_ascii_lowercase();
    host == CLOUD_HOST || host.strip_suffix(CLOUD_HOST).is_some_and(|sub| sub.ends_with('.'))
}

/// Whose account a setup code is for. Only the Cloud names one: another server
/// could claim any.
pub fn account_name(url: &str, email: &str) -> String {
    if url == CLOUD_URL && !email.is_empty() {
        email.to_string()
    } else {
        "Your own server".to_string()
    }
}

impl Account {
    /// "Free plan · 2 of 3 devices", or on Premium (its badge says so) "3 of 24 devices".
    pub fn plan_line(&self) -> String {
        let devices = (self.limits.devices > 0).then(|| format!("{} of {} devices", self.device_count, self.limits.devices));
        match (self.plan == "premium", devices) {
            (true, Some(d)) => d,
            (true, None) => "Premium".into(),
            (false, Some(d)) => format!("Free plan · {d}"),
            (false, None) => "Free plan".into(),
        }
    }

    /// The Account page's plan: "Free plan · 2 of 3 devices", or "Premium · 3 of 24 devices".
    pub fn page_plan_line(&self) -> String {
        match self.plan_line() {
            line if self.plan == "premium" && line != "Premium" => format!("Premium · {line}"),
            line => line,
        }
    }
}

/// A new password's keys, made as for a new account: a new salt, the sign-in
/// key's public half, and the content key wrapped with the new wrap key. The
/// content key stays the same, so devices and passkeys carry on.
pub struct NewKeys {
    pub kdf: Kdf,
    pub public_key: Vec<u8>,
    pub wrapped_key: Vec<u8>,
}

impl NewKeys {
    pub fn new(password: &str, content: &[u8]) -> Result<NewKeys, String> {
        let kdf = Kdf::new_random();
        let keys = Keys::new(&unlock_key(password, &kdf)?);
        Ok(NewKeys { public_key: keys.public_key(), wrapped_key: wrap(content, &keys.wrap_key, None), kdf })
    }

    /// `{"kdf", "publicKey", "wrappedKey"}`, as creating an account sends them.
    pub fn json(&self) -> serde_json::Map<String, serde_json::Value> {
        let mut m = serde_json::Map::new();
        m.insert("kdf".into(), serde_json::to_value(&self.kdf).expect("JSON"));
        m.insert("publicKey".into(), proto::b64url(&self.public_key).into());
        m.insert("wrappedKey".into(), proto::b64url(&self.wrapped_key).into());
        m
    }
}

/// This PC, as it signs in: its name, and which PC it is (`client::install_value`
/// for the Cloud), so that the account gives it its old place back instead
/// of another one (docs/protocol.md, "Apps sign in as a device").
pub struct NewDevice {
    pub name: String,
    pub install: Vec<u8>,
}

impl NewDevice {
    fn json(&self) -> serde_json::Value {
        serde_json::json!({ "name": self.name, "install": proto::b64url(&self.install) })
    }
}

/// This PC, signed in: its own token and the content key.
pub struct Session {
    pub name: String,
    pub token: String,
    pub key: Vec<u8>,
}

/// Why signing in or creating an account didn't work, when there's more to do
/// than read the message.
#[derive(Debug, Clone, PartialEq)]
pub enum CloudError {
    /// Every place on the plan is taken; these devices fill it.
    PlanFull { plan: String, limit: u32, devices: Vec<String> },
    /// The emailed code was wrong or expired: back to the code.
    BadCode(String),
    /// The address already has an account: back to the email.
    Exists(String),
    Other(Error),
}

impl CloudError {
    pub fn message(&self) -> String {
        match self {
            CloudError::PlanFull { plan, limit, .. } if plan == "premium" => {
                format!("Premium has room for {limit} devices, and they’re all in use. Remove one you don’t use any more.")
            }
            CloudError::PlanFull { limit, .. } => {
                format!("Your free plan has room for {limit} devices, and they’re all in use. Remove one you don’t use any more, or go Premium.")
            }
            CloudError::BadCode(m) | CloudError::Exists(m) => m.clone(),
            CloudError::Other(e) => e.message.clone(),
        }
    }
}

impl From<Error> for CloudError {
    fn from(e: Error) -> CloudError {
        CloudError::Other(e)
    }
}

impl From<String> for CloudError {
    fn from(m: String) -> CloudError {
        CloudError::Other(Error { kind: ErrorKind::Other, message: m })
    }
}

/// The account API before this PC has a token: signing in and creating an
/// account. Afterwards it's a device like any other (`Client`).
pub struct CloudApi {
    http: Client,
    /// Where the web app lives ("https://crosscopypaste.com"): passkeys
    /// answer as if asked there.
    origin: String,
}

impl CloudApi {
    pub fn new(server: &str) -> Result<CloudApi, Error> {
        Ok(CloudApi { http: Client::new(server, "", &[0; KEY_BYTES], None)?, origin: origin(server) })
    }

    /// The Cloud, answered by `fake`.
    #[cfg(test)]
    fn faked(fake: crate::client::Fake) -> CloudApi {
        CloudApi { http: Client::faked(CLOUD_URL, "", fake), origin: origin(CLOUD_URL) }
    }

    pub fn origin(&self) -> &str {
        &self.origin
    }

    /// Step 1 of signing in with a passkey: what the server asks it to sign.
    pub fn passkey_request(&self) -> Result<PasskeyRequest, CloudError> {
        let (status, data) = self.http.request("POST", "/api/passkey/login/start", Some(b"{}".to_vec()))?;
        if status != 200 {
            return Err(failure(status, &data).into());
        }
        Ok(PasskeyRequest::parse(&data)?)
    }

    /// Step 2: sends the passkey's answer (never its PRF output), which signs
    /// this PC in as a device. With PRF the passkey unlocks the content
    /// key here; without, what this PC kept does (`KeptPasskey`), and the first
    /// time the password (`PasskeySignIn::Unlock`).
    pub fn passkey_sign_in(&self, answer: &PasskeyAnswer, device: &NewDevice, kept: Option<&KeptPasskey>) -> Result<PasskeySignIn, CloudError> {
        let mut body = serde_json::json!({ "credential": answer.to_json(), "device": device.json() });
        if let Some(k) = kept {
            body["browser"] = k.pc.as_str().into();
        }
        let (status, data) = self.http.request("POST", "/api/passkey/login", Some(serde_json::to_vec(&body).expect("JSON")))?;
        match status {
            201 => {}
            403 => return Err(plan_full(&data).unwrap_or_else(|| failure(status, &data).into())),
            _ => return Err(failure(status, &data).into()),
        }
        Ok(passkey_session(&data, answer, kept)?)
    }

    /// What the free and premium plans give, for the welcome; None when the Cloud can't be reached.
    pub fn plans(&self) -> Option<(Limits, Limits)> {
        #[derive(Deserialize)]
        struct Status {
            free: Option<Limits>,
            premium: Option<Limits>,
        }
        let (status, body) = self.http.request("GET", "/api/status", None).ok()?;
        let s: Status = serde_json::from_slice(&body).ok().filter(|_| status == 200)?;
        Some((s.free?, s.premium?))
    }

    /// Signs this PC in as a device: a new one, or the place it had.
    pub fn sign_in(&self, email: &str, password: &str, device: &NewDevice) -> Result<Session, CloudError> {
        let (challenge, keys) = self.start(email, password)?;
        let body = serde_json::json!({
            "challenge": challenge,
            "signature": proto::b64url(&keys.sign("login", &challenge)),
            "device": device.json(),
        });
        self.session(self.http.request("POST", "/api/login", Some(serde_json::to_vec(&body).expect("JSON")))?, &keys, false)
    }

    /// Step 1 of creating an account: a code is emailed (or the address is told
    /// it has an account). The answer is the attempt the code is tied to, which
    /// finishing sends with it: somebody else's guesses, without it, don't use
    /// up the code's tries. Asking for a new code sends the attempt there is,
    /// which the new code joins, so the code from an earlier email still works;
    /// keep the attempt the server answers with.
    pub fn start_sign_up(&self, email: &str, attempt: Option<&str>) -> Result<String, CloudError> {
        #[derive(Deserialize)]
        struct Started {
            attempt: String,
        }
        let mut body = serde_json::json!({ "email": email });
        if let Some(a) = attempt.filter(|a| !a.is_empty()) {
            body["attempt"] = a.into();
        }
        let (status, data) = self.http.request("POST", "/api/signup", Some(serde_json::to_vec(&body).expect("JSON")))?;
        if status != 200 {
            return Err(failure(status, &data).into());
        }
        let s = serde_json::from_slice::<Started>(&data).ok().filter(|s| !s.attempt.is_empty());
        Ok(s.ok_or_else(|| "The server's answer wasn't what this app expects.".to_string())?.attempt)
    }

    /// Step 3: makes the account's salt and content key here, and its keys from
    /// the password, and creates the account with the emailed code and the
    /// attempt that asked for it (`start_sign_up`). This PC becomes its first
    /// device.
    pub fn finish_sign_up(&self, email: &str, attempt: &str, code: &str, password: &str, device: &NewDevice) -> Result<Session, CloudError> {
        let kdf = Kdf::new_random();
        let keys = Keys::new(&unlock_key(password, &kdf)?);
        let mut content = [0u8; KEY_BYTES];
        SystemRandom::new().fill(&mut content).expect("the system's random number generator");
        let new = NewKeys { kdf, public_key: keys.public_key(), wrapped_key: wrap(&content, &keys.wrap_key, None) };
        let mut body = new.json();
        body.insert("email".into(), email.into());
        body.insert("attempt".into(), attempt.into());
        body.insert("code".into(), code.into());
        body.insert("device".into(), device.json());
        self.session(self.http.request("POST", "/api/signup/finish", Some(serde_json::to_vec(&body).expect("JSON")))?, &keys, true)
    }

    /// After a passkey that can't unlock (`PendingUnlock`): proves the password,
    /// as when signing in, and only then gets the content key wrapped by it, as
    /// the device the passkey made.
    pub fn unlock(&self, pending: &PendingUnlock, password: &str) -> Result<Session, CloudError> {
        let (challenge, keys) = self.start(&pending.email, password)?;
        let body = serde_json::json!({ "challenge": challenge, "signature": proto::b64url(&keys.sign("get-key", &challenge)) });
        let device = self.http.with_token(&pending.token);
        let (status, data) = device.request("POST", "/device/key", Some(serde_json::to_vec(&body).expect("JSON")))?;
        match status {
            200 => {}
            401 => return Err("That isn’t your password.".to_string().into()),
            _ => return Err(failure(status, &data).into()),
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Key {
            wrapped_key: String,
        }
        let k: Key = serde_json::from_slice(&data).map_err(|_| "The server's answer wasn't what this app expects.".to_string())?;
        let wrapped = proto::unb64url(&k.wrapped_key).ok_or("The server's wrapped key isn't one.".to_string())?;
        Ok(Session { name: pending.name.clone(), token: pending.token.clone(), key: unwrap(&wrapped, &keys.wrap_key)? })
    }

    /// A fresh proof from the password, for one purpose ("delete-account",
    /// "change-password"…): `{"challenge", "signature"}` (docs/protocol.md,
    /// Proofs). A wrong password shows when it's used: the server answers 403.
    pub fn signed(&self, email: &str, password: &str, purpose: &str) -> Result<serde_json::Value, CloudError> {
        let (challenge, keys) = self.start(email, password)?;
        Ok(signature(&keys, purpose, &challenge))
    }

    /// A fresh proof from keys the password made earlier (`check_password`):
    /// only a new challenge is asked for.
    pub fn signed_with(&self, email: &str, keys: &Keys, purpose: &str) -> Result<serde_json::Value, CloudError> {
        let (challenge, _) = self.challenge(email)?;
        Ok(signature(keys, purpose, &challenge))
    }

    /// Checks the password at once, as `device` (the server
    /// gives the password's wrapped key only for the right one: POST
    /// /device/key), and keeps its keys for a proof a moment later: "Confirm
    /// it's you" before changing the email address.
    pub fn check_password(&self, device: &Client, email: &str, password: &str) -> Result<Keys, CloudError> {
        let (challenge, keys) = self.start(email, password)?;
        let (status, data) = device.request("POST", "/device/key", Some(serde_json::to_vec(&signature(&keys, "get-key", &challenge)).expect("JSON")))?;
        match status {
            200 => Ok(keys),
            // A wrong password gets 401 here (as when signing in); the
            // server's words tell this PC being signed out apart.
            401 if String::from_utf8_lossy(&data).contains("this device") => Err(crate::account::signed_out().into()),
            401 => Err("That isn’t your password.".to_string().into()),
            _ => Err(failure(status, &data).into()),
        }
    }

    fn start(&self, email: &str, password: &str) -> Result<(String, Keys), CloudError> {
        let (challenge, kdf) = self.challenge(email)?;
        Ok((challenge, Keys::new(&unlock_key(password, &kdf)?)))
    }

    /// A challenge to sign (it works once, for two minutes), and the
    /// account's password hashing.
    fn challenge(&self, email: &str) -> Result<(String, Kdf), CloudError> {
        #[derive(Deserialize)]
        struct Start {
            challenge: String,
            kdf: Kdf,
        }
        let body = serde_json::to_vec(&serde_json::json!({ "email": email })).expect("JSON");
        let (status, data) = self.http.request("POST", "/api/login/start", Some(body))?;
        if status != 200 {
            return Err(failure(status, &data).into());
        }
        let s: Start = serde_json::from_slice(&data).map_err(|_| "The server's answer wasn't what this app expects.".to_string())?;
        Ok((s.challenge, s.kdf))
    }

    fn session(&self, (status, data): (u16, Vec<u8>), keys: &Keys, sign_up: bool) -> Result<Session, CloudError> {
        match status {
            201 => {}
            400 if sign_up => return Err(CloudError::BadCode("That code isn’t right, or it expired. Check the email, or ask for a new one.".into())),
            409 if sign_up => return Err(CloudError::Exists("This address already has an account. Sign in instead.".into())),
            401 => return Err("Wrong email or password.".to_string().into()),
            403 => return Err(plan_full(&data).unwrap_or_else(|| failure(status, &data).into())),
            _ => return Err(failure(status, &data).into()),
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Signed {
            name: String,
            token: String,
            wrapped_key: String,
        }
        let s: Signed = serde_json::from_slice(&data).map_err(|_| "The server's answer wasn't what this app expects.".to_string())?;
        let wrapped = proto::unb64url(&s.wrapped_key).ok_or("The server's wrapped key isn't one.".to_string())?;
        Ok(Session { name: s.name, token: s.token, key: unwrap(&wrapped, &keys.wrap_key)? })
    }
}

/// `{"challenge", "signature"}`: `challenge` signed for `purpose`.
fn signature(keys: &Keys, purpose: &str, challenge: &str) -> serde_json::Value {
    serde_json::json!({ "challenge": challenge, "signature": proto::b64url(&keys.sign(purpose, challenge)) })
}

/// "https://host[:port]" of a server's address.
fn origin(server: &str) -> String {
    let s = server.trim_end_matches('/');
    match s.find("://") {
        Some(i) => match s[i + 3..].find('/') {
            Some(j) => s[..i + 3 + j].to_string(),
            None => s.to_string(),
        },
        None => s.to_string(),
    }
}

/// A request for a passkey, from the server's
/// `{"publicKey": PublicKeyCredentialRequestOptions}` (WebAuthn's JSON form).
#[derive(Debug, Clone, PartialEq)]
pub struct PasskeyRequest {
    pub challenge: String,
    pub rp_id: String,
    pub timeout_ms: u32,
    /// Credential IDs it may be; empty: any of the site's passkeys.
    pub allow: Vec<Vec<u8>>,
}

impl PasskeyRequest {
    /// Only for the Cloud's own passkeys: a browser lets a site ask for no
    /// other site's, and this app stands in for the browser.
    pub fn parse(data: &[u8]) -> Result<PasskeyRequest, String> {
        #[derive(Deserialize)]
        struct Descriptor {
            id: String,
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Options {
            challenge: String,
            rp_id: String,
            #[serde(default)]
            timeout: u32,
            #[serde(default)]
            allow_credentials: Vec<Descriptor>,
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Wrapper {
            public_key: Options,
        }
        let bad = || "The server's passkey request wasn't what this app expects.".to_string();
        let o = serde_json::from_slice::<Wrapper>(data).map_err(|_| bad())?.public_key;
        if o.challenge.is_empty() || o.rp_id != CLOUD_HOST {
            return Err(bad());
        }
        let allow = o.allow_credentials.iter().map(|d| proto::unb64url(&d.id).ok_or_else(bad)).collect::<Result<_, _>>()?;
        Ok(PasskeyRequest { challenge: o.challenge, rp_id: o.rp_id, timeout_ms: if o.timeout == 0 { 120_000 } else { o.timeout }, allow })
    }

    /// The clientDataJSON a browser at `origin` would make for this request.
    pub fn client_data(&self, origin: &str) -> Vec<u8> {
        serde_json::to_vec(&serde_json::json!({ "type": "webauthn.get", "challenge": self.challenge, "origin": origin, "crossOrigin": false }))
            .expect("JSON")
    }
}

/// A passkey's answer.
#[derive(Debug, Clone, Default)]
pub struct PasskeyAnswer {
    pub credential_id: Vec<u8>,
    pub client_data: Vec<u8>,
    pub authenticator_data: Vec<u8>,
    pub signature: Vec<u8>,
    pub user_handle: Vec<u8>,
    /// The PRF output, if the passkey has PRF. It stays on this PC.
    pub prf: Option<Vec<u8>>,
}

impl PasskeyAnswer {
    /// WebAuthn's AuthenticationResponseJSON, without clientExtensionResults
    /// (where the PRF output would be).
    pub fn to_json(&self) -> serde_json::Value {
        let id = proto::b64url(&self.credential_id);
        serde_json::json!({
            "id": id,
            "rawId": id,
            "type": "public-key",
            "response": {
                "clientDataJSON": proto::b64url(&self.client_data),
                "authenticatorData": proto::b64url(&self.authenticator_data),
                "signature": proto::b64url(&self.signature),
                "userHandle": proto::b64url(&self.user_handle),
            },
        })
    }
}

/// How signing in with a passkey ended.
pub enum PasskeySignIn {
    /// Signed in and unlocked: this PC's session, and the account's address.
    Done(Session, String),
    /// This PC is a device now, but the passkey can't unlock: the password has to.
    Unlock(PendingUnlock),
}

/// Signed in with a passkey that can't unlock (no PRF): the password has to
/// open the content key (`CloudApi::unlock`). The passkey's answer doesn't
/// have the key wrapped by the password, which would let whoever can use the
/// passkey guess the password offline: it comes once the password is proved.
pub struct PendingUnlock {
    pub email: String,
    /// The passkey that signed in, to keep a key for (`KeptPasskey`).
    pub credential_id: String,
    name: String,
    token: String,
}

impl PendingUnlock {
    /// This PC's token, to remove the device again if unlocking is given up.
    pub fn token(&self) -> &str {
        &self.token
    }
}

/// For a passkey that can't unlock by itself (no PRF): after the password was
/// entered once, the server keeps the content key wrapped with this key, and
/// gives it back only when the passkey signs in. The key stays on this PC, so
/// neither opens anything alone (docs/protocol.md, Passkeys).
#[derive(Debug, Clone, PartialEq)]
pub struct KeptPasskey {
    /// What this PC calls itself to the server: 16 random bytes.
    pub pc: String,
    pub key: Vec<u8>,
}

impl KeptPasskey {
    pub fn new_random() -> KeptPasskey {
        let (mut pc, mut key) = ([0u8; 16], vec![0u8; KEY_BYTES]);
        let random = SystemRandom::new();
        random.fill(&mut pc).expect("the system's random number generator");
        random.fill(&mut key).expect("the system's random number generator");
        KeptPasskey { pc: proto::b64url(&pc), key }
    }

    /// What the server keeps.
    pub fn wrap(&self, content: &[u8]) -> Vec<u8> {
        wrap(content, &self.key, None)
    }
}

/// The server's answer to a passkey, unlocked with its PRF output or with what
/// this PC kept, if it can be.
fn passkey_session(data: &[u8], answer: &PasskeyAnswer, kept: Option<&KeptPasskey>) -> Result<PasskeySignIn, String> {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Signed {
        name: String,
        token: String,
        email: String,
        passkey_wrapped_key: Option<String>,
        browser_wrapped_key: Option<String>,
    }
    let s: Signed = serde_json::from_slice(data).map_err(|_| "The server's answer wasn't what this app expects.".to_string())?;
    let open = |wrapped: &Option<String>, key: Option<Vec<u8>>| unwrap(&proto::unb64url(wrapped.as_deref()?)?, &key?).ok();
    let by_prf = open(&s.passkey_wrapped_key, answer.prf.as_deref().map(|prf| passkey_wrap_key(prf).to_vec()));
    let unlocked = by_prf.or_else(|| open(&s.browser_wrapped_key, kept.map(|k| k.key.clone())));
    if let Some(key) = unlocked {
        return Ok(PasskeySignIn::Done(Session { name: s.name, token: s.token, key }, s.email));
    }
    let credential_id = proto::b64url(&answer.credential_id);
    Ok(PasskeySignIn::Unlock(PendingUnlock { email: s.email, credential_id, name: s.name, token: s.token }))
}

/// The 403 of a full plan, with the devices that fill it.
pub fn plan_full(data: &[u8]) -> Option<CloudError> {
    #[derive(Deserialize)]
    struct Device {
        name: String,
    }
    #[derive(Deserialize)]
    struct Full {
        #[serde(default)]
        plan: String,
        #[serde(default)]
        limit: u32,
        #[serde(default)]
        devices: Vec<Device>,
    }
    let f: Full = serde_json::from_slice(data).ok()?;
    (f.limit > 0).then(|| CloudError::PlanFull { plan: f.plan, limit: f.limit, devices: f.devices.into_iter().map(|d| d.name).collect() })
}

fn failure(status: u16, data: &[u8]) -> Error {
    #[derive(Deserialize)]
    struct ApiError {
        error: String,
    }
    if status == 426 {
        return crate::client::too_old(data);
    }
    let message = match status {
        429 => "Too many tries. Wait a moment, then try again.".to_string(),
        _ => match serde_json::from_slice::<ApiError>(data) {
            Ok(e) if !e.error.is_empty() => crate::client::sentence(&e.error),
            _ => format!("The server answered with HTTP {status}."),
        },
    };
    Error { kind: ErrorKind::Other, message }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn hex(b: &[u8]) -> String {
        b.iter().map(|x| format!("{x:02x}")).collect()
    }

    fn unhex(s: &str) -> Vec<u8> {
        (0..s.len()).step_by(2).map(|i| u8::from_str_radix(&s[i..i + 2], 16).unwrap()).collect()
    }

    const UNLOCK: &str = "0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0";

    /// The protocol's Cloud test vectors (docs/protocol.md), as every app checks them.
    #[test]
    fn cloud_vectors() {
        let kdf = Kdf { kind: "argon2id".into(), salt: "EBESExQVFhcYGRobHB0eHw".into(), m: 65536, t: 3, p: 4 };
        assert_eq!(hex(&unlock_key("correct horse battery st\u{e4}ple", &kdf).unwrap()), UNLOCK);
        let keys = Keys::new(&unhex(UNLOCK));
        assert_eq!(proto::b64url(&keys.public_key()), "3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY");
        assert_eq!(
            proto::b64url(&keys.sign("login", "test-challenge")),
            "qk3yyxih2QtS_dNLU_zXgM23V5s1ocpSGCjzkpgautOjI29pqKDr-6wUtyHjLjBmqOCPTk7v9Dhl4JRX8fqFBw"
        );
        assert_eq!(hex(&keys.wrap_key), "2cc0a8282b7cb7a9dbd0493900e80fcca8a7710b9042f68765348f7443a58cc4");
        let wrapped = proto::unb64url("AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY").unwrap();
        let content = unwrap(&wrapped, &keys.wrap_key).unwrap();
        assert_eq!(proto::b64url(&content), "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA");
        assert_eq!(wrap(&content, &keys.wrap_key, Some(wrapped[..12].try_into().unwrap())), wrapped);
        assert!(unwrap(&wrapped, &[0; 32]).is_err());
    }

    /// A new password keeps the content key: wrapped again, with the keys a
    /// new salt makes from the new password.
    #[test]
    fn a_new_password_wraps_the_same_content_key() {
        let content = proto::unb64url("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA").unwrap();
        let new = NewKeys::new("Correct horse 8", &content).unwrap();
        assert_eq!((new.kdf.m, new.kdf.t, new.kdf.p), (65536, 3, 4));
        let keys = Keys::new(&unlock_key("Correct horse 8", &new.kdf).unwrap());
        assert_eq!(new.public_key, keys.public_key());
        assert_eq!(unwrap(&new.wrapped_key, &keys.wrap_key).unwrap(), content);
        assert!(unwrap(&new.wrapped_key, &Keys::new(&unlock_key("Correct horse 7", &new.kdf).unwrap()).wrap_key).is_err());
        let j = serde_json::Value::Object(new.json());
        assert_eq!(j["kdf"]["type"], "argon2id");
        assert_eq!(j["publicKey"], proto::b64url(&keys.public_key()));
        assert_eq!(proto::unb64url(j["wrappedKey"].as_str().unwrap()).unwrap().len(), 60);
        assert_ne!(NewKeys::new("Correct horse 8", &content).unwrap().kdf.salt, new.kdf.salt, "a new salt each time");
    }

    #[test]
    fn self_hosted_vector() {
        let keys = Keys::new(&unhex("000102030405060708090a0b0c0d0e"));
        assert_eq!(proto::b64url(&keys.public_key()), "cfgtw4MdXYDh4yXq11_wsHT1djeonaB7x0tHXef80Rg");
    }

    #[test]
    fn unsafe_kdf_parameters_are_refused() {
        let ok = Kdf { kind: "argon2id".into(), salt: "EBESExQVFhcYGRobHB0eHw".into(), m: 65536, t: 3, p: 4 };
        assert!(ok.checked().is_ok());
        for bad in [
            Kdf { m: 32768, ..ok.clone() },
            Kdf { t: 2, ..ok.clone() },
            Kdf { p: 1, ..ok.clone() },
            Kdf { m: 262_145, ..ok.clone() },
            Kdf { t: 5, ..ok.clone() },
            Kdf { p: 17, ..ok.clone() },
            Kdf { salt: "c2hvcnQ".into(), ..ok.clone() },
            Kdf { kind: "secret".into(), ..ok.clone() },
        ] {
            assert!(bad.checked().is_err(), "{bad:?}");
        }
        let new = Kdf::new_random();
        assert_eq!(new.checked().unwrap().len(), 16);
        assert_eq!((new.m, new.t, new.p), (65536, 3, 4));
    }

    #[test]
    fn password_rules_match_the_web() {
        assert!(Rules::check("Correct horse 7").ok());
        assert!(!Rules::check("Short 7a").length);
        assert!(!Rules::check("correct horse 7").upper);
        assert!(!Rules::check("CORRECT HORSE 7").lower);
        assert!(!Rules::check("Correct horse battery").digit);
        assert_eq!(Rules::check("correct horse").met(), 2);
        assert!(Rules::check(&"👋".repeat(10)).length);
    }

    #[test]
    fn wording() {
        let a = Account { email: "a@b.c".into(), plan: "free".into(), limits: Limits { devices: 3, clip_bytes: 16384 }, device_count: 2, ..Account::default() };
        assert_eq!(a.plan_line(), "Free plan · 2 of 3 devices");
        assert_eq!(a.page_plan_line(), "Free plan · 2 of 3 devices");
        let p = Account { plan: "premium".into(), limits: Limits { devices: 24, clip_bytes: 1 << 20 }, device_count: 5, ..a };
        assert_eq!(p.plan_line(), "5 of 24 devices");
        assert_eq!(p.page_plan_line(), "Premium · 5 of 24 devices");
        assert_eq!(Account { limits: Limits::default(), ..p }.page_plan_line(), "Premium");
    }

    #[test]
    fn prf_salt_is_webauthns() {
        assert_eq!(hex(&prf_salt(PASSKEY_PRF_INPUT)), "4c9407c2d03d57335f4b967b0b36de7c58518d6ec679bfd9441c331d8708eb3d");
    }

    /// The protocol's passkey vector: the PRF output's wrap key opens the content key.
    #[test]
    fn passkey_vector() {
        let prf: Vec<u8> = (0x40..0x60).collect();
        let key = passkey_wrap_key(&prf);
        assert_eq!(hex(&key), "b07aace778cb44012bb2a93c94b3f9cbb1bf732bde227af19841e03e8a029ad4");
        let wrapped = proto::unb64url("AAECAwQFBgcICQoLgTBHnuIyMAqqObX804zHxd9UYrmhBySz7wDKUHwKDkNROifiglfECAubR92mZRIg").unwrap();
        assert_eq!(proto::b64url(&unwrap(&wrapped, &key).unwrap()), "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA");
    }

    #[test]
    fn passkey_requests_and_answers() {
        let r = PasskeyRequest::parse(br#"{"publicKey":{"challenge":"abc","rpId":"crosscopypaste.com","timeout":120000,"userVerification":"required","allowCredentials":[{"type":"public-key","id":"AQID"}]}}"#).unwrap();
        assert_eq!(r, PasskeyRequest { challenge: "abc".into(), rp_id: "crosscopypaste.com".into(), timeout_ms: 120_000, allow: vec![vec![1, 2, 3]] });
        assert!(PasskeyRequest::parse(br#"{"publicKey":{"challenge":"","rpId":"crosscopypaste.com"}}"#).is_err());
        // Never another site's passkeys, whatever the server asks for.
        for rp in ["", "example.com", "evil.crosscopypaste.com", "CrossCopyPaste.com", "crosscopypaste.com."] {
            let req = format!(r#"{{"publicKey":{{"challenge":"abc","rpId":"{rp}"}}}}"#);
            assert!(PasskeyRequest::parse(req.as_bytes()).is_err(), "{rp}");
        }
        assert_eq!(CLOUD_URL, format!("https://{CLOUD_HOST}"));
        let cd: serde_json::Value = serde_json::from_slice(&r.client_data("https://crosscopypaste.com")).unwrap();
        assert_eq!(cd, serde_json::json!({ "type": "webauthn.get", "challenge": "abc", "origin": "https://crosscopypaste.com", "crossOrigin": false }));

        let a = PasskeyAnswer { credential_id: vec![1, 2, 3], user_handle: b"acct".to_vec(), prf: Some(vec![9; 32]), ..Default::default() };
        let j = a.to_json();
        assert_eq!(j["id"], "AQID");
        assert_eq!(j["response"]["userHandle"], "YWNjdA");
        assert!(j.get("clientExtensionResults").is_none(), "the PRF output must never be sent");
        assert!(!j.to_string().contains(&proto::b64url(&[9; 32])));

        assert_eq!(origin("https://crosscopypaste.com/"), "https://crosscopypaste.com");
        assert_eq!(origin("https://localhost:8443/some/path"), "https://localhost:8443");
    }

    /// The Cloud of the test vectors, for a passkey that can't unlock: the
    /// password's wrapped key only for a signature that proves the password,
    /// and to the device the passkey made. `busy` answers that with 429.
    fn key_server(busy: bool) -> crate::client::Fake {
        use ring::signature::{ED25519, UnparsedPublicKey};
        std::sync::Arc::new(move |method: &str, path: &str, token: &str, body: &[u8]| {
            let body: serde_json::Value = serde_json::from_slice(body).unwrap();
            match (method, path) {
                ("POST", "/api/login/start") => {
                    assert_eq!((token, &body), ("", &serde_json::json!({ "email": "a@b.c" })));
                    let kdf = serde_json::json!({ "type": "argon2id", "salt": "EBESExQVFhcYGRobHB0eHw", "m": 65536, "t": 3, "p": 4 });
                    (200, serde_json::to_vec(&serde_json::json!({ "challenge": "test-challenge", "kdf": kdf })).unwrap())
                }
                ("POST", "/device/key") if busy => (429, br#"{"error":"too many tries"}"#.to_vec()),
                ("POST", "/device/key") => {
                    assert_eq!(token, "device-token", "asked as the device the passkey made");
                    let signed = format!("ccopy v2 get-key:{}", body["challenge"].as_str().unwrap());
                    let signature = proto::unb64url(body["signature"].as_str().unwrap()).unwrap();
                    let public = proto::unb64url("3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY").unwrap();
                    match UnparsedPublicKey::new(&ED25519, public).verify(signed.as_bytes(), &signature) {
                        Ok(()) => (200, br#"{"wrappedKey":"AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY"}"#.to_vec()),
                        Err(_) => (401, br#"{"error":"wrong password"}"#.to_vec()),
                    }
                }
                _ => panic!("unexpected {method} {path}"),
            }
        })
    }

    #[test]
    fn a_passkey_without_prf_leaves_the_password_to_unlock() {
        let pending = PendingUnlock { email: "a@b.c".into(), credential_id: "AQID".into(), name: "PC".into(), token: "device-token".into() };
        let api = CloudApi::faked(key_server(false));
        let s = api.unlock(&pending, "correct horse battery st\u{e4}ple").unwrap();
        assert_eq!((proto::b64url(&s.key).as_str(), s.name.as_str(), s.token.as_str()), ("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", "PC", "device-token"));
        // A session isn't Debug (its key would show), so no unwrap_err.
        let refused = |r: Result<Session, CloudError>| r.err().expect("refused").message();
        assert_eq!(refused(api.unlock(&pending, "correct horse battery staple!")), "That isn’t your password.");
        let busy = CloudApi::faked(key_server(true)).unlock(&pending, "correct horse battery st\u{e4}ple");
        assert_eq!(refused(busy), "Too many tries. Wait a moment, then try again.");
    }

    /// Each code is tied to whoever asked for it: asking for a new one sends
    /// the attempt there is, which the new code joins (so the earlier email's
    /// code still works), and finishing sends the attempt the server answered.
    #[test]
    fn creating_an_account_sends_the_attempt() {
        use std::sync::{Arc, Mutex};
        // The fake Cloud's attempts, each with its codes; a third request is too many.
        let attempts = Arc::new(Mutex::new(Vec::<Vec<String>>::new()));
        let fake: crate::client::Fake = Arc::new(move |method: &str, path: &str, token: &str, body: &[u8]| {
            let body: serde_json::Value = serde_json::from_slice(body).unwrap();
            assert_eq!((method, token, body["email"].as_str()), ("POST", "", Some("new@b.c")));
            let mut attempts = attempts.lock().unwrap();
            let which = body["attempt"].as_str().and_then(|a| a.strip_prefix("attempt-")?.parse::<usize>().ok());
            match path {
                "/api/signup" if attempts.iter().map(Vec::len).sum::<usize>() == 2 => (429, br#"{"error":"too many tries"}"#.to_vec()),
                "/api/signup" => {
                    let i = match which {
                        Some(i) => i,
                        None if body.get("attempt").is_none() => {
                            attempts.push(Vec::new());
                            attempts.len() - 1
                        }
                        None => panic!("an attempt that isn't one: {body}"),
                    };
                    let code = format!("{}", 111111 * (attempts.iter().map(Vec::len).sum::<usize>() + 1));
                    attempts[i].push(code);
                    (200, format!(r#"{{"attempt":"attempt-{i}"}}"#).into_bytes())
                }
                "/api/signup/finish" if which.and_then(|i| attempts.get(i)).is_some_and(|codes| codes.iter().any(|c| body["code"] == c.as_str())) => {
                    // Which PC it is goes with its name, so signing in again takes the same place.
                    assert_eq!(body["device"], serde_json::json!({ "name": "PC", "install": proto::b64url(&[7; 32]) }));
                    let answer = serde_json::json!({ "id": "d1", "name": "PC", "token": "device-token", "wrappedKey": body["wrappedKey"] });
                    (201, serde_json::to_vec(&answer).unwrap())
                }
                "/api/signup/finish" => (400, br#"{"error":"wrong code"}"#.to_vec()),
                _ => panic!("unexpected {path}"),
            }
        });
        let api = CloudApi::faked(fake);
        let pc = NewDevice { name: "PC".into(), install: vec![7; 32] };
        let first = api.start_sign_up("new@b.c", None).unwrap();
        let again = api.start_sign_up("new@b.c", Some(&first)).unwrap();
        assert_eq!((first.as_str(), again.as_str()), ("attempt-0", "attempt-0"), "a new code joins the attempt");
        assert!(matches!(api.finish_sign_up("new@b.c", "attempt-9", "111111", "Correct horse 7", &pc), Err(CloudError::BadCode(_))));
        // The first email's code, arriving late, still works.
        let s = api.finish_sign_up("new@b.c", &again, "111111", "Correct horse 7", &pc).unwrap();
        assert_eq!((s.token.as_str(), s.key.len()), ("device-token", KEY_BYTES));
        assert_eq!(api.start_sign_up("new@b.c", Some(&again)).unwrap_err().message(), "Too many tries. Wait a moment, then try again.");

        // An answer without an attempt isn't one this app can finish with.
        let old: crate::client::Fake = Arc::new(|_: &str, _: &str, _: &str, _: &[u8]| (200, b"{}".to_vec()));
        assert_eq!(CloudApi::faked(old).start_sign_up("new@b.c", None).unwrap_err().message(), "The server's answer wasn't what this app expects.");
    }

    #[test]
    fn a_pc_that_kept_a_key_isnt_asked_for_the_password_again() {
        let content = proto::unb64url("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA").unwrap();
        let kept = KeptPasskey::new_random();
        assert_eq!(proto::unb64url(&kept.pc).unwrap().len(), 16);
        let answer = PasskeyAnswer { credential_id: vec![1, 2, 3], ..Default::default() };
        // A passkey's answer: never the password's wrapped key, nor its KDF.
        let data = serde_json::to_vec(&serde_json::json!({
            "id": "d1", "name": "PC", "token": "t", "email": "a@b.c",
            "browserWrappedKey": proto::b64url(&kept.wrap(&content)),
        }))
        .unwrap();
        match passkey_session(&data, &answer, Some(&kept)).unwrap() {
            PasskeySignIn::Done(s, email) => assert_eq!((s.key, email.as_str()), (content, "a@b.c")),
            PasskeySignIn::Unlock(_) => panic!("asked for the password again"),
        }
        // Nothing kept, or another key: the password.
        for other in [None, Some(KeptPasskey::new_random())] {
            match passkey_session(&data, &answer, other.as_ref()).unwrap() {
                PasskeySignIn::Unlock(p) => assert_eq!(p.credential_id, "AQID"),
                PasskeySignIn::Done(..) => panic!("opened without its key"),
            }
        }
    }

    #[test]
    fn a_full_plan_says_which_devices_fill_it() {
        let full = plan_full(br#"{"error":"x","plan":"free","limit":3,"devices":[{"id":"a","name":"Pixel 9"},{"id":"b","name":"Laptop"}]}"#).unwrap();
        assert_eq!(full, CloudError::PlanFull { plan: "free".into(), limit: 3, devices: vec!["Pixel 9".into(), "Laptop".into()] });
        assert!(full.message().starts_with("Your free plan has room for 3 devices"));
        assert!(plan_full(br#"{"error":"x"}"#).is_none());
    }

    #[test]
    fn a_setup_codes_secret_opens_the_content_key() {
        let secret: Vec<u8> = (0x60..0x80).collect();
        let wrapped = proto::unb64url("AAECAwQFBgcICQoLm554W_ilCxLpsgT8u_T6HJ9vw8a1p-3A6Is1qtdm9nxkvI-y-ts5ZZu3FRVtqVNy").unwrap();
        assert_eq!(proto::b64url(&setup_key(&secret, &wrapped).unwrap()), "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA");
        assert!(setup_key(&[0; 32], &wrapped).unwrap_err().contains("setup code"));
        assert!(setup_key(&secret, &[]).is_err());
    }

    /// A setup code for somebody else's account isn't joined without asking.
    #[test]
    fn joining_another_account() {
        let here = Some((CLOUD_URL, "ana@example.com", None));
        assert!(stays(here, CLOUD_URL, "ana@example.com", None));
        assert!(!stays(here, CLOUD_URL, "bob@example.com", None));
        assert!(!stays(here, "https://clips.example.com", "", None));
        assert!(!stays(None, CLOUD_URL, "ana@example.com", None));
        let own = Some(("https://clips.example.com", "", None));
        assert!(stays(own, "https://clips.example.com", "x", None));
        assert!(!stays(own, "https://other.example.com", "", None));
        assert_eq!(account_name(CLOUD_URL, "bob@example.com"), "bob@example.com");
        assert_eq!(account_name("https://clips.example.com", "bob@example.com"), "Your own server");
    }

    /// A setup code for the address this PC already uses, but with another
    /// certificate, may be somebody else answering there: it's asked about.
    #[test]
    fn another_certificate_at_the_same_address() {
        let (ours, theirs) = ([1u8; 32], [2u8; 32]);
        let here = Some(("https://192.168.1.10:8443", "", Some(&ours[..])));
        assert!(stays(here, "https://192.168.1.10:8443", "", Some(&ours)));
        assert!(!stays(here, "https://192.168.1.10:8443", "", Some(&theirs)));
        assert!(!stays(here, "https://192.168.1.10:8443", "", None), "Windows' certificates instead");
        assert!(!stays(Some(("https://192.168.1.10:8443", "", None)), "https://192.168.1.10:8443", "", Some(&theirs)), "a certificate of its own now");

        // The question says why it asks.
        assert!(!certificate_changed(here, "https://192.168.1.10:8443", Some(&ours)));
        assert!(certificate_changed(here, "https://192.168.1.10:8443", Some(&theirs)));
        assert!(certificate_changed(here, "https://192.168.1.10:8443", None));
        assert!(!certificate_changed(here, "https://192.168.1.11:8443", Some(&theirs)), "another server: it names both");
        assert!(!certificate_changed(None, "https://192.168.1.10:8443", Some(&theirs)), "not set up");
    }

    /// The Cloud's name, and every name under it, on any port.
    #[test]
    fn the_clouds_names() {
        for a in ["crosscopypaste.com", "crosscopypaste.com:8443", "www.crosscopypaste.com", "a.b.crosscopypaste.com:443", "WWW.CrossCopyPaste.com"] {
            assert!(is_cloud_host(a), "{a}");
        }
        for a in ["xcrosscopypaste.com", "crosscopypaste.com.example", "crosscopypaste.co", "clips.example.com:8443", "[fd00::10]:8443", "192.168.1.10:8443"] {
            assert!(!is_cloud_host(a), "{a}");
        }
    }
}
