# Protocol

How Cross Copy Paste's end-to-end encryption works, for anyone writing or
checking a client. There are two kinds of server:

- **Cross Copy Paste Cloud**, which we run: accounts with an email address and
  a password or a passkey, on the free or the premium plan.
- **Self-hosted**, which you run: no accounts, one owner secret.

Both use the same encryption and the same device API; they differ in how
you sign in and in their limits. Neither ever sees a password, the secret, the
content key or a clip in the clear.

The self-hosted server is in this repository. The Cloud runs the same server
with an account system of its own, which isn't: this document is all a client
needs, and [What the Cloud stores](#what-the-cloud-stores) says what it keeps.

Binary values are written as **unpadded base64url** (RFC 4648 §5) everywhere:
in JSON, in setup codes and in links. Readers should also accept padding.

Every label starts with `ccopy v2`, and says what it's for, so nothing made for one
use passes for another.

## Which kind of server

`GET /api/status` → `{"mode", "setUp", "signedIn", "version", "protocol"}`,
where `mode` is `"cloud"` or `"self-hosted"`, and `protocol` is the API's
version, now `1`. The Cloud adds what its plans give, `"free"` and
`"premium"` (each `{"clipBytes", "devices"}`), and Premium's `"price"`, which
the apps' welcome and the Go Premium dialog show, and `"passkeys"` (whether
passkeys are on). Once signed in, it also says `"email"` and
`"passwordChanged"` (when). Its `"source"` links to the commit of this
repository it runs. The apps use the Cloud unless you choose **Self-hosted**
and give your server's address.

### Apps too old for the server

Every app says what it is, and its version, in `X-Ccopy-App`: `android`,
`ios`, `macos`, `windows` or `cli`, then `/` and the version, like
`android/0.4.0`. A server can set the oldest version of each it accepts
(`CCOPY_MIN_APPS`); `GET /api/status` then has `"minApps"`, like
`{"android": "0.4.0"}`. An older app gets `426 Upgrade Required` with
`{"error", "update": true, "min"}` on every request but the status, and asks
its person to update: nothing else about it changes, and it carries on once
it's updated. An app of a kind that has a minimum, and doesn't send its
version, gets the same `426`.

### Update notices

`GET /api/status` also has `"apps"`: the newest version of each app the
server knows of, like `{"android": "0.5.9", "macos": "0.5.9", "windows":
"0.5.9", "cli": "0.5.9"}`. A server of your own says its own version, as it's
released with the apps, for the apps its release has (a build from source
says nothing); the Cloud says the release its website offers. The iPhone app has none: the App Store updates it,
as Google Play and the Mac App Store update theirs, which don't look at it.

An app older than its entry says so, once per version, and offers the update.
Its files are the GitHub release's, `…/releases/download/v<version>/<file>`;
the server names only a version, never a file or an address. An app that
installs the update itself first checks the file against the release's
`SHA256SUMS.txt`, and that against `SHA256SUMS.txt.sig`: an Ed25519
signature, in base64, of `Cross Copy Paste release v<version>` and a newline,
then `SHA256SUMS.txt` as it is, by one of the release keys (as `ccopy update`
does: `clients/cli/update.go`).

## Keys at a glance

Every account (and every self-hosted server, which is one account) has a random
**content key** that encrypts clips. The server keeps it only *wrapped*:
encrypted with a key that comes from what you know.

```
password ──Argon2id──┐
                     ├─▶ unlock key ──HKDF "ccopy v2 login"──▶ sign-in key (Ed25519; the server keeps the public key)
secret (self-hosted)─┘              └─HKDF "ccopy v2 wrap"───▶ wrap key ──▶ wrapped content key (the server keeps it)

passkey's PRF output ──HKDF "ccopy v2 passkey"──▶ passkey wrap key ──▶ that passkey's wrapped content key

setup code's secret ──HKDF "ccopy v2 setup"──▶ setup wrap key ──▶ the content key, wrapped for one new device
```

## The unlock key

### Cloud: from the password

`Argon2id(password, salt, m, t, p)` (RFC 9106), 32 bytes of output:

- **The password** is UTF-8 in Unicode **NFC**, so it gives the same key
  whichever keyboard typed it. Clients ask for at least 10 characters, with an
  uppercase letter, a lowercase letter and a number (symbols are allowed, not
  required). The server can't check: it never sees the password.
- **The salt and parameters** belong to the account, and the client makes them
  when the account is created: 16 random bytes of salt, `m` = 65536 (KiB, so
  64 MiB), `t` = 3, `p` = 4.
- **Bounds.** Clients refuse parameters below those, or above `m` = 262144
  (256 MiB), `t` = 4 or `p` = 16, so a server can't make them weaken the key or stall.

### Self-hosted: the secret

The secret is the unlock key: 15 random bytes (120 bits, already too many to
guess, so it isn't stretched). The browser makes it at setup and shows it as 24
[Crockford base32](https://www.crockford.com/base32.html) characters in six
groups of four:

```
000G-40R4-0M30-E209-185G-R38E
```

Alphabet `0123456789ABCDEFGHJKMNPQRSTVWXYZ`, most significant bit first, no
padding (120 bits are exactly 24 characters). When reading one, ignore case,
spaces and dashes, and treat `O` as `0` and `I`, `L` as `1`.

## Sign-in key and wrap key

Both come from HKDF-SHA256 (RFC 5869) with the unlock key as input key
material, salt `CrossCopyPaste` (UTF-8) and 32 bytes of output:

| Key | HKDF info | Used as |
|---|---|---|
| Sign-in key | `ccopy v2 login` | Ed25519 private key seed (RFC 8032). The server keeps its public key. |
| Wrap key | `ccopy v2 wrap` | AES-256-GCM key that wraps the content key. |

Web Crypto can't import a raw Ed25519 seed; wrap it in PKCS #8 by prefixing
the 16 bytes `302e020100300506032b657004220420`.

## The content key

32 random bytes, made by the client when the account is created (or the
self-hosted server is set up). Only you and your devices have it. Wrapped, it's
60 bytes:

```
IV (12 random bytes) ‖ AES-256-GCM(wrap key, IV, content key, AAD = UTF-8 "ccopy v2 wrap")
```

| When | Content key | Devices |
|---|---|---|
| Changing the password | Kept, wrapped again with the new wrap key | Keep working |
| Forgot password (Cloud) | New | All removed, with every session and passkey |
| Changing the secret (self-hosted) | New | All removed, as before |

## Passkeys (Cloud)

WebAuthn, with relying party ID `crosscopypaste.com` (so passkeys work on all
of its subdomains), user verification required and a discoverable credential,
so signing in needs no email address. The user handle is the account's ID.
Attestation isn't asked for: the server checks a passkey's signatures, not
what made it. It accepts EdDSA, ES256 and RS256 keys.

So that a passkey alone can unlock the content key, clients ask for the
**PRF extension** with `eval.first` = the UTF-8 bytes `ccopy v2 passkey`. The
32-byte result goes through HKDF-SHA256 (salt `CrossCopyPaste`, info
`ccopy v2 passkey`) to make that passkey's wrap key, which wraps the content key
exactly as above. The server keeps one wrapped key per passkey.

- **The PRF output never leaves the device.** Clients send a passkey's answer
  in WebAuthn's JSON form (`RegistrationResponseJSON`,
  `AuthenticationResponseJSON`) *without* `clientExtensionResults`. The
  server refuses an answer that carries PRF results.
- **Some authenticators only give PRF results when signing.** If creating the
  passkey says `prf.enabled` but has no results, the client asks the new
  passkey once more (`navigator.credentials.get` with its own random
  challenge, which the server never sees) before sending it.
- **A passkey without PRF still signs in.** The answer then has no
  `passkeyWrappedKey`, and the client asks for the password once to unwrap the
  content key. A passkey's answer never has the password's wrapped key, which
  would let whoever can use the passkey guess the password offline. So the
  client proves the password first, as in [signing in](#signing-in):
  `POST /api/login/start` with the account's `"email"` (in the passkey's
  answer) gives a challenge and the KDF, and `POST /api/key` (signed in) or
  `POST /device/key` (an app, with its token) with `{"challenge",
  "signature"}`, signed for `get-key` ([Proofs](#proofs)), answers
  `{"wrappedKey"}`. A wrong password gets `401`, and waits like a sign-in.
- **A browser can ask for it only once.** After the password, if you stay signed
  in, the web app makes a random AES-256-GCM key that can't be read out, keeps it
  in the browser (even signed out), and wraps the content key with it, exactly as
  above. `POST /api/passkey/browser` with `{"credentialId", "browser",
  "wrappedKey"}` has the server keep that for the passkey; `browser` is 16 random
  bytes the browser calls itself. Signing in with the passkey and the same
  `"browser"` gets it back as `browserWrappedKey`. The server has only the wrapped
  key and the browser only its own key, so neither opens anything alone. It's
  forgotten when the passkey is removed, when the password is changed or reset,
  and after 90 days without use; each passkey has at most 20 browsers.
  Apps do the same: the Android app keeps its key in the Android Keystore, the
  Windows app locks it with the Windows account (DPAPI), the iPhone and Mac
  apps keep it in their Keychain item. An app stores the
  wrapped key with its device token, `POST /device/passkey` (same body, `browser`
  being what this phone or PC calls itself).
- **Or a phone can do it:** [Unlocking a browser with a phone](#unlocking-a-browser-with-a-phone-cloud).
- **Apps use the site's passkeys.** The Android app asks with Credential Manager;
  `/.well-known/assetlinks.json` says it may, and the server accepts its origin,
  `android:apk-key-hash:` and its certificate's SHA-256. The Windows app asks with
  `webauthn.dll`, with the site's own origin. The iPhone and Mac apps ask with
  AuthenticationServices, which lets them because the site's
  `/.well-known/apple-app-site-association` names them (`webcredentials`); their
  answers have the site's own origin too.

## Unlocking a browser with a phone (Cloud)

Instead of the password, after a passkey that can't unlock:

1. The browser, signed in, makes a P-256 key pair and `POST /api/unlock` →
   `201 {"id", "expiresIn"}` (5 minutes). It shows a QR code of
   `https://crosscopypaste.com/approve#<id>.<public key>` (uncompressed, 65 bytes).
   The `#` part never reaches the server, which so never sees that public key.
2. A phone on the same account scans it. The link opens the app, or the page hands it
   to the app ([Links to the apps](#links-to-the-apps)). The app asks what's waiting, `GET
   /device/unlock/<id>` → `{"browser": "Chrome on Windows", "age"}`
   (`404` if it's another account's, or expired; `age` in seconds), and then the
   person. Both screens show a number to compare: the first 4 bytes of SHA-256 of
   `ccopy v2 unlock code` ‖ the browser's public key, as a big-endian number, modulo
   1,000,000, in six digits. Unlocking takes the phone's fingerprint, face or PIN.
3. **Unlock:** the app makes its own P-256 key pair. HKDF-SHA256 (salt
   `CrossCopyPaste`, info `ccopy v2 unlock`) of *what the pairs share (ECDH, 32
   bytes) ‖ the browser's public key ‖ the phone's* makes a wrap key, which wraps
   the content key exactly as above. `POST /device/unlock/<id>` with
   `{"publicKey", "wrappedKey"}` → `204`. **Not me:** `DELETE /device/unlock/<id>`.
4. The browser asks `GET /api/unlock/<id>` every 2 seconds: `204` not yet, `200
   {"publicKey", "wrappedKey"}` once, `410` refused, `404` expired.

The server can't open what it passes on: that takes the browser's public key,
which is only in the QR code. A link to a key of somebody else's shows another
number on the phone than the browser does. The number guards against such a
link, sent by someone who can't see the browser. It doesn't guard against
someone who can see the browser's screen: they could make a key with the same
number in seconds. So approve only a browser you're in front of.

## Signing in

The same in both modes: prove you hold the sign-in key by signing a challenge.

1. `POST /api/login/start` with `{"email"}` (`{}` when self-hosted) →
   `{"challenge", "kdf"}`. Challenges work once, for two minutes.
   - Cloud: `"kdf": {"type": "argon2id", "salt", "m", "t", "p"}`. For an
     unknown address the server answers the same way, with a salt made from the
     address (`HMAC-SHA256(server key, address)`, first 16 bytes), so one answer
     doesn't say whether an address has an account. Answers compared over time
     can: an address's salt changes when an account is made for it, when its
     password changes, and when it's deleted.
   - Self-hosted: `"kdf": {"type": "secret"}`.
2. Sign the UTF-8 bytes of `ccopy v2 login:` followed by the challenge with the
   sign-in key. (The word is what the signature is for: see
   [Proofs](#proofs).)
3. `POST /api/login` with `{"challenge", "signature"}` →
   `{"wrappedKey"}` and a session cookie (`HttpOnly`, `Secure`,
   `SameSite=Strict`). A wrong password or an unknown address both get
   `401` "Wrong email or password".

**Browsers** are listed in the web UI (`GET /api/browsers`), where each can be
signed out (`DELETE /api/browsers/<id>`, or `DELETE /api/browsers` for all but the
one asking). A second random cookie says which browser it is, while it's signed in;
the server keeps it scrambled, differently for each account. A session ends after
12 hours without use, or 7 days.

A browser that stays signed in keeps the content key and a key of its own: an
Ed25519 key pair it makes, which can't be read out. It never keeps the account's
sign-in key. It sends the public half with `POST /api/browsers/keep`
`{"publicKey"}` as it signs in, once (later than 15 minutes after signing in,
or a second time: `409`). When its session ends, it signs in by itself: steps 1 and 3,
with the challenge signed by its own key for `again` ([Proofs](#proofs)) and
`"again": true` in step 3. That gives it a new session in place of the old one,
and no wrapped key (it has the content key). It gets `401` if the browser was
signed out meanwhile, or not used for 90 days, and then forgets its keys. So
signing a browser out from the list is for good: its key opens nothing else.
Without `"again"`, signing in always starts a new entry.

**Apps sign in as a device.** They add `"device": {"name", "install"?}` in step
3. A device's name is at most 24 characters: the server cuts a longer one,
here and when renaming, rather than refusing it. The server then adds the
device (within the plan's limit) and answers
`201 {"id", "name", "token", "wrappedKey"}` instead of setting a cookie.
`install` says which phone it is: 32 bytes that stay the same when the app is
deleted and installed again (Android: the SHA-256 of `ccopy phone `, the
server's address, a space and `ANDROID_ID`, so that two servers can't tell they
have the same phone; Windows: an HMAC-SHA256 of the server's address, keyed
with 32 random bytes made once and kept, encrypted for the Windows account). The server keeps it scrambled with its own key, differently for
each account. If the account already has that phone, it gets the new token
instead of another place, and keeps the name it has. The
app unwraps the content key and keeps it with the token, exactly as if it had
used a setup code; it doesn't keep the password or a session.

**With a passkey:** `POST /api/passkey/login/start` →
`{"publicKey": <PublicKeyCredentialRequestOptions>}` (no
`allowCredentials`: any of the site's passkeys), then
`POST /api/passkey/login` with `{"credential", "device"?}`. The answer is
like the above (a cookie, or a device), without `"wrappedKey"`, plus `"email"`
and, if the passkey can unlock, `"passkeyWrappedKey"`. If it can't, see
[Passkeys](#passkeys-cloud). A passkey the server doesn't know (removed, or its
account deleted) gets `401`.

Every sign-in is emailed to the account's address: which device or browser, when,
and how. So is a device set up with a setup code. (Creating the account isn't,
nor the sign-in after a password reset, which has its own email, nor a browser
that stays signed in and signs in by itself.)

Too many attempts get `429` with `Retry-After`. On the Cloud, wrong passwords
make the next try wait, longer each time, for that account and that network
address together. An address without an account is treated just the same. An
account guessed at from very many addresses takes passwords only from those
that have signed in to it before, until a day is over; passkeys and **Forgot
password** carry on. On a self-hosted server, whose secret can't be guessed, a
wrong try only waits a second, so nobody else's tries can keep the owner out.

### Proofs

A signature is good for one thing. It's over the UTF-8 bytes of
`ccopy v2 <purpose>:<challenge>`, with a challenge from `POST /api/login/start`:

| Purpose | For |
|---|---|
| `login` | Signing in |
| `change-password` | `POST /api/account/password`, `POST /device/account/password` |
| `delete-account` | `DELETE /api/account`, `DELETE /device/account` |
| `add-passkey` | `POST /api/passkeys/start`, `POST /device/passkeys/start` |
| `change-secret` | `POST /api/secret` (self-hosted) |
| `change-email` | `POST /api/account/email`, `POST /device/account/email` |
| `get-key` | `POST /api/key`, `POST /device/key`: the password's wrapped key, after a passkey |
| `again` | A browser that stays signed in, signing in by itself (signed with its own key) |

Signed in to the web UI, a passkey can stand in for the signature when changing the
password or the email address, deleting the account or adding a passkey. Ask `POST
/api/passkey/confirm/start` with `{"purpose"}` → `{"publicKey": ...}` (the account's
passkeys only), and send `{"passkey": <answer>}`. That answer, too, is good for that
purpose alone. Apps ask `POST /device/passkey/confirm/start`, with their device token.
A passkey that isn't the account's, or whose answer doesn't check out, gets `403`,
like a wrong password (not `401`: the session or device is still signed in).

## Accounts (Cloud)

Email codes are 6 digits and work for 15 minutes. Each is tied to whoever asked
for it: the answer has an `"attempt"`, 32 random bytes, which finishing has to
send. Asking for a new code sends the attempt it has, and the new code joins it:
any of its last 3 codes works, so an email that arrives late still does. An
attempt allows 5 wrong codes in all. Somebody else's guesses, with another
attempt or none, never count against it.

An address gets at most 10 codes and links by email a day, whoever asks for
them: someone else can use up a day's by asking for codes for it, and then no
email comes until the day is over (the answer stays the same).

- **Create:**
  1. `POST /api/signup` with `{"email", "attempt"?}` → `200 {"attempt"}`, always. The email has a
     code, or says the address already has an account, or that it can't be
     used for one (a [barred](#suspended-accounts-and-barred-addresses)
     address). The only exception is an address that can't receive email:
     a reserved domain such as example.com or `.test`, or one whose DNS has no
     mail server and no address. A server that sends its emails (rather than
     writing them to its log) answers `400` for it, and sends nothing. The
     same goes for the new address in `POST /api/account/email`.
  2. The client makes the salt and the content key, derives the keys, and sends
     `POST /api/signup/finish` with `{"email", "attempt", "code", "kdf",
     "publicKey", "wrappedKey", "device"?}`. The answer is the same as signing in.
- **Forgot password:**
  1. `POST /api/reset` with `{"email", "attempt"?}` → `200 {"attempt"}`, always.
  2. `POST /api/reset/finish` with `{"email", "attempt", "code", "kdf",
     "publicKey", "wrappedKey", "device"?}`, made like a new account. Everything encrypted
     with the old content key is lost (only the waiting clip), and devices,
     sessions and passkeys are removed. The answer is the same as signing in,
     and an email says the password was reset.
- **Change password** (signed in): `POST /api/account/password` with a fresh
  [proof](#proofs) from the current sign-in key (or a passkey's), plus the new
  `{"kdf", "publicKey", "wrappedKey"}`. Devices carry on, the account's other sessions end, and an
  email says the password was changed (and from which app, by `X-Ccopy-App`).
  A wrong current password gets `403` "wrong password" (not `401`: the
  session is still good).
- **Change the email address** (signed in):
  1. `POST /api/account/email` with `{"email"}` and a fresh [proof](#proofs)
     → `202 {"emailChange": {"email", "expires"}}`. A link goes to the new
     address. Nothing changes until it's opened. It works once, for 24 hours.
  2. The link is `/confirm-email#<token>`. That page sends
     `POST /api/email/confirm` with `{"token"}` → `{"email"}`. It needs no
     session, so the link works on any device. Then an email tells the old
     address.
  - `404`: the link ran out, was used, or was replaced by a newer one.
    `409`: the new address has an account already, or is
    [barred](#suspended-accounts-and-barred-addresses). Only whoever opens the
    link learns that: step 1 answers the same either way.
  - `POST /api/account/email/again` sends a new link (the old one stops
    working). `DELETE /api/account/email` cancels.
  - While a change waits, `GET /api/status` has `"emailChange"`.
  - The owner can change the address once a month. Within a month of the
    last change, step 1 gets `409 {"error", "after"}`, and `GET /api/status`
    has `"emailChangeAfter"`.
- **Passkeys** (signed in):
  - **Add:** `POST /api/passkeys/start` with a fresh [proof](#proofs), since
    a passkey can sign in and unlock →
    `{"publicKey": <PublicKeyCredentialCreationOptions>}`, then
    `POST /api/passkeys` with `{"credential", "wrappedKey"?}` (the content key
    wrapped with the passkey's PRF key) → `201 {"passkey"}`. The server names
    it after where it's kept, from its AAGUID ("iCloud Keychain", "Google
    Password Manager", "Windows Hello"…), or "Security key", or "Passkey on"
    the system, and emails the account that a passkey was added.
  - **List:** `GET /api/passkeys` → `{"passkeys": [{"id", "name",
    "credentialId", "unlocks", "created", "lastUsed"?}], "rpId", "userId", "now"}`.
    `rpId`, `userId` and the credential IDs are for
    `PublicKeyCredential.signalAllAcceptedCredentials`, so password managers
    can tidy away removed ones.
  - **Remove:** `DELETE /api/passkeys/{id}`.
- **Delete the account** (signed in, even if it's suspended):
  `DELETE /api/account` with a fresh [proof](#proofs); a wrong password gets
  `403`, as above.
- **From an app:** apps have no session, so they do all of the above with
  their device token (see [Devices](#devices)) on these routes, with the same
  bodies and answers. What takes a fresh proof still does.

  | Web UI | App |
  |---|---|
  | `POST /api/account/password` | `POST /device/account/password` |
  | `POST /api/account/email`, `…/again`, `DELETE` | `POST /device/account/email`, `…/again`, `DELETE` |
  | `POST /api/passkey/confirm/start` | `POST /device/passkey/confirm/start` |
  | `GET /api/passkeys` | `GET /device/passkeys` |
  | `POST /api/passkeys/start`, `POST /api/passkeys` | `POST /device/passkeys/start`, `POST /device/passkeys` |
  | `DELETE /api/passkeys/{id}` | `DELETE /device/passkeys/{id}` |
  | `DELETE /api/account` | `DELETE /device/account` |
  | `GET /api/status` (the account's part) | `GET /device` (below) |

  Changing the password from an app ends every browser session; all devices
  stay signed in.

### Suspended accounts and barred addresses

A Cloud account can be **suspended**. Then:

- Its devices get `403` with `{"error", "suspended": true}` on every request
  but `DELETE /device` (an app signing out), not `401`. (A `401` tells apps the device was removed, and they'd forget
  their sign-in.) Its unused setup codes get the same `403`, and an app can't
  sign in as a new device.
- A browser can still sign in. The answer has `"suspended": true`, and so does
  `GET /api/status`. Every other call gets the same `403`, except signing out
  and deleting the account (from the web or from an app).
- A password reset gets the same `403` once its code is right.
- A wrong password never says the account is suspended.

On the Cloud, `GET /api/status` also has `"contact"`: the address for
questions, which the `403`'s error names too.

An address can be **barred**: it can't be used to sign up. `POST /api/signup`
still answers `202`, and the email says the address can't make an account.
Deleting a suspended account bars its address. The server keeps barred
addresses only as an HMAC with its server key, never the address itself.

The Cloud's operator suspends accounts and bars addresses.

## What the Cloud stores

Everything the Cloud keeps about you, in its database. None of it opens a
clip: the content key is only ever kept wrapped, with a key that only your
password, a passkey or a device's setup code can make.

| What | Kept |
|---|---|
| **Your account** | Its email address; when it was made; the KDF's salt and parameters; the sign-in public key; the content key, wrapped; its plan; when the password and the address were last changed; whether it's suspended; whether problem reports are on. |
| **Each device** | Its name; its app and version (`X-Ccopy-App`); the name it reaches the Cloud by; when it was added and last seen; what it last did (sent, received or cleared) and how many characters; a SHA-256 of its token; which phone it is, as an HMAC that's different for each account. A device still setting up also has its setup code's token, hashed, the content key wrapped with the setup code's secret, and a SHA-256 of the app's claim value, for 10 minutes at most. |
| **Each browser you're signed in with** | A SHA-256 of its cookie; its kind, like "Chrome on Windows"; the name it reached the Cloud by; when it signed in and was last used; if it stays signed in, the public half of its own key. |
| **Wrong passwords** | How many wrong tries an account had in the last day, so a restart doesn't start the count again. Never from where. |
| **Each passkey** | Its credential ID and public key; its signature counter; the kind of authenticator (its AAGUID) and whether it's synced; its name; when it was added and last used; and, if it can unlock, the content key wrapped with its PRF key. A browser that a passkey without PRF unlocks keeps a random ID there, with the content key wrapped with a key only that browser has. |
| **Codes and links by email** | An HMAC of each code, never the code, for 15 minutes, with a SHA-256 of the attempt it belongs to and how many wrong tries that had. A new address waiting for its link, with a SHA-256 of the link's token, for 24 hours. |
| **Blocked network addresses** | Only an address that misused the Cloud (far more refused requests than any app makes), or that was blocked by hand: while it's blocked, up to 30 days, and 90 days after, so a repeat block lasts longer. |
| **Promo codes** | Which account used one, and when. |
| **Barred addresses** | An HMAC of each, never the address. |
| **Clips** | Never stored: a clip waits in memory, encrypted, for a few minutes, and is wiped when it's taken, replaced, cleared or out of time. |

And beyond the database:

- **The log** has a line for most requests: the method, the path, the status
  and how long it took. Never the network address it came from, a header or a
  clip. Problems name accounts and devices by ID only; an email that couldn't be
  sent is named by a shortened form of its address, like `a…@example.com`. The
  log is kept for 60 days.
- **Undeliverable addresses:** Amazon SES, which sends the Cloud's email, keeps
  an address whose email bounced for good or was marked as spam, and sends
  nothing more to it until it's taken off that list.
- **Backups:** a copy of the database every night, kept for 30 days,
  encrypted where it's stored.
- **Email** goes through Amazon SES, which sees the address and the email.

## Self-hosted: first run and the secret

The browser sends the public sign-in key, the wrapped content key and the
12-character setup code from the server's log (like `7KQM-2XPD-HN4R`; capitals and dashes don't matter, and a wrong one makes that network address wait 2 seconds): `POST /api/setup` with
`{"code", "publicKey", "wrappedKey"}`. Changing the secret (`POST /api/secret`)
needs a fresh [proof](#proofs) from the current sign-in key, so the web UI asks
for the current secret, plus the new `publicKey` and `wrappedKey`, and removes
every device. A wrong current secret gets `403` (not `401`: the session is
still good).

## Plans and limits

`GET /device` and, once signed in, `GET /api/status` include:

```json
"plan": "free", "limits": { "clipBytes": 16384, "devices": 3 }
```

| Plan | `clipBytes` | `devices` |
|---|---|---|
| `free` (Cloud) | 16384 (16 KiB) | 3 |
| `premium` (Cloud) | 1048576 (1 MiB) | 24 |
| `self-hosted` | `CCOPY_MAX_BYTES` (1 MiB unless set) | `CCOPY_MAX_DEVICES` (24 unless set; absent if `0`, no limit) |

These are defaults. The Cloud's are settings that can change at any
time, and a self-hosted server's owner can set its own. So clients never
build them in; they use the `limits` the server sends.

- **Clip size** is the text's size: the data's length minus its 16-byte tag and
  256 bytes for who sent it and when. A bigger clip gets `413` with `{"error", "limit"}`. Apps check before
  sending and say what the limit is.
- **Devices:** adding one past the limit gets `403` with `{"error", "plan", "limit"}`:
  signing in as a device, claiming a setup code, or making one. A browser
  signed in to the web UI isn't a device. Devices over the limit after a
  refund keep working; no more can be added. When an app signs in as a device
  with the right password, the `403` also lists the account's `"devices"` (as
  `GET /api/devices` does), so it can show which ones fill the plan.

## Clips

AES-256-GCM with the content key, a fresh random 12-byte IV for every clip,
and the UTF-8 bytes `ccopy v2 clip` as additional authenticated data. The
plaintext is a line of JSON, a line break (`0x0a`), and the clip's text in UTF-8:

```
{"at":1796000000000,"from":"Pixel 9","app":"android/0.3.0"}
Hello, 世界 👋
```

| Field | |
|---|---|
| `at` | When it was sent, by the sender's clock, in milliseconds since 1970 (a whole number). |
| `from` | The sender's name, as `GET /device` gives it; `Web browser` for the web UI. At most 24 characters. |
| `app` | The sender's `X-Ccopy-App`; empty for the web UI. Readers treat one that isn't 0 to 32 of `a`–`z`, `0`–`9` and `./_+-` as empty. |

The line takes at most 256 bytes, its line break included. Readers drop invisible
characters from `from`, and what's past 24, and refuse a clip whose line is longer,
missing, or lacks a field. On the wire:

```json
{ "iv": "<12 bytes>", "data": "<ciphertext with its 16-byte tag at the end>", "chars": 87 }
```

`chars` is the text's length in Unicode code points. It's optional, not encrypted,
and only used for the device list ("↗ 87 characters").

A device sends with `PUT /clip` and receives with `GET /clip` → `{"iv", "data",
"chars"?, "expiresIn"}` (`expiresIn` in seconds), or `204` when nothing is waiting.
Who sent it and when are only inside, where the server can't change them.

**Old clips are refused.** A server could keep a clip, and hand it out again much
later. So readers compare `at` with their own clock, and refuse a clip that's
further away, either way, than one can wait: 25 hours (`CCOPY_TTL` is at most 24,
on the Cloud and on a self-hosted server). The rest is for clocks that are off. Say that it's too old, and to check the date and time on
both devices. Within that window, an earlier clip can be handed out again (by
the server, or by someone signed in without the content key), and "receive and
paste" would paste it: a known limit.

A clip that fails to decrypt was sent with a different content key: tell the
person, don't show garbage.

## Devices

Each device has its own token: 32 random bytes from the server, stored there
only as a SHA-256 hash. It goes in `Authorization: Bearer <token>`. Devices
should also send `X-Ccopy-App: <app>/<version>` (`android`, `ios`, `windows`,
`cli` or `macos`), which the web UI shows. `GET /device` returns
`{"id", "name", "via", "plan", "limits"}`, so an app can show its name and pick
up a rename; on the Cloud it adds the account's `"email"`, its
`"deviceCount"`, what `"premium"` gives and its `"price"`, whether
`"passkeys"` are on, and for the app's Account page what `GET /api/status`
tells the web UI: `"passwordChanged"`, a waiting `"emailChange"` and
`"emailChangeAfter"`. `PATCH /device` (or `POST`) with `{"name"}` renames it and
returns the same.

`DELETE /device` removes the device itself: an app signing out of the Cloud,
which frees its place on the plan. On the Cloud, `DELETE /device/account` with
a fresh `{"challenge", "signature"}` (from `POST /api/login/start`) or
`{"passkey"}` deletes the whole account from an app, which has no session; a
wrong password gets `403`. The rest of an app's Account page is in
[Accounts](#accounts-cloud).

`via` says how the device reaches the server: `"local"` when the address it
used (the request's `Host`) is one in a self-hosted server's own certificate
(`CCOPY_HOSTS`, plus `localhost`), so it connects directly on the home network
or a VPN; `"web"` for any other address, such as a Cloudflare Tunnel's. The
Cloud leaves it out: every device reaches it the same way. The apps show it as
a badge on their device icon, and the web UI's device list shows it for every
device (with the address, from the device's last request).

An app that's set up again, with another account or server, removes itself from the
one before (`DELETE /device` with the old token), as far as it can reach it.

A setup code carries a one-time **setup token**, not the device's own. The
device's first request is `POST /device/claim` with the setup token as its
bearer token; the answer, `{"id", "name", "token", "wrappedKey"}`, holds the device's
own token, which it keeps from then on, and the content key, wrapped (next section).
As soon as the device uses its own token, the setup token stops working, and the
server deletes the wrapped key. So a setup code left in a clipboard history or a
screenshot is worth nothing: it adds no device, and its secret opens nothing. If the
answer to a claim gets lost, claiming again works (and replaces the token from before)
until then. A setup code that isn't used within 10 minutes lapses.

A claim's body is `{"claim", "install"?}`. `claim` is 32 bytes that only this app
can make for this code, and makes the same each time, so claiming again (even after
the app was closed) sends the same: the apps use HMAC-SHA256 of the setup token,
keyed with 32 random bytes that the app makes once and keeps.
A claim with another value, from somebody who copied the code, gets `409`: the
device itself learns that someone else took its place, instead of nobody noticing.
`install` is as when signing in: if the account already has that phone, its old
place goes. A revoked device gets `401` on everything.

`GET /clip?peek=1` returns the clip without counting it as received, for
status displays. To check for a new clip without downloading the one it has, a
device adds `have=<iv>` (that clip's `iv`): if it's still the one waiting, the
answer is `{"unchanged": true, "expiresIn"}`, not counted as received. The web
UI does the same with `GET /api/clip?have=<iv>`.

### Setup codes

The web UI gives a new device everything it needs in one code, on the Cloud
and self-hosted alike. The browser makes a one-time secret, 32 random bytes, and
wraps the content key with it, as above: the wrap key is HKDF-SHA256 of the secret
(salt `CrossCopyPaste`, info `ccopy v2 setup`). `POST /api/devices` with
`{"name", "wrappedKey"}` adds the device, and the server keeps the wrapped key until
the device has it. The code has the secret, and never goes to the server:

```
ccopy2-<base64url of the UTF-8 JSON below>

{"v":2,"u":"https://clips.example.com","t":"<token>","k":"<secret>","n":"Work laptop","e":1796000000}
```

A self-hosted server used directly on the network adds `"c"`.

| Field | |
|---|---|
| `v` | Version, `2`. |
| `u` | The server's address, exactly as a browser writes it: `https://` and a host (and port), in lower case, without `:443`, a user name or a trailing dot. Apps refuse any other. |
| `t` | The device's setup token, swapped for its own on first use. |
| `k` | The one-time secret, 32 bytes. |
| `n` | The device's name: none of its characters invisible. Apps cut a name longer than 24 characters. |
| `e` | When the setup token lapses if unused, in Unix seconds. |
| `c` | Never for the Cloud. Only for a self-hosted server, at an address in its own certificate: the SHA-256 of its CA certificate (the DER), 32 bytes. `POST /api/devices` answers with it, as `"ca"`. |

With `c`, a device that the server's certificate isn't trusted on (by the
system) trusts that CA by itself, for this server only: it takes the one with
this fingerprint from `GET /ca.crt`, or from the certificates the server sends
when connecting, and keeps it with its setup. If there's no such certificate,
something else is answering, and it stops.

Phones get it as a QR code of `https://<server>/join#<code>`. The browser never
sends the part after `#`. The link opens the app, or the join page hands the code to
it ([Links to the apps](#links-to-the-apps)). Apps refuse an `https:` link that isn't
`<u>/join`: one server's link with a code for another. Computers paste the code into
the app; `ccopy setup` asks for it, or reads it from its input, never from the
command line, where other programs could see it.

A code can be somebody else's, who could then read what the device sends. So apps
show the server's whole address before they connect. Once connected, before they
save the setup, they ask whether to join: always for a Cloud account (they show its
email address) unless the device is on it already, and whenever the device would
leave another setup. (On Windows and Mac, which show no page before connecting,
they ask on any new server; `ccopy` asks only before leaving another setup.) The answer "no" removes the device again (`DELETE /device`).
Only the Cloud's own answer names an account, since another server could claim any.

### Links to the apps

| Link | Opens |
|---|---|
| `https://crosscopypaste.com/join#<code>`, `…/approve#<id>.<public key>` | On Android, the app itself, if it's installed: the site's `/.well-known/assetlinks.json` names the app's certificate, so no other app can take them. On iPhone and Mac likewise: the site's `/.well-known/apple-app-site-association` names the apps (`applinks`). |
| `intent://setup#<code>#Intent;scheme=ccopy;package=com.crosscopypaste;end` (and `unlock`) | The button on those pages, on Android: only this app. |
| `ccopy://setup#<code>`, `ccopy://unlock#<id>.<public key>` | The same button elsewhere. |

### Problem reports

When something goes wrong in an app, it tells the server what kind of
problem it was. It never sends anything that was copied.

- **Apps:** `POST /device/report` with `{"kind", "os", "count"?}` → `204`.
  The app and its version come from `X-Ccopy-App`.
- **The web app:** `POST /api/report` with `{"kind"}` → `204`. The browser,
  like "Chrome on Windows", stands in for the system.

| `kind` | When |
|---|---|
| `decrypt-failed` | A clip couldn't be decrypted. (Not one that's only too old.) |
| `offline` | Two or more requests in a row couldn't reach the server (a single failed one isn't sent). Sent once it can be reached again. |
| `clipboard-failed` | The clipboard couldn't be written. |

- **`os`:** the system, like `Android 17` or `Windows`, at most 60
  bytes. Anything else is dropped.
- **`count`:** how many times it happened since the last report (1 if left
  out). The apps leave it out.
- **Limits:** a device may send 10 an hour (`429` after that). The apps send
  one of each kind every 10 minutes at most.
- **The account's switch:** reports are on unless the account turns them off,
  for all its devices: `PUT /api/account/reports` with `{"on"}` (Cloud,
  signed in). `GET /device` and `GET /api/status` say `"reports": true` or
  `false`. With it off, the apps send nothing, and the server ignores any
  report that still comes.

The server writes each report as one line in its log:
`problem app-report kind=… account=… device=… app=… os=… count=…`.

## Purchases (Cloud)

Premium is one product, `com.crosscopypaste.premium`: a one-time purchase that
makes the account premium for good. It belongs to the account, not to a store,
so it shows on every device signed in to that account. A refund takes the
account back to free.

| Bought | How the server learns of it |
|---|---|
| **On the web** (Windows, `ccopy` and the web UI open this) | The web UI's Go Premium dialog opens the payment provider's checkout with the account's ID. The provider's signed webhook records the purchase, and later any refund. (The provider isn't chosen yet.) |
| **App Store** (iPhone and Mac: one purchase for both) | StoreKit 2, with the account's ID as `appAccountToken`. The app sends the signed transaction to `POST /api/purchases/apple` with `{"transaction"}`. The server checks Apple's signature chain, the bundle and product IDs and the account ID. App Store Server Notifications report refunds. |
| **Google Play** | Play Billing, with the account's ID as `obfuscatedAccountId`. The app sends `POST /api/purchases/google` with `{"purchaseToken"}`. The server checks it with the Play Developer API and acknowledges it; voided purchases are checked daily. |

### Promo codes

A promo code takes a percentage off Premium. Each works **once, for one
account**, and may have an end date; the server keeps which account used it,
and when. Codes look like `CCOPY-7K4M-Q2XP-9DHT`: twelve letters and digits
without 0, O, 1, I and L. Any case works, with or without the dashes and the
`CCOPY`.

- **Check one:** `POST /api/promo` with `{"code"}` → `{"code", "percent",
  "price"}`, the price with the code (`"$0"` at 100%; `""` if the server can't
  work it out). It doesn't use the code.
- **Go Premium:** `POST /api/premium` with `{"code"}` → `{"plan", "limits"}`,
  without any payment, if the code covers the whole price. One for less answers
  `402` until paying opens.

Both need to be signed in on the web, or come from the Mac or Windows app
with its device token: `POST /device/promo` and `POST /device/premium`, the
same bodies and answers. The iPhone and Android apps don't take codes: their
stores allow only their own. `404`: the code isn't right, or was used
or has expired. `409`: the account has Premium already (the code isn't used up).
`429`: too many tries.

Restoring a purchase on a new device needs nothing: signing in is enough. The
iPhone and Mac apps also send their current entitlement again when you choose
**Restore Purchases**.

## Test vectors

Checked by `server/internal/relay/protocol_test.go`; each client checks the parts it uses.
Values are base64url unless marked hex.

**Self-hosted**

| | |
|---|---|
| Secret (hex) | `000102030405060708090a0b0c0d0e` |
| Secret, as shown | `000G-40R4-0M30-E209-185G-R38E` |
| Sign-in key seed (hex) | `d9d03c2d6210decde938ddd327900333bc9049edc159be43e929763084a512d0` |
| Sign-in public key | `cfgtw4MdXYDh4yXq11_wsHT1djeonaB7x0tHXef80Rg` |
| Signature of `ccopy v2 login:test-challenge` | `I6jOGwe6hP3-MMrrSb-bFb3z7d2ijI5gCgApey2wOGLnhZO8s4iP63TdVs-jl-2Hmf2-XKAJ5DMWDIiaRpW5CQ` |
| Wrap key (hex) | `3574febf2a1cace9f7e6ae6b71ed58a64478de1072b6589a9ac86f0698759535` |
| Wrapped content key | `AAECAwQFBgcICQoL4x1L8IdFce-Vt-YInNICE46gw3KzvCY_2Nn_4K49wqyUi66idaiicix9Wsv4qai0` |

**Cloud**

| | |
|---|---|
| Password | `correct horse battery stäple` (`ä` as U+00E4; typed as `a` + U+0308, it must give the same unlock key after NFC) |
| Salt (hex) | `101112131415161718191a1b1c1d1e1f`, with `m` = 65536, `t` = 3, `p` = 4 |
| Unlock key (hex) | `0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0` |
| Sign-in key seed (hex) | `f2f0004abb5ef0a97d85c1438ecc3db4fb301023ab090ba10f0ebd940290dcd7` |
| Sign-in public key | `3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY` |
| Signature of `ccopy v2 login:test-challenge` | `qk3yyxih2QtS_dNLU_zXgM23V5s1ocpSGCjzkpgautOjI29pqKDr-6wUtyHjLjBmqOCPTk7v9Dhl4JRX8fqFBw` |
| Wrap key (hex) | `2cc0a8282b7cb7a9dbd0493900e80fcca8a7710b9042f68765348f7443a58cc4` |
| Wrapped content key | `AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY` |

**Passkey**

| | |
|---|---|
| PRF output (hex) | `404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f` |
| Passkey wrap key (hex) | `b07aace778cb44012bb2a93c94b3f9cbb1bf732bde227af19841e03e8a029ad4` |
| Wrapped content key | `AAECAwQFBgcICQoLgTBHnuIyMAqqObX804zHxd9UYrmhBySz7wDKUHwKDkNROifiglfECAubR92mZRIg` |

**A phone unlocking a browser** (private keys: bytes 1 to 32, and 33 to 64)

| | |
|---|---|
| Browser's public key | `BFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q` |
| Phone's public key | `BB8UAUa_sbJR-E9N2-DUzc_Xev2YSpUg41eUAh-DErue7JlaCLH6dwTfPcwLUKlmUmP7dxH5X5-KRJxQluR8iSs` |
| Shared (hex) | `4fe243908f378aa1c2a69538822e6ed908c3225d8692575507c649901245150a` |
| Wrap key (hex) | `5229f6ecde8964967004fbe1f67dae5d56e3b981d684a910ef36888c78805ce3` |
| Number on both screens | `614 742` |
| Wrapped content key | `AAECAwQFBgcICQoLCIFXn4YxGH3heyrfu4-mdeO8rwYjGgvGQKOii_uU4j1NfL1q8XeSsbuQPDfhMZeu` |

**A setup code's secret**

| | |
|---|---|
| Secret (hex) | `606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f` |
| Wrap key (hex) | `98a9af6c8abd3d4e2ab21d32cf79e95d3186c182a1e1b63bd82b33f60ea0902f` |
| Wrapped content key | `AAECAwQFBgcICQoLm554W_ilCxLpsgT8u_T6HJ9vw8a1p-3A6Is1qtdm9nxkvI-y-ts5ZZu3FRVtqVNy` |

**Content key and a clip** (every wrapped key above uses IV `AAECAwQFBgcICQoL`)

| | |
|---|---|
| Content key | `39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA` |
| Clip's first line | `{"at":1796000000000,"from":"Pixel 9","app":"android/0.3.0"}` |
| Clip text | `Hello, 世界 👋` (11 characters) |
| IV | `AAECAwQFBgcICQoL` |
| Data | `aqe-gz-d-1h_MN8vl3vllcmJ1PjTNOgdQDFkareOnaUVov9iBh6NniuP558fHRUc5SjaARiNqtgHA3yE1gc048zLfhZKv66PpYNM3-Me4Po8EkTE8i1sfogVVi6aYw` |
