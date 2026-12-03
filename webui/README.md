# Web UI

The server's web interface: Angular 22 with the Angular CDK and its own styles
(no component library). The server embeds the build and serves it with a strict
Content Security Policy (see `server/internal/relay/webui.go`). All the cryptography happens
here, with the browser's Web Crypto ([docs/protocol.md](../docs/protocol.md)).

## Working on it

Needs Node 26. Run a server on `https://localhost:8443` (for example the image,
with `-p 8443:8443`), then:

```sh
npm ci
npm start          # http://localhost:4200, API calls go to the server (proxy.conf.json)
npm test           # unit tests (Vitest), including the protocol test vectors
npm run build      # dist/, which server/Dockerfile copies into the server
npm run format     # Prettier
```

The dev server serves the page without the server's CSP, so check anything
that touches styles or scripts in the real image too.

## Layout

- `src/app/core/`: the API client, keys and encryption, sessions, formatting.
- `src/app/pages/`: setup, sign-in, the dashboard, the setup guide, and the
  page phones open from a QR code (`/join`).
- `src/app/dialogs/`: add a device, revoke one, change the secret.
- `src/app/ui/`: icons, the logo, code boxes, the QR code.
- `src/styles.css`: colours (dark and light), buttons, cards, fields.

The server only serves the page at `/`, `/login`, `/setup`, `/guide` and
`/join`; add new routes to `pageRoutes` in `server/internal/relay/webui.go` too.
