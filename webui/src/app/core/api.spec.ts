import { Api, ApiError, isStatus } from './api';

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

describe('what the app sends', () => {
  let sent: { url: string; method: string; body: unknown }[];
  let answer: unknown;

  beforeEach(() => {
    sent = [];
    answer = {};
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      sent.push({
        url,
        method: init.method ?? 'GET',
        body: init.body === undefined ? undefined : JSON.parse(init.body as string),
      });
      return { status: 200, ok: true, json: async () => answer };
    });
  });

  afterEach(() => vi.unstubAllGlobals());

  it('takes a 200 that isn’t JSON (a Wi-Fi sign-in page, say) as no answer from the server', async () => {
    vi.stubGlobal('fetch', async () => ({
      status: 200,
      ok: true,
      json: async () => {
        throw new SyntaxError('Unexpected token <');
      },
    }));
    const err = await new Api().clip().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).status).toBe(0);
  });

  it('asks for the clip with the one it has, which isn’t sent again', async () => {
    const api = new Api();
    answer = { unchanged: true, expiresIn: 42 };
    expect(await api.clip('AAECAwQFBgcICQoL')).toEqual({ unchanged: true, expiresIn: 42 });
    answer = { clip: null };
    expect(await api.clip('AAECAwQFBgcICQoL')).toBeNull();
    answer = { clip: { iv: 'a', data: 'b', expiresIn: 9 } };
    expect(await api.clip()).toEqual({ iv: 'a', data: 'b', expiresIn: 9 });
    expect(sent.map((s) => s.url)).toEqual([
      '/api/clip?have=AAECAwQFBgcICQoL',
      '/api/clip?have=AAECAwQFBgcICQoL',
      '/api/clip',
    ]);
  });

  it('keeps a browser with its own key, and signs it in again with it', async () => {
    const api = new Api();
    await api.keepBrowser('pk');
    await api.loginAgain({ challenge: 'c', signature: 's' });
    await api.key({ challenge: 'c', signature: 's' });
    expect(sent).toEqual([
      { url: '/api/browsers/keep', method: 'POST', body: { publicKey: 'pk' } },
      { url: '/api/login', method: 'POST', body: { challenge: 'c', signature: 's', again: true } },
      { url: '/api/key', method: 'POST', body: { challenge: 'c', signature: 's' } },
    ]);
  });

  it('finishes with the attempt the email code was asked for with', async () => {
    const api = new Api();
    const keys = { kdf: { type: 'secret' as const }, publicKey: 'p', wrappedKey: 'w' };
    answer = { attempt: 'a1' };
    expect(await api.signup('a@example.com')).toEqual({ attempt: 'a1' });
    expect(await api.reset('a@example.com')).toEqual({ attempt: 'a1' });
    // A new code joins the attempt from before.
    await api.signup('a@example.com', 'a1');
    await api.reset('a@example.com', 'a2');
    expect(sent.map((s) => s.body)).toEqual([
      { email: 'a@example.com' },
      { email: 'a@example.com' },
      { email: 'a@example.com', attempt: 'a1' },
      { email: 'a@example.com', attempt: 'a2' },
    ]);
    await api.signupFinish('a@example.com', 'a1', '123456', keys);
    await api.resetFinish('a@example.com', 'a2', '654321', keys);
    expect(sent.slice(4)).toEqual([
      {
        url: '/api/signup/finish',
        method: 'POST',
        body: { email: 'a@example.com', attempt: 'a1', code: '123456', ...keys },
      },
      {
        url: '/api/reset/finish',
        method: 'POST',
        body: { email: 'a@example.com', attempt: 'a2', code: '654321', ...keys },
      },
    ]);
  });
});
