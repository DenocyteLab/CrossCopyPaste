import { ago, agoShort, appInfo, phoneSized, chars, countdown, duration, serverVersion, viaLabel, when } from './format';

const now = new Date(2026, 10, 30, 14, 32, 0).getTime();
const min = 60_000;

describe('format', () => {
  it('counts characters', () => {
    expect(chars(1)).toBe('1 character');
    expect(chars(87)).toBe('87 characters');
  });

  it('says how long ago', () => {
    expect(ago(now - 20_000, now)).toBe('Just now');
    expect(ago(now + 5_000, now)).toBe('Just now');
    expect(ago(now - 2 * min, now)).toBe('2 min ago');
    expect(ago(now - 3 * 60 * min, now)).toBe('3 h ago');
    expect(ago(new Date(2026, 10, 29, 21, 14).getTime(), now)).toBe('Yesterday');
    expect(ago(new Date(2026, 10, 27, 9, 5).getTime(), now)).toBe('3 days ago');
    expect(ago(new Date(2026, 9, 1).getTime(), now)).not.toMatch(/ago|Yesterday/);
  });

  it('says how long ago, short, on a phone', () => {
    expect(agoShort(now - 20_000, now)).toBe('Now');
    expect(agoShort(now - 12 * min, now)).toBe('12m ago');
    expect(agoShort(now - 3 * 60 * min, now)).toBe('3h ago');
    expect(agoShort(new Date(2026, 10, 29, 21, 14).getTime(), now)).toBe('1d ago');
    expect(agoShort(new Date(2026, 10, 27, 9, 5).getTime(), now)).toBe('3d ago');
    expect(agoShort(new Date(2026, 9, 1).getTime(), now)).not.toMatch(/ago|Now/);
  });

  it('says how long ago in the short form on a phone', () => {
    phoneSized.set(true);
    try {
      expect(ago(now - 20_000, now)).toBe('Now');
      expect(ago(now - 2 * min, now)).toBe('2m ago');
      expect(ago(new Date(2026, 10, 29, 21, 14).getTime(), now)).toBe('1d ago');
    } finally {
      phoneSized.set(false);
    }
    expect(ago(now - 2 * min, now)).toBe('2 min ago');
  });

  it('says when', () => {
    expect(when(now - 10 * min, now)).toMatch(/^Today, 2:22\s?PM$/i);
    expect(when(new Date(2026, 10, 29, 21, 14).getTime(), now)).not.toMatch(/^Today/);
    expect(when(new Date(2025, 0, 2).getTime(), now)).toMatch(/2025/);
  });

  it('says how long is left', () => {
    expect(duration(45_000)).toBe('45 s');
    expect(duration(8 * min)).toBe('8 min');
    expect(duration(7 * min + 1)).toBe('8 min');
    expect(duration(80 * min)).toBe('1 h 20 min');
    expect(duration(-1)).toBe('0 s');
    expect(countdown(9 * min + 41_000)).toBe('9:41');
    expect(countdown(-5)).toBe('0:00');
  });

  it('shows the server version', () => {
    expect(serverVersion('v0.2.0')).toBe('v0.2.0');
    expect(serverVersion('0.2.0')).toBe('v0.2.0');
    expect(serverVersion('edge-931e526')).toBe('edge 931e526');
    expect(serverVersion('edge-931e526dfb1e8c35d8a0aa2b81c7a6f2a07ae0d1')).toBe('edge 931e526');
    expect(serverVersion('dev')).toBe('dev');
    expect(serverVersion(undefined)).toBe('');
  });

  it('says how a device connects', () => {
    expect(viaLabel('local', '192.168.1.10:8443')).toBe(
      'Local: connects at 192.168.1.10:8443, only on your home network',
    );
    expect(viaLabel('web', 'clips.example.com')).toBe(
      'Web: connects through clips.example.com, from anywhere',
    );
    expect(viaLabel('web', undefined)).toBe('Web: connects from anywhere');
  });

  it('names apps', () => {
    expect(appInfo('android/0.2.0')).toEqual({
      label: 'Android app',
      kind: 'android',
      version: '0.2.0',
    });
    expect(appInfo('windows/0.2.0').kind).toBe('desktop');
    expect(appInfo('cli/0.2.0')).toEqual({ label: 'Command line', kind: 'terminal', version: '0.2.0' });
    expect(appInfo('macos/0.2.0').label).toBe('Mac app');
    expect(appInfo(undefined).label).toBe('Not connected yet');
  });
});
