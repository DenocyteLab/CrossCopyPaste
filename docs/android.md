# Android

A small app (Android 10+) with Quick Settings tiles, plus a "Send to
Cross Copy Paste" entry in the share sheet and in the menu for selected text.
Each of those can be switched off.
It doesn't need Google Play. Its one library is BouncyCastle, for the
password hashing (Argon2id) and signing that Android doesn't have built in.

<p align="center"><img src="../clients/android/app/src/test/screenshots/cloud_home_light.png" width="260" alt="The home screen"> <img src="../clients/android/app/src/test/screenshots/cloud_home_dark.png" width="260" alt="The home screen, dark theme"></p>

## Install

1. Download the APK, **`CrossCopyPaste-v<version>.apk`** (like `CrossCopyPaste-v0.5.6.apk`),
   from the [latest release](https://github.com/DenocyteLab/CrossCopyPaste/releases/latest)
   on your phone and open it. Allow your browser or file manager to install
   apps when asked.
2. Open **Cross Copy Paste**: **Create account** or **Sign in** to Cross Copy
   Paste Cloud, or choose **Use your own server**.

When a new version is out, the app from the website shows a card on its home
screen. **Download update** gets the new APK: open it, and Android installs it
over the old one, with the phone's setup and settings kept. The app from
Google Play shows no card: Google Play updates it.

## Cross Copy Paste Cloud

- **Create account** asks for your email, then the 6-digit code emailed to
  you, then a password (at least 10 characters, with an uppercase letter, a
  lowercase letter and a number).
- **Sign in** with your email and password, or with a passkey (Android 14 and
  later). **Forgot password?** opens
  crosscopypaste.com, where a reset by email makes a new key.

Your password never leaves the phone: it makes the key that opens your clips,
right there. The phone keeps only its own token and that key, encrypted with a
key that never leaves the Android Keystore.

The free plan has room for a few devices. Signing in on a full plan shows which
devices fill it: remove one at crosscopypaste.com, or go Premium (a one-time
payment, no subscription).

The profile icon, top right, shows your plan, **Account** and **Sign out**
(removes the phone from your devices, which frees its place).

**Account** manages the account in the app:

- **Change email**: type the new address and confirm it's you. A link goes
  there, and your email changes when you open it. Once a month at most.
- **Change password**: your current password (or a passkey), then the new one.
  Your devices stay signed in; other browsers are signed out.
- **Passkeys**: add one (Android 14 and later, after confirming it's you), or
  remove one. A passkey that can't unlock your clips by itself asks for your
  password once on each device.
- **Delete account…**: your password, or a passkey. The account goes at once,
  with its devices and passkeys.

<p align="center"><img src="../clients/android/app/src/test/screenshots/account_page_dark.png" width="260" alt="The Account page"> <img src="../clients/android/app/src/test/screenshots/account_change_password_dark.png" width="260" alt="Changing the password"> <img src="../clients/android/app/src/test/screenshots/account_confirm_dark.png" width="260" alt="Confirm it's you, before adding a passkey"></p>

<p align="center"><img src="../clients/android/app/src/test/screenshots/cloud_welcome_dark.png" width="260" alt="The welcome"> <img src="../clients/android/app/src/test/screenshots/cloud_sign_in_dark.png" width="260" alt="Signing in"> <img src="../clients/android/app/src/test/screenshots/cloud_sign_up_password_dark.png" width="260" alt="Creating an account: the password"></p>

## Or set up with your own server

1. On your computer, open your server's web UI and choose **Add device**. Give
   the phone a name.
2. Scan the QR code with the phone's **Camera** app and open the link. The page
   that opens has an **Open Cross Copy Paste** button.
3. Check the server and the name, and tap **Connect**. Only do this if you just
   chose **Add device** yourself: whoever made a code can read what the phone
   sends.

If the phone is set up with something else already, the code is for a Cross
Copy Paste Cloud account, or it brings a certificate other than the one the
phone trusts for that server, the app then shows whose account it is and what
the phone leaves (or, when only the server's certificate changed, says so), and
asks before it changes anything.

No camera handy? Open the web UI on the phone, choose **Add device**, copy the
setup code, and tap **Paste setup code** in the app.

The code gets the phone its own token and the key that encrypts your clips.
Both are stored encrypted with a key that never leaves the Android Keystore.
Codes work once, for 10 minutes.

<p align="center"><img src="../clients/android/app/src/test/screenshots/main_first_run_dark.png" width="260" alt="First run"> <img src="../clients/android/app/src/test/screenshots/join_dark.png" width="260" alt="After scanning: confirm and connect"></p>

**Using the server directly on your network** (not through a Cloudflare
Tunnel)? Open the web UI at the server's address on your network, like
`https://192.168.1.10:8443`, before you choose **Add device**. The code then
also says which certificate is your server's, so there's nothing to install.

On Android 17 and later, Android asks whether Cross Copy Paste may *"find,
connect to, and determine the relative position of nearby devices"*. That's how
it words local network access. Tap **Allow**.

## This phone

- **Rename** it with the pencil. The new name shows in the web UI and on clips
  it sends. (Removing it is done in the web UI.)
- The **last clip** row shows what it last sent or received.
- **Hide clip previews** marks received clips as sensitive, so Android hides
  their preview.
- **Set up again** if it was removed, or to move it to another server (your
  own server only).

## Use

| | Sends | Receives | |
|---|---|---|---|
| **Quick Settings tiles** | ✓ the clipboard | ✓ onto the clipboard | One tap from the notification shade, in any app, without opening Cross Copy Paste |
| **Share sheet** | ✓ shared text | | Share text from any app to **Send to Cross Copy Paste** |
| **Selected text** | ✓ the selection | | Select text and choose **Send to Cross Copy Paste** in the menu that pops up (on some phones, under ⋮ or More) |
| **The app** | ✓ the clipboard | ✓ onto the clipboard | The Send and Receive buttons at the top |

The share sheet and the selection menu can only send: Android has no
equivalent menu for bringing text in. The **Cross Receive** tile is the quick
way to receive. Pull down the shade, tap it, and paste.

### Shortcuts: choose what shows up

The **Shortcuts** section of the app has one switch each for the tiles, the
share sheet and selected text. Each takes effect straight away and doesn't
affect the others.

- **Share sheet** and **Selected text** start out on.
- **Quick Settings tiles** start out off. Turning the switch on asks Android to
  add **Cross Send** and **Cross Receive** to Quick Settings (Android 13+). Say no to
  both and the switch turns itself back off. On Android 10–12, turn it on and
  then add the tiles with the ✎ button in Quick Settings.

Notes:

- Android only lets the app on screen read the clipboard, so **Cross Send** opens
  an invisible screen for a split second. Android may show "Cross Copy Paste
  pasted from your clipboard": that's this.
- Received clips are marked **sensitive** by default, so Android hides their
  preview. Turn this off in the app if you prefer.
- Clips are end-to-end encrypted: the phone encrypts what it sends and
  decrypts what it receives. The server never sees them in the clear.
- If your phone is locked, the tiles ask you to unlock first.
- App data is excluded from cloud backups and device transfers.

## Build from source

```sh
docker build -o dist clients/android      # dist/app-release.apk
```

Or open `clients/android` in Android Studio. Release builds are signed with
the key in the `CCOPY_KEYSTORE*` environment variables, or with the debug key
when those aren't set.

The screenshots above are rendered on the JVM with Roborazzi (no device
needed). After changing the UI, refresh them with
`./gradlew recordRoborazziDebug` and review the diff.
