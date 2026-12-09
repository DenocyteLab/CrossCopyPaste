import { approveAppLink, approveLink } from './approve';
import { fromBase64Url, toBase64Url } from './bytes';
import {
  countChars,
  decryptClip,
  DecryptError,
  deriveKeys,
  encryptClip,
  newContentKey,
  newSetupSecret,
  newUnlockKeys,
  passkeyWrapBits,
  passkeyWrapKey,
  passwordUnlock,
  phoneWrapBits,
  phoneWrapKey,
  unlockNumber,
  setupWrapBits,
  signChallenge,
  StaleClipError,
  unwrapContentKey,
  wrapContentKey,
  WrongKeyError,
} from './keys';
import { formatSecret, generateSecret, parseSecret } from './secret';

// The test vectors from docs/protocol.md (also checked in server/internal/relay/protocol_test.go).
const V = {
  secretHex: '000102030405060708090a0b0c0d0e',
  secret: '000G-40R4-0M30-E209-185G-R38E',
  publicKey: 'cfgtw4MdXYDh4yXq11_wsHT1djeonaB7x0tHXef80Rg',
  challenge: 'test-challenge',
  signature:
    'I6jOGwe6hP3-MMrrSb-bFb3z7d2ijI5gCgApey2wOGLnhZO8s4iP63TdVs-jl-2Hmf2-XKAJ5DMWDIiaRpW5CQ',
  wrappedKey: 'AAECAwQFBgcICQoL4x1L8IdFce-Vt-YInNICE46gw3KzvCY_2Nn_4K49wqyUi66idaiicix9Wsv4qai0',
  contentKey: '39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA',
  plaintext: 'Hello, 世界 👋',
  iv: 'AAECAwQFBgcICQoL',
  data: 'aqe-gz-d-1h_MN8vl3vllcmJ1PjTNOgdQDFkareOnaUVov9iBh6NniuP558fHRUc5SjaARiNqtgHA3yE1gc048zLfhZKv66PpYNM3-Me4Po8EkTE8i1sfogVVi6aYw',
};

/** The content key's raw bytes. */
async function exportContentKey(content: CryptoKey): Promise<string> {
  return toBase64Url(new Uint8Array(await crypto.subtle.exportKey('raw', content)));
}

function hex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

describe('secret', () => {
  it('formats and parses the vector', () => {
    const bytes = parseSecret(V.secret)!;
    expect(hex(bytes)).toBe(V.secretHex);
    expect(formatSecret(bytes)).toBe(V.secret);
  });

  it('reads secrets the way people type them', () => {
    for (const typed of [
      V.secret.toLowerCase(),
      V.secret.replace(/-/g, ' '),
      V.secret.replace(/-/g, ''),
      V.secret.replace(/0/g, 'O'),
      `  ${V.secret}\n`,
    ]) {
      expect(hex(parseSecret(typed)!), typed).toBe(V.secretHex);
    }
  });

  it('rejects things that aren’t secrets', () => {
    for (const bad of [
      '',
      V.secret.slice(0, -1),
      V.secret + 'X',
      V.secret.replace('G', 'U'),
      'hunter2',
    ]) {
      expect(parseSecret(bad), bad).toBeNull();
    }
  });

  it('round-trips random secrets', () => {
    for (let i = 0; i < 50; i++) {
      const s = generateSecret();
      const text = formatSecret(s);
      expect(text).toMatch(/^([0-9A-HJKMNP-TV-Z]{4}-){5}[0-9A-HJKMNP-TV-Z]{4}$/);
      expect(hex(parseSecret(text)!)).toBe(hex(s));
    }
  });
});

describe('keys', () => {
  it('derives the vector keys', async () => {
    const { publicKey, signing, wrap } = await deriveKeys(parseSecret(V.secret)!);
    expect(publicKey).toBe(V.publicKey);
    expect(signing.extractable).toBe(false);
    expect(wrap.extractable).toBe(false);
  });

  it('signs the vector challenge', async () => {
    const { signing } = await deriveKeys(parseSecret(V.secret)!);
    expect(await signChallenge(signing, 'login', V.challenge)).toBe(V.signature);
  });

  it('unwraps the vector content key, which decrypts the vector clip', async () => {
    const { wrap } = await deriveKeys(parseSecret(V.secret)!);
    const content = await unwrapContentKey(V.wrappedKey, wrap);
    expect(await exportContentKey(content)).toBe(V.contentKey);
    expect(await decryptClip(content, V.iv, V.data, Infinity)).toEqual({
      at: 1_796_000_000_000,
      from: 'Pixel 9',
      app: 'android/0.3.0',
      text: V.plaintext,
    });
  });

  it('wraps content keys that unwrap again, with a fresh IV each time', async () => {
    const { wrap } = await deriveKeys(generateSecret());
    const content = await newContentKey();
    const a = await wrapContentKey(content, wrap);
    const b = await wrapContentKey(content, wrap);
    expect(a).not.toBe(b);
    expect(fromBase64Url(a).length).toBe(60);
    expect(await exportContentKey(await unwrapContentKey(a, wrap))).toBe(
      await exportContentKey(content),
    );
  });

  it('refuses a content key wrapped with another secret, or damaged', async () => {
    const mine = (await deriveKeys(generateSecret())).wrap;
    const theirs = (await deriveKeys(generateSecret())).wrap;
    const wrapped = await wrapContentKey(await newContentKey(), theirs);
    await expect(unwrapContentKey(wrapped, mine)).rejects.toBeInstanceOf(WrongKeyError);
    await expect(unwrapContentKey('not base64!', theirs)).rejects.toBeInstanceOf(WrongKeyError);
  });

  it('encrypts clips that decrypt again, with a fresh IV each time', async () => {
    const content = await newContentKey();
    const a = await encryptClip(content, V.plaintext);
    const b = await encryptClip(content, V.plaintext);
    expect(a.iv).not.toBe(b.iv);
    expect(fromBase64Url(a.iv).length).toBe(12);
    expect(a.chars).toBe(11);
    const opened = await decryptClip(content, a.iv, a.data, 60_000);
    expect(opened.text).toBe(V.plaintext);
    expect(opened.from).toBe('Web browser');
  });

  it('refuses clips from another content key or tampered with', async () => {
    const mine = await newContentKey();
    const theirs = await newContentKey();
    const sealed = await encryptClip(theirs, 'not for you');
    await expect(decryptClip(mine, sealed.iv, sealed.data, Infinity)).rejects.toBeInstanceOf(
      DecryptError,
    );
    const data = fromBase64Url(sealed.data);
    data[0] ^= 1;
    await expect(
      decryptClip(theirs, sealed.iv, toBase64Url(data), Infinity),
    ).rejects.toBeInstanceOf(DecryptError);
  });

  it('counts characters as people do', () => {
    expect(countChars('')).toBe(0);
    expect(countChars('👋🏽')).toBe(2);
    expect(countChars('héllo')).toBe(5);
  });
});

// The Cloud vectors from docs/protocol.md.
describe('Cloud passwords', () => {
  const kdf = { type: 'argon2id' as const, salt: 'EBESExQVFhcYGRobHB0eHw', m: 65536, t: 3, p: 4 };

  it('make the vector unlock key with Argon2id, whichever way ä was typed', async () => {
    const composed = await passwordUnlock('correct horse battery st\u00e4ple', kdf);
    expect(hex(composed)).toBe('0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0');
    const decomposed = await passwordUnlock('correct horse battery sta\u0308ple', kdf);
    expect(hex(decomposed)).toBe(hex(composed));
  });

  it('derive the vector sign-in key and unwrap the vector content key', async () => {
    const unlocked = await deriveKeys(
      await passwordUnlock('correct horse battery st\u00e4ple', kdf),
    );
    expect(unlocked.publicKey).toBe('3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY');
    const content = await unwrapContentKey(
      'AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY',
      unlocked.wrap,
    );
    expect(await exportContentKey(content)).toBe(V.contentKey);
  });

  it('refuse settings weaker than the protocol allows', async () => {
    for (const weak of [
      { ...kdf, m: 1024 },
      { ...kdf, t: 1 },
      { ...kdf, p: 1 },
      { ...kdf, salt: 'AAAA' },
      { ...kdf, m: 2_000_000 },
    ]) {
      await expect(passwordUnlock('whatever', weak)).rejects.toThrow('unsafe');
    }
  });
});

describe('passkeys', () => {
  const prf = new Uint8Array(32).map((_, i) => 0x40 + i);
  const wrapped =
    'AAECAwQFBgcICQoLgTBHnuIyMAqqObX804zHxd9UYrmhBySz7wDKUHwKDkNROifiglfECAubR92mZRIg';

  it('make the vector wrap key from the PRF output', async () => {
    expect(hex(await passkeyWrapBits(prf))).toBe(
      'b07aace778cb44012bb2a93c94b3f9cbb1bf732bde227af19841e03e8a029ad4',
    );
  });

  it('unwrap the vector content key', async () => {
    const content = await unwrapContentKey(wrapped, await passkeyWrapKey(prf));
    expect(await exportContentKey(content)).toBe(V.contentKey);
  });
});

describe('setup codes', () => {
  it('make the vector key', async () => {
    const secret = new Uint8Array(32).map((_, i) => 0x60 + i);
    expect(hex(await setupWrapBits(secret))).toBe(
      '98a9af6c8abd3d4e2ab21d32cf79e95d3186c182a1e1b63bd82b33f60ea0902f',
    );
    expect(newSetupSecret().length).toBe(32);
  });
});

describe('a clip', () => {
  const seal = async (content: CryptoKey, plain: string) => {
    const iv = crypto.getRandomValues(new Uint8Array(12));
    const data = await crypto.subtle.encrypt(
      { name: 'AES-GCM', iv, additionalData: new TextEncoder().encode('ccopy v2 clip') },
      content,
      new TextEncoder().encode(plain),
    );
    return [toBase64Url(iv), toBase64Url(new Uint8Array(data))] as const;
  };

  it('is only opened for a while', async () => {
    const content = await newContentKey();
    for (const [ms, fresh] of [
      [0, true],
      [-29, true],
      [29, true],
      [-31, false],
      [31, false],
    ] as const) {
      const at = Date.now() + ms * 60_000;
      const [iv, data] = await seal(content, `{"at":${at},"from":"x","app":""}\nhi`);
      const opened = decryptClip(content, iv, data, 30 * 60_000);
      if (fresh) expect((await opened).text).toBe('hi');
      else await expect(opened).rejects.toThrow(StaleClipError);
    }
  });

  it('has a header, and nothing hidden in the sender’s name', async () => {
    const content = await newContentKey();
    for (const plain of [
      'hi',
      '\nhi',
      '{}\nhi',
      '{"at":"1","from":"x","app":""}\nhi',
      '{"at":1.5,"from":"x","app":""}\nhi',
      `${' '.repeat(300)}{"at":1,"from":"x","app":""}\nhi`,
    ]) {
      const [iv, data] = await seal(content, plain);
      await expect(decryptClip(content, iv, data, Infinity), plain).rejects.toThrow(DecryptError);
    }
    const [iv, data] = await seal(
      content,
      `{"at":1,"from":"a\\u202eb\\u0007${'c'.repeat(60)}","app":"Bad App"}\nline 1\nline 2`,
    );
    const opened = await decryptClip(content, iv, data, Infinity);
    expect(opened.from).toBe('ab' + 'c'.repeat(38));
    expect(opened.app).toBe('');
    expect(opened.text).toBe('line 1\nline 2');
  });
});

describe('unlocking with a phone', () => {
  const browserPublic = fromBase64Url(
    'BFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q',
  );
  const phonePublic = fromBase64Url(
    'BB8UAUa_sbJR-E9N2-DUzc_Xev2YSpUg41eUAh-DErue7JlaCLH6dwTfPcwLUKlmUmP7dxH5X5-KRJxQluR8iSs',
  );
  const wrapped =
    'AAECAwQFBgcICQoLCIFXn4YxGH3heyrfu4-mdeO8rwYjGgvGQKOii_uU4j1NfL1q8XeSsbuQPDfhMZeu';
  const d = new Uint8Array(32).map((_, i) => i + 1);

  const privateKey = () =>
    crypto.subtle.importKey(
      'jwk',
      {
        kty: 'EC',
        crv: 'P-256',
        d: toBase64Url(d),
        x: toBase64Url(browserPublic.subarray(1, 33)),
        y: toBase64Url(browserPublic.subarray(33)),
      },
      { name: 'ECDH', namedCurve: 'P-256' },
      false,
      ['deriveBits'],
    );

  it('makes the vector key, which opens the vector content key', async () => {
    expect(hex(await phoneWrapBits(await privateKey(), browserPublic, phonePublic))).toBe(
      '5229f6ecde8964967004fbe1f67dae5d56e3b981d684a910ef36888c78805ce3',
    );
    const key = await phoneWrapKey(await privateKey(), browserPublic, phonePublic);
    expect(await exportContentKey(await unwrapContentKey(wrapped, key))).toBe(V.contentKey);
  });

  it('makes another key for another browser', async () => {
    const other = await newUnlockKeys();
    expect(other.publicKey.length).toBe(65);
    const key = await phoneWrapKey(other.privateKey, other.publicKey, phonePublic);
    await expect(unwrapContentKey(wrapped, key)).rejects.toThrow(WrongKeyError);
  });

  it('puts the request and the public key in the link, and makes a number of the key', async () => {
    expect(await unlockNumber(browserPublic)).toBe('614 742');
    expect(await unlockNumber(phonePublic)).not.toBe('614 742');
    const link = approveLink('AAAAAAAAAAAAAAAAAAAAAA', toBase64Url(browserPublic), 'https://x');
    const code = link.slice('https://x/approve#'.length);
    expect(approveAppLink(code, 'iPhone')).toBe(`ccopy://unlock#${code}`);
    expect(approveAppLink(code, 'Mozilla/5.0 (Linux; Android 16) Chrome')).toBe(
      `intent://unlock#${code}#Intent;scheme=ccopy;package=com.crosscopypaste;end`,
    );
    for (const bad of ['', 'x', code + 'x', code.replace('.', '')])
      expect(approveAppLink(bad)).toBeNull();
  });
});
