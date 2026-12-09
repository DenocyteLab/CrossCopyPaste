//! The Account page (Cross Copy Paste Cloud): what it shows, and the requests
//! that change the account, made with this PC's own token (docs/protocol.md,
//! "From an app"). What needs a fresh proof sends one: a signature from the
//! password (`CloudApi::signed`), or a passkey's answer.

use crate::client::{Client, Error, ErrorKind, sentence};
use crate::cloud::{CLOUD_HOST, NewKeys, PasskeyRequest};
use crate::proto;
use serde::Deserialize;
use serde_json::{Map, Value, json};

/// What a fresh proof is for (docs/protocol.md, Proofs).
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Purpose {
    ChangePassword,
    ChangeEmail,
    AddPasskey,
    DeleteAccount,
}

impl Purpose {
    /// The word the proof is signed for.
    pub fn word(self) -> &'static str {
        match self {
            Purpose::ChangePassword => "change-password",
            Purpose::ChangeEmail => "change-email",
            Purpose::AddPasskey => "add-passkey",
            Purpose::DeleteAccount => "delete-account",
        }
    }
}

/// A fresh proof, as it starts a request's body: `{"challenge", "signature"}`
/// from the password, or `{"passkey": <answer>}`.
#[derive(Debug, Clone, PartialEq)]
pub enum Proof {
    Signed(Value),
    Passkey(Value),
}

impl Proof {
    /// What a 403 says after it: `wrong_password` for the password's
    /// signature; for a passkey's answer, the server's own words ("That
    /// passkey isn't on any account…").
    fn wrong(&self, wrong_password: &'static str) -> Option<&'static str> {
        matches!(self, Proof::Signed(_)).then_some(wrong_password)
    }

    fn body(&self) -> Map<String, Value> {
        match self {
            Proof::Signed(Value::Object(m)) => m.clone(),
            Proof::Signed(_) => Map::new(),
            Proof::Passkey(answer) => Map::from_iter([("passkey".to_string(), answer.clone())]),
        }
    }
}

/// The body of `POST /device/account/password`: the proof and the new keys.
pub fn password_body(proof: &Proof, new: &NewKeys) -> Value {
    let mut body = proof.body();
    body.extend(new.json());
    Value::Object(body)
}

/// The body of `POST /device/account/email`.
pub fn email_body(proof: &Proof, email: &str) -> Value {
    let mut body = proof.body();
    body.insert("email".into(), email.into());
    Value::Object(body)
}

/// One of the account's passkeys (GET /device/passkeys).
#[derive(Debug, Clone, PartialEq)]
pub struct Passkey {
    pub id: String,
    /// Where it's kept: "iCloud Keychain", "Windows Hello"…
    pub name: String,
    /// base64url, as passkeys.json keeps it.
    pub credential_id: String,
    /// It has PRF, so it opens the content key by itself.
    pub unlocks: bool,
    pub created: i64,
    pub last_used: Option<i64>,
}

/// The account's passkeys, and the server's time (for "Used today").
#[derive(Debug, Clone, PartialEq, Default)]
pub struct PasskeyList {
    pub passkeys: Vec<Passkey>,
    pub now: i64,
}

impl PasskeyList {
    pub fn parse(data: &[u8]) -> Result<PasskeyList, Error> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Item {
            id: String,
            #[serde(default)]
            name: String,
            #[serde(default)]
            credential_id: String,
            #[serde(default)]
            unlocks: bool,
            #[serde(default)]
            created: String,
            #[serde(default)]
            last_used: String,
        }
        #[derive(Deserialize)]
        struct List {
            passkeys: Vec<Item>,
            #[serde(default)]
            now: String,
        }
        let l: List = serde_json::from_slice(data).map_err(|_| unexpected())?;
        let passkeys = l
            .passkeys
            .into_iter()
            .map(|p| Passkey {
                name: if p.name.is_empty() { "Passkey".into() } else { p.name },
                id: p.id,
                credential_id: p.credential_id,
                unlocks: p.unlocks,
                created: parse_time(&p.created).unwrap_or(0),
                last_used: parse_time(&p.last_used),
            })
            .collect();
        Ok(PasskeyList { passkeys, now: parse_time(&l.now).unwrap_or_else(now) })
    }
}

/// What the server asks a new passkey to be, from its
/// `{"publicKey": PublicKeyCredentialCreationOptions}` (WebAuthn's JSON form).
#[derive(Debug, Clone, PartialEq)]
pub struct PasskeyCreation {
    pub challenge: String,
    pub rp_id: String,
    pub rp_name: String,
    /// The user handle: the account's ID.
    pub user_id: Vec<u8>,
    pub user_name: String,
    pub user_display_name: String,
    /// COSE algorithms, most wanted first.
    pub algorithms: Vec<i32>,
    pub timeout_ms: u32,
    /// The account's passkeys, so the same authenticator isn't added twice.
    pub exclude: Vec<Vec<u8>>,
}

impl PasskeyCreation {
    /// Only for the Cloud's own passkeys, as a browser at its address would.
    pub fn parse(data: &[u8]) -> Result<PasskeyCreation, String> {
        #[derive(Deserialize)]
        struct Rp {
            id: String,
            #[serde(default)]
            name: String,
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct User {
            id: String,
            #[serde(default)]
            name: String,
            #[serde(default)]
            display_name: String,
        }
        #[derive(Deserialize)]
        struct Param {
            #[serde(rename = "type")]
            kind: String,
            alg: i32,
        }
        #[derive(Deserialize)]
        struct Descriptor {
            id: String,
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Options {
            rp: Rp,
            user: User,
            challenge: String,
            #[serde(default)]
            pub_key_cred_params: Vec<Param>,
            #[serde(default)]
            timeout: u32,
            #[serde(default)]
            exclude_credentials: Vec<Descriptor>,
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Wrapper {
            public_key: Options,
        }
        let bad = || "The server's passkey request wasn't what this app expects.".to_string();
        let o = serde_json::from_slice::<Wrapper>(data).map_err(|_| bad())?.public_key;
        let user_id = proto::unb64url(&o.user.id).filter(|id| (1..=64).contains(&id.len())).ok_or_else(bad)?;
        let algorithms: Vec<i32> = o.pub_key_cred_params.iter().filter(|p| p.kind == "public-key").map(|p| p.alg).collect();
        if o.challenge.is_empty() || o.rp.id != CLOUD_HOST || algorithms.is_empty() {
            return Err(bad());
        }
        let exclude = o.exclude_credentials.iter().map(|d| proto::unb64url(&d.id).ok_or_else(bad)).collect::<Result<_, _>>()?;
        Ok(PasskeyCreation {
            challenge: o.challenge,
            rp_name: if o.rp.name.is_empty() { o.rp.id.clone() } else { o.rp.name },
            rp_id: o.rp.id,
            user_id,
            user_display_name: if o.user.display_name.is_empty() { o.user.name.clone() } else { o.user.display_name },
            user_name: o.user.name,
            algorithms,
            timeout_ms: if o.timeout == 0 { 120_000 } else { o.timeout },
            exclude,
        })
    }

    /// The clientDataJSON a browser at `origin` would make for it.
    pub fn client_data(&self, origin: &str) -> Vec<u8> {
        serde_json::to_vec(&json!({ "type": "webauthn.create", "challenge": self.challenge, "origin": origin, "crossOrigin": false })).expect("JSON")
    }
}

/// A new passkey, as Windows made it.
#[derive(Debug, Clone, Default)]
pub struct NewPasskey {
    pub credential_id: Vec<u8>,
    pub client_data: Vec<u8>,
    pub attestation_object: Vec<u8>,
    /// How it was reached: "internal" (Windows Hello), "usb", "nfc", "ble",
    /// "hybrid" (a phone); empty if Windows didn't say.
    pub transport: String,
    /// It said it has PRF (it may still give the output only when signing).
    pub prf_enabled: bool,
    /// The PRF output, if it gave it at once. It never leaves this PC.
    pub prf: Option<Vec<u8>>,
}

impl NewPasskey {
    /// WebAuthn's RegistrationResponseJSON, with empty clientExtensionResults:
    /// a PRF output never leaves this PC.
    pub fn to_json(&self) -> Value {
        let id = proto::b64url(&self.credential_id);
        let mut j = json!({
            "id": id,
            "rawId": id,
            "type": "public-key",
            "response": {
                "clientDataJSON": proto::b64url(&self.client_data),
                "attestationObject": proto::b64url(&self.attestation_object),
                "transports": if self.transport.is_empty() { vec![] } else { vec![self.transport.clone()] },
            },
            "clientExtensionResults": {},
        });
        if !self.transport.is_empty() {
            j["authenticatorAttachment"] = if self.transport == "internal" { "platform" } else { "cross-platform" }.into();
        }
        j
    }
}

/// A promo code, checked (POST /device/promo): how much it takes off, and the price with it.
#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct Promo {
    pub code: String,
    pub percent: u32,
    #[serde(default)]
    pub price: String,
}

impl Promo {
    /// It covers the whole price: Premium at once, without paying.
    pub fn free(&self) -> bool {
        self.percent >= 100
    }
}

/// The Account page's requests, as this PC.
impl Client {
    /// The account's passkeys.
    pub fn account_passkeys(&self) -> Result<PasskeyList, Error> {
        let (status, data) = self.request("GET", "/device/passkeys", None)?;
        PasskeyList::parse(&answer(status, &data, None)?)
    }

    /// A request for one of the account's passkeys, to confirm `purpose` with.
    pub fn passkey_to_confirm(&self, purpose: Purpose) -> Result<PasskeyRequest, Error> {
        let body = json!({ "purpose": purpose.word() });
        let (status, data) = self.request("POST", "/device/passkey/confirm/start", Some(serde_json::to_vec(&body).expect("JSON")))?;
        PasskeyRequest::parse(&answer(status, &data, None)?).map_err(other)
    }

    /// A new password: the same content key, wrapped with its keys. Devices
    /// stay signed in; the account's browsers are signed out.
    pub fn change_password(&self, proof: &Proof, new: &NewKeys) -> Result<(), Error> {
        let (status, data) = self.request("POST", "/device/account/password", Some(serde_json::to_vec(&password_body(proof, new)).expect("JSON")))?;
        answer(status, &data, proof.wrong("That isn’t your current password.")).map(drop)
    }

    /// Starts moving the account to `email`: a link goes there. A 400 about
    /// the address (not an email address, the one it uses, can't receive
    /// email) is the field's; one about the proof (it expired) isn't.
    pub fn change_email(&self, proof: &Proof, email: &str) -> Result<(), Error> {
        let (status, data) = self.request("POST", "/device/account/email", Some(serde_json::to_vec(&email_body(proof, email)).expect("JSON")))?;
        match answer(status, &data, proof.wrong(WRONG_PASSWORD)) {
            Err(e) if status == 400 && server_said(&data).contains("address") => Err(Error { kind: ErrorKind::Invalid, ..e }),
            result => result.map(drop),
        }
    }

    /// Sends the waiting change's link again (a new one).
    pub fn email_again(&self) -> Result<(), Error> {
        let (status, data) = self.request("POST", "/device/account/email/again", Some(b"{}".to_vec()))?;
        answer(status, &data, None).map(drop)
    }

    /// Cancels the waiting change of address.
    pub fn cancel_email_change(&self) -> Result<(), Error> {
        let (status, data) = self.request("DELETE", "/device/account/email", None)?;
        answer(status, &data, None).map(drop)
    }

    /// Step 1 of adding a passkey: what to make, after a fresh proof.
    pub fn add_passkey_start(&self, proof: &Proof) -> Result<PasskeyCreation, Error> {
        let body = Value::Object(proof.body());
        let (status, data) = self.request("POST", "/device/passkeys/start", Some(serde_json::to_vec(&body).expect("JSON")))?;
        PasskeyCreation::parse(&answer(status, &data, proof.wrong(WRONG_PASSWORD))?).map_err(other)
    }

    /// Step 2: the new passkey, and the content key wrapped with its PRF key if it has PRF.
    pub fn add_passkey(&self, passkey: &NewPasskey, wrapped: Option<&[u8]>) -> Result<Passkey, Error> {
        let mut body = json!({ "credential": passkey.to_json() });
        if let Some(w) = wrapped {
            body["wrappedKey"] = proto::b64url(w).into();
        }
        let (status, data) = self.request("POST", "/device/passkeys", Some(serde_json::to_vec(&body).expect("JSON")))?;
        let data = answer(status, &data, None)?;
        #[derive(Deserialize)]
        struct Added {
            passkey: Value,
        }
        let added: Added = serde_json::from_slice(&data).map_err(|_| unexpected())?;
        let list = serde_json::to_vec(&json!({ "passkeys": [added.passkey] })).expect("JSON");
        PasskeyList::parse(&list)?.passkeys.pop().ok_or_else(unexpected)
    }

    pub fn remove_passkey(&self, id: &str) -> Result<(), Error> {
        let path = format!("/device/passkeys/{}", percent_path(id));
        let (status, data) = self.request("DELETE", &path, None)?;
        answer(status, &data, None).map(drop)
    }

    /// Deletes the whole Cloud account, with a fresh proof.
    pub fn delete_account(&self, proof: &Proof) -> Result<(), Error> {
        let body = Value::Object(proof.body());
        let (status, data) = self.request("DELETE", "/device/account", Some(serde_json::to_vec(&body).expect("JSON")))?;
        answer(status, &data, proof.wrong(WRONG_PASSWORD)).map(drop)
    }

    /// Checks a promo code, without using it.
    pub fn check_promo(&self, code: &str) -> Result<Promo, Error> {
        let (status, data) = self.request("POST", "/device/promo", Some(serde_json::to_vec(&json!({ "code": code })).expect("JSON")))?;
        serde_json::from_slice(&promo_answer(status, &data)?).map_err(|_| unexpected())
    }

    /// Premium with a code that covers the whole price. Premium already (an
    /// answer that got lost) is as good.
    pub fn premium_with(&self, code: &str) -> Result<(), Error> {
        let (status, data) = self.request("POST", "/device/premium", Some(serde_json::to_vec(&json!({ "code": code })).expect("JSON")))?;
        match status {
            409 => Ok(()),
            _ => promo_answer(status, &data).map(drop),
        }
    }
}

const WRONG_PASSWORD: &str = "That isn’t your password.";

fn promo_answer(status: u16, data: &[u8]) -> Result<Vec<u8>, Error> {
    match status {
        404 if !server_said(data).is_empty() => Err(Error::new(ErrorKind::Invalid, "That code isn’t right, or it was used or has expired.")),
        _ => answer(status, data, None),
    }
}

/// The body of a 2xx answer, or what went wrong, as the Account page says it.
/// `wrong_password`: what a 403 means after the password's proof (a 403
/// after a passkey's says why in the server's words).
fn answer(status: u16, data: &[u8], wrong_password: Option<&str>) -> Result<Vec<u8>, Error> {
    #[derive(Deserialize, Default)]
    struct ApiError {
        #[serde(default)]
        suspended: bool,
    }
    let said = server_said(data);
    match status {
        200..=299 => Ok(data.to_vec()),
        401 => Err(signed_out()),
        403 if serde_json::from_slice::<ApiError>(data).unwrap_or_default().suspended => Err(Error::new(ErrorKind::Suspended, sentence_of(&said))),
        403 if wrong_password.is_some() => Err(other(wrong_password.unwrap_or_default().into())),
        404 | 405 if said.is_empty() => Err(other("The server doesn't know this request. Update this app.".into())),
        426 => Err(crate::client::too_old(data)),
        429 if said.is_empty() => Err(other("Too many tries. Wait a moment, then try again.".into())),
        _ if said.is_empty() => Err(other(format!("The server answered with HTTP {status}."))),
        _ => Err(other(sentence_of(&said))),
    }
}

/// This PC was signed out of the Cloud elsewhere.
pub fn signed_out() -> Error {
    Error::new(ErrorKind::Removed, "This PC was signed out. It was removed in the web app, or your password was reset: sign in again.")
}

/// The server's `{"error"}`, or "".
fn server_said(data: &[u8]) -> String {
    #[derive(Deserialize)]
    struct ApiError {
        error: String,
    }
    serde_json::from_slice::<ApiError>(data).map(|e| e.error).unwrap_or_default()
}

/// The server's words as a sentence, with typographic apostrophes, as the
/// app writes its own: "that address can't receive email" → "That address can’t receive email."
fn sentence_of(said: &str) -> String {
    sentence(said).replace('\'', "’")
}

fn other(message: String) -> Error {
    Error::new(ErrorKind::Other, message)
}

fn unexpected() -> Error {
    other("The server's answer wasn't what this app expects.".into())
}

/// A passkey's ID as a path segment (the server's are base64url or hex, but
/// nothing else gets through as it is).
fn percent_path(id: &str) -> String {
    id.bytes().map(|b| if b.is_ascii_alphanumeric() || b"-_.~".contains(&b) { (b as char).to_string() } else { format!("%{b:02X}") }).collect()
}

/// What's wrong with a new password, before anything is sent: the rules (at
/// least 10 characters, an uppercase letter, a lowercase letter and a number),
/// and the two copies.
pub fn new_password_problem(new: &str, repeat: &str) -> Option<&'static str> {
    if !crate::cloud::Rules::check(new).ok() {
        Some("Choose a new password that meets all four rules.")
    } else if new != repeat {
        Some("The new passwords aren’t the same.")
    } else {
        None
    }
}

// ---- Words for the page ----

/// Go Premium's lines: "Clips up to about 150,000 words (a whole novel),
/// instead of about 2,500" and "Up to 24 devices, instead of 3" (`now`: the
/// plan's limits until then). Once on Premium (`now` None), without "instead".
pub fn premium_lines(premium: crate::cloud::Limits, now: Option<crate::cloud::Limits>) -> (String, String) {
    let mut words = format!("Clips up to {}", proto::clip_size(premium.clip_bytes));
    let mut devices = if premium.devices > 0 { format!("Up to {} devices", premium.devices) } else { String::new() };
    if let Some(now) = now {
        if now.clip_bytes > 0 {
            words += &format!(", instead of {}", proto::clip_words(now.clip_bytes).trim_end_matches(" words"));
        }
        if now.devices > 0 && !devices.is_empty() {
            devices += &format!(", instead of {}", now.devices);
        }
    }
    (words, devices)
}

/// "Added 1 Dec 2026 · Used today"; `now` is the server's time.
pub fn passkey_line(p: &Passkey, now: i64) -> String {
    let used = match p.last_used {
        None => "Not used yet".to_string(),
        Some(t) => match local_day(now) - local_day(t) {
            ..=0 => "Used today".into(),
            1 => "Used yesterday".into(),
            d @ 2..7 => format!("Used {d} days ago"),
            _ => format!("Used on {}", day(t)),
        },
    };
    format!("Added {} · {used}", day(p.created))
}

const MONTHS: [&str; 12] = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];

/// A date like "1 Dec 2026", on this PC's calendar.
pub fn day(t: i64) -> String {
    let (y, m, d) = civil(local_day(t));
    format!("{d} {} {y}", &MONTHS[m as usize - 1][..3])
}

/// A date like "9 January 2027".
pub fn long_day(t: i64) -> String {
    let (y, m, d) = civil(local_day(t));
    format!("{d} {} {y}", MONTHS[m as usize - 1])
}

/// The day, counted from 1970-01-01, of a time on this PC's clock.
fn local_day(t: i64) -> i64 {
    (t + local_offset(t)).div_euclid(86_400)
}

/// How far this PC's clock is from UTC at `t`, in seconds (summer time included).
#[cfg(windows)]
fn local_offset(t: i64) -> i64 {
    use windows_sys::Win32::Foundation::SYSTEMTIME;
    use windows_sys::Win32::System::Time::SystemTimeToTzSpecificLocalTime;
    let (y, m, d) = civil(t.div_euclid(86_400));
    let secs = t.rem_euclid(86_400);
    let utc = SYSTEMTIME {
        wYear: y as u16,
        wMonth: m as u16,
        wDayOfWeek: 0,
        wDay: d as u16,
        wHour: (secs / 3600) as u16,
        wMinute: (secs / 60 % 60) as u16,
        wSecond: (secs % 60) as u16,
        wMilliseconds: 0,
    };
    let mut local: SYSTEMTIME = unsafe { std::mem::zeroed() };
    if unsafe { SystemTimeToTzSpecificLocalTime(std::ptr::null(), &utc, &mut local) } == 0 {
        return 0;
    }
    let local_secs = days_from_civil(local.wYear as i64, local.wMonth as u32, local.wDay as u32) * 86_400
        + local.wHour as i64 * 3600
        + local.wMinute as i64 * 60
        + local.wSecond as i64;
    local_secs - t
}

/// Elsewhere (the tests), UTC.
#[cfg(not(windows))]
fn local_offset(_: i64) -> i64 {
    0
}

/// Now, in seconds since 1970.
pub fn now() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map_or(0, |d| d.as_secs() as i64)
}

/// Seconds since 1970 of an RFC 3339 time, as the server writes them:
/// "2026-12-09T10:15:30.123Z", "2026-12-09T11:15:30+01:00". None for "".
pub fn parse_time(s: &str) -> Option<i64> {
    let b = s.as_bytes();
    let num = |r: std::ops::Range<usize>| -> Option<i64> { s.get(r).filter(|t| t.bytes().all(|c| c.is_ascii_digit()))?.parse().ok() };
    if b.len() < 20 || b[4] != b'-' || b[7] != b'-' || !matches!(b[10], b'T' | b't' | b' ') || b[13] != b':' || b[16] != b':' {
        return None;
    }
    let (y, mo, d) = (num(0..4)?, num(5..7)?, num(8..10)?);
    let (h, mi, sec) = (num(11..13)?, num(14..16)?, num(17..19)?);
    if !(1..=12).contains(&mo) || !(1..=31).contains(&d) || h > 23 || mi > 59 || sec > 60 {
        return None;
    }
    let mut i = 19;
    if b[i] == b'.' {
        i += 1;
        while i < b.len() && b[i].is_ascii_digit() {
            i += 1;
        }
    }
    let offset = match b.get(i)? {
        b'Z' | b'z' if i + 1 == b.len() => 0,
        sign @ (b'+' | b'-') if i + 6 == b.len() && b[i + 3] == b':' => {
            let o = num(i + 1..i + 3)? * 3600 + num(i + 4..i + 6)? * 60;
            if *sign == b'+' { o } else { -o }
        }
        _ => return None,
    };
    Some(days_from_civil(y, mo as u32, d as u32) * 86_400 + h * 3600 + mi * 60 + sec - offset)
}

/// Days since 1970-01-01 of a date (Howard Hinnant's algorithm).
fn days_from_civil(y: i64, m: u32, d: u32) -> i64 {
    let y = if m <= 2 { y - 1 } else { y };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let mp = (m as i64 + 9) % 12;
    let doy = (153 * mp + 2) / 5 + d as i64 - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}

/// The date of a day since 1970-01-01.
fn civil(days: i64) -> (i64, u32, u32) {
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z - era * 146_097;
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = (doy - (153 * mp + 2) / 5 + 1) as u32;
    let m = if mp < 10 { mp + 3 } else { mp - 9 } as u32;
    (if m <= 2 { yoe + era * 400 + 1 } else { yoe + era * 400 }, m, d)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::client::Fake;
    use crate::cloud::{CLOUD_URL, Kdf, Keys, Limits, unlock_key, unwrap};
    use std::sync::{Arc, Mutex};

    /// The requests a fake Cloud got: (method, path, token, body).
    type Seen = Arc<Mutex<Vec<(String, String, String, Value)>>>;

    fn cloud(answer: impl Fn(&str, &str, &Value) -> (u16, Value) + Send + Sync + 'static) -> (Client, Seen) {
        let seen: Seen = Arc::default();
        let log = seen.clone();
        let fake: Fake = Arc::new(move |method: &str, path: &str, token: &str, body: &[u8]| {
            let body: Value = if body.is_empty() { Value::Null } else { serde_json::from_slice(body).unwrap() };
            log.lock().unwrap().push((method.into(), path.into(), token.into(), body.clone()));
            let (status, out) = answer(method, path, &body);
            (status, if out.is_null() { Vec::new() } else { serde_json::to_vec(&out).unwrap() })
        });
        (Client::faked(CLOUD_URL, "device-token", fake), seen)
    }

    fn signed() -> Proof {
        Proof::Signed(json!({ "challenge": "c1", "signature": "sig" }))
    }

    #[test]
    fn purposes_are_the_protocols_words() {
        let words: Vec<&str> = [Purpose::ChangePassword, Purpose::ChangeEmail, Purpose::AddPasskey, Purpose::DeleteAccount].map(Purpose::word).into();
        assert_eq!(words, ["change-password", "change-email", "add-passkey", "delete-account"]);
    }

    /// A new password sends the proof and the new keys, as the web does, with
    /// this PC's token; a passkey's answer stands in for the signature.
    #[test]
    fn changing_the_password_sends_the_proof_and_the_new_keys() {
        let content: Vec<u8> = (0..32).collect();
        let new = NewKeys::new("Correct horse 8", &content).unwrap();
        let (c, seen) = cloud(|_, _, body| if body["signature"] == "wrong" { (403, json!({ "error": "wrong password" })) } else { (204, Value::Null) });
        c.change_password(&signed(), &new).unwrap();
        let (method, path, token, body) = seen.lock().unwrap()[0].clone();
        assert_eq!((method.as_str(), path.as_str(), token.as_str()), ("POST", "/device/account/password", "device-token"));
        let mut keys: Vec<&String> = body.as_object().unwrap().keys().collect();
        keys.sort();
        assert_eq!(keys, ["challenge", "kdf", "publicKey", "signature", "wrappedKey"]);
        assert_eq!((body["challenge"].as_str(), body["signature"].as_str()), (Some("c1"), Some("sig")));
        let kdf: Kdf = serde_json::from_value(body["kdf"].clone()).unwrap();
        let wrap_key = Keys::new(&unlock_key("Correct horse 8", &kdf).unwrap()).wrap_key;
        assert_eq!(unwrap(&proto::unb64url(body["wrappedKey"].as_str().unwrap()).unwrap(), &wrap_key).unwrap(), content);

        let by_passkey = password_body(&Proof::Passkey(json!({ "id": "AQID" })), &new);
        assert_eq!(by_passkey["passkey"], json!({ "id": "AQID" }));
        assert!(by_passkey.get("challenge").is_none() && by_passkey.get("signature").is_none());

        let wrong = Proof::Signed(json!({ "challenge": "c1", "signature": "wrong" }));
        assert_eq!(c.change_password(&wrong, &new).unwrap_err().message, "That isn’t your current password.");
    }

    #[test]
    fn changing_the_email_address() {
        let (c, seen) = cloud(|method, path, body| match (method, path, body["email"].as_str()) {
            ("POST", "/device/account/email", Some("ana@exmaple.com")) => (400, json!({ "error": "that address can't receive email: check it for a typo" })),
            ("POST", "/device/account/email", Some("late@b.c")) => (400, json!({ "error": "the sign-in request expired: try again" })),
            ("POST", "/device/account/email", Some("other@b.c")) => (403, json!({ "error": "that passkey isn’t on any account" })),
            ("POST", "/device/account/email", Some("ana@b.c")) => {
                (409, json!({ "error": "you can change your email once a month: next on 9 January 2027", "after": "2027-01-09T10:00:00Z" }))
            }
            ("POST", "/device/account/email", _) => (202, json!({ "emailChange": { "email": "new@b.c", "expires": "2026-12-10T10:00:00Z" } })),
            ("POST", "/device/account/email/again", _) => (202, json!({ "emailChange": { "email": "new@b.c", "expires": "2026-12-10T11:00:00Z" } })),
            ("DELETE", "/device/account/email", _) => (204, Value::Null),
            _ => panic!("unexpected {method} {path}"),
        });
        c.change_email(&signed(), "new@b.c").unwrap();
        assert_eq!(seen.lock().unwrap()[0].3, json!({ "challenge": "c1", "signature": "sig", "email": "new@b.c" }));
        c.change_email(&Proof::Passkey(json!({ "id": "AQID" })), "new@b.c").unwrap();
        assert_eq!(seen.lock().unwrap()[1].3, json!({ "passkey": { "id": "AQID" }, "email": "new@b.c" }));
        // The server's 400, as a sentence; and the once-a-month lock.
        let typo = c.change_email(&signed(), "ana@exmaple.com").unwrap_err();
        assert_eq!((typo.kind, typo.message.as_str()), (ErrorKind::Invalid, "That address can’t receive email: check it for a typo."));
        assert_eq!(c.change_email(&signed(), "ana@b.c").unwrap_err().message, "You can change your email once a month: next on 9 January 2027.");
        // A proof that expired, or a passkey that's refused: not the address's fault.
        let late = c.change_email(&Proof::Passkey(json!({ "id": "AQID" })), "late@b.c").unwrap_err();
        assert_eq!((late.kind, late.message.as_str()), (ErrorKind::Other, "The sign-in request expired: try again."));
        let refused = c.change_email(&Proof::Passkey(json!({ "id": "AQID" })), "other@b.c").unwrap_err();
        assert_eq!((refused.kind, refused.message.as_str()), (ErrorKind::Other, "That passkey isn’t on any account."));
        assert_eq!(c.change_email(&signed(), "other@b.c").unwrap_err().message, "That isn’t your password.");
        c.email_again().unwrap();
        c.cancel_email_change().unwrap();
        let seen = seen.lock().unwrap();
        assert_eq!((seen[7].0.as_str(), seen[7].1.as_str(), &seen[7].3), ("POST", "/device/account/email/again", &json!({})));
        assert_eq!((seen[8].0.as_str(), seen[8].1.as_str(), &seen[8].3), ("DELETE", "/device/account/email", &Value::Null));
    }

    /// GET /device on the Cloud: everything the Account page shows.
    #[test]
    fn reads_the_account_from_get_device() {
        let me: crate::client::Device = serde_json::from_str(
            r#"{"id":"d1","name":"PC","plan":"free","limits":{"clipBytes":16384,"devices":3},"email":"ana@example.com",
            "deviceCount":2,"premium":{"clipBytes":1048576,"devices":24},"price":"$4.99","passkeys":true,
            "passwordChanged":"2026-12-01T09:30:00.123456789Z","emailChange":{"email":"ana.new@example.com","expires":"2026-12-10T09:30:00Z"},
            "emailChangeAfter":"2027-01-09T00:30:00+01:00","reports":true}"#,
        )
        .unwrap();
        let a = me.account().unwrap();
        assert_eq!((a.email.as_str(), a.plan.as_str(), a.device_count, a.price.as_str(), a.passkeys), ("ana@example.com", "free", 2, "$4.99", true));
        assert_eq!(a.premium, Some(Limits { clip_bytes: 1 << 20, devices: 24 }));
        assert_eq!(a.password_changed.map(day), Some("1 Dec 2026".into()));
        let change = a.email_change.unwrap();
        assert_eq!((change.email.as_str(), change.expires), ("ana.new@example.com", parse_time("2026-12-10T09:30:00Z")));
        assert_eq!(a.email_change_after.map(long_day), Some("8 January 2027".into()), "23:30 UTC");
        // A server of your own says none of it.
        let own: crate::client::Device = serde_json::from_str(r#"{"id":"d1","name":"PC","plan":"self-hosted","limits":{"clipBytes":1048576}}"#).unwrap();
        assert!(own.account().is_none());
        let bare = crate::client::Device { email: "a@b.c".into(), ..Default::default() }.account().unwrap();
        assert_eq!((bare.password_changed, bare.email_change, bare.email_change_after, bare.passkeys), (None, None, None, false));
    }

    #[test]
    fn reads_the_passkey_list() {
        let (c, seen) = cloud(|_, _, _| {
            (
                200,
                json!({
                    "passkeys": [
                        { "id": "p1", "name": "iCloud Keychain", "credentialId": "AQID", "unlocks": true, "created": "2026-12-01T10:00:00Z", "lastUsed": "2026-12-09T08:00:00Z" },
                        { "id": "p2", "name": "Bitwarden", "credentialId": "BAUG", "unlocks": false, "created": "2026-11-20T10:00:00Z" },
                        { "id": "p3", "name": "", "credentialId": "BwgJ", "unlocks": false, "created": "2026-10-01T10:00:00Z", "lastUsed": "2026-12-06T23:59:00Z" },
                    ],
                    "rpId": "crosscopypaste.com", "userId": "YWNjdA", "now": "2026-12-09T12:00:00Z",
                }),
            )
        });
        let list = c.account_passkeys().unwrap();
        assert_eq!(seen.lock().unwrap()[0].1, "/device/passkeys");
        assert_eq!(list.now, parse_time("2026-12-09T12:00:00Z").unwrap());
        let p = &list.passkeys;
        assert_eq!((p[0].id.as_str(), p[0].name.as_str(), p[0].credential_id.as_str(), p[0].unlocks), ("p1", "iCloud Keychain", "AQID", true));
        assert_eq!(passkey_line(&p[0], list.now), "Added 1 Dec 2026 · Used today");
        assert_eq!((p[1].unlocks, p[1].last_used), (false, None));
        assert_eq!(passkey_line(&p[1], list.now), "Added 20 Nov 2026 · Not used yet");
        assert_eq!(p[2].name, "Passkey");
        assert_eq!(passkey_line(&p[2], list.now), "Added 1 Oct 2026 · Used 3 days ago");
        let old = Passkey { last_used: parse_time("2026-11-01T10:00:00Z"), ..p[0].clone() };
        assert_eq!(passkey_line(&old, list.now), "Added 1 Dec 2026 · Used on 1 Nov 2026");
        let yesterday = Passkey { last_used: parse_time("2026-12-08T22:00:00Z"), ..p[0].clone() };
        assert_eq!(passkey_line(&yesterday, list.now), "Added 1 Dec 2026 · Used yesterday");
        assert!(PasskeyList::parse(b"{}").is_err());
    }

    /// Adding a passkey: the proof, then what the server asks for (only the
    /// Cloud's own), then the passkey without any extension results, and the
    /// content key wrapped by its PRF key, if it has one.
    #[test]
    fn adding_a_passkey() {
        let options = json!({ "publicKey": {
            "rp": { "id": "crosscopypaste.com", "name": "Cross Copy Paste" },
            "user": { "id": "YWNjdA", "name": "ana@example.com", "displayName": "ana@example.com" },
            "challenge": "chal",
            "pubKeyCredParams": [{ "type": "public-key", "alg": -8 }, { "type": "public-key", "alg": -7 }, { "type": "public-key", "alg": -257 }],
            "timeout": 120000,
            "excludeCredentials": [{ "type": "public-key", "id": "AQID" }],
            "authenticatorSelection": { "residentKey": "required", "requireResidentKey": true, "userVerification": "required" },
            "attestation": "none",
        }});
        let opts = options.clone();
        let (c, seen) = cloud(move |_, path, body| match path {
            "/device/passkeys/start" if body.get("passkey").is_some() || body["signature"] == "sig" => (200, opts.clone()),
            "/device/passkeys/start" => (403, json!({ "error": "wrong password" })),
            "/device/passkeys" => (
                201,
                json!({ "passkey": { "id": "p9", "name": "Windows Hello", "credentialId": "CgsM", "unlocks": body.get("wrappedKey").is_some(), "created": "2026-12-09T12:00:00Z" } }),
            ),
            _ => panic!("unexpected {path}"),
        });
        let made = c.add_passkey_start(&signed()).unwrap();
        assert_eq!(seen.lock().unwrap()[0].3, json!({ "challenge": "c1", "signature": "sig" }));
        assert_eq!((made.rp_id.as_str(), made.user_id.as_slice(), made.user_name.as_str()), ("crosscopypaste.com", &b"acct"[..], "ana@example.com"));
        assert_eq!((made.algorithms.as_slice(), made.exclude.as_slice(), made.timeout_ms), (&[-8, -7, -257][..], &[vec![1u8, 2, 3]][..], 120_000));
        let cd: Value = serde_json::from_slice(&made.client_data("https://crosscopypaste.com")).unwrap();
        assert_eq!(cd, json!({ "type": "webauthn.create", "challenge": "chal", "origin": "https://crosscopypaste.com", "crossOrigin": false }));
        let wrong = Proof::Signed(json!({ "challenge": "c1", "signature": "nope" }));
        assert_eq!(c.add_passkey_start(&wrong).unwrap_err().message, "That isn’t your password.");

        let new = NewPasskey {
            credential_id: vec![10, 11, 12],
            client_data: b"{}".to_vec(),
            attestation_object: vec![0xa0],
            transport: "internal".into(),
            prf_enabled: true,
            prf: Some(vec![9; 32]),
        };
        let j = new.to_json();
        assert_eq!(j["id"], "CgsM");
        assert_eq!(j["rawId"], "CgsM");
        assert_eq!(j["authenticatorAttachment"], "platform");
        assert_eq!(j["response"], json!({ "clientDataJSON": "e30", "attestationObject": "oA", "transports": ["internal"] }));
        assert_eq!(j["clientExtensionResults"], json!({}), "never the PRF output");
        assert!(!j.to_string().contains(&proto::b64url(&[9; 32])));
        let phone = NewPasskey { transport: "hybrid".into(), ..new.clone() }.to_json();
        assert_eq!(phone["authenticatorAttachment"], "cross-platform");
        assert!(NewPasskey { transport: String::new(), ..new.clone() }.to_json().get("authenticatorAttachment").is_none());

        let wrapped = vec![7u8; 60];
        let added = c.add_passkey(&new, Some(&wrapped)).unwrap();
        assert_eq!((added.id.as_str(), added.name.as_str(), added.unlocks), ("p9", "Windows Hello", true));
        let sent = seen.lock().unwrap()[2].3.clone();
        assert_eq!(sent["credential"], j);
        assert_eq!(sent["wrappedKey"], proto::b64url(&wrapped));
        assert!(!c.add_passkey(&new, None).unwrap().unlocks);
        assert!(seen.lock().unwrap()[3].3.get("wrappedKey").is_none(), "no PRF: no wrapped key");

        // Never another site's passkey, whatever the server asks for.
        for rp in ["example.com", "evil.crosscopypaste.com", ""] {
            let mut o = options.clone();
            o["publicKey"]["rp"]["id"] = rp.into();
            assert!(PasskeyCreation::parse(&serde_json::to_vec(&o).unwrap()).is_err(), "{rp}");
        }
        let mut o = options.clone();
        o["publicKey"]["pubKeyCredParams"] = json!([]);
        assert!(PasskeyCreation::parse(&serde_json::to_vec(&o).unwrap()).is_err(), "no algorithm");
    }

    #[test]
    fn removing_a_passkey_and_confirming_with_one() {
        let (c, seen) = cloud(|method, path, body| match (method, path) {
            ("DELETE", "/device/passkeys/p1") => (204, Value::Null),
            ("DELETE", _) => (404, json!({ "error": "no such passkey" })),
            ("POST", "/device/passkey/confirm/start") if body["purpose"] == "delete-account" => {
                (200, json!({ "publicKey": { "challenge": "ch", "rpId": "crosscopypaste.com", "allowCredentials": [{ "type": "public-key", "id": "AQID" }] } }))
            }
            ("POST", "/device/passkey/confirm/start") => (409, json!({ "error": "this account has no passkeys: use the password" })),
            _ => panic!("unexpected {method} {path}"),
        });
        c.remove_passkey("p1").unwrap();
        assert_eq!(c.remove_passkey("p/2").unwrap_err().message, "No such passkey.");
        assert_eq!(seen.lock().unwrap()[1].1, "/device/passkeys/p%2F2");
        let req = c.passkey_to_confirm(Purpose::DeleteAccount).unwrap();
        assert_eq!((req.challenge.as_str(), req.allow.as_slice()), ("ch", &[vec![1u8, 2, 3]][..]));
        assert_eq!(seen.lock().unwrap()[2].3, json!({ "purpose": "delete-account" }));
        assert_eq!(c.passkey_to_confirm(Purpose::ChangeEmail).unwrap_err().message, "This account has no passkeys: use the password.");
    }

    #[test]
    fn deleting_the_account() {
        let (c, seen) = cloud(|_, _, body| match body["signature"].as_str() {
            Some("sig") | None => (204, Value::Null),
            _ => (403, json!({ "error": "wrong password" })),
        });
        c.delete_account(&signed()).unwrap();
        c.delete_account(&Proof::Passkey(json!({ "id": "AQID" }))).unwrap();
        let seen_now = seen.lock().unwrap().clone();
        assert_eq!(
            (seen_now[0].0.as_str(), seen_now[0].1.as_str(), &seen_now[0].3),
            ("DELETE", "/device/account", &json!({ "challenge": "c1", "signature": "sig" }))
        );
        assert_eq!(seen_now[1].3, json!({ "passkey": { "id": "AQID" } }));
        let wrong = Proof::Signed(json!({ "challenge": "c1", "signature": "x" }));
        assert_eq!(c.delete_account(&wrong).unwrap_err().message, "That isn’t your password.");
    }

    /// A 401 always means this PC was signed out. A 403 after a proof: the
    /// password's was wrong, or the server says why a passkey's was refused.
    #[test]
    fn signed_out_and_refused_proofs() {
        let (c, _) = cloud(|_, path, body| match (path, body.get("passkey").is_some()) {
            ("/device/account", true) => {
                (403, json!({ "error": "that passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password" }))
            }
            ("/device/account", false) => (403, json!({ "error": "wrong password" })),
            _ => (401, json!({ "error": "this device isn't set up, or was revoked: add it again in the web UI" })),
        });
        let passkey = c.delete_account(&Proof::Passkey(json!({}))).unwrap_err();
        assert_eq!(passkey.kind, ErrorKind::Other);
        assert_eq!(passkey.message, "That passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password.");
        assert_eq!(c.delete_account(&signed()).unwrap_err().message, "That isn’t your password.");
        let new = NewKeys::new("Correct horse 8", &[0; 32]).unwrap();
        assert_eq!(c.change_password(&signed(), &new).unwrap_err().kind, ErrorKind::Removed);
        assert_eq!(c.account_passkeys().unwrap_err().kind, ErrorKind::Removed);
    }

    /// Promo codes: one for the whole price gives Premium at once; a used or
    /// wrong one says so; Premium already is as good.
    #[test]
    fn promo_codes() {
        let (c, seen) = cloud(|_, path, body| match (path, body["code"].as_str().unwrap()) {
            ("/device/promo", "FULL") => (200, json!({ "code": "CCOPY-FULL", "percent": 100, "price": "$0" })),
            ("/device/promo", "HALF") => (200, json!({ "code": "CCOPY-HALF", "percent": 50, "price": "$2.50" })),
            ("/device/promo", "BUSY") | ("/device/premium", "BUSY") => (429, json!({ "error": "too many requests" })),
            ("/device/promo", _) => (404, json!({ "error": "that code isn't right, or it was used or has expired" })),
            ("/device/premium", "CCOPY-FULL") => (200, json!({ "plan": "premium", "limits": { "clipBytes": 1048576, "devices": 24 } })),
            ("/device/premium", "CCOPY-AGAIN") => (409, json!({ "error": "you already have Premium" })),
            ("/device/premium", _) => (402, json!({ "error": "that code doesn't cover the whole price, and paying isn't open yet" })),
            _ => panic!("unexpected {path}"),
        });
        let full = c.check_promo("FULL").unwrap();
        assert_eq!(full, Promo { code: "CCOPY-FULL".into(), percent: 100, price: "$0".into() });
        assert!(full.free());
        assert!(!c.check_promo("HALF").unwrap().free());
        let wrong = c.check_promo("NOPE").unwrap_err();
        assert_eq!((wrong.kind, wrong.message.as_str()), (ErrorKind::Invalid, "That code isn’t right, or it was used or has expired."));
        assert_eq!(c.check_promo("BUSY").unwrap_err().message, "Too many requests.");
        c.premium_with("CCOPY-FULL").unwrap();
        c.premium_with("CCOPY-AGAIN").unwrap();
        assert_eq!(c.premium_with("CCOPY-HALF").unwrap_err().message, "That code doesn’t cover the whole price, and paying isn’t open yet.");
        let seen = seen.lock().unwrap();
        assert!(seen.iter().all(|(m, _, t, b)| m == "POST" && t == "device-token" && b.as_object().unwrap().len() == 1));
        assert_eq!(seen[0].3, json!({ "code": "FULL" }));
    }

    #[test]
    fn new_password_rules() {
        assert_eq!(new_password_problem("Correct horse 8", "Correct horse 8"), None);
        let rules = Some("Choose a new password that meets all four rules.");
        for weak in ["Short 7a", "correct horse 8", "CORRECT HORSE 8", "Correct horse", ""] {
            assert_eq!(new_password_problem(weak, weak), rules, "{weak}");
        }
        // Symbols are allowed, never needed.
        assert_eq!(new_password_problem("Correcthorse8", "Correcthorse8"), None);
        assert_eq!(new_password_problem("C0rrect h0rse!#", "C0rrect h0rse!#"), None);
        assert_eq!(new_password_problem("Correct horse 8", "Correct horse 9"), Some("The new passwords aren’t the same."));
    }

    #[test]
    fn premium_wording() {
        let premium = Limits { clip_bytes: 1 << 20, devices: 24 };
        let free = Limits { clip_bytes: 16384, devices: 3 };
        assert_eq!(
            premium_lines(premium, Some(free)),
            ("Clips up to about 150,000 words (a whole novel), instead of about 2,500".into(), "Up to 24 devices, instead of 3".into())
        );
        assert_eq!(premium_lines(premium, None), ("Clips up to about 150,000 words (a whole novel)".into(), "Up to 24 devices".into()));
        assert_eq!(premium_lines(Limits { devices: 0, ..premium }, Some(free)).1, "");
    }

    #[test]
    fn times() {
        assert_eq!(parse_time("1970-01-01T00:00:00Z"), Some(0));
        assert_eq!(parse_time("2026-12-09T10:15:30.123456789Z"), Some(1_796_811_330));
        assert_eq!(parse_time("2026-12-09T11:15:30+01:00"), Some(1_796_811_330));
        assert_eq!(parse_time("2026-12-09T05:15:30-05:00"), Some(1_796_811_330));
        for bad in ["", "2026-12-09", "2026-13-09T10:15:30Z", "2026-12-09T10:15:30", "2026-12-09T10:15:30+0100", "x026-12-09T10:15:30Z"] {
            assert_eq!(parse_time(bad), None, "{bad}");
        }
        assert_eq!(day(parse_time("2026-12-01T09:30:00Z").unwrap()), "1 Dec 2026");
        assert_eq!(long_day(parse_time("2027-01-09T09:30:00Z").unwrap()), "9 January 2027");
        assert_eq!(day(parse_time("2024-02-29T23:59:59Z").unwrap()), "29 Feb 2024");
        for d in [-1, 0, 59, 10_957, 20_796, 100_000] {
            let (y, m, dd) = civil(d);
            assert_eq!(days_from_civil(y, m, dd), d);
        }
    }
}
