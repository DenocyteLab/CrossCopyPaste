// What the web app and the apps do, with the real cryptography
// (docs/protocol.md): the keys from the unlock key, wrapping the content key,
// sealing and opening clips, and talking to a server as a browser (a cookie)
// or an app (a device token). For the end-to-end checks in this folder.

export const subtle = globalThis.crypto.subtle;
export const enc = new TextEncoder();
export const b64url = (b) => Buffer.from(b).toString('base64url');
export const unb64url = (s) => new Uint8Array(Buffer.from(s, 'base64url'));
const PKCS8 = Uint8Array.from([0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x04, 0x22, 0x04, 0x20]);

export function check(ok, what) {
  if (!ok) throw new Error(`failed: ${what}`);
  console.log(`ok - ${what}`);
}

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// From the unlock key (the secret on a self-hosted server, Argon2id of the
// password on the Cloud): the sign-in key and the key that wraps the content key.
export async function deriveKeys(unlock) {
  const ikm = await subtle.importKey('raw', unlock, 'HKDF', false, ['deriveBits']);
  const hkdf = async (info) =>
    new Uint8Array(await subtle.deriveBits({ name: 'HKDF', hash: 'SHA-256', salt: enc.encode('CrossCopyPaste'), info: enc.encode(info) }, ikm, 256));
  const signing = await subtle.importKey('pkcs8', new Uint8Array([...PKCS8, ...(await hkdf('ccopy v2 login'))]), { name: 'Ed25519' }, true, ['sign']);
  const publicKey = (await subtle.exportKey('jwk', signing)).x;
  const wrap = await subtle.importKey('raw', await hkdf('ccopy v2 wrap'), { name: 'AES-GCM' }, false, ['encrypt', 'decrypt']);
  return { signing, publicKey, wrap };
}

// The key a setup code's secret makes, to carry the content key to a new device.
export async function setupWrapKey() {
  const secret = await subtle.importKey('raw', crypto.getRandomValues(new Uint8Array(32)), 'HKDF', false, ['deriveKey']);
  return subtle.deriveKey(
    { name: 'HKDF', hash: 'SHA-256', salt: enc.encode('CrossCopyPaste'), info: enc.encode('ccopy v2 setup') },
    secret, { name: 'AES-GCM', length: 256 }, false, ['encrypt', 'decrypt'],
  );
}

const wrapAAD = enc.encode('ccopy v2 wrap');
export async function wrapKey(wrap, raw) {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  return b64url(new Uint8Array([...iv, ...new Uint8Array(await subtle.encrypt({ name: 'AES-GCM', iv, additionalData: wrapAAD }, wrap, raw))]));
}
export async function unwrapKey(wrap, wrapped) {
  const b = unb64url(wrapped);
  return new Uint8Array(await subtle.decrypt({ name: 'AES-GCM', iv: b.subarray(0, 12), additionalData: wrapAAD }, wrap, b.subarray(12)));
}

// A proof: a challenge signed for a purpose ("login", "change-secret"...).
export async function sign(signing, purpose, challenge) {
  return b64url(new Uint8Array(await subtle.sign('Ed25519', signing, enc.encode(`ccopy v2 ${purpose}:${challenge}`))));
}

// A clip: a line about who sent it and when, then its text, sealed with the
// content key (raw bytes).
const clipAAD = enc.encode('ccopy v2 clip');
export async function seal(content, text, from, app = '') {
  const key = await subtle.importKey('raw', content, 'AES-GCM', false, ['encrypt']);
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const plain = `${JSON.stringify({ at: Date.now(), from, app })}\n${text}`;
  const data = await subtle.encrypt({ name: 'AES-GCM', iv, additionalData: clipAAD }, key, enc.encode(plain));
  return { iv: b64url(iv), data: b64url(new Uint8Array(data)), chars: [...text].length };
}
export async function open(content, clip) {
  const key = await subtle.importKey('raw', content, 'AES-GCM', false, ['decrypt']);
  const plain = await subtle.decrypt({ name: 'AES-GCM', iv: unb64url(clip.iv), additionalData: clipAAD }, key, unb64url(clip.data));
  const all = new TextDecoder('utf-8', { fatal: true }).decode(plain);
  const end = all.indexOf('\n');
  const header = JSON.parse(all.slice(0, end));
  if (Math.abs(Date.now() - header.at) > 60_000) throw new Error('an old clip');
  return { ...header, text: all.slice(end + 1) };
}

// A browser (it keeps a cookie) or an app (with a device token): a function
// that calls the server, and fails if expect is given and the status isn't it.
export function client(url, { token } = {}) {
  let cookie = '';
  const call = async (method, path, { body, expect, headers = {} } = {}) => {
    const h = { ...headers };
    if (body !== undefined) h['Content-Type'] = 'application/json';
    if (token) {
      h.Authorization = `Bearer ${token}`;
      h['X-Ccopy-App'] = 'cli/e2e';
    } else if (cookie) h.Cookie = cookie;
    const res = await fetch(url + path, { method, headers: h, body: body === undefined ? undefined : JSON.stringify(body) });
    const set = res.headers.get('set-cookie');
    if (set && !token) cookie = set.split(';')[0];
    const text = await res.text();
    if (expect !== undefined && res.status !== expect) throw new Error(`${method} ${path}: ${res.status}, want ${expect}: ${text}`);
    return { status: res.status, headers: res.headers, json: text ? JSON.parse(text) : null, text };
  };
  call.cookie = () => cookie;
  call.forget = () => { cookie = ''; };
  return call;
}
