# Setting up the server

The same steps are built into the web UI at `/guide`.

## 1. Install the server

There's nothing to fill in. The server makes its own certificate and keeps your
device list in its data folder, so it survives restarts and updates.

<details open>
<summary><b>Unraid</b></summary>

1. In the Unraid terminal, add the template:

   ```sh
   wget -qO /boot/config/plugins/dockerMan/templates-user/my-CrossCopyPaste.xml \
     https://raw.githubusercontent.com/DenocyteLab/CrossCopyPaste/master/unraid/crosscopypaste.xml
   ```

2. Go to **Docker › Add Container** and pick the **CrossCopyPaste** template.
3. Keep the port (8443) and the appdata folder as they are, then click **Apply**.
</details>

<details>
<summary><b>Docker Compose</b></summary>

```sh
mkdir crosscopypaste && cd crosscopypaste
curl -fsSLO https://raw.githubusercontent.com/DenocyteLab/CrossCopyPaste/master/docker-compose.yml
docker compose up -d
```

Settings are optional: copy [`.env.example`](../.env.example) to `.env` to change them.
</details>

<details>
<summary><b>Docker</b></summary>

```sh
docker run -d --name crosscopypaste --restart unless-stopped \
  -p 8443:8443 -e PUID=1000 -e PGID=1000 \
  -v "$PWD/crosscopypaste":/data \
  --read-only --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID \
  --security-opt no-new-privileges --ulimit core=0 \
  ghcr.io/denocytelab/crosscopypaste:latest
```
</details>

<details>
<summary><b>Synology</b></summary>

1. Open **Container Manager › Project › Create**.
2. Name it `crosscopypaste`, choose a folder, and paste in
   [`docker-compose.yml`](../docker-compose.yml).
3. Click **Next**, then **Done**. The container starts on its own.
</details>

<details>
<summary><b>Portainer</b></summary>

1. Go to **Stacks › Add stack** and name it `crosscopypaste`.
2. Paste [`docker-compose.yml`](../docker-compose.yml) into the web editor.
3. Click **Deploy the stack**.
</details>

## 2. Find your setup code

It's in the server's log, printed at every start until setup is done:

| | |
|---|---|
| Unraid | **Docker** tab › the CrossCopyPaste icon › **Logs** |
| Docker Compose | `docker compose logs crosscopypaste` |
| Docker | `docker logs crosscopypaste` |
| Synology | **Container Manager › Container** › crosscopypaste › **Details › Log** |
| Portainer | **Containers** › crosscopypaste › **Logs** |

Look for:

```
Setup code: 7KQM-2XPD-HN4R (open https://…:8443, or the server's public address, to finish setup)
```

Open the web UI, enter the code, and save the secret your browser makes in your
password manager. Wrong tries don't change the code.

## 3. Put it online (optional)

To use it away from home, publish it through a Cloudflare Tunnel you already run:

1. In the Cloudflare dashboard, open **Zero Trust › Networks › Tunnels** and
   choose your tunnel.
2. Add a published application route (older dashboards call it a public
   hostname): subdomain `ccopy`, your domain, and service URL
   `https://your-server-ip:8443`. It must start with `https://`: the server
   doesn't answer plain HTTP.
3. Under **TLS**, turn on **Disable TLS certificate verification** (**No TLS
   Verify** in older dashboards) and leave the rest as it is. The server uses
   its own certificate, which Cloudflare can't check.
4. Save, then open `https://ccopy.your-domain.com` to finish setup there.

Clips are encrypted on your devices before they leave, so Cloudflare only
relays scrambled data. Prefer a VPN? Tailscale or WireGuard work too: use the
server's VPN address instead.

Through a tunnel, the server sees every visitor at the tunnel's one address.
That's fine: your secret can't be guessed, so a wrong try only waits a second,
and nobody else's tries can keep you out.

## 4. Add your devices

In the dashboard, choose **Add device** and give it a name. Then:

- **Android and iPhone**: scan the QR code with the Camera app, then tap
  **Open Cross Copy Paste**.
- **Windows**: click the tray icon, paste the setup code and click **Connect**.
- **Linux and Mac terminal**: run `ccopy setup` and paste the setup code.

Each code expires after 10 minutes, and stops working once its device has
connected. App downloads:
[latest release](https://github.com/DenocyteLab/CrossCopyPaste/releases/latest).

## Troubleshooting

- **There's no setup code in the log**: restart the container and look again.
  If setup was already finished, sign in instead.
- **I lost my secret**: nobody can recover it. Stop the container, delete
  the `ccopy.db` files from its data folder and start it again. You'll get a new
  setup code, and every device has to be added again.
- **The page doesn't load through Cloudflare**: check that the tunnel shows
  Healthy and that certificate verification is disabled for the route. A 502
  error usually means the server's address or port in the route is wrong.

## What the log says

Besides each request, the log has a line for each thing that went wrong. These
lines start with `problem`, then what happened, then the details:

```
problem clip-too-big account=7f3c2a91-… device=a1b2c3d4e5f60718 bytes=23456 limit=16384
```

| Line | What happened |
|---|---|
| `problem clip-too-big` | A device sent a clip over the size limit (`CCOPY_MAX_BYTES`). The device was told. |
| `problem clip-expired` | A clip waited until its time ran out (`CCOPY_TTL`), and no device received it. |
| `problem device-limit` | A device couldn't be added: the server already has as many as it allows (`CCOPY_MAX_DEVICES`). |
| `problem setup-code-refused` | Someone used a setup code that was wrong, already used, or too old. Once a minute at most for each address. |
| `problem server-error` | Something went wrong on the server itself. `error=` says what. |
| `problem app-report` | An app said something went wrong on it: a clip it couldn't decrypt, the server it couldn't reach, or the clipboard. `kind=` says which. |

The lines name accounts and devices only by their ID. They never show a
device's name, an email address, an IP address, or anything from a clip.

A `stats` line says how many clips are waiting, how much memory they use,
and how many clips were sent since the server started (`sent=`, a count
only). It's written once a minute, but only when the numbers changed, and
once more when the server stops.
