#!/usr/bin/env node
// End-to-end check of a running self-hosted server (ccopy-server), doing what
// the web app and the apps do, with the real cryptography (docs/protocol.md):
//
//   CCOPY_URL=https://host:8443 CCOPY_SETUP_CODE=7KQM-2XPD-HN4R NODE_EXTRA_CA_CERTS=ca.crt node e2e/self-hosted.mjs
//
// It sets the server up with a fresh secret, so point it at a new, empty
// server only. Needs Node 22 or later.

import { b64url, check, client, deriveKeys, sign, unwrapKey, wrapKey } from './protocol.mjs';
import { devicesAndClips } from './devices.mjs';

const url = (process.env.CCOPY_URL ?? '').replace(/\/$/, '');
const setupCode = process.env.CCOPY_SETUP_CODE ?? '';
if (!url || !setupCode) {
  console.error('usage: CCOPY_URL=https://host:8443 CCOPY_SETUP_CODE=7KQM-2XPD-HN4R node e2e/self-hosted.mjs');
  process.exit(2);
}

const page = await fetch(url + '/');
const html = await page.text();
const nonce = /'nonce-([A-Za-z0-9_-]+)'/.exec(page.headers.get('content-security-policy') ?? '')?.[1];
check(page.ok && nonce && html.includes(`nonce="${nonce}"`) && !html.includes('CCOPY_CSP_NONCE'), 'the web app is served with a fresh CSP nonce');

const browser = client(url);
let r = await browser('GET', '/api/status', { expect: 200 });
check(r.json.mode === 'self-hosted' && r.json.setUp === false, 'a new self-hosted server is not set up');

// The secret is the unlock key.
const secret = crypto.getRandomValues(new Uint8Array(15));
const keys = await deriveKeys(secret);
const content = crypto.getRandomValues(new Uint8Array(32));
await browser('POST', '/api/setup', { body: { code: setupCode, publicKey: keys.publicKey, wrappedKey: await wrapKey(keys.wrap, content) }, expect: 204 });
r = await browser('GET', '/api/status', { expect: 200 });
check(r.json.setUp && r.json.signedIn && r.json.plan === 'self-hosted' && r.json.limits.clipBytes > 0, 'setup with the code from the log signs the browser in');

await devicesAndClips({ url, browser, content, plan: 'self-hosted' });

await browser('POST', '/api/logout', { body: {}, expect: 204 });
browser.forget();
await browser('GET', '/api/devices', { expect: 401 });
r = await browser('POST', '/api/login/start', { body: {}, expect: 200 });
check(r.json.kdf?.type === 'secret', 'sign-in says the secret is the unlock key');
r = await browser('POST', '/api/login', { body: { challenge: r.json.challenge, signature: await sign(keys.signing, 'login', r.json.challenge) }, expect: 200 });
check(b64url(await unwrapKey(keys.wrap, r.json.wrappedKey)) === b64url(content), 'signing in with the secret hands back the content key, wrapped');
check((await browser('GET', '/api/status')).json.signedIn, 'signing in with the secret works');

const cross = await fetch(url + '/api/devices', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', 'Sec-Fetch-Site': 'cross-site', Cookie: browser.cookie() },
  body: '{"name":"x"}',
});
check(cross.status === 403, 'cross-site requests are refused');

console.log('all good');
