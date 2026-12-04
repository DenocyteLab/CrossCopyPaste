#!/usr/bin/env node
// End-to-end check of a running server, doing what the web UI and the apps
// do, with the real cryptography (docs/protocol.md):
//
//   CCOPY_URL=https://host:8443 CCOPY_SETUP_CODE=1234-5678 NODE_EXTRA_CA_CERTS=ca.crt node scripts/e2e.mjs
//
// It sets the server up with a fresh secret, so point it at a new, empty
// server only. Needs Node 22 or later.

const url = (process.env.CCOPY_URL ?? '').replace(/\/$/, '');
const setupCode = process.env.CCOPY_SETUP_CODE ?? '';
if (!url || !setupCode) {
  console.error('usage: CCOPY_URL=https://host:8443 CCOPY_SETUP_CODE=1234-5678 node scripts/e2e.mjs');
  process.exit(2);
}

const subtle = globalThis.crypto.subtle;
const enc = new TextEncoder();
const b64url = (b) => Buffer.from(b).toString('base64url');
const unb64url = (s) => new Uint8Array(Buffer.from(s, 'base64url'));
const PKCS8 = Uint8Array.from([0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x04, 0x22, 0x04, 0x20]);

// From the secret (the unlock key on a self-hosted server): the sign-in key
// and the key that wraps the random content key.
async function deriveKeys(secret) {
  const ikm = await subtle.importKey('raw', secret, 'HKDF', false, ['deriveBits']);
  const hkdf = async (info) =>
    new Uint8Array(await subtle.deriveBits({ name: 'HKDF', hash: 'SHA-256', salt: enc.encode('CrossCopyPaste'), info: enc.encode(info) }, ikm, 256));
  const pkcs8 = new Uint8Array([...PKCS8, ...(await hkdf('ccopy v2 login'))]);
  const signing = await subtle.importKey('pkcs8', pkcs8, { name: 'Ed25519' }, true, ['sign']);
  const publicKey = (await subtle.exportKey('jwk', signing)).x;
  const wrap = await subtle.importKey('raw', await hkdf('ccopy v2 wrap'), { name: 'AES-GCM' }, false, ['encrypt', 'decrypt']);
  return { signing, publicKey, wrap };
}

const wrapAAD = enc.encode('ccopy v2 wrap');
async function wrapKey(wrap, rawKey) {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const sealed = await subtle.encrypt({ name: 'AES-GCM', iv, additionalData: wrapAAD }, wrap, rawKey);
  return b64url(new Uint8Array([...iv, ...new Uint8Array(sealed)]));
}
async function unwrapKey(wrap, wrapped) {
  const b = unb64url(wrapped);
  return new Uint8Array(await subtle.decrypt({ name: 'AES-GCM', iv: b.subarray(0, 12), additionalData: wrapAAD }, wrap, b.subarray(12)));
}

// A clip: a line about who sent it and when, then its text.
const aad = enc.encode('ccopy v2 clip');
async function seal(key, text, from, app = '') {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const plain = `${JSON.stringify({ at: Date.now(), from, app })}\n${text}`;
  const data = await subtle.encrypt({ name: 'AES-GCM', iv, additionalData: aad }, key, enc.encode(plain));
  return { iv: b64url(iv), data: b64url(new Uint8Array(data)), chars: [...text].length };
}
async function open(key, clip) {
  const plain = await subtle.decrypt({ name: 'AES-GCM', iv: unb64url(clip.iv), additionalData: aad }, key, unb64url(clip.data));
  const all = new TextDecoder('utf-8', { fatal: true }).decode(plain);
  const end = all.indexOf('\n');
  const header = JSON.parse(all.slice(0, end));
  if (Math.abs(Date.now() - header.at) > 60_000) throw new Error('an old clip');
  return { ...header, text: all.slice(end + 1) };
}

let cookie = '';
async function call(method, path, { body, token, expect } = {}) {
  const headers = {};
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (token) headers.Authorization = `Bearer ${token}`;
  else if (cookie) headers.Cookie = cookie;
  if (token) headers['X-Ccopy-App'] = 'ccopy/e2e';
  const res = await fetch(url + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const set = res.headers.get('set-cookie');
  if (set && !token) cookie = set.split(';')[0];
  const text = await res.text();
  if (expect !== undefined && res.status !== expect) throw new Error(`${method} ${path}: ${res.status}, want ${expect}: ${text}`);
  return { status: res.status, headers: res.headers, json: text ? JSON.parse(text) : null, text };
}

function check(ok, what) {
  if (!ok) throw new Error(`failed: ${what}`);
  console.log(`ok - ${what}`);
}

const page = await fetch(url + '/');
const html = await page.text();
const nonce = /'nonce-([A-Za-z0-9_-]+)'/.exec(page.headers.get('content-security-policy') ?? '')?.[1];
check(page.ok && nonce && html.includes(`nonce="${nonce}"`) && !html.includes('CCOPY_CSP_NONCE'), 'the web UI is served with a fresh CSP nonce');

let r = await call('GET', '/api/status', { expect: 200 });
check(r.json.mode === 'self-hosted' && r.json.setUp === false, 'a new self-hosted server is not set up');

const secret = crypto.getRandomValues(new Uint8Array(15));
const keys = await deriveKeys(secret);
const contentRaw = crypto.getRandomValues(new Uint8Array(32));
keys.content = await subtle.importKey('raw', contentRaw, { name: 'AES-GCM' }, false, ['encrypt', 'decrypt']);
const wrappedKey = await wrapKey(keys.wrap, contentRaw);
await call('POST', '/api/setup', { body: { code: setupCode, publicKey: keys.publicKey, wrappedKey }, expect: 204 });
r = await call('GET', '/api/status', { expect: 200 });
check(r.json.setUp && r.json.signedIn && r.json.plan === 'self-hosted' && r.json.limits.clipBytes > 0, 'setup with the code from the log signs the browser in');

// The setup code's secret: what it wraps is all the server has.
const setupSecret = await subtle.importKey('raw', crypto.getRandomValues(new Uint8Array(32)), 'HKDF', false, ['deriveKey']);
const setupWrap = await subtle.deriveKey(
  { name: 'HKDF', hash: 'SHA-256', salt: enc.encode('CrossCopyPaste'), info: enc.encode('ccopy v2 setup') },
  setupSecret, { name: 'AES-GCM', length: 256 }, false, ['encrypt', 'decrypt'],
);
await call('POST', '/api/devices', { body: { name: 'No key' }, expect: 400 });
r = await call('POST', '/api/devices', { body: { name: 'E2E device', wrappedKey: await wrapKey(setupWrap, contentRaw) }, expect: 201 });
const { device, token: setupToken } = r.json;
check(device.pending && setupToken.length === 43, 'a new device gets a setup token');
await call('GET', '/device', { token: setupToken, expect: 401 });
r = await call('POST', '/device/claim', { token: setupToken, expect: 200 });
const { token } = r.json;
check(r.json.id === device.id && token.length === 43 && token !== setupToken, 'the setup token is swapped for the device\'s own');
check(b64url(await unwrapKey(setupWrap, r.json.wrappedKey)) === b64url(contentRaw), 'with the content key, which only the setup code opens');

r = await call('GET', '/device', { token, expect: 200 });
await call('POST', '/device/claim', { token: setupToken, expect: 401 }); // a setup code works once
check(r.json.name === 'E2E device' && r.json.plan === 'self-hosted' && r.json.limits.clipBytes > 0, 'the device can see its name, plan and limits');

const fromDevice = 'Hello from the device 👋\nline two';
await call('PUT', '/clip', { token, body: await seal(keys.content, fromDevice, 'E2E device', 'ccopy/e2e'), expect: 204 });
r = await call('GET', '/api/clip', { expect: 200 });
let got = await open(keys.content, r.json.clip);
check(got.from === 'E2E device' && got.app === 'ccopy/e2e' && got.text === fromDevice && r.json.clip.from === undefined, 'the web UI decrypts what the device sent, and who sent it');

const fromWeb = 'Sent from the web UI, ünïcödé';
await call('PUT', '/api/clip', { body: await seal(keys.content, fromWeb, 'Web browser'), expect: 204 });
r = await call('GET', '/clip', { token, expect: 200 });
got = await open(keys.content, r.json);
check(got.from === 'Web browser' && got.text === fromWeb && r.json.expiresIn > 0, 'the device decrypts what the web UI sent');

r = await call('GET', '/api/devices', { expect: 200 });
const listed = r.json.devices.find((d) => d.id === device.id);
check(!listed.pending && listed.app === 'ccopy/e2e' && listed.lastAction === 'received', 'the device list shows it connected, its app and last action');

await call('PATCH', `/api/devices/${device.id}`, { body: { name: 'Renamed' }, expect: 200 });
r = await call('GET', '/device', { token, expect: 200 });
check(r.json.name === 'Renamed', 'a rename reaches the device');

await call('POST', '/api/logout', { body: {}, expect: 204 });
cookie = '';
await call('GET', '/api/devices', { expect: 401 });
r = await call('POST', '/api/login/start', { body: {}, expect: 200 });
check(r.json.kdf?.type === 'secret', 'sign-in says the secret is the unlock key');
const sig = await subtle.sign('Ed25519', keys.signing, enc.encode('ccopy v2 login:' + r.json.challenge));
r = await call('POST', '/api/login', { body: { challenge: r.json.challenge, signature: b64url(new Uint8Array(sig)) }, expect: 200 });
const unwrapped = await unwrapKey(keys.wrap, r.json.wrappedKey);
check(b64url(unwrapped) === b64url(contentRaw), 'signing in with the secret hands back the content key, wrapped');
check((await call('GET', '/api/status')).json.signedIn, 'signing in with the secret works');

await call('DELETE', `/api/devices/${device.id}`, { expect: 204 });
await call('GET', '/clip', { token, expect: 401 });
check(true, 'a revoked device is shut out');

const cross = await fetch(url + '/api/devices', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', 'Sec-Fetch-Site': 'cross-site', Cookie: cookie },
  body: '{"name":"x"}',
});
check(cross.status === 403, 'cross-site requests are refused');

console.log('all good');
