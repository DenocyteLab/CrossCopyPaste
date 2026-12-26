# Mac

A menu bar app for macOS 15 or later: click its icon to send the clipboard
or receive the latest clip, or use its keyboard shortcuts from any app. It has
no Dock icon. It uses no third-party libraries.

Clips are encrypted on the Mac before they're sent, and decrypted on it when
they're received, like on every other device. For the terminal and SSH, use
the [`ccopy` command](linux.md) instead (or as well).

## Install

Download the disk image, **`CrossCopyPaste-v<version>.dmg`** (like
`CrossCopyPaste-v0.5.7.dmg`), from the
[latest release](https://github.com/DenocyteLab/CrossCopyPaste/releases/latest).
Open it: its window shows the way, dragging **Cross Copy Paste** onto
**Applications**. Then open it from Applications: its icon appears in the menu
bar, and its panel opens under it for a moment (not when it opens by itself at
login). The first time, macOS asks whether to open an app from the internet.

If macOS says instead that it can't check the app for malicious software (a
release whose Mac app isn't notarized by Apple says so on its page), click
**Done**, open **System Settings › Privacy & Security**, and click **Open
Anyway** next to the message about Cross Copy Paste. (It stays there for about
an hour: if it's gone, open the app again first.) macOS asks for your
password, then opens it. That's once: updates open without asking.

The app tidies up after itself, if you like. Opened straight from the disk
image, it offers to move itself to Applications. Opened from Applications
while the disk image is still open, it offers to eject it and to move the
downloaded `.dmg` to the Trash (macOS then asks once whether it may use your
Downloads folder).

- **Updating:** the app asks its server for the newest version at most every
  six hours, restarts and wakes included; **Check for Updates…** in the
  panel, below Settings, asks at once.
  When a new version is out, a notification says so (once per version), an
  orange dot shows on the menu bar icon, and the panel and Settings offer
  **Update**. It downloads the new
  disk image from the release, checks it against the release's signed
  checksums and the new app's signature (the same signer as the copy you
  have), puts the new app in the old one's place
  (the old one goes to the Trash) and restarts it. Your settings stay. If it
  can't, nothing changes, and **Download Instead** gets the disk image to
  install by hand: drag the app onto Applications again, replacing the old
  one. (A copy from the Mac App Store is updated by the App Store.)
- **Between a notarized copy and one that isn't:** neither updates itself to
  the other, as their signers differ. Install the new one by hand, as above.
  macOS then asks once whether the app may use its Keychain item (type your
  Mac's password and click **Always Allow**), and the switch for the
  copy-and-paste shortcuts needs turning on again, as below.
- **Switching from a copy you built with Xcode** (or between a notarized
  copy and one that isn't): macOS ties the permission for the copy-and-paste
  shortcuts to who signed the app, so the switch for the old copy stays on
  but doesn't count for the new one. In **System
  Settings › Privacy & Security**, select **Cross Copy Paste** in the list
  (see [Keyboard shortcuts](#keyboard-shortcuts)), click **−**, then allow it
  again as described there.
- **Uninstalling:** quit it (its menu › Quit), and drag it from Applications
  to the Trash. To remove its settings too:

  ```sh
  security delete-generic-password -s CrossCopyPaste -a state
  defaults delete com.crosscopypaste
  rm -f ~/Library/LaunchAgents/com.crosscopypaste.login.plist
  ```

### Build it yourself

You can also build it with Xcode, from the same project as the
[iPhone app](ios.md). If you've built the iPhone app, steps 1 to 3 are done.

1. **Xcode.** Install it from the Mac App Store and open it once. In
   **Xcode › Settings › Apple Accounts**, add your Apple ID. A free account
   (your Personal Team) is enough.
2. **XcodeGen**, which makes the Xcode project from `clients/apple/project.yml`:

   ```sh
   brew install xcodegen
   ```

3. **Your team.** In `clients/apple/Config`, save your team ID in
   `Signing.xcconfig` (it isn't committed):

   ```sh
   cd clients/apple
   defaults read com.apple.dt.Xcode IDEProvisioningTeamByIdentifier | grep -A3 'isFreeProvisioningTeam = 1'
   printf 'CCOPY_TEAM_ID = %s\n' YOURTEAMID > Config/Signing.xcconfig
   ```

   The `teamID` under `isFreeProvisioningTeam = 1` is your Personal Team.
   See [docs/ios.md](ios.md#install) for a paid team, or for building your own
   copy with a bundle ID of your own.
4. **Make the project and open it:**

   ```sh
   xcodegen && open CrossCopyPaste.xcodeproj
   ```

5. At the top of Xcode, choose the **CrossCopyPasteMac** scheme and
   **My Mac**, and press **Run** (⌘R). The icon appears in the menu bar.
6. **To keep it:** an app run from Xcode stops when Xcode quits, and it's a
   Debug build, which other programs may be able to attach to. Build a Release
   copy for Applications, and open it from there:

   ```sh
   xcodebuild -quiet -scheme CrossCopyPasteMac -configuration Release -derivedDataPath DerivedData -allowProvisioningUpdates
   cp -R DerivedData/Build/Products/Release/"Cross Copy Paste.app" /Applications/
   open "/Applications/Cross Copy Paste.app"
   ```

   Only one copy runs at a time: one that starts quits the other, so running
   it from Xcode again replaces the one in Applications until you reopen it.

   **After an update** (`git pull`): run `xcodegen`, then build and copy it
   again the same way.

## Cross Copy Paste Cloud

The setup window that opens the first time signs you in: your email and
password (Passwords and iCloud Keychain can fill them in), or a passkey in a
copy notarized by Apple (not one that isn't, or one you build yourself). **Create Account**
asks for your email, the 6-digit code emailed to you, and a password, right in
the window. **Forgot Password?** opens crosscopypaste.com.

Your password never leaves the Mac: it makes the key that opens your clips,
right there. The Mac keeps only its own token and that key, in your Keychain.

On the Cloud, **Settings** has two tabs. **General** has this Mac, the options
and the shortcuts. **Account** has your email (**Change Email…**, and **Sign
Out**, which removes the Mac from your devices, freeing its place), your plan,
your password (**Change Password…**), your passkeys (**Add a Passkey…** in a
notarized copy, and **Remove**) and **Delete Account…**. Each change asks for
your password first, or one of your passkeys. Your devices stay signed in when
you change the password.

**Go Premium…** shows what Premium gives and costs. Paying opens soon; until
then, **Have a Promo Code?** takes a code, and one for the whole price gives
you Premium at once.

## Or set up with your own server

In the setup window, choose **Self-Hosting? Use Your Own Server**.

1. On any device, open your server's web UI and choose **Add device**. Give
   the Mac a name.
2. Choose **Copy** next to the setup code, paste it into the setup window that
   opens the first time, and click **Connect**.
3. Check whose account it is and which server, and click **Join This Account**.
   Only do this if you just chose **Add device** yourself: whoever made a code
   can read what the Mac sends.

Opening the web UI on the Mac itself? The QR code's page has an **Open Cross
Copy Paste** button that fills the code in for you.

To move to Cross Copy Paste Cloud later, open **Settings** and choose **Sign In to
Cross Copy Paste Cloud…**: signing in replaces this setup, and your server is told.

**Using the server directly on your network** (not through a Cloudflare
Tunnel)? Open the web UI at the server's address on your network before you
choose **Add device**. The code then also says which certificate is your
server's, and the app trusts it for that server only.

The code gets the Mac its own token and the key that encrypts your clips. They're
kept in your Keychain. Codes work once, for 10 minutes.

## Use

Click the icon in the menu bar for:

- **Send**: the clipboard to your devices.
- **Receive**: the latest clip to the clipboard.
- **Last clip**: which device sent it, and when.
- **This Mac**: its name and server. The badge on its icon says how it
  connects: Wi-Fi on your home network, a globe through a public address.
- **Settings…** (⌘S while the panel is open), and **Quit**.

The icon's badge says what's happening:

| Badge | Means |
|---|---|
| Blue ↗ or ↙ | A clip is on its way out, or in |
| Green ✓, for 2 seconds | It worked |
| Red !, for 3 seconds | That didn't work. A notification says why |
| Orange dot, until it's back | The server can't be reached. It looks again each minute |
| Red !, until it's fixed | Something needs you: this Mac was removed or signed out, the server's certificate isn't trusted, or the account is suspended. The panel says which |

### Keyboard shortcuts

They work in any app:

| Shortcut | What it does |
|---|---|
| ⌃⌥⌘C | **Send selection**: copies what you've selected and sends it |
| ⌃⌥⌘V | **Receive and paste**: receives the latest clip and pastes it where you are |
| ⌃⌥⌘S | **Send clipboard** |
| ⌃⌥⌘R | **Receive** |

Change them in **Settings**: click a shortcut and press the keys you want, or
click the × to turn it off.

Send selection and Receive and paste copy and paste in the app you're using,
which macOS allows once you turn on **Cross Copy Paste** in **System Settings ›
Privacy & Security**, under **Accessibility** (up to macOS 26), **Device
Control and Data Access** (macOS 27) or **System & App Protection Override**
(macOS 27.3 and later). The app asks the first time;
**Settings › Allow in System Settings…** gets you there too. The other two
shortcuts don't need it.

macOS 27.3 doesn't add the app to the list itself: click **+**, choose **Cross
Copy Paste** in Applications, then **Override System Protections** (**Choose
Apps** may not cover pressing keys). Then quit Cross Copy Paste and open it
again. macOS warns about everything such an app could do; Cross Copy Paste only
presses ⌘C and ⌘V, when you use these two shortcuts. Rather not allow it? Press
⌘C and then ⌃⌥⌘S to send, or ⌃⌥⌘R and then ⌘V to receive, and turn these two off
in Settings.

### Settings

| Setting | |
|---|---|
| Notify after sending and receiving | A notification after each one. Problems always show. |
| Hide notifications after | 2, 3, 5 or 10 seconds. |
| Open at login | Starts with your Mac. If macOS refuses the app as a login item, as it does after a copy signed by someone else, the app adds a launch agent instead (`~/Library/LaunchAgents/com.crosscopypaste.login.plist`). |
| Let clipboard managers keep received clips | Off by default: received clips are marked private, so clipboard managers skip them, and they don't sync to your other Apple devices through Universal Clipboard. |
| Clear the clipboard after receiving | Never, or after 30 seconds to 10 minutes, if the clip is still on it. |

**Rename** this Mac in Settings (or in the web UI). **Remove** it in the web
UI; the app then says it was removed and offers **Set Up Again**.

## Development

The Mac app is the `CrossCopyPasteMac` target in `clients/apple/project.yml`.
Its code is in `clients/apple/Mac`; it shares the protocol package (`Core/`) and
`Shared/Store.swift`, `ClipActions.swift`, `CloudActions.swift`, `Joining.swift`,
`Passkeys.swift` and `Theme.swift` with the iPhone app. It isn't sandboxed,
because it presses ⌘C and ⌘V for its shortcuts.
