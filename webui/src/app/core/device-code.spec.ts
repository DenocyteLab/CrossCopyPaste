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
  key: '39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA',
  name: 'Ana’s phone 📱',
  expires: 1_800_000_000_000,
};

describe('device codes', () => {
  it('round-trip', () => {
    const text = encodeDeviceCode(code);
    expect(text).toMatch(/^ccopy1-[A-Za-z0-9_-]+$/);
    expect(decodeDeviceCode(text)).toEqual(code);
    expect(decodeDeviceCode(`  ${text}\n`)).toEqual(code);
  });

  it('carry the fingerprint of a self-hosted server’s certificate', () => {
    expect(encodeDeviceCode({ ...code, ca: undefined })).toBe(encodeDeviceCode(code));
    const own: DeviceCode = { ...code, url: 'https://192.168.1.10:8443', ca: code.key };
    expect(decodeDeviceCode(encodeDeviceCode(own))).toEqual(own);
  });

  it('make join and app links', () => {
    expect(joinLink('ccopy1-abc', 'https://h:8443')).toBe('https://h:8443/join#ccopy1-abc');
    expect(appLink('ccopy1-abc')).toBe('ccopy://setup#ccopy1-abc');
  });

  it('take only an address exactly as a browser writes it', () => {
    for (const u of [
      'https://crosscopypaste.com',
      'https://192.168.1.10:8443',
      'https://tower.local:8443',
      'https://nas',
      'https://[fd00::10]:8443',
      'https://xn--caf-dma.example',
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
    ])
      expect(isServerUrl(u), u).toBe(false);
  });

  it('reject anything else', () => {
    const encode = (o: unknown) => 'ccopy1-' + toBase64Url(utf8(JSON.stringify(o)));
    const good = { v: 1, u: code.url, t: code.token, k: code.key, n: code.name, e: 1 };
    for (const bad of [
      '',
      'ccopy1-',
      'ccopy2-' + encodeDeviceCode(code).slice('ccopy1-'.length),
      'ccopy1-not json!',
      encode({ ...good, v: 2 }),
      encode({ ...good, u: 'http://insecure.example' }),
      encode({ ...good, u: 'https://h/path' }),
      encode({ ...good, k: 'c2hvcnQ' }),
      encode({ ...good, e: 'soon' }),
      encode({ ...good, t: undefined }),
      encode({ ...good, c: 'c2hvcnQ' }),
      encode({ ...good, c: 1 }),
      encode({ ...good, e: 1e30 }),
      encode({ ...good, n: 'x'.repeat(41) }),
      encode({ ...good, n: 'a\u202eb' }),
      encode({ ...good, u: 'https://crosscopypaste.com', c: code.key }),
    ]) {
      expect(decodeDeviceCode(bad), bad).toBeNull();
    }
  });
});
