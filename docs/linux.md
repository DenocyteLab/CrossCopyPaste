# Linux, macOS terminal & SSH

`ccopy` is one small program with nothing to install alongside it. It runs on
any Linux box (Unraid included), on macOS, and inside SSH sessions, where it's
handy for moving keys, configs and command output between machines. Like the
apps, it encrypts clips before they leave and decrypts them when they arrive.

```sh
cat ~/.ssh/id_ed25519.pub | ccopy push     # send a text file
kubectl get pods | ccopy push              # send command output
ccopy pull > notes.txt                     # receive into a file
ccopy pull                                 # print it
ccopy status                               # what's waiting, and from whom (doesn't fetch it)
ccopy clear                                # delete it from the server
ccopy name "Build server"                  # rename this machine (ccopy name shows it)
ccopy logout                               # sign out, removing this machine from your devices
ccopy update                               # update ccopy to the latest release
```

`ccopy pull` exits with code `3` when nothing is waiting, which is useful in scripts.

## Install

Download the one for your machine from the
[latest release](https://github.com/DenocyteLab/CrossCopyPaste/releases/latest):
`ccopy-linux-amd64` (most PCs and servers), `ccopy-linux-arm64` (Raspberry Pi and
other ARM boards), `ccopy-macos-arm64` (Apple silicon) or `ccopy-macos-amd64`
(Intel Macs). For example:

```sh
mkdir -p ~/.local/bin
curl -fsSL -o ~/.local/bin/ccopy https://github.com/DenocyteLab/CrossCopyPaste/releases/latest/download/ccopy-linux-amd64
chmod +x ~/.local/bin/ccopy
ccopy login
```

`SHA256SUMS.txt` on the release has the checksums. To check that a download is
this project's own release, see
[Check a download](../SECURITY.md#check-a-download).

> On a Mac, a file downloaded with a browser (rather than `curl`) is quarantined:
> run `xattr -d com.apple.quarantine ccopy` once.

## Sign in to Cross Copy Paste Cloud

```sh
ccopy login                 # asks for your email and password (the password isn't shown)
ccopy signup                # no account yet? opens the sign-up page in your browser
```

`ccopy login` signs this machine in as one of your devices, named after it
(`ccopy name` changes that). Your password never leaves it: it makes the key that
opens your clips, right here. On a full plan it says so: remove a device at
[crosscopypaste.com/app](https://crosscopypaste.com/app), or go Premium.

`ccopy logout` signs out and removes this machine from your devices, which frees
its place on your plan.

If this machine is already signed in, or set up with your own server, `ccopy login`
says where and asks first. Signed in to the Cloud, it logs out, then signs in again.
Set up with your own server, it signs in to the Cloud first, and leaves your server
only once that has worked, so a mistyped password changes nothing. Piped, it doesn't
ask: run `ccopy logout` first.

In a script, pipe the email and password in, a line each:
`printf '%s\n%s\n' "$EMAIL" "$PASSWORD" | ccopy login`.

## Or set up with your own server

1. In your server's web UI, choose **Add device**, name this machine, and copy
   its setup code.
2. Run `ccopy setup` and paste the code. It isn't shown as you paste, since it's a
   secret until it's used. If this machine is set up with something else
   already, it asks before changing that.

`ccopy setup` connects once, which uses up the code. (A setup code from the
Cloud's **Add device** works too.)

In a script, pipe the code in: `printf '%s\n' "$CODE" | ccopy setup --yes`. It isn't
taken from the command line, where other programs on the machine could see it.

Either way, `ccopy` writes `~/.config/ccopy/config` (mode `600`) with the server
address, this machine's own token and the content key.

**Using the server directly on your network** (not through a Cloudflare
Tunnel)? Open the web UI at the server's address on your network before you
choose **Add device**. The code then also says which certificate is your
server's; `ccopy` keeps it as `ca.crt` next to the config.

## On Unraid itself

Unraid rebuilds `/root` and `/usr/local/bin` at every boot, so keep `ccopy` and
its config on the flash drive:

```sh
mkdir -p /boot/config/ccopy
curl -fsSL -o /boot/config/ccopy/ccopy https://github.com/DenocyteLab/CrossCopyPaste/releases/latest/download/ccopy-linux-amd64
install -m 755 /boot/config/ccopy/ccopy /usr/local/bin/ccopy
CCOPY_CONFIG=/boot/config/ccopy/config ccopy setup
echo 'install -m 755 /boot/config/ccopy/ccopy /usr/local/bin/ccopy' >> /boot/config/go
```

Make its setup code in the web UI opened at the server's local address
(Unraid's WebUI button), so its clips stay on your network. A code made at a
public address through a Cloudflare Tunnel works too. `ccopy`
finds `/boot/config/ccopy/config` by itself when there's no config in your home
folder.

## Update

```sh
ccopy update
```

It updates to the release your server (or the Cloud) names, the one the hint
below says; without one, the
[latest release](https://github.com/DenocyteLab/CrossCopyPaste/releases/latest).
It downloads the file for your system, and checks it against the release's
`SHA256SUMS.txt`, which is signed with a key that isn't on GitHub. Then it runs the
new `ccopy` once, and only then replaces itself. On Unraid it
also updates `/boot/config/ccopy/ccopy`, so the new version stays after a reboot.
If `ccopy` is somewhere only root can write to, like `/usr/local/bin` on most
Linux machines, run `sudo ccopy update`.

`ccopy update` contacts GitHub only when you run it (and asks your server
which version first, then tells it the new one, for the web UI's device list). When you use `ccopy` in a
terminal, it says when a newer version is out, at most every six hours: "ccopy
0.5.9 is out: run ccopy update". It learns that from your server (or the
Cloud), not from GitHub, and scripts never see the line.

## Configuration

`~/.config/ccopy/config` (or `$CCOPY_CONFIG`) holds `KEY=value` lines, written by
`ccopy login` or `ccopy setup`:

| Key | |
|---|---|
| `CCOPY_URL` | The server, `https://host[:port]`. |
| `CCOPY_TOKEN` | This machine's own token. A secret. |
| `CCOPY_KEY` | The key your clips are encrypted with. A secret. |
| `CCOPY_NAME` | This machine's name, which its clips say they're from. |
| `CCOPY_CA` | The server's own certificate, when you use it directly on your network (relative to the config's folder). |

HTTPS proxies set in `HTTPS_PROXY` are used. Only the encrypted clip passes
through them.
