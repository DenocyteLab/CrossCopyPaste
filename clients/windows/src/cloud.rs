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

    /// Signs a challenge from /api/login/start, for one purpose: "login" or
    /// "delete-account".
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
}

/// A Cloud account, as this PC sees it (GET /device).
#[derive(Debug, Clone, PartialEq, Default)]
pub struct Account {
    pub email: String,
    pub plan: String,
    pub limits: Limits,
    pub device_count: u32,
    pub premium: Option<Limits>,
}

/// Whether a setup code leaves this PC where it is: on the same server of its
/// own, or the same Cloud account. `now` is its server and account.
pub fn stays(now: Option<(&str, &str)>, url: &str, email: &str) -> bool {
    now.is_some_and(|(at, account)| at == url && (url != CLOUD_URL || account == email))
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
    /// this PC in as a new device. With PRF the passkey unlocks the content
    /// key here; without, what this PC kept does (`KeptPasskey`), and the first
    /// time the password (`PasskeySignIn::Unlock`).
    pub fn passkey_sign_in(&self, answer: &PasskeyAnswer, device_name: &str, kept: Option<&KeptPasskey>) -> Result<PasskeySignIn, CloudError> {
        let mut body = serde_json::json!({ "credential": answer.to_json(), "device": { "name": device_name } });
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

    /// Signs this PC in as a new device named `device_name`.
    pub fn sign_in(&self, email: &str, password: &str, device_name: &str) -> Result<Session, CloudError> {
        let (challenge, keys) = self.start(email, password)?;
        let body = serde_json::json!({
            "challenge": challenge,
            "signature": proto::b64url(&keys.sign("login", &challenge)),
            "device": { "name": device_name },
        });
        self.session(self.http.request("POST", "/api/login", Some(serde_json::to_vec(&body).expect("JSON")))?, &keys, false)
    }

    /// Step 1 of creating an account: a code is emailed (or the address is told it has an account).
    pub fn start_sign_up(&self, email: &str) -> Result<(), CloudError> {
        let body = serde_json::to_vec(&serde_json::json!({ "email": email })).expect("JSON");
        let (status, data) = self.http.request("POST", "/api/signup", Some(body))?;
        if (200..300).contains(&status) { Ok(()) } else { Err(failure(status, &data).into()) }
    }

    /// Step 3: makes the account's salt and content key here, and its keys from
    /// the password, and creates the account with the emailed code. This PC
    /// becomes its first device.
    pub fn finish_sign_up(&self, email: &str, code: &str, password: &str, device_name: &str) -> Result<Session, CloudError> {
        let kdf = Kdf::new_random();
        let keys = Keys::new(&unlock_key(password, &kdf)?);
        let mut content = [0u8; KEY_BYTES];
        SystemRandom::new().fill(&mut content).expect("the system's random number generator");
        let body = serde_json::json!({
            "email": email,
            "code": code,
            "kdf": kdf,
            "publicKey": proto::b64url(&keys.public_key()),
            "wrappedKey": proto::b64url(&wrap(&content, &keys.wrap_key, None)),
            "device": { "name": device_name },
        });
        self.session(self.http.request("POST", "/api/signup/finish", Some(serde_json::to_vec(&body).expect("JSON")))?, &keys, true)
    }

    /// A fresh signature from the password, for deleting the account.
    pub fn signed_to_delete(&self, email: &str, password: &str) -> Result<serde_json::Value, CloudError> {
        let (challenge, keys) = self.start(email, password)?;
        Ok(serde_json::json!({ "challenge": challenge, "signature": proto::b64url(&keys.sign("delete-account", &challenge)) }))
    }

    fn start(&self, email: &str, password: &str) -> Result<(String, Keys), CloudError> {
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
        Ok((s.challenge, Keys::new(&unlock_key(password, &s.kdf)?)))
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
        if o.challenge.is_empty() || o.rp_id.is_empty() {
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

/// Signed in with a passkey that can't unlock (no PRF): the password opens the
/// content key here, with no second sign-in.
pub struct PendingUnlock {
    pub email: String,
    /// The passkey that signed in, to keep a key for (`KeptPasskey`).
    pub credential_id: String,
    name: String,
    token: String,
    kdf: Kdf,
    wrapped: Vec<u8>,
}

impl PendingUnlock {
    pub fn unlock(&self, password: &str) -> Result<Session, String> {
        let keys = Keys::new(&unlock_key(password, &self.kdf)?);
        let key = unwrap(&self.wrapped, &keys.wrap_key).map_err(|_| "That isn’t your password.".to_string())?;
        Ok(Session { name: self.name.clone(), token: self.token.clone(), key })
    }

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
        kdf: Kdf,
        wrapped_key: String,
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
    let wrapped = proto::unb64url(&s.wrapped_key).ok_or("The server's wrapped key isn't one.".to_string())?;
    let credential_id = proto::b64url(&answer.credential_id);
    Ok(PasskeySignIn::Unlock(PendingUnlock { email: s.email, credential_id, name: s.name, token: s.token, kdf: s.kdf, wrapped }))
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
        let a = Account { email: "a@b.c".into(), plan: "free".into(), limits: Limits { devices: 3 }, device_count: 2, premium: None };
        assert_eq!(a.plan_line(), "Free plan · 2 of 3 devices");
        let p = Account { plan: "premium".into(), limits: Limits { devices: 24 }, device_count: 5, ..a };
        assert_eq!(p.plan_line(), "5 of 24 devices");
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
        assert!(PasskeyRequest::parse(br#"{"publicKey":{"challenge":"","rpId":"x"}}"#).is_err());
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

    #[test]
    fn a_passkey_without_prf_leaves_the_password_to_unlock() {
        let kdf = Kdf { kind: "argon2id".into(), salt: "EBESExQVFhcYGRobHB0eHw".into(), m: 65536, t: 3, p: 4 };
        let wrapped = proto::unb64url("AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY").unwrap();
        let pending = PendingUnlock { email: "a@b.c".into(), credential_id: "AQID".into(), name: "PC".into(), token: "t".into(), kdf, wrapped };
        let s = pending.unlock("correct horse battery st\u{e4}ple").unwrap();
        assert_eq!(proto::b64url(&s.key), "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA");
    }

    #[test]
    fn a_pc_that_kept_a_key_isnt_asked_for_the_password_again() {
        let content = proto::unb64url("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA").unwrap();
        let kept = KeptPasskey::new_random();
        assert_eq!(proto::unb64url(&kept.pc).unwrap().len(), 16);
        let answer = PasskeyAnswer { credential_id: vec![1, 2, 3], ..Default::default() };
        let data = serde_json::to_vec(&serde_json::json!({
            "name": "PC", "token": "t", "email": "a@b.c",
            "kdf": { "type": "argon2id", "salt": "EBESExQVFhcYGRobHB0eHw", "m": 65536, "t": 3, "p": 4 },
            "wrappedKey": proto::b64url(&[0; 60]),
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
        let here = Some((CLOUD_URL, "ana@example.com"));
        assert!(stays(here, CLOUD_URL, "ana@example.com"));
        assert!(!stays(here, CLOUD_URL, "bob@example.com"));
        assert!(!stays(here, "https://clips.example.com", ""));
        assert!(!stays(None, CLOUD_URL, "ana@example.com"));
        assert!(stays(Some(("https://clips.example.com", "")), "https://clips.example.com", "x"));
        assert!(!stays(Some(("https://clips.example.com", "")), "https://other.example.com", ""));
        assert_eq!(account_name(CLOUD_URL, "bob@example.com"), "bob@example.com");
        assert_eq!(account_name("https://clips.example.com", "bob@example.com"), "Your own server");
    }
}
