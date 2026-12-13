import type { Kdf } from './api';
import { Bytes, concat, fromBase64Url, toBase64Url, utf8 } from './bytes';
import { cutName } from './format';
import { lazy } from './lazy';

/**
 * The cryptography, all done here with the browser's Web Crypto. See
 * docs/protocol.md; the test vectors there are checked in keys.spec.ts.
 *
 * From the unlock key (on a self-hosted server, the secret itself),
 * HKDF-SHA256 (salt "CrossCopyPaste") makes:
 * - "ccopy v2 login": the seed of an Ed25519 key that signs sign-in
 *   challenges. The server only knows its public half.
 * - "ccopy v2 wrap": the AES-256-GCM key that wraps (encrypts) the content key.
 *
 * The content key is random: it encrypts clips. The server only keeps it
 * wrapped, so it can't read clips. A new device gets it wrapped with a one-time
 * secret in its setup code (newSetupSecret).
 *
 * A Cloud passkey with the PRF extension wraps it too: HKDF of the PRF
 * output with "ccopy v2 passkey" makes that passkey's wrap key. So does a
 * phone unlocking this browser (see phoneWrapBits).
 */
export interface Keys {
  /**
   * Encrypts and decrypts clips. Exportable, so that it can be wrapped. (The
   * account's sign-in key isn't kept, not even in memory: each proof makes it
   * again from what's typed.)
   */
  content: CryptoKey;
}

const SALT = utf8('CrossCopyPaste');
const LOGIN_INFO = utf8('ccopy v2 login');
const WRAP_INFO = utf8('ccopy v2 wrap');
const WRAP_AAD = utf8('ccopy v2 wrap');
const PASSKEY_INFO = utf8('ccopy v2 passkey');
const UNLOCK_INFO = utf8('ccopy v2 unlock');
const SETUP_INFO = utf8('ccopy v2 setup');
const P256 = { name: 'ECDH', namedCurve: 'P-256' } as const;
/** What passkeys are asked to evaluate with PRF (docs/protocol.md, Passkeys). */
export const PASSKEY_PRF_INPUT = utf8('ccopy v2 passkey');
const CLIP_AAD = utf8('ccopy v2 clip');
/** How much who sent a clip, and when, may take, with the line break after it. */
const MAX_HEADER = 256;
const IV_BYTES = 12;

/** PKCS #8 wrapping for a raw Ed25519 seed (RFC 8410). */
const ED25519_PKCS8_PREFIX = new Uint8Array([
  0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x04, 0x22, 0x04, 0x20,
]);

export class UnsupportedBrowserError extends Error {
  constructor() {
    super(
      "This browser can't do the encryption Cross Copy Paste needs. Update it, or try another one.",
    );
  }
}

/** What the unlock key makes: the sign-in key (and its public half) and the wrap key. */
export interface UnlockedKeys {
  signing: CryptoKey;
  /** The public sign-in key, for the server. */
  publicKey: string;
  /** Wraps and unwraps the content key. Can't be exported. */
  wrap: CryptoKey;
}

/** Derives the sign-in and wrap keys from the unlock key. */
export async function deriveKeys(unlock: Bytes): Promise<UnlockedKeys> {
  const subtle = crypto.subtle;
  const ikm = await subtle.importKey('raw', unlock, 'HKDF', false, ['deriveBits', 'deriveKey']);
  const seed = new Uint8Array(
    await subtle.deriveBits(
      { name: 'HKDF', hash: 'SHA-256', salt: SALT, info: LOGIN_INFO },
      ikm,
      256,
    ),
  );
  const pkcs8 = concat(ED25519_PKCS8_PREFIX, seed);
  try {
    const exportable = await subtle.importKey('pkcs8', pkcs8, { name: 'Ed25519' }, true, ['sign']);
    const jwk = await subtle.exportKey('jwk', exportable);
    if (!jwk.x) throw new UnsupportedBrowserError();
    const signing = await subtle.importKey('pkcs8', pkcs8, { name: 'Ed25519' }, false, ['sign']);
    const wrap = await subtle.deriveKey(
      { name: 'HKDF', hash: 'SHA-256', salt: SALT, info: WRAP_INFO },
      ikm,
      { name: 'AES-GCM', length: 256 },
      false,
      ['wrapKey', 'unwrapKey'],
    );
    return { signing, publicKey: jwk.x, wrap };
  } catch (e) {
    if (e instanceof DOMException && e.name === 'NotSupportedError')
      throw new UnsupportedBrowserError();
    throw e;
  } finally {
    seed.fill(0);
    pkcs8.fill(0);
  }
}

/** A passkey's wrap key, as raw bits (for the test vectors). */
export async function passkeyWrapBits(prf: Bytes): Promise<Bytes> {
  const ikm = await crypto.subtle.importKey('raw', prf, 'HKDF', false, ['deriveBits']);
  return new Uint8Array(
    await crypto.subtle.deriveBits(
      { name: 'HKDF', hash: 'SHA-256', salt: SALT, info: PASSKEY_INFO },
      ikm,
      256,
    ),
  ) as Bytes;
}

/** The key a passkey's PRF output makes, which wraps and unwraps the content key. */
export async function passkeyWrapKey(prf: Bytes): Promise<CryptoKey> {
  const ikm = await crypto.subtle.importKey('raw', prf, 'HKDF', false, ['deriveKey']);
  return crypto.subtle.deriveKey(
    { name: 'HKDF', hash: 'SHA-256', salt: SALT, info: PASSKEY_INFO },
    ikm,
    { name: 'AES-GCM', length: 256 },
    false,
    ['wrapKey', 'unwrapKey'],
  );
}

/** A key pair for one unlocking with a phone. The private half can't be read out. */
export async function newUnlockKeys(): Promise<{ privateKey: CryptoKey; publicKey: Bytes }> {
  const pair = await crypto.subtle.generateKey(P256, false, ['deriveBits']);
  const raw = await crypto.subtle.exportKey('raw', pair.publicKey);
  return { privateKey: pair.privateKey, publicKey: new Uint8Array(raw) as Bytes };
}

/**
 * What a phone wraps the content key with, for the browser whose public key it
 * scanned: HKDF of what the two key pairs share and of both public keys. The
 * server never sees the browser's, so it can't make this key. As raw bits, for
 * the test vectors.
 */
export async function phoneWrapBits(
  privateKey: CryptoKey,
  browserPublic: Bytes,
  phonePublic: Bytes,
): Promise<Bytes> {
  const subtle = crypto.subtle;
  const phone = await subtle.importKey('raw', phonePublic, P256, false, []);
  const shared = await subtle.deriveBits({ name: 'ECDH', public: phone }, privateKey, 256);
  const all = concat(concat(new Uint8Array(shared) as Bytes, browserPublic), phonePublic);
  const ikm = await subtle.importKey('raw', all, 'HKDF', false, ['deriveBits']);
  return new Uint8Array(
    await subtle.deriveBits(
      { name: 'HKDF', hash: 'SHA-256', salt: SALT, info: UNLOCK_INFO },
      ikm,
      256,
    ),
  ) as Bytes;
}

/**
 * A number for the person to compare on both screens, "482 913": made from the
 * browser's public key, so a link to another key shows another number.
 */
export async function unlockNumber(browserPublic: Bytes): Promise<string> {
  const label = new TextEncoder().encode('ccopy v2 unlock code') as Bytes;
  const sum = await crypto.subtle.digest('SHA-256', concat(label, browserPublic));
  const n = String(new DataView(sum).getUint32(0) % 1_000_000).padStart(6, '0');
  return `${n.slice(0, 3)} ${n.slice(3)}`;
}

/** The key that opens what a phone sent this browser. */
export async function phoneWrapKey(
  privateKey: CryptoKey,
  browserPublic: Bytes,
  phonePublic: Bytes,
): Promise<CryptoKey> {
  const bits = await phoneWrapBits(privateKey, browserPublic, phonePublic);
  return crypto.subtle.importKey('raw', bits, 'AES-GCM', false, ['unwrapKey']);
}

/** A setup code's secret: 32 random bytes that only the code has. */
export function newSetupSecret(): Bytes {
  return crypto.getRandomValues(new Uint8Array(32));
}

/** The key a setup code's secret makes, as raw bits (for the test vectors). */
export async function setupWrapBits(secret: Bytes): Promise<Bytes> {
  const ikm = await crypto.subtle.importKey('raw', secret, 'HKDF', false, ['deriveBits']);
  return new Uint8Array(
    await crypto.subtle.deriveBits(
      { name: 'HKDF', hash: 'SHA-256', salt: SALT, info: SETUP_INFO },
      ikm,
      256,
    ),
  ) as Bytes;
}

/** What wraps the content key for the device that gets the setup code. */
export async function setupWrapKey(secret: Bytes): Promise<CryptoKey> {
  const bits = await setupWrapBits(secret);
  return crypto.subtle.importKey('raw', bits, 'AES-GCM', false, ['wrapKey']);
}

/** A new random content key. Exportable, so that it can be wrapped. */
export function newContentKey(): Promise<CryptoKey> {
  return crypto.subtle.generateKey({ name: 'AES-GCM', length: 256 }, true, ['encrypt', 'decrypt']);
}

/** A key that only this browser has: it can be used here, but not read out. */
export function newBrowserKey(): Promise<CryptoKey> {
  return crypto.subtle.generateKey({ name: 'AES-GCM', length: 256 }, false, [
    'wrapKey',
    'unwrapKey',
  ]);
}

/**
 * A browser's own key pair, when it stays signed in: Ed25519, its private half
 * can't be read out. It signs in again with it by itself, and the server has
 * only the public half (raw, 32 bytes): it opens nothing else.
 */
export function newOwnKey(): Promise<CryptoKeyPair> {
  return crypto.subtle.generateKey({ name: 'Ed25519' }, false, ['sign', 'verify']);
}

/** The public half of a key pair, raw, in base64url: what the server keeps. */
export async function publicKeyOf(pair: CryptoKeyPair): Promise<string> {
  return toBase64Url(new Uint8Array(await crypto.subtle.exportKey('raw', pair.publicKey)));
}

/** The content key wrapped for the server: an IV, then the key sealed with AES-256-GCM (60 bytes). */
export async function wrapContentKey(content: CryptoKey, wrap: CryptoKey): Promise<string> {
  const iv = crypto.getRandomValues(new Uint8Array(IV_BYTES));
  const sealed = await crypto.subtle.wrapKey('raw', content, wrap, {
    name: 'AES-GCM',
    iv,
    additionalData: WRAP_AAD,
  });
  return toBase64Url(concat(iv, new Uint8Array(sealed)));
}

export class WrongKeyError extends Error {
  constructor() {
    super("The server's copy of the key doesn't open with this secret.");
  }
}

/** Unwraps the content key the server keeps. */
export async function unwrapContentKey(wrapped: string, wrap: CryptoKey): Promise<CryptoKey> {
  try {
    const bytes = fromBase64Url(wrapped);
    return await crypto.subtle.unwrapKey(
      'raw',
      bytes.subarray(IV_BYTES),
      wrap,
      { name: 'AES-GCM', iv: bytes.subarray(0, IV_BYTES), additionalData: WRAP_AAD },
      { name: 'AES-GCM' },
      true,
      ['encrypt', 'decrypt'],
    );
  } catch {
    throw new WrongKeyError();
  }
}

/**
 * What a signature is for: one made for one thing is no good for another.
 * again is signed with a browser's own key (newOwnKey), the rest with the account's.
 */
export type Purpose =
  | 'login'
  | 'change-password'
  | 'delete-account'
  | 'add-passkey'
  | 'change-secret'
  | 'change-email'
  | 'get-key'
  | 'again';

/** Signs a challenge from the server. */
export async function signChallenge(
  signing: CryptoKey,
  purpose: Purpose,
  challenge: string,
): Promise<string> {
  const message = utf8(`ccopy v2 ${purpose}:${challenge}`);
  const sig = await crypto.subtle.sign('Ed25519', signing, message);
  return toBase64Url(new Uint8Array(sig));
}

export interface SealedClip {
  iv: string;
  data: string;
  chars: number;
}

/** Number of characters as people count them (not UTF-16 units). */
export function countChars(text: string): number {
  let n = 0;
  for (const _ of text) n++;
  return n;
}

/** What a clip says about itself, encrypted with it, so that the server can't change it. */
export interface ClipHeader {
  /** When it was sent, by the sender's clock (ms since 1970). */
  at: number;
  /** The sender's name. */
  from: string;
  /** The sender's app, like "windows/0.3.0"; "" for the web UI. */
  app: string;
}

export interface OpenClip extends ClipHeader {
  text: string;
}

/** Encrypts a clip: a line of JSON about it, then its text. */
export async function encryptClip(content: CryptoKey, text: string): Promise<SealedClip> {
  const iv = crypto.getRandomValues(new Uint8Array(IV_BYTES));
  const header: ClipHeader = { at: Date.now(), from: 'Web browser', app: '' };
  const data = await crypto.subtle.encrypt(
    { name: 'AES-GCM', iv, additionalData: CLIP_AAD },
    content,
    utf8(`${JSON.stringify(header)}\n${text}`),
  );
  return { iv: toBase64Url(iv), data: toBase64Url(new Uint8Array(data)), chars: countChars(text) };
}

export class DecryptError extends Error {
  constructor() {
    super("This clip can't be decrypted. It was sent with a different secret.");
  }
}

/** A clip from longer ago (or later) than one can wait: the server may have kept it. */
export class StaleClipError extends Error {
  constructor() {
    super(
      'This clip is too old, so it wasn’t opened. If you just sent it, check the date and time on both devices.',
    );
  }
}

/** Opens a clip. maxAge is how far its time may be from this browser's (ms). */
export async function decryptClip(
  content: CryptoKey,
  iv: string,
  data: string,
  maxAge: number,
): Promise<OpenClip> {
  let clip: OpenClip;
  try {
    const plain = new Uint8Array(
      await crypto.subtle.decrypt(
        { name: 'AES-GCM', iv: fromBase64Url(iv), additionalData: CLIP_AAD },
        content,
        fromBase64Url(data),
      ),
    );
    const end = plain.subarray(0, MAX_HEADER).indexOf(0x0a);
    if (end < 0) throw new DecryptError();
    const utf8Text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true });
    const h = JSON.parse(utf8Text.decode(plain.subarray(0, end)));
    if (!Number.isSafeInteger(h?.at) || typeof h.from !== 'string' || typeof h.app !== 'string')
      throw new DecryptError();
    clip = {
      at: h.at,
      from: cutName(h.from.replace(/[\p{Cc}\p{Cf}]/gu, '')),
      app: /^[a-z0-9./_+-]{0,32}$/.test(h.app) ? h.app : '',
      text: utf8Text.decode(plain.subarray(end + 1)),
    };
  } catch {
    throw new DecryptError();
  }
  if (Math.abs(Date.now() - clip.at) > maxAge) throw new StaleClipError();
  return clip;
}

/** A Cloud account's KDF settings (docs/protocol.md, The unlock key). */
export type ArgonKdf = Extract<Kdf, { type: 'argon2id' }>;

const KDF_MIN = { m: 65536, t: 3, p: 4 };
const KDF_MAX = { m: 262144, t: 4, p: 16 };

/** Settings for a new password: a fresh random salt and the defaults. */
export function newKdf(): ArgonKdf {
  return {
    type: 'argon2id',
    salt: toBase64Url(crypto.getRandomValues(new Uint8Array(16))),
    ...KDF_MIN,
  };
}

export class UnsafeKdfError extends Error {
  constructor() {
    super('This sign-in asked for unsafe password settings, so it was stopped. Try again later.');
  }
}

/**
 * A Cloud account's unlock key: Argon2id of the password, in Unicode NFC so
 * it's the same whichever keyboard typed it. Settings outside the protocol's
 * bounds are refused, so nobody can make the key weaker.
 */
export async function passwordUnlock(password: string, kdf: Kdf): Promise<Bytes> {
  if (
    kdf.type !== 'argon2id' ||
    !(
      kdf.m >= KDF_MIN.m &&
      kdf.m <= KDF_MAX.m &&
      kdf.t >= KDF_MIN.t &&
      kdf.t <= KDF_MAX.t &&
      kdf.p >= KDF_MIN.p &&
      kdf.p <= KDF_MAX.p
    )
  ) {
    throw new UnsafeKdfError();
  }
  const salt = fromBase64Url(kdf.salt);
  if (salt.length !== 16) throw new UnsafeKdfError();
  // Loaded when needed: only Cloud accounts have passwords.
  const { argon2id } = await lazy(import('./argon2'));
  const key = await argon2id({
    password: utf8(password.normalize('NFC')),
    salt,
    parallelism: kdf.p,
    iterations: kdf.t,
    memorySize: kdf.m,
    hashLength: 32,
    outputType: 'binary',
  });
  return new Uint8Array(key) as Bytes;
}
