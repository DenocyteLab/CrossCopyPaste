# Windows

**Cross Copy Paste** (`crosscopypaste.exe`) is a small tray app for Windows 10 and 11. It
works in every app, browsers and Notepad included. Select text and send it with
a hotkey (or an optional Ctrl+right-click menu), and receive clips onto the
clipboard or straight into whatever you're typing in. Clips are encrypted on
this PC before they're sent, and decrypted on it when they arrive.

<p align="center"><img src="../clients/windows/ui/screenshots/home-dark.png" width="640" alt="The Cross Copy Paste window"></p>

## Install

Download the installer, **`CrossCopyPaste-Setup-v<version>.exe`** (like
`CrossCopyPaste-Setup-v0.5.6.exe`), from the
[latest release](https://github.com/DenocyteLab/CrossCopyPaste/releases/latest) and run it.
The installer isn't code-signed yet, so SmartScreen may warn: click **More info → Run anyway**.

- It installs for your Windows account only, so there's **no administrator prompt**. The
  app goes to `%LOCALAPPDATA%\Programs\Cross Copy Paste`.
- You choose whether to add a **Start menu entry** and **Start with Windows**.
- Cross Copy Paste shows up in **Settings → Apps**, with an uninstaller.
- **Updating:** when a new version is out, Cross Copy Paste says so once, in a
  notification, and offers it at the top of its window and in the tray menu, above
  About. **Update** downloads it, checks that it's signed by Cross Copy Paste, and runs
  its installer, which closes Cross Copy Paste, replaces it, keeps your choices and
  settings, and starts it again. Started from the tray menu or the notification, a
  notification says it's updating (or why it couldn't). (It learns of new versions from
  the server it's set up with, every 6 hours at most; **Check for updates** in the tray
  menu asks at once.) Or run the newer installer yourself.
- **Uninstalling** asks whether to delete your settings too. A silent uninstall keeps them.
- Silent install and uninstall: add `/S`.

Prefer no installer? Download the portable **`crosscopypaste.exe`** instead, and
give it a folder of its own (not Downloads). It says when a new version is out too,
and links to the new file: quit Cross Copy Paste and put the new file in place of the
old one.

The Windows program is free software, under the GPL 3.0: its window is built with
[Slint](https://slint.dev) under that license.

## Cross Copy Paste Cloud

The first time Cross Copy Paste starts, its window opens on signing in:

- **Sign in** with your email and password, or with a passkey (Windows Hello, a
  phone or a security key). **Forgot password?** opens crosscopypaste.com.
- **Create an account** asks for your email, then the 6-digit code emailed to
  you, then a password.

Your password never leaves the PC: it makes the key that opens your clips, right
there. The PC keeps only its own token and that key, encrypted for your Windows
account.

Click your initial at the top right for **Account** and **Sign out** (which frees
this PC's place on your plan). **Account** opens your account in the window:

- **Change email**: a link goes to the new address, and your email changes when
  you open it. You can change it once a month.
- **Change password**: your devices stay signed in; browsers are signed out.
- **Passkeys**: add one (Windows Hello, a phone or a security key) or remove one.
  A passkey that can't unlock your clips by itself asks for your password once
  on each device.
- **Go Premium**, and **Delete account…**, which deletes it at once, with its
  devices and passkeys.

Changing your email or password, adding a passkey and deleting your account ask
for your password, or one of your passkeys. Go Premium takes a promo code until
paying opens.

<p align="center"><img src="../clients/windows/ui/screenshots/account.png" width="520" alt="The Account page"></p>

## Or set up with your own server

In that window, choose **Use your own server**:

1. On any device, open your server's web UI and choose **Add device**. Name
   this PC and choose **Copy** next to its setup code.
2. Paste the code into the window (the paste button does it for you) and click
   **Connect**.
3. Check whose account it is and which server, and click **Join this account**.
   Only do this if you just chose **Add device** yourself: whoever made a code
   can read what this PC sends.

That's it. The code gets this PC its own token and the key that encrypts your
clips; they're stored in `config.ini` encrypted for your Windows account
(DPAPI), so only your Windows account can use them. Codes work once, for 10
minutes.

Next to `config.ini`, the folder keeps `claim.key` and `install.key` (random
values that tell this PC apart, encrypted the same way), `passkeys.json` (for a
passkey that can't unlock by itself), `state.ini` (the last clip's size and
time, never its text, and the last new version it told you about), `icon.png` (for notifications) and, after a self-test,
`selftest.log`.

<p align="center"><img src="../clients/windows/ui/screenshots/setup.png" width="520" alt="Setting up with a setup code"></p>

**Using the server directly on your network** (not through a Cloudflare
Tunnel)? Open the web UI at the server's address on your network before you
choose **Add device**. The code then also says which certificate is your
server's, and the app trusts it for its own connections only.

Open the window any time by clicking the tray icon, or by starting Cross Copy
Paste again (for example from the Start menu). It follows Windows' light or
dark mode, and its settings take effect as you change them. It's only loaded
while it's open.

## Use

| | |
|---|---|
| <kbd>Ctrl</kbd>+right-click, anywhere (optional) | Opens the Cross Copy Paste menu where you clicked: **Send selection**, **Receive and paste**, **Send clipboard**, **Receive to clipboard**. Off by default; turn it on with **Ctrl+right-click menu** in the tray menu |
| <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>C</kbd> | **Send** the text you've selected. No need to copy it first |
| <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>V</kbd> | **Receive and paste** straight into the app you're typing in |
| <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>S</kbd> | Send the clipboard as it is (what you last copied) |
| <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>R</kbd> | Receive onto the clipboard; paste with <kbd>Ctrl</kbd>+<kbd>V</kbd> |
| The window (click the tray icon) | **Send** and **Receive**, the last clip, this PC's name (rename it there), options and hotkeys |
| Tray icon menu (right-click) | Send clipboard, Receive clip, Delete clip from server, Open Cross Copy Paste, Check connection, Open settings folder, Start with Windows, Ctrl+right-click menu, Check for updates (or **Update to** the new version, in bold), About, Quit |

The icon's badge says what's happening:

| Badge | Means |
|---|---|
| Blue ↗ or ↙ | A clip is on its way out, or in |
| Green ✓, for 2 seconds | It worked |
| Red !, for 3 seconds | That didn't work. A notification says why |
| Orange dot at the bottom right, until it's back | The server can't be reached. It looks again each minute |
| Red !, until it's fixed | Something needs you: this PC was removed or signed out, the server's certificate isn't trusted, or the account is suspended, or config.ini can't be read. The window says which |
| Small orange dot at the top right, until you update | A new version is out: **Update to** it in the tray menu. Hover over the icon to see which |

A notification also says what happened. **Hide notifications after** (2, 3, 5 or 10
seconds) sets how long they stay up; warnings and errors stay at least 10
seconds, and always show, even with notifications off. They don't pile up in
Windows' notification center.

If this PC is removed in the web UI (or the secret is changed), the window says
so and offers **Set up again**.

### How "send selection" and "receive and paste" work

Windows has no system-wide way to read another app's selection, so
CrossCopyPaste does what you would do: it presses copy (or paste) in that app.

- It waits until you've let go of the hotkey, so the app sees a clean
  <kbd>Ctrl</kbd>+<kbd>C</kbd> and not <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>C</kbd>.
- It only sends once the clipboard actually changes. If nothing was selected,
  it tells you so instead of sending whatever was on the clipboard before.
- **Send selection** replaces your clipboard with the selection, just like copying would.
- **Receive and paste** only pastes into the window you were in. If you've
  switched windows by the time the clip arrives, it stays on the clipboard.

**Terminals and IDEs:**
- In a terminal, <kbd>Ctrl</kbd>+<kbd>C</kbd> with nothing selected stops the
  running command. So in terminals and editors with a built-in terminal (VS
  Code, JetBrains IDEs, Visual Studio…), CrossCopyPaste copies with
  <kbd>Ctrl</kbd>+<kbd>Insert</kbd>, which never interrupts anything. In
  terminals it pastes with <kbd>Shift</kbd>+<kbd>Insert</kbd>.
- It **doesn't auto-paste text with line breaks into the terminals, editors with
  a built-in terminal, and remote-desktop, remote-control and virtual machine
  windows it knows** (Windows Terminal, PuTTY, VS Code, Remote Desktop, AnyDesk,
  TeamViewer, VNC viewers and others), because that could run it. In a terminal
  it doesn't know, or one in a web page, paste yourself. The clip is left on the
  clipboard for you to paste deliberately.

Windows doesn't let normal apps press keys in programs running **as
administrator**. There, copy and paste yourself and use the clipboard hotkeys.

The <kbd>Ctrl</kbd>+right-click menu works through a mouse hook that only
reacts to that exact combination. Every other click passes through untouched.
While it's on, apps no longer receive Ctrl+right-click themselves: for example
Blender, some games, CAD tools, or a Remote Desktop/VM window (the menu opens on
your PC instead of the remote one). That's why it's off by default.

## Start with Windows

Choose it in the installer, or turn on **Start with Windows** in the window or
the tray menu. It adds a startup entry for your user (the same list Task Manager
shows under *Startup apps*). No Startup-folder shortcut is needed, and it needs
no admin rights. With the portable exe, the entry points at the exe where it is
now: if you move `crosscopypaste.exe`, the tick clears; tick it again.

To remove the portable exe completely: untick Start with Windows, Quit, then
delete `crosscopypaste.exe`, the `%LOCALAPPDATA%\CrossCopyPaste` folder and the
registry key `HKCU\Software\Classes\AppUserModelId\com.crosscopypaste` (its name
and icon for notifications). Sign out first to free this PC's place on your
plan.

## All settings

The window covers everything most people need. These are all the options in
`config.ini` (**Edit config.ini** at the bottom of the window opens it):

| Setting | Default | |
|---|---|---|
| `server_url` | | `https://host:port` of your server; written by setup |
| `token_protected`, `key_protected` | | This PC's own token and the key to your clips, encrypted for your Windows account; written by setup |
| `ca_file` | (empty) | The server's own certificate, when you use it directly on your network; empty trusts Windows' certificates |
| `hotkey_send_selection` | `Ctrl+Alt+Shift+C` | Copy the selection and send it |
| `hotkey_receive_paste` | `Ctrl+Alt+Shift+V` | Receive and paste into the current app |
| `hotkey_send` / `hotkey_receive` | `Ctrl+Alt+Shift+S` / `R` | Send the clipboard as it is / receive onto it. Any combination works, e.g. `Win+Alt+C`, `Ctrl+F12`; `none` disables |
| `right_click_menu` | `none` | `ctrl+right-click` or `alt+right-click` turns on the menu (also via the tray menu) |
| `notifications` | `true` | Notify after successful sends/receives (errors always show) |
| `hide_notifications_after` | `5` | Seconds: 2, 3, 5 or 10 |
| `clear_clipboard_after` | `0` | Empty the clipboard N seconds after receiving, if you haven't copied anything since |
| `allow_clipboard_history` | `false` | Let received clips into Clipboard History (Win+V) and Cloud Clipboard |

Line endings are converted for you: Windows `CRLF` becomes `LF` on the way out,
and `LF` becomes `CRLF` on the way in.

**Portable mode:** put `config.ini` next to `crosscopypaste.exe`, and the app uses that folder
instead of `%LOCALAPPDATA%\CrossCopyPaste`.

## Troubleshooting

`crosscopypaste.exe --self-test` runs a full check without the tray UI: settings,
connection, clipboard, encrypt and send, receive and decrypt, and delete (set
the PC up first). It writes the results to
`selftest.log` in the config folder. It **overwrites your clipboard and the
server's clip**.

## Build from source

From the repository root:

```sh
docker build -f clients/windows/Dockerfile -o dist .   # dist/crosscopypaste.exe and dist/CrossCopyPaste-Setup-<version>.exe
```

Or natively on Windows with Rust installed: `cargo build --release` in `clients/windows`.

The window is [Slint](https://slint.dev) (ui/app.slint), drawn in software:
no GPU or browser engine. To review it on any OS, render pictures of its
screens (Inter stands in for Segoe UI):

```sh
CCOPY_SNAPSHOT_DIR=ui/screenshots cargo test snapshots -- --ignored
```
