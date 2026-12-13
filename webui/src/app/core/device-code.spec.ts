import { toBase64Url, utf8 } from './bytes';
import {
  DeviceCode,
  appLink,
  decodeDeviceCode,
  encodeDeviceCode,
  isServerUrl,
  joinLink,
} from './device-code';

const code: DeviceCode = {
  url: 'https://clips.example.com',
  token: 'tok-ABC_123',
  secret: '39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA',
  name: 'Ana’s phone 📱',
  expires: 1_800_000_000_000,
};

describe('device codes', () => {
  it('round-trip', () => {
    const text = encodeDeviceCode(code);
    expect(text).toMatch(/^ccopy2-[A-Za-z0-9_-]+$/);
    expect(decodeDeviceCode(text)).toEqual(code);
    expect(decodeDeviceCode(`  ${text}\n`)).toEqual(code);
  });

  it('carry the fingerprint of a self-hosted server’s certificate', () => {
    expect(encodeDeviceCode({ ...code, ca: undefined })).toBe(encodeDeviceCode(code));
    const own: DeviceCode = { ...code, url: 'https://192.168.1.10:8443', ca: code.secret };
    expect(decodeDeviceCode(encodeDeviceCode(own))).toEqual(own);
  });

  it('make join and app links', () => {
    expect(joinLink('ccopy2-abc', 'https://h:8443')).toBe('https://h:8443/join#ccopy2-abc');
    expect(appLink('ccopy2-abc', 'iPhone')).toBe('ccopy://setup#ccopy2-abc');
    // On Android, only for our app.
    expect(appLink('ccopy2-abc', 'Mozilla/5.0 (Linux; Android 16; Pixel 9) Chrome')).toBe(
      'intent://setup#ccopy2-abc#Intent;scheme=ccopy;package=com.crosscopypaste;end',
    );
  });

  it('take only an address exactly as a browser writes it', () => {
    for (const u of [
      'https://crosscopypaste.com',
      'https://192.168.1.10:8443',
      'https://tower.local:8443',
      'https://nas',
      'https://[fd00::10]:8443',
      'https://xn--caf-dma.example',
      // Names that only look like the Cloud's.
      'https://xcrosscopypaste.com',
      'https://crosscopypaste.com.example',
      'https://crosscopypaste.co',
      'https://mycrosscopypaste.com',
    ])
      expect(isServerUrl(u), u).toBe(true);
    for (const u of [
      'https://crosscopypaste.com@evil.example',
      'https://crosscopypaste.com\\@evil.example',
      'https://CrossCopyPaste.com',
      'https://crosscopypaste.com.',
      'https://crosscopypaste.com:443',
      'https://h:0443',
      'https://h:99999',
      'https://h:',
      'https://a b',
      'https://-h',
      'https://h_x',
      'https://h/',
      'https://h?x',
      'https://%68',
      'https://',
      'HTTPS://h',
      'https://h..x',
      'https://h\n',
      'https://caf\u00e9.example',
      // The Cloud's name is only ever the Cloud's own address.
      'https://crosscopypaste.com:8443',
      'https://www.crosscopypaste.com',
      'https://www.crosscopypaste.com:8443',
      'https://a.b.crosscopypaste.com',
      'https://clips.crosscopypaste.com:8443',
    ])
      expect(isServerUrl(u), u).toBe(false);
  });

  it('reject anything else', () => {
    const encode = (o: unknown) => 'ccopy2-' + toBase64Url(utf8(JSON.stringify(o)));
    const good = { v: 2, u: code.url, t: code.token, k: code.secret, n: code.name, e: 1 };
    for (const bad of [
      '',
      'ccopy2-',
      'ccopy1-' + encodeDeviceCode(code).slice('ccopy2-'.length),
      'ccopy2-not json!',
      encode({ ...good, v: 1 }),
      encode({ ...good, u: 'http://insecure.example' }),
      encode({ ...good, u: 'https://h/path' }),
      encode({ ...good, k: 'c2hvcnQ' }),
      encode({ ...good, e: 'soon' }),
      encode({ ...good, t: undefined }),
      encode({ ...good, c: 'c2hvcnQ' }),
      encode({ ...good, c: 1 }),
      encode({ ...good, e: 1e30 }),
      encode({ ...good, n: 'a\u202eb' }),
      encode({ ...good, u: 'https://crosscopypaste.com', c: code.secret }),
    ]) {
      expect(decodeDeviceCode(bad), bad).toBeNull();
    }
    // A long name (from a server that allows one) is cut, not refused.
    expect(decodeDeviceCode(encode({ ...good, n: 'x'.repeat(41) }))?.name).toBe('x'.repeat(24));
  });
});
