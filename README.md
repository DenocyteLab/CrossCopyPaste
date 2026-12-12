<p align="center"><img src="assets/icon-256.png" width="96" alt=""></p>

<h1 align="center">CrossCopyPaste</h1>

<p align="center">Copy text on one device, paste it on another. End-to-end encrypted.</p>

Send text from your Windows PC and paste it on your phone, send from Android and
pull it into an SSH session, and so on. Clips are **end-to-end encrypted**, live
in memory for a few minutes, and are never written to disk. Use it either way:

- **Cross Copy Paste Cloud**, at [crosscopypaste.com](https://crosscopypaste.com):
  create an account, sign in on each device, done. This is what the apps start with.
- **Self-hosted:** run the server yourself, with no account and no limits but your
  own. Every app has "Use your own server".

| Device | What you install | Send | Receive |
|---|---|---|---|
| **Any browser** | Nothing: the web app | Type or paste, then Send | Copy |
| **Windows** | [Tray app](docs/windows.md): installer or portable `crosscopypaste.exe` | Hotkey for the selection or the clipboard; optional Ctrl+right-click menu | Hotkey to receive, or receive and paste |
| **Android** | [App](docs/android.md) (APK) | Quick Settings tile, share sheet, text-selection menu | Quick Settings tile |
| **iPhone** | [App](docs/ios.md), built with Xcode | Control Center, share sheet, Shortcuts | Control Center, Action button, Back Tap |
| **Mac** | [Menu bar app](docs/mac.md): a disk image (`.dmg`), signed and notarized | Menu bar; shortcut for the selection or the clipboard | Menu bar; shortcut to receive, or receive and paste |
| **Linux, macOS terminal, SSH** | [`ccopy` command](docs/linux.md) | `cat file \| ccopy push` | `ccopy pull` |

## How it works

This is the self-hosted server; the Cloud works the same way, with an account's
password or passkey in place of the secret.

```
  phone ─┐     ciphertext only      ┌─ web UI (any browser)
 laptop ─┼──────── HTTPS ─────► server ◄─┼─ terminal / SSH
     PC ─┘                     (Docker)   └─ …
```

- **End-to-end encrypted.** When you set the server up, your browser makes a
  **secret** for you to keep in your password manager, and a random key that
  encrypts clips (AES-256-GCM) on the device that sends them; the one that
  receives them decrypts them. The server keeps that key only wrapped with a
  key from your secret, so it only ever sees ciphertext, and never the secret
  or the key. So does anything in between, such as a Cloudflare Tunnel.
- **One clip, in memory only.** A new clip replaces the old one, and clips
  expire after `CCOPY_TTL` (10 minutes by default). They are never written to
  disk or to logs, and they disappear when the container stops.
- **Each device has its own token.** You add devices in the web UI: a QR code
  for phones, a code to paste for computers. The code works once: it gets the device
  its token and the content key, and then it's worth nothing. It's made in your
  browser and never sent to the server. Revoke a device and its token stops working
  at once.
- **Sign-in without sending the secret.** The secret also derives a signing key.
  The server keeps only its public half and checks a signed, single-use challenge
  when you sign in to the web UI.

The details, with test vectors, are in [docs/protocol.md](docs/protocol.md).

## Self-hosting: quick start

The [setup guide](docs/server.md) (also built into the web UI at `/guide`) has
the steps for Unraid, Docker Compose, Synology, Portainer and plain Docker, and
for putting the server online with a Cloudflare Tunnel.

1. **Run the server.** For example:

   ```sh
   docker run -d --name crosscopypaste --restart unless-stopped \
     -p 8443:8443 -e PUID=1000 -e PGID=1000 \
     -v "$PWD/crosscopypaste":/data \
     --read-only --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID \
     --security-opt no-new-privileges --ulimit core=0 \
     ghcr.io/denocytelab/crosscopypaste:latest
   ```

2. **Claim it.** Find the setup code in its log (`docker logs crosscopypaste`),
   open `https://<server>:8443`, enter the code and save the secret your
   browser makes.
3. **Add your devices** from the web UI's dashboard.

## Self-hosting: server settings

All optional.

| Variable | Default | |
|---|---|---|
| `CCOPY_HOSTS` | `localhost` | Comma-separated IPs and hostnames your devices use to reach the server directly, e.g. `192.168.1.10,tower.local`. They go into its certificate. Not needed behind a Cloudflare Tunnel. |
| `CCOPY_TTL` | `10m` | How long a clip is kept: `30s`, `10m`, `2h`… At most `24h`. |
| `CCOPY_MAX_BYTES` | `1048576` | Largest clip accepted (max 16 MiB). A 16 MiB clip needs about 210 MB of memory as it passes through: the 256 MB limit in the examples allows that. |
| `CCOPY_MAX_DEVICES` | `24` | How many devices can be added. `0` means no limit. |
| `CCOPY_MIN_APPS` | (none) | The oldest version of each app the server accepts, like `android=0.4.0,windows=0.4.0` (apps: `android`, `ios`, `macos`, `windows`, `cli`). An older app asks its person to update. |
| `CCOPY_PORT` | `8443` | Port inside the container. |
| `PUID` / `PGID` | `99` / `100` | Owner of the data folder (Unraid's `nobody:users`). The container starts as root only to set this, then drops to that user. |
| `CCOPY_CA_NAME_CONSTRAINTS` | `true` | Restrict a newly generated CA to local names and private IPs (plus anything in `CCOPY_HOSTS`). Turn off only if a device refuses the CA. Either way, a CA made from version 0.5.1 on is for web servers only. |

The data folder holds `ccopy.db`, a SQLite database (the sign-in key, the
device list with tokens stored only as hashes, and browser sessions), and the
server's certificates. Deleting the `ccopy.db` files (`ccopy.db`, `ccopy.db-wal` and
`ccopy.db-shm`) starts setup over.

Using the server directly on your network rather than through a tunnel? It then
uses its own certificate. A setup code made in the web UI at that address says
which one it is, so your devices trust it without any extra step.

## Security

**What's protected**

- *Your clips, from the server and anything in between*: they're encrypted on
  your devices with a key the server never has. Someone who gets the server, its
  data folder, its memory or its traffic sees only ciphertext. Who sent a clip and
  when are encrypted with it, so a server can't change them, or pass off an old clip
  as a new one.
- *Your secret* (on the Cloud, your password): it never leaves your device. The
  server stores only a public key to check sign-ins. A secret is too long to
  guess from that. A password isn't always: someone with a copy of the Cloud's
  database could try guesses at it, slowed down by Argon2id, so choose a strong
  one, or sign in with a passkey.
- *Sign-in*: setup needs the code from the server's log; sign-in is a signed,
  single-use challenge, so a recorded sign-in can't be replayed, and a signature made
  for one thing is no good for another. Changing the secret needs a fresh signature,
  not just a session.
- *Your disks, backups and logs*: clips only ever live in RAM. Core dumps are off
  in the provided configs. Logs never contain clips, tokens or the secret.
- *Third parties*: a self-hosted server has none. Nothing phones home, the web UI loads nothing
  from other sites, and it runs under a strict Content Security Policy.

**What isn't**

- A lost device still holds the content key. Revoke it, then change the secret
  in the web UI (which removes every device, so add the others again).
- The web UI's code comes from your server, through whatever sits in front of
  it. If that's a Cloudflare Tunnel, Cloudflare could in theory change the page.
  The apps don't have this exposure.
- The server can see who sends and receives, when, and roughly how much.

Found a security problem? See [SECURITY.md](SECURITY.md).

## API

Every device call needs its own token, `Authorization: Bearer <token>`. Binary
values are unpadded base64url. See [docs/protocol.md](docs/protocol.md) for how
to make the token and key from a setup code, and how to encrypt.

| Request | Result |
|---|---|
| `PUT /clip` (or `POST`) with `{"iv": "...", "data": "...", "chars": 12}` | `204` stored; `400` malformed; `413` too large |
| `GET /clip` | `200 {"iv", "data", "chars", "expiresIn"}`; `204` nothing waiting |
| `DELETE /clip` | `204` cleared |
| `GET /device` | `200 {"id", "name"}` |
| `PATCH /device` (or `POST`) with `{"name": "..."}` | `200 {"id", "name"}`: rename this device |
| `GET /ca.crt` | the CA certificate (public) |
| `GET /healthz` | `200 ok` |

Errors are `{"error": "..."}`; `401` means the device was revoked or never set
up. Send `X-Ccopy-App: name/version` so the web UI can show which app a device
uses. The web UI's own API lives under `/api/` (see `server/internal/relay/api.go`).

## Building from source

Everything builds with Docker alone:

```sh
docker build -f server/Dockerfile -t crosscopypaste .   # server image, web UI included
docker build -f clients/windows/Dockerfile -o dist .    # dist/crosscopypaste.exe + installer
docker build -o dist clients/android                    # dist/app-release.apk
```

The iPhone and Mac apps build with Xcode on a Mac: see [docs/ios.md](docs/ios.md)
and [docs/mac.md](docs/mac.md).

For the toolchains (Go 1.27, Node 26 with Angular 22, Rust, Android Gradle
Plugin 9) and working on the web UI with live reload, see
[webui/README.md](webui/README.md). `e2e/self-hosted.mjs` checks a running server end to end.

## Troubleshooting

- **No setup code in the log**: it's printed at every start until setup is
  done. Restart the container and look again.
- **Lost the secret**: nobody can recover it. Stop the container, delete the
  `ccopy.db` files from the data folder and start it again for a new setup code.
- **A device says it isn't set up or was revoked**: add it again in the web UI.
- **"This clip can't be decrypted"**: it was sent by a device set up with an
  older secret. Add that device again.
- **The page doesn't load through Cloudflare**: check the tunnel is healthy and
  that No TLS Verify is on for it.

## License

| Part | License |
|---|---|
| The server, `server/` | [GNU AGPL 3.0](server/LICENSE). You may run it, change it and share it, also as a service for others. Whoever offers a changed version over a network must offer its source to the people who use it. |
| Everything else: the apps, the command-line tool, the web app, the docs and the scripts | [MIT](LICENSE) |
| The Windows program, as built | [GPL 3.0](clients/windows/COPYING), because its window is built with [Slint](https://slint.dev) under that license. Its source here is MIT too. |

Copyright © 2026 shifatul-i. Outside code isn't taken yet: see [CONTRIBUTING.md](CONTRIBUTING.md).

**Cross Copy Paste Cloud** runs this server, with an account system of its own
that isn't in this repository. What you copy is encrypted on your device
before it leaves it, so the Cloud can't read it, just as your own server
can't. [docs/protocol.md](docs/protocol.md) says exactly what the Cloud
stores, and its `/api/status` names the commit of this repository it runs.

Everything used, with its license, is in [credits/](credits), shown at
crosscopypaste.com/credits. The Android app's interface icons are [Material Symbols](https://github.com/google/material-design-icons) (Apache 2.0) by Google. The web app uses Angular and the Angular CDK (MIT), [qr](https://github.com/paulmillr/qr) (MIT) and the Inter, Space Grotesk and JetBrains Mono fonts (SIL OFL 1.1).
