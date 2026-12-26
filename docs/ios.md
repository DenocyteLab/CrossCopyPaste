# iPhone

A native app for iPhone (iOS 18 or later), with Control Center buttons that
also work from the Action button and Back Tap, a share sheet entry, and
Shortcuts actions. It uses no third-party libraries (its Argon2id, for the
Cloud's password, is its own, in C).

Clips are encrypted on the iPhone before they're sent, and decrypted on it
when they're received, like on every other device.

## Install

The app isn't on the App Store. You build it onto your iPhone with Xcode, on a
Mac. That's a one-time setup of about 15 minutes.

**Which Apple account?** A free Apple ID works, but iOS stops opening apps
signed with a free account after **7 days**: connect the iPhone and press Run
in Xcode again to renew it. With a paid Apple Developer Program membership the
app lasts a year.

1. **Xcode.** Install it from the Mac App Store and open it once. In
   **Xcode › Settings › Accounts**, add your Apple ID.
2. **XcodeGen**, which makes the Xcode project from `clients/apple/project.yml`:

   ```sh
   brew install xcodegen
   ```

   (No Homebrew? Download `xcodegen.zip` from
   [its releases](https://github.com/yonaskolb/XcodeGen/releases) instead.)
3. **Your signing settings.** In `clients/apple/Config`, copy
   `Signing.xcconfig.example` to `Signing.xcconfig` and fill in:
   - `CCOPY_TEAM_ID`: your team ID. To print it:
     `security find-certificate -c "Apple Development" -p | openssl x509 -noout -subject`
     (the `OU=` value). No certificate yet? In Xcode, open any project's
     **Signing & Capabilities** and pick your team once; Xcode makes one.
   - Building your own copy outside the project's Apple team? Also set
     `CCOPY_BUNDLE_ID` to something of your own, like `com.yourname.crosscopypaste`:
     bundle IDs are unique across all of Apple, and `com.crosscopypaste` is the
     project's.

   `Signing.xcconfig` isn't committed.
4. **Make the project and open it:**

   ```sh
   cd clients/apple
   xcodegen
   open CrossCopyPaste.xcodeproj
   ```

5. **On the iPhone**, turn on **Settings › Privacy & Security › Developer Mode**
   (it restarts). Connect it to the Mac with a cable and tap **Trust**.
6. In Xcode, choose your iPhone at the top, and press **Run** (⌘R).
7. With a free account, the first launch is refused until you trust yourself:
   **Settings › General › VPN & Device Management**, your Apple ID, **Trust**.

**After an update** (`git pull`): run `xcodegen`, connect the iPhone, and press
**Run** again. The iPhone keeps the old version until you do.

## Cross Copy Paste Cloud

The app opens on a welcome: **Create Account** or **Sign In**.

- **Create Account** asks for your email, then the 6-digit code emailed to
  you (the keyboard offers it **From Mail**), then a password (at least 10
  characters, with an uppercase letter, a lowercase letter and a number).
- **Sign In** with your email and password; Passwords and iCloud Keychain can
  fill them in. Or with a passkey, in the project's own app (not a copy you
  build yourself). **Forgot Password?** opens crosscopypaste.com, where a reset
  by email makes a new key.

Your password never leaves the iPhone: it makes the key that opens your clips,
right there. The iPhone keeps only its own token and that key, in its Keychain.
On a full plan, signing in shows which devices fill it: remove one at
crosscopypaste.com, or go Premium (a one-time payment, no subscription).

The profile icon, top right, shows your plan, **Account** and **Sign Out**
(removes the iPhone from your devices, which frees its place). **Account** is
where you change your email or password, add or remove passkeys (adding one
works in the project's own app), and delete your account. Each change asks for
your password first, or one of your passkeys. Your devices stay signed in when
you change the password.

## Or set up with your own server

On the welcome, choose **Self-Hosting? Use Your Own Server**.

1. On your computer, open your server's web UI and choose **Add device**. Give
   the iPhone a name.
2. Scan the QR code with the iPhone's **Camera** app and open the link. The
   page that opens has an **Open Cross Copy Paste** button.
3. Check the server and the name, and tap **Connect**. Only do this if you just
   chose **Add device** yourself: whoever made a code can read what the iPhone
   sends.

If the iPhone is set up with something else already (or the code is for a Cross
Copy Paste Cloud account), the app then shows whose account it is and what the
iPhone leaves (or, when only the server's certificate changed, says so), and
asks before it changes anything.

To move to Cross Copy Paste Cloud later, tap **Sign In to Cross Copy Paste Cloud**
on Home: signing in replaces this setup, and your server is told.

No camera handy? Open the web UI on the iPhone, choose **Add device**, copy the
setup code, and tap **Paste Setup Code** in the app.

The code gets the iPhone its own token and the key that encrypts your clips.
They're kept in the iPhone's Keychain, readable only by the app and its
extensions, and they don't go into backups or to other devices. Codes work
once, for 10 minutes.

**Using the server directly on your network** (not through a Cloudflare
Tunnel)? Open the web UI at the server's address on your network, like
`https://192.168.1.10:8443`, before you choose **Add device**. The code then
also says which certificate is your server's, so there's nothing to install.
The first time the app connects, allow it to find devices on your **local
network**.

## Use

- **In the app:** **Send** sends what's on the clipboard; **Receive** puts the
  latest clip on it. The home screen shows the last clip, which device sent it,
  and whether the server can be reached.
- **Control Center:** open it, tap **+**, **Add a Control**, search for Cross
  Copy Paste, and add **Receive Clip** and **Send Clipboard**.
- **Action button** (iPhone 15 Pro and later): **Settings › Action Button**,
  swipe to **Controls**, choose **Receive Clip**. Or swipe to **Shortcut** and
  choose the shortcut below, to receive without opening the app.
- **Back Tap:** make the shortcut below. Then **Settings › Accessibility ›
  Touch › Back Tap › Triple Tap**, and pick it.
- **Share sheet:** select text in any app, tap **Share**, then **Cross Copy
  Paste**. It sends what you selected, not your clipboard.
- **Shortcuts:** **Receive Clip** (also returns the text), **Send Clipboard**
  and **Send Text**, for your own shortcuts.

The app's **Quick Access** screen has the same steps.

### Receive without leaving your app

The Control Center buttons open the app for a moment, because iOS only lets
the app in front change the clipboard; the app then shows how it went.
Shortcuts may do it in the background, so a shortcut receives right where you
are. It's a one-time setup of about a minute:

1. In **Shortcuts**, start a new shortcut and name it **Receive Clip**. Give it
   a symbol (**⌄ › Choose Icon**): with the app's icon, it looks blurry in
   Control Center.
2. Add **Receive Clip** from Cross Copy Paste, and turn off **Show When Run**.
3. Add **If**, and set it to **Receive Clip** **has any value**, so an empty
   result doesn't clear your clipboard.
4. Inside it, add **Copy to Clipboard**. To keep clips off your other Apple
   devices, tap **›** and turn on **Local Only**.
5. Choose it for the **Action button** (**Shortcut**), **Back Tap**, or
   **Control Center** (**+ › Add a Control › Shortcut › Receive Clip**).

**Add Shortcut** in Quick Access adds it in one tap, if your build has the
shortcut's iCloud link: set `CCOPY_SHORTCUT_LINK` in `Config/Signing.xcconfig`
(see the example file). A shared shortcut names the app by its bundle ID, so
the link only works with the ID it was made with.

### Send without leaving your app

The same the other way, for text you've copied:

1. In **Shortcuts**, start a new shortcut and name it **Send Clip**.
2. Add **Get Clipboard**.
3. Add **Get Type**, of the **Clipboard**.
4. Add **If**: **Clipboard** **has any value**. Tap **+** under it to add
   **Type** **is not** **Image**, and choose **All**, so an empty clipboard or a
   picture isn't sent.
5. Inside it, add **Send Text** from Cross Copy Paste, with **Clipboard** as its
   text.

Sending reads the clipboard, so your iPhone asks first each time. Once you've
sent a clip, you can stop that (your iPhone only offers the setting after it
has asked once):

1. Open **Stop the paste question** under **Quick access** in the app, and tap
   **Open Settings**. (Or go to **Settings › Apps › Cross Copy Paste**.) It
   appears in the app after your first send.
2. Tap **Paste from Other Apps**, and choose **Allow**.

**Keep clips on this iPhone** (on by default) marks received clips as local
only, so they don't sync to your other Apple devices through Universal
Clipboard.

Signing in names the iPhone by its model, like "iPhone 17 Pro" or
`iPad Pro 12.9"` (iOS gives apps only "iPhone" as its name, so the app looks
the model up). **Rename** it by tapping its name under *This iPhone* (or in
the web UI). **Remove** it in the web UI. The app then says it was removed and offers
**Set Up Again**.

## Development

`clients/apple`:

| Folder | What's in it |
|---|---|
| `Core/` | A Swift package with the protocol: encryption, setup codes, the Cloud's keys (Argon2id in C, in `CArgon2`), the server client. The app and both extensions link it. |
| `Shared/` | What the app and extensions share: the Keychain store, send and receive, App Intents, colours. |
| `App/` | The SwiftUI app. |
| `Widgets/` | The Control Center buttons. |
| `Share/` | The share sheet extension. |
| `Mac/` | The Mac app ([docs/mac.md](mac.md)), which shares `Core/` and six files of `Shared/`. |

The core's tests include the protocol's test vectors. They run on a Mac or on
Linux (where swift-crypto stands in for CryptoKit):

```sh
cd clients/apple/Core
swift test
```

With `CCOPY_IT_SETUP_CODE` set to a fresh setup code, they also do a round trip
against that server: connect, rename, send, receive, and a revoked token.
