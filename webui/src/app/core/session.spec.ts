import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { Api, ApiError, Kdf, PROTOCOL, SignedChallenge, Status } from './api';
import { fromBase64Url, utf8 } from './bytes';
import {
  deriveKeys,
  newContentKey,
  newKdf,
  passwordUnlock,
  WrongKeyError,
  wrapContentKey,
} from './keys';
import { lazy } from './lazy';
import { Session, tabAction } from './session';

describe('the session', () => {
  it('guesses nothing when the server can’t be reached, and tries again next time', async () => {
    const answers: (Status | Error)[] = [
      new ApiError(0, 'Can’t reach the server.'),
      { mode: 'cloud', setUp: false, signedIn: false, version: '0.3.0', protocol: 1 },
    ];
    let calls = 0;
    const api = {
      status: async () => {
        const a = answers[calls++];
        if (a instanceof Error) throw a;
        return a;
      },
    };
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    const session = TestBed.inject(Session);

    expect(await session.ready()).toBe(false);
    expect(session.status()).toBeNull();
    expect(session.offline()).toBe(true);

    expect(await session.ready()).toBe(true);
    expect(session.cloud).toBe(true);
    expect(session.offline()).toBe(false);

    expect(await session.ready()).toBe(true);
    expect(calls).toBe(2);
  });

  it('says the page is out of date when the server speaks a newer API', async () => {
    let protocol = PROTOCOL;
    const api = { status: async (): Promise<Status> => ({ mode: 'self-hosted', setUp: true, signedIn: false, version: '1', protocol }) };
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    const session = TestBed.inject(Session);
    await session.ready();
    expect(session.outdated()).toBe(false);
    protocol = PROTOCOL + 1;
    await session.refreshStatus();
    expect(session.outdated()).toBe(true);
  });
});

describe('what a tab does when another one speaks', () => {
  it('forgets its keys after a sign-out, and starts again after another account’s sign-in', () => {
    expect(tabAction('signed-out', 'a@example.com', true)).toBe('sign-out');
    expect(tabAction({ signedIn: 'b@example.com' }, 'a@example.com', true)).toBe('reload');
    // A new secret or a password reset: a new content key.
    expect(tabAction('keys-changed', 'a@example.com', true)).toBe('reload');
    expect(tabAction('keys-changed', '', false)).toBeNull();
    // The same account (in any case), or a server of your own: nothing to do.
    expect(tabAction({ signedIn: 'A@Example.com' }, 'a@example.com', true)).toBeNull();
    expect(tabAction({ signedIn: '' }, '', true)).toBeNull();
    // A tab with no keys has nothing to drop.
    expect(tabAction('signed-out', '', false)).toBeNull();
    expect(tabAction({ signedIn: 'b@example.com' }, '', false)).toBeNull();
    for (const odd of [null, 'hello', 42, {}, { signedIn: 7 }])
      expect(tabAction(odd, 'a@example.com', true)).toBeNull();
  });
});

/** IndexedDB, as much of it as key-store.ts uses, in memory: what's kept, by key. */
function fakeIndexedDB(): Map<IDBValidKey, unknown> {
  const data = new Map<IDBValidKey, unknown>();
  const later = (fn: () => void) => setTimeout(fn);
  const store = (tx: { oncomplete?: () => void }) => {
    const op = (fn: () => unknown) => {
      const req: { result?: unknown } = {};
      later(() => {
        req.result = fn();
        tx.oncomplete?.();
      });
      return req;
    };
    return {
      get: (k: IDBValidKey) => op(() => data.get(k)),
      put: (v: unknown, k: IDBValidKey) => op(() => data.set(k, v) && k),
      delete: (k: IDBValidKey) => op(() => void data.delete(k)),
    };
  };
  const db = {
    createObjectStore: () => undefined,
    close: () => undefined,
    transaction: () => {
      const tx: { oncomplete?: () => void; objectStore?: () => unknown } = {};
      tx.objectStore = () => store(tx);
      return tx;
    },
  };
  vi.stubGlobal('indexedDB', {
    open: () => {
      const req: { result?: unknown; onsuccess?: () => void } = {};
      later(() => {
        req.result = db;
        req.onsuccess?.();
      });
      return req;
    },
  });
  return data;
}

/** Whether signature is publicKey's, for purpose and challenge. */
async function signedBy(publicKey: string, purpose: string, signed: SignedChallenge) {
  const key = await crypto.subtle.importKey('raw', fromBase64Url(publicKey), 'Ed25519', false, [
    'verify',
  ]);
  return crypto.subtle.verify(
    'Ed25519',
    key,
    fromBase64Url(signed.signature),
    utf8(`ccopy v2 ${purpose}:${signed.challenge}`),
  );
}

describe('the session, signed in', () => {
  const selfHosted = (signedIn: boolean, version = '1'): Status => ({
    mode: 'self-hosted',
    setUp: true,
    signedIn,
    version,
    protocol: PROTOCOL,
  });

  /** A server of your own, with the account's keys behind a secret. */
  async function server(secret: Uint8Array<ArrayBuffer>) {
    const unlocked = await deriveKeys(secret);
    const wrappedKey = await wrapContentKey(await newContentKey(), unlocked.wrap);
    const api = {
      signedIn: false,
      version: '1',
      logins: 0,
      agains: 0,
      keeps: 0,
      logouts: 0,
      logoutFails: false,
      /** The public half of the key the browser that stays signed in made. */
      browserKey: '',
      status: async () => selfHosted(api.signedIn, api.version),
      loginStart: async () => ({ challenge: 'c', kdf: { type: 'secret' } }),
      login: async (signed: SignedChallenge) => {
        api.logins++;
        if (!(await signedBy(unlocked.publicKey, 'login', signed))) throw new ApiError(401, 'No.');
        await new Promise((r) => setTimeout(r, 5));
        api.signedIn = true;
        return { wrappedKey };
      },
      loginAgain: async (signed: SignedChallenge) => {
        api.agains++;
        if (!api.browserKey || !(await signedBy(api.browserKey, 'again', signed)))
          throw new ApiError(401, 'This browser was signed out: sign in again.');
        await new Promise((r) => setTimeout(r, 5));
        api.signedIn = true;
        return {};
      },
      keepBrowser: async (publicKey: string) => {
        api.keeps++;
        api.browserKey = publicKey;
      },
      changeSecret: async () => undefined,
      logout: async () => {
        api.logouts++;
        if (api.logoutFails) throw new ApiError(0, 'Can’t reach the server.');
        api.signedIn = false;
      },
    };
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    return api;
  }

  afterEach(() => {
    localStorage.clear();
    sessionStorage.clear();
    vi.unstubAllGlobals();
  });

  it('stays signed in in this tab only when the browser won’t store the keys', async () => {
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    // No IndexedDB here, as with site data blocked.
    await session.signIn(secret, true);
    expect(session.signedIn).toBe(true);
    expect(api.keeps).toBe(0);
  });

  it('keeps a key of its own when it stays signed in, never the account’s', async () => {
    const kept = fakeIndexedDB();
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    await session.signIn(secret, true);
    const stored = kept.get('current') as Record<string, unknown> & { own: CryptoKeyPair };
    expect(Object.keys(stored).sort()).toEqual(['content', 'email', 'own']);
    expect(stored.own.privateKey.extractable).toBe(false);
    expect(stored.own.privateKey.algorithm.name).toBe('Ed25519');
    // The server has its public half.
    const raw = new Uint8Array(await crypto.subtle.exportKey('raw', stored.own.publicKey));
    expect(fromBase64Url(api.browserKey)).toEqual(raw);
  });

  it('signs in again with its own key, once for all calls that found it signed out', async () => {
    fakeIndexedDB();
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    await session.signIn(secret, true);
    expect(api.logins).toBe(1);
    api.signedIn = false; // it timed out
    const call = async () => {
      if (!api.signedIn) throw new ApiError(401, 'Sign in first.');
      return 'ok';
    };
    const calls = [session.authed(call), session.authed(call), session.authed(call)];
    expect(await Promise.all(calls)).toEqual(['ok', 'ok', 'ok']);
    expect(api.agains).toBe(1);
    expect(api.logins).toBe(1);
  });

  it('signs in again with its own key when the page loads, and keeps the content key', async () => {
    fakeIndexedDB();
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    await session.signIn(secret, true);
    const content = session.contentKey;
    api.signedIn = false; // the browser was closed for a day

    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    const next = TestBed.inject(Session);
    await next.ready();
    expect(api.agains).toBe(1);
    expect(next.signedIn).toBe(true);
    expect(next.contentKey).toBe(content);
  });

  it('is signed in only in its tab when it doesn’t stay signed in', async () => {
    fakeIndexedDB();
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    await session.signIn(secret, false);
    api.signedIn = false;
    const call = async () => {
      if (!api.signedIn) throw new ApiError(401, 'Sign in first.');
    };
    await expect(session.authed(call)).rejects.toThrow();
    expect(api.agains).toBe(0);
    expect(api.keeps).toBe(0);
    expect(session.signedIn).toBe(false);
  });

  it('forgets keys kept the old way, with the account’s sign-in key', async () => {
    const kept = fakeIndexedDB();
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const unlocked = await deriveKeys(secret);
    kept.set('current', { signing: unlocked.signing, content: await newContentKey() });
    const session = TestBed.inject(Session);
    await session.ready();
    expect(session.signedIn).toBe(false);
    expect(kept.has('current')).toBe(false);
    expect(api.logins + api.agains).toBe(0);
  });

  it('sends a sign-out the server didn’t hear again, before anything else', async () => {
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    await session.signIn(secret, false);
    api.logoutFails = true;
    await session.signOut();
    expect(session.signedIn).toBe(false);
    expect(api.signedIn).toBe(true); // the cookie still works

    // The next time the page loads, and the server can be reached:
    api.logoutFails = false;
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    const next = TestBed.inject(Session);
    expect(await next.ready()).toBe(true);
    expect(api.signedIn).toBe(false);
    expect(next.status()?.signedIn).toBe(false);
    // Paid: not sent again.
    const logouts = api.logouts;
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    await TestBed.inject(Session).ready();
    expect(api.logouts).toBe(logouts);
  });

  it('doesn’t owe a sign-out once signed in again with a new cookie', async () => {
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    await session.signIn(secret, false);
    api.logoutFails = true;
    await session.signOut();
    // Still offline when it's sent before the new sign-in; the new cookie replaces the old one.
    await session.signIn(secret, false);
    api.logoutFails = false;
    const logouts = api.logouts;
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    await TestBed.inject(Session).ready();
    expect(api.logouts).toBe(logouts);
    expect(api.signedIn).toBe(true);
  });

  it('says the page is out of date when a part fails to load after a server update', async () => {
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    const gone = new Error('Failed to fetch dynamically imported module');
    const fail = () => lazy(Promise.reject(gone));

    // The same server: the connection, say. Not out of date.
    await expect(fail()).rejects.toThrow();
    await new Promise((r) => setTimeout(r, 10));
    expect(session.outdated()).toBe(false);

    api.version = '2';
    await expect(fail()).rejects.toThrow("Can't reach the server. Check your connection.");
    await vi.waitFor(() => expect(session.outdated()).toBe(true));
  });

  it('tells the other tabs when the secret changes, so they don’t keep the old content key', async () => {
    const secret = crypto.getRandomValues(new Uint8Array(15));
    await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    await session.signIn(secret, false);
    const heard: unknown[] = [];
    const other = new BroadcastChannel('ccopy-session');
    other.onmessage = (e) => heard.push(e.data);
    await session.changeSecret(secret, crypto.getRandomValues(new Uint8Array(15)));
    await vi.waitFor(() => expect(heard).toContain('keys-changed'));
    other.close();
  });

  it('says the page is out of date as soon as the status shows a server update', async () => {
    const secret = crypto.getRandomValues(new Uint8Array(15));
    const api = await server(secret);
    const session = TestBed.inject(Session);
    await session.ready();
    await session.refreshStatus();
    expect(session.outdated()).toBe(false);
    api.version = '2';
    await session.refreshStatus();
    expect(session.outdated()).toBe(true);
  });
});

describe('unlocking after a passkey that can’t', () => {
  afterEach(() => sessionStorage.clear());

  function session(): Session {
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: {} }],
    });
    return TestBed.inject(Session);
  }

  it('keeps "Stay signed in" as chosen on the sign-in page, also after a reload', () => {
    const s = session();
    expect(s.stayAfterUnlock).toBe(true);
    // Unticked on the sign-in page, then a passkey that can't unlock.
    (s as unknown as { pendingUnlock: object }).pendingUnlock = {
      email: 'a@example.com',
      remember: false,
      credentialId: 'cred',
    };
    expect(s.stayAfterUnlock).toBe(false);
    s.skipUnlock();

    TestBed.resetTestingModule();
    const reloaded = session();
    expect(reloaded.stayAfterUnlock).toBe(false);
    // Skipped again after the reload: the passkey is still known.
    reloaded.skipUnlock(true);
    expect(sessionStorage.getItem('ccopy-locked')).toBe('cred');
    expect(reloaded.stayAfterUnlock).toBe(true);
  });
});

describe('unlocking with the password after a passkey that can’t', () => {
  afterEach(() => {
    sessionStorage.clear();
    localStorage.clear();
  });

  it('proves the password to get the content key, and says when it’s wrong', async () => {
    const password = 'Correct-Horse-9';
    const kdf = newKdf();
    const unlocked = await deriveKeys(await passwordUnlock(password, kdf));
    const content = await newContentKey();
    const wrappedKey = await wrapContentKey(content, unlocked.wrap);
    const api = {
      asked: [] as string[],
      status: async (): Promise<Status> => ({
        mode: 'cloud',
        setUp: true,
        signedIn: true,
        version: '1',
        protocol: PROTOCOL,
        email: 'a@example.com',
      }),
      loginStart: async (email: string): Promise<{ challenge: string; kdf: Kdf }> => {
        api.asked.push(email);
        return { challenge: 'c' + api.asked.length, kdf };
      },
      key: async (signed: SignedChallenge) => {
        if (!(await signedBy(unlocked.publicKey, 'get-key', signed)))
          throw new ApiError(401, 'That password isn’t right.');
        return { wrappedKey };
      },
    };
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    const session = TestBed.inject(Session);
    await session.ready();
    // What signing in with the passkey left: its answer has no wrapped key.
    (session as unknown as { pendingUnlock: object }).pendingUnlock = {
      email: 'a@example.com',
      remember: false,
      credentialId: '',
    };

    await expect(session.unlock('Wrong-Horse-9', false)).rejects.toBeInstanceOf(WrongKeyError);
    expect(session.signedIn).toBe(false);

    await session.unlock(password, false);
    expect(api.asked).toEqual(['a@example.com', 'a@example.com']);
    expect(session.signedIn).toBe(true);
    const raw = (k: CryptoKey) => crypto.subtle.exportKey('raw', k);
    const got = new Uint8Array(await raw(session.contentKey));
    expect(got).toEqual(new Uint8Array(await raw(content)));
  });

  it('sends to the sign-in page, not "that isn’t your password", when the session ended', async () => {
    const kdf = newKdf();
    const api = {
      signedIn: true,
      status: async (): Promise<Status> => ({
        mode: 'cloud',
        setUp: true,
        signedIn: api.signedIn,
        version: '1',
        protocol: PROTOCOL,
        email: 'a@example.com',
      }),
      loginStart: async (): Promise<{ challenge: string; kdf: Kdf }> => ({ challenge: 'c', kdf }),
      key: async () => {
        throw new ApiError(401, 'Sign in first.');
      },
    };
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    const navigate = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    const session = TestBed.inject(Session);
    await session.ready();
    (session as unknown as { pendingUnlock: object }).pendingUnlock = {
      email: 'a@example.com',
      remember: false,
      credentialId: '',
    };
    api.signedIn = false; // the page was left open for hours
    const e = await session.unlock('Correct-Horse-9', false).catch((x: unknown) => x);
    expect(e).toBeInstanceOf(ApiError);
    expect(e).not.toBeInstanceOf(WrongKeyError);
    expect(navigate).toHaveBeenCalledWith('/login');
    expect(session.unlockFor).toBeNull();
  });
});
