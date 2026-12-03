import { Bytes } from './bytes';

/**
 * The owner's secret: 15 random bytes (120 bits), written as 24 Crockford
 * base32 characters in groups of four, like 000G-40R4-0M30-E209-185G-R38E.
 * It's made in the browser and never leaves it. See docs/protocol.md.
 */
export const SECRET_BYTES = 15;

const ALPHABET = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';

export function generateSecret(): Bytes {
  return crypto.getRandomValues(new Uint8Array(SECRET_BYTES));
}

export function formatSecret(secret: Uint8Array): string {
  let out = '';
  let acc = 0;
  let bits = 0;
  for (const byte of secret) {
    acc = ((acc << 8) | byte) & 0xffff;
    bits += 8;
    while (bits >= 5) {
      bits -= 5;
      out += ALPHABET[(acc >> bits) & 31];
    }
  }
  return out.match(/.{1,4}/g)?.join('-') ?? '';
}

/**
 * Reads a secret as people type or paste it: any case, with or without
 * dashes and spaces, O for 0 and I or L for 1. Returns null if it isn't one.
 */
export function parseSecret(text: string): Bytes | null {
  const clean = text
    .toUpperCase()
    .replace(/[\s-]/g, '')
    .replace(/O/g, '0')
    .replace(/[IL]/g, '1');
  if (clean.length !== 24) return null;
  const out = new Uint8Array(SECRET_BYTES);
  let acc = 0;
  let bits = 0;
  let at = 0;
  for (const ch of clean) {
    const v = ALPHABET.indexOf(ch);
    if (v < 0) return null;
    acc = ((acc << 5) | v) & 0xffff;
    bits += 5;
    if (bits >= 8) {
      bits -= 8;
      out[at++] = (acc >> bits) & 0xff;
    }
  }
  return out;
}
