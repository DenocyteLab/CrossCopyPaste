#!/usr/bin/env node
// End-to-end check of a Cross Copy Paste Cloud server (ccopy-cloud), doing
// what the apps and the web app do, with the real cryptography: Argon2id,
// the sign-in key, the wrapped content key (docs/protocol.md).
//
//   CCOPY_URL=https://localhost:8443 CCOPY_LOG=server.log NODE_EXTRA_CA_CERTS=cert.pem node scripts/e2e-cloud.mjs
//
// The server must have CCOPY_MAIL=log and no SMTP settings, so it writes emails (with their
// codes) to its log, which CCOPY_LOG names. It creates and deletes an
// account. Needs Node 24.7 or later (crypto.argon2).

import crypto from 'node:crypto';
import fs from 'node:fs';

const url = (process.env.CCOPY_URL ?? '').replace(/\/$/, '');
const logFile = process.env.CCOPY_LOG ?? '';
if (!url || !logFile) {
  console.error('usage: CCOPY_URL=https://host:port CCOPY_LOG=server.log node scripts/e2e-cloud.mjs');
  process.exit(2);
}

const subtle = crypto.webcrypto.subtle;
const enc = new TextEncoder();
const b64url = (b) => Buffer.from(b).toString('base64url');
const unb64url = (s) => new Uint8Array(Buffer.from(s, 'base64url'));
const PKCS8 = Uint8Array.from([0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x04, 0x22, 0x04, 0x20]);

function check(ok, what) {
  if (!ok) throw new Error(`failed: ${what}`);
  console.log(`ok - ${what}`);
}

// The unlock key: Argon2id of the password (NFC), with the account's salt.
function unlockKey(password, kdf) {
  if (kdf.type !== 'argon2id' || kdf.m < 65536 || kdf.t < 3 || kdf.p < 4) throw new Error('refusing weak KDF parameters');
  return crypto.argon2Sync('argon2id', {
    message: Buffer.from(password.normalize('NFC')),
    nonce: Buffer.from(unb64url(kdf.salt)),
    memory: kdf.m,
    passes: kdf.t,
    parallelism: kdf.p,
    tagLength: 32,
  });
}

async function deriveKeys(unlock) {
  const ikm = await subtle.importKey('raw', unlock, 'HKDF', false, ['deriveBits']);
  const hkdf = async (info) =>
    new Uint8Array(await subtle.deriveBits({ name: 'HKDF', hash: 'SHA-256', salt: enc.encode('CrossCopyPaste'), info: enc.encode(info) }, ikm, 256));
  const signing = await subtle.importKey('pkcs8', new Uint8Array([...PKCS8, ...(await hkdf('ccopy v2 login'))]), { name: 'Ed25519' }, true, ['sign']);
  const publicKey = (await subtle.exportKey('jwk', signing)).x;
  const wrap = await subtle.importKey('raw', await hkdf('ccopy v2 wrap'), { name: 'AES-GCM' }, false, ['encrypt', 'decrypt']);
  return { signing, publicKey, wrap };
}

const wrapAAD = enc.encode('ccopy v2 wrap');
async function wrapKey(wrap, raw) {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  return b64url(new Uint8Array([...iv, ...new Uint8Array(await subtle.encrypt({ name: 'AES-GCM', iv, additionalData: wrapAAD }, wrap, raw))]));
}
async function unwrapKey(wrap, wrapped) {
  const b = unb64url(wrapped);
  return new Uint8Array(await subtle.decrypt({ name: 'AES-GCM', iv: b.subarray(0, 12), additionalData: wrapAAD }, wrap, b.subarray(12)));
}

// A clip: a line about who sent it and when, then its text.
const clipAAD = enc.encode('ccopy v2 clip');
async function seal(raw, text) {
  const key = await subtle.importKey('raw', raw, 'AES-GCM', false, ['encrypt']);
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const data = await subtle.encrypt({ name: 'AES-GCM', iv, additionalData: clipAAD }, key, enc.encode(`${JSON.stringify({ at: Date.now(), from: 'E2E phone', app: 'ccopy/e2e' })}\n${text}`));
  return { iv: b64url(iv), data: b64url(new Uint8Array(data)), chars: [...text].length };
}
async function open(raw, clip) {
  const key = await subtle.importKey('raw', raw, 'AES-GCM', false, ['decrypt']);
  const all = new TextDecoder().decode(await subtle.decrypt({ name: 'AES-GCM', iv: unb64url(clip.iv), additionalData: clipAAD }, key, unb64url(clip.data)));
  const end = all.indexOf('\n');
  return { ...JSON.parse(all.slice(0, end)), text: all.slice(end + 1) };
}

// A browser (keeps a cookie) or an app (a device token).
function client({ token } = {}) {
  let cookie = '';
  return async function call(method, path, { body, expect, headers = {} } = {}) {
    const h = { ...headers };
    if (body !== undefined) h['Content-Type'] = 'application/json';
    if (token) h.Authorization = `Bearer ${token}`;
    else if (cookie) h.Cookie = cookie;
    const res = await fetch(url + path, { method, headers: h, body: body === undefined ? undefined : JSON.stringify(body) });
    const set = res.headers.get('set-cookie');
    if (set) cookie = set.split(';')[0];
    const text = await res.text();
    if (expect !== undefined && res.status !== expect) throw new Error(`${method} ${path}: ${res.status}, want ${expect}: ${text}`);
    return { status: res.status, json: text ? JSON.parse(text) : null, text };
  };
}

// The newest code the server wrote to its log for an email kind.
async function codeFromLog(after, what) {
  const re = what === 'reset' ? /"(\d{6}) is your Cross Copy Paste reset code"/g : /"(\d{6}) is your Cross Copy Paste code"/g;
  for (let i = 0; i < 50; i++) {
    const log = fs.readFileSync(logFile, 'utf8').slice(after);
    const all = [...log.matchAll(re)];
    if (all.length) return all[all.length - 1][1];
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`no ${what} code in the log`);
}
const logSize = () => fs.statSync(logFile).size;

// The token in the newest link to confirm a new address the server wrote to its log.
async function linkFromLog(after) {
  for (let i = 0; i < 50; i++) {
    const all = [...fs.readFileSync(logFile, 'utf8').slice(after).matchAll(/its link: \/confirm-email#([\w-]+)/g)];
    if (all.length) return all[all.length - 1][1];
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error('no link in the log');
}

// The client's own Argon2id agrees with the published vector.
const vector = unlockKey('correct horse battery stäple', { type: 'argon2id', salt: b64url(Buffer.from('101112131415161718191a1b1c1d1e1f', 'hex')), m: 65536, t: 3, p: 4 });
check(vector.toString('hex') === '0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0', 'Argon2id matches the test vector (and NFC applies)');

const browser = client();
let r = await browser('GET', '/api/status', { expect: 200 });
check(r.json.mode === 'cloud' && r.json.setUp && !r.json.signedIn, 'the server is Cross Copy Paste Cloud');

// Sign up.
let email = `e2e-${Date.now()}@example.com`; // changes, below
const password = 'correct horse battery stäple';
let mark = logSize();
await browser('POST', '/api/signup', { body: { email }, expect: 202 });
const code = await codeFromLog(mark, 'signup');
const kdf = { type: 'argon2id', salt: b64url(crypto.getRandomValues(new Uint8Array(16))), m: 65536, t: 3, p: 4 };
let keys = await deriveKeys(unlockKey(password, kdf));
const content = crypto.getRandomValues(new Uint8Array(32));
r = await browser('POST', '/api/signup/finish', {
  body: { email, code, kdf, publicKey: keys.publicKey, wrappedKey: await wrapKey(keys.wrap, content) },
  expect: 200,
});
check(b64url(await unwrapKey(keys.wrap, r.json.wrappedKey)) === b64url(content), 'signing up with the emailed code signs the browser in');
r = await browser('GET', '/api/status', { expect: 200 });
check(r.json.signedIn && r.json.plan === 'free' && r.json.limits.clipBytes === 16384 && r.json.limits.devices === 3, 'a new account is on the free plan: 16 KiB, 3 devices');

// An app signs in with the password, as a device.
async function signIn(as, pw, extra = {}) {
  const start = await as('POST', '/api/login/start', { body: { email }, expect: 200 });
  const k = await deriveKeys(unlockKey(pw, start.json.kdf));
  const sig = await subtle.sign('Ed25519', k.signing, enc.encode('ccopy v2 login:' + start.json.challenge));
  return { k, r: await as('POST', '/api/login', { body: { challenge: start.json.challenge, signature: b64url(new Uint8Array(sig)), ...extra } }) };
}
const app = client();
let { k, r: login } = await signIn(app, password, { device: { name: 'E2E phone' } });
check(login.status === 201 && login.json.token.length === 43, 'an app signs in with the password as a device');
check(b64url(await unwrapKey(k.wrap, login.json.wrappedKey)) === b64url(content), 'the app unwraps the same content key');
const phone = client({ token: login.json.token });

const text = 'Hello from the Cloud 👋';
await phone('PUT', '/clip', { body: await seal(content, text), expect: 204 });
r = await browser('GET', '/api/clip', { expect: 200 });
const opened = await open(content, r.json.clip);
check(opened.text === text && opened.from === 'E2E phone', 'the web app decrypts what the device sent');

r = await phone('PUT', '/clip', { body: await seal(content, 'x'.repeat(16385 + 256)) });
check(r.status === 413 && r.json.limit === 16384, 'the free plan refuses clips over 16 KiB');

for (const name of ['E2E laptop', 'E2E tablet']) {
  const { r } = await signIn(client(), password, { device: { name } });
  check(r.status === 201, `device "${name}" signs in`);
}
({ r } = await signIn(client(), password, { device: { name: 'One too many' } }));
check(r.status === 403 && r.json.limit === 3, 'the free plan allows 3 devices');

// A wrong password and an unknown address look the same.
({ r } = await signIn(client(), 'not my password'));
const wrong = r;
const nobody = client();
const start = await nobody('POST', '/api/login/start', { body: { email: 'nobody-' + email }, expect: 200 });
check(start.json.kdf.type === 'argon2id' && unb64url(start.json.kdf.salt).length === 16, 'an unknown address gets a KDF like a real one');
const kn = await deriveKeys(unlockKey(password, start.json.kdf));
const sig = await subtle.sign('Ed25519', kn.signing, enc.encode('ccopy v2 login:' + start.json.challenge));
r = await nobody('POST', '/api/login', { body: { challenge: start.json.challenge, signature: b64url(new Uint8Array(sig)) } });
check(wrong.status === 401 && r.status === 401 && wrong.text === r.text, 'a wrong password and an unknown address fail the same way');
await new Promise((r) => setTimeout(r, 1100)); // after a wrong password, the account waits a second

// Forgot the password: a reset makes a new content key.
mark = logSize();
await browser('POST', '/api/reset', { body: { email }, expect: 202 });
const resetCode = await codeFromLog(mark, 'reset');
const newPassword = 'a brand new password';
const kdf2 = { ...kdf, salt: b64url(crypto.getRandomValues(new Uint8Array(16))) };
keys = await deriveKeys(unlockKey(newPassword, kdf2));
const content2 = crypto.getRandomValues(new Uint8Array(32));
const fresh = client();
await fresh('POST', '/api/reset/finish', {
  body: { email, code: resetCode, kdf: kdf2, publicKey: keys.publicKey, wrappedKey: await wrapKey(keys.wrap, content2) },
  expect: 200,
});
r = await phone('GET', '/clip');
check(r.status === 401, 'after a reset, the old devices are signed out');
({ r } = await signIn(client(), newPassword));
check(r.status === 200, 'the new password signs in');

// Change the address: a link goes to the new one, and only opening it makes the change.
const web = client();
({ r } = await signIn(web, newPassword));
const newEmail = `e2e-new-${Date.now()}@example.com`;
const c = await web('POST', '/api/login/start', { body: { email }, expect: 200 });
const forEmail = await subtle.sign('Ed25519', keys.signing, enc.encode('ccopy v2 change-email:' + c.json.challenge));
mark = logSize();
await web('POST', '/api/account/email', { body: { challenge: c.json.challenge, signature: b64url(new Uint8Array(forEmail)), email: newEmail }, expect: 202 });
const link = await linkFromLog(mark);
r = await client()('POST', '/api/email/confirm', { body: { token: link }, expect: 200 });
check(r.json.email === newEmail, 'opening the link moves the account to the new address');
await client()('POST', '/api/email/confirm', { body: { token: link }, expect: 404 });
check(true, 'the link works once');
await new Promise((r) => setTimeout(r, 300)); // the old address's email is sent in the background
check(fs.readFileSync(logFile, 'utf8').slice(mark).includes('Your account’s email changed'), 'the old address is told');
email = newEmail;
({ r } = await signIn(client(), newPassword));
check(r.status === 200, 'the new address signs in');

// Delete the account.
const s = await fresh('POST', '/api/login/start', { body: { email }, expect: 200 });
const forLogin = await subtle.sign('Ed25519', keys.signing, enc.encode('ccopy v2 login:' + s.json.challenge));
await fresh('DELETE', '/api/account', { body: { challenge: s.json.challenge, signature: b64url(new Uint8Array(forLogin)) }, expect: 403 });
check(true, "a sign-in's signature doesn't delete the account");
await new Promise((r) => setTimeout(r, 1100));
const s2 = await fresh('POST', '/api/login/start', { body: { email }, expect: 200 });
const sig2 = await subtle.sign('Ed25519', keys.signing, enc.encode('ccopy v2 delete-account:' + s2.json.challenge));
await fresh('DELETE', '/api/account', { body: { challenge: s2.json.challenge, signature: b64url(new Uint8Array(sig2)) }, expect: 204 });
({ r } = await signIn(client(), newPassword));
check(r.status === 401, 'a deleted account is gone');

console.log('all good');
