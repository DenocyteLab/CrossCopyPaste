import { isStatus } from './api';

describe('the server’s status', () => {
  it('is taken only in a shape this app understands', () => {
    expect(isStatus({ mode: 'cloud', setUp: true, signedIn: false, version: '0.3.0' })).toBe(true);
    expect(isStatus({ mode: 'self-hosted', setUp: false, signedIn: false, version: '' })).toBe(
      true,
    );
    for (const bad of [
      null,
      '<html>Sign in to the Wi-Fi</html>',
      {},
      { mode: 'other', setUp: true, signedIn: false, version: '' },
      { mode: 'cloud', setUp: 'yes', signedIn: false, version: '' },
      { mode: 'cloud', setUp: true, version: '' },
      { mode: 'cloud', setUp: true, signedIn: false },
    ])
      expect(isStatus(bad)).toBe(false);
  });
});
