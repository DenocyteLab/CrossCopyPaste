import { fromBase64Url, toBase64Url, utf8 } from './bytes';
import { cutName } from './format';

/**
 * What a new device needs to join: the server address, a one-time token, a
 * one-time secret, which opens the content key that the server hands it for the
 * token, and its name. The browser makes it; it's shown as a QR code (a /join
 * link) and as text to paste, and never sent to the server. Once it's used, it
 * opens nothing.
 *
 *   ccopy2-<base64url of {"v":2,"u":url,"t":token,"k":secret,"n":name,"e":expiry,"c":ca}>
 *
 * See docs/protocol.md.
 */
export interface DeviceCode {
  url: string;
  token: string;
  /** The secret that the content key is wrapped with, 32 bytes. */
  secret: string;
  name: string;
  /** When the token stops working if unused (ms since 1970). */
  expires: number;
  /**
   * The SHA-256 of the server's own CA certificate, base64url: only for a
   * self-hosted server at an address that its own certificate covers.
   */
  ca?: string;
}

const PREFIX = 'ccopy2-';
const B64URL = /^[A-Za-z0-9_-]+$/;
const LABEL = '[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?';
const SERVER_URL = new RegExp(
  `^https://(\\[[0-9a-f:.]+\\]|${LABEL}(?:\\.${LABEL})*)(?::([1-9][0-9]{0,4}))?$`,
);
/** A setup code's last second: the year 9999. */
const LATEST = 253_402_300_799;
export const CLOUD_URL = 'https://crosscopypaste.com';

/**
 * Whether it's a server's address exactly as a browser writes it:
 * https://host[:port], in lower case, and nothing that could make it read as
 * another one. The Cloud's name, or a name under it, on any port, is only ever
 * the Cloud's own address: never somebody's server (docs/protocol.md, Setup codes).
 */
export function isServerUrl(s: string): boolean {
  const m = SERVER_URL.exec(s);
  if (!m || m[1].length > 253) return false;
  if (m[1] === 'crosscopypaste.com' || m[1].endsWith('.crosscopypaste.com')) return s === CLOUD_URL;
  return m[2] === undefined || (Number(m[2]) <= 65535 && m[2] !== '443');
}

export function encodeDeviceCode(c: DeviceCode): string {
  const json = JSON.stringify({
    v: 2,
    u: c.url,
    t: c.token,
    k: c.secret,
    n: c.name,
    e: Math.floor(c.expires / 1000),
    c: c.ca,
  });
  return PREFIX + toBase64Url(utf8(json));
}

export function decodeDeviceCode(text: string): DeviceCode | null {
  const s = text.trim();
  if (!s.startsWith(PREFIX) || !B64URL.test(s.slice(PREFIX.length))) return null;
  try {
    const o = JSON.parse(
      new TextDecoder('utf-8', { fatal: true }).decode(fromBase64Url(s.slice(PREFIX.length))),
    );
    if (
      o?.v !== 2 ||
      typeof o.u !== 'string' ||
      !isServerUrl(o.u) ||
      typeof o.t !== 'string' ||
      typeof o.k !== 'string' ||
      fromBase64Url(o.k).length !== 32 ||
      typeof o.n !== 'string' ||
      /[\p{Cc}\p{Cf}]/u.test(o.n) ||
      typeof o.e !== 'number' ||
      !(o.e > 0 && o.e <= LATEST) ||
      // (The Cloud's certificate is a public one.)
      (o.c !== undefined &&
        (typeof o.c !== 'string' || fromBase64Url(o.c).length !== 32 || o.u === CLOUD_URL))
    ) {
      return null;
    }
    // A longer name (from a server that allows one) is cut, not refused.
    const code: DeviceCode = { url: o.u, token: o.t, secret: o.k, name: cutName(o.n), expires: o.e * 1000 };
    if (o.c !== undefined) code.ca = o.c;
    return code;
  } catch {
    return null;
  }
}

/** The link in the QR code: opens /join on the phone, which hands the code to the app. */
export function joinLink(code: string, origin = location.origin): string {
  return `${origin}/join#${code}`;
}

/** The link the apps open with (Android and iPhone). */
export function appLink(code: string, userAgent = navigator.userAgent): string {
  return toApp(`setup#${code}`, userAgent);
}

/**
 * A ccopy:// link. On Android, one that only our app can be opened with: other
 * apps could take ccopy:// links too.
 */
export function toApp(rest: string, userAgent: string): string {
  return /\bAndroid\b/.test(userAgent)
    ? `intent://${rest}#Intent;scheme=ccopy;package=com.crosscopypaste;end`
    : `ccopy://${rest}`;
}
