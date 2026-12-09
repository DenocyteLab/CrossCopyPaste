import { Injectable } from '@angular/core';
import { Purpose, SealedClip } from './keys';

/** The server's API (server/internal/relay/api.go). Binary values are base64url strings. */
/** The API version this web app speaks (docs/protocol.md). */
export const PROTOCOL = 1;

export interface Status {
  /** Cross Copy Paste Cloud, or a server of your own. */
  mode: 'cloud' | 'self-hosted';
  setUp: boolean;
  signedIn: boolean;
  version: string;
  /** The API version the server speaks: newer than PROTOCOL means this page is out of date. */
  protocol: number;
  /** The oldest version of each app the server accepts, like {"android": "0.4.0"}. */
  minApps?: Record<string, string>;
  /** Cloud: the public code it runs, at its commit. */
  source?: string;
  /** Once signed in: the account's plan and what it allows. */
  plan?: 'free' | 'premium' | 'self-hosted';
  limits?: Limits;
  /** Cloud, once signed in: the account's address, and when its password last changed. */
  email?: string;
  passwordChanged?: string;
  /** Cloud: whether passkeys are on. */
  passkeys?: boolean;
  /** Cloud: what Premium gives, and what it costs once (like "$4.99"). */
  premium?: Limits;
  price?: string;
  /** Cloud: the address for questions, if the server has one. */
  contact?: string;
  /** Cloud, once signed in: the account is suspended (only signing out and deleting it work). */
  suspended?: boolean;
  /** Cloud, once signed in: a new address waiting for its link to be opened. */
  emailChange?: EmailChange;
  /** Cloud, once signed in: when the address may change again (once a month). */
  emailChangeAfter?: string;
  /** Once signed in: whether this account's apps send problem reports. */
  reports?: boolean;
}

/** A change of address waiting for the link sent to the new one. */
export interface EmailChange {
  email: string;
  expires: string;
}

/**
 * Whether an answer to GET /api/status is one this app understands: not, say,
 * a sign-in page from a café's Wi-Fi.
 */
export function isStatus(s: unknown): s is Status {
  if (typeof s !== 'object' || s === null) return false;
  const v = s as Record<string, unknown>;
  return (
    (v['mode'] === 'cloud' || v['mode'] === 'self-hosted') &&
    typeof v['setUp'] === 'boolean' &&
    typeof v['signedIn'] === 'boolean' &&
    typeof v['version'] === 'string'
  );
}

/** What a client sends when it sets a password (docs/protocol.md). */
export interface NewKeys {
  kdf: Kdf;
  publicKey: string;
  wrappedKey: string;
}

export interface Limits {
  /** The largest clip, in bytes of text. */
  clipBytes: number;
  /** How many devices the account may have; absent: no limit. */
  devices?: number;
}

/** How clients make the unlock key (docs/protocol.md). */
export type Kdf =
  { type: 'secret' } | { type: 'argon2id'; salt: string; m: number; t: number; p: number };

export interface LoginStart {
  challenge: string;
  kdf: Kdf;
}

export interface Device {
  id: string;
  name: string;
  app?: string;
  created: string;
  pending: boolean;
  setupExpires?: string;
  lastSeen?: string;
  lastAction?: 'sent' | 'received' | 'cleared';
  lastChars?: number;
  lastActionAt?: string;
  /** The address it last reached the server at, like "clips.example.com". */
  host?: string;
  /** "local": straight to the server on the home network; "web": through a public address. */
  via?: Via;
}

export type Via = 'local' | 'web';

export interface DeviceList {
  devices: Device[];
  /** The server's clock, so times read right even if this computer's is off. */
  now: string;
}

/** A browser that's signed in. */
export interface BrowserInfo {
  id: string;
  /** "Chrome on Windows" */
  browser: string;
  signedIn: string;
  lastSeen: string;
  /** The one asking. */
  current: boolean;
  /** On your own server: the address it signed in at, like "clips.example.com". */
  host?: string;
}

export interface BrowserList {
  browsers: BrowserInfo[];
  now: string;
}

export interface ClipEnvelope {
  iv: string;
  data: string;
  chars?: number;
  /** Seconds until it expires. */
  expiresIn: number;
}

/** The clip asked about (have) is still the one waiting: it isn't sent again. */
export interface ClipUnchanged {
  unchanged: true;
  /** Seconds until it expires. */
  expiresIn: number;
}

export interface SignedChallenge {
  challenge: string;
  signature: string;
}

/** What changing the password or deleting the account takes: the password's signature, or a passkey's answer. */
export type Proof = SignedChallenge | { passkey: Record<string, unknown> };

/** WebAuthn options, in its JSON form (passkeys.ts turns them into the browser's). */
export interface PasskeyOptions {
  publicKey: Record<string, unknown>;
}

/**
 * Signing in with a passkey (docs/protocol.md, Passkeys). Never the content
 * key wrapped with the password's key: that takes proving the password (key()).
 */
export interface PasskeyLogin {
  email: string;
  /** The content key wrapped with this passkey's PRF key; absent if it can't unlock. */
  passkeyWrappedKey?: string;
  /** The content key wrapped with the key this browser kept; absent if it has none. */
  browserWrappedKey?: string;
}

export interface Passkey {
  id: string;
  name: string;
  credentialId: string;
  /** It has PRF, so it unlocks the content key by itself. */
  unlocks: boolean;
  created: string;
  lastUsed?: string;
}

export interface PasskeyList {
  passkeys: Passkey[];
  rpId: string;
  /** The account's WebAuthn user handle, for telling password managers what still works. */
  userId: string;
  now: string;
}

/** What a promo code takes off Premium (docs/protocol.md, Promo codes). */
export interface Promo {
  /** As it's shown: CCOPY-XXXX-XXXX-XXXX. */
  code: string;
  percent: number;
  /** Premium's price with the code: "$0" when it covers all of it. */
  price: string;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    /** Cloud: a 403 because the account is suspended. */
    readonly suspended = false,
  ) {
    super(message);
  }
}

@Injectable({ providedIn: 'root' })
export class Api {
  /** Called when an answer says the account is suspended (set by Session). */
  onSuspended: (() => void) | null = null;

  async status(): Promise<Status> {
    const s = await this.call<unknown>('GET', '/api/status');
    if (!isStatus(s)) throw new ApiError(0, "Can't reach the server. Check your connection.");
    return s;
  }

  setup(code: string, publicKey: string, wrappedKey: string) {
    return this.call<void>('POST', '/api/setup', { code, publicKey, wrappedKey });
  }

  /** A sign-in challenge, and how to make the unlock key (Cloud: for an address). */
  loginStart(email?: string) {
    return this.call<LoginStart>('POST', '/api/login/start', email === undefined ? {} : { email });
  }

  /** Signs in; the answer is the content key, wrapped. */
  login(signed: SignedChallenge) {
    return this.call<{ wrappedKey: string }>('POST', '/api/login', signed);
  }

  /** A browser that stays signed in, by itself with its own key: it has the content key. */
  loginAgain(signed: SignedChallenge) {
    return this.call<unknown>('POST', '/api/login', { ...signed, again: true });
  }

  /** After a passkey that can't unlock: the content key wrapped by the password, for its proof. */
  key(signed: SignedChallenge) {
    return this.call<{ wrappedKey: string }>('POST', '/api/key', signed);
  }

  logout() {
    return this.call<void>('POST', '/api/logout', {});
  }

  devices() {
    return this.call<DeviceList>('GET', '/api/devices');
  }

  /** wrappedKey: the content key, wrapped with the setup code's secret. */
  addDevice(name: string, wrappedKey: string) {
    // ca: for the setup code (see DeviceCode).
    return this.call<{ device: Device; token: string; ca?: string }>('POST', '/api/devices', {
      name,
      wrappedKey,
    });
  }

  renameDevice(id: string, name: string) {
    return this.call<{ device: Device }>('PATCH', `/api/devices/${encodeURIComponent(id)}`, {
      name,
    });
  }

  removeDevice(id: string) {
    return this.call<void>('DELETE', `/api/devices/${encodeURIComponent(id)}`);
  }

  browsers() {
    return this.call<BrowserList>('GET', '/api/browsers');
  }

  endBrowser(id: string) {
    return this.call<void>('DELETE', `/api/browsers/${encodeURIComponent(id)}`);
  }

  endOtherBrowsers() {
    return this.call<void>('DELETE', '/api/browsers');
  }

  /**
   * This browser stays signed in: it may sign in again by itself, with its own
   * key. publicKey: its public half.
   */
  keepBrowser(publicKey: string) {
    return this.call<void>('POST', '/api/browsers/keep', { publicKey });
  }

  /** The waiting clip. have: the iv of the one shown, not sent again while it's still waiting. */
  async clip(have?: string): Promise<ClipEnvelope | ClipUnchanged | null> {
    const path = have === undefined ? '/api/clip' : `/api/clip?have=${encodeURIComponent(have)}`;
    const answer = await this.call<{ clip?: ClipEnvelope | null } & Partial<ClipUnchanged>>(
      'GET',
      path,
    );
    if (answer.unchanged === true) return { unchanged: true, expiresIn: answer.expiresIn ?? 0 };
    return answer.clip ?? null;
  }

  putClip(clip: SealedClip) {
    return this.call<void>('PUT', '/api/clip', clip);
  }

  clearClip() {
    return this.call<void>('DELETE', '/api/clip');
  }

  changeSecret(signed: SignedChallenge, publicKey: string, wrappedKey: string) {
    return this.call<void>('POST', '/api/secret', { ...signed, publicKey, wrappedKey });
  }

  // Premium with a promo code (docs/protocol.md, Promo codes).

  /** Checks a promo code, without using it. */
  promo(code: string) {
    return this.call<Promo>('POST', '/api/promo', { code });
  }

  /** Gets Premium with a code that covers the whole price. */
  premium(code: string) {
    return this.call<void>('POST', '/api/premium', { code });
  }

  // Cloud accounts (docs/protocol.md, Accounts).

  /**
   * Emails a code to confirm the address (or says it already has an account).
   * The code works only with the attempt in the answer. Asking for a new code
   * sends the attempt it has: the new code joins it, and the earlier ones still work.
   */
  signup(email: string, attempt?: string) {
    return this.call<{ attempt: string }>('POST', '/api/signup', withAttempt(email, attempt));
  }

  signupFinish(email: string, attempt: string, code: string, keys: NewKeys) {
    return this.call<{ wrappedKey: string }>('POST', '/api/signup/finish', {
      email,
      attempt,
      code,
      ...keys,
    });
  }

  /** Emails a code to reset the password, if the address has an account; as signup(). */
  reset(email: string, attempt?: string) {
    return this.call<{ attempt: string }>('POST', '/api/reset', withAttempt(email, attempt));
  }

  resetFinish(email: string, attempt: string, code: string, keys: NewKeys) {
    return this.call<{ wrappedKey: string }>('POST', '/api/reset/finish', {
      email,
      attempt,
      code,
      ...keys,
    });
  }

  changePassword(proof: Proof, keys: NewKeys) {
    return this.call<void>('POST', '/api/account/password', { ...proof, ...keys });
  }
  changeEmail(proof: Proof, email: string) {
    return this.call<{ emailChange: EmailChange }>('POST', '/api/account/email', {
      ...proof,
      email,
    });
  }
  resendEmailChange() {
    return this.call<{ emailChange: EmailChange }>('POST', '/api/account/email/again', {});
  }
  cancelEmailChange() {
    return this.call<void>('DELETE', '/api/account/email');
  }
  /** Tells the server what kind of problem happened (core/reports.ts). */
  report(kind: string) {
    return this.call<void>('POST', '/api/report', { kind });
  }
  /** Turns the account's problem reports on or off, for all its devices. */
  setReports(on: boolean) {
    return this.call<void>('PUT', '/api/account/reports', { on });
  }
  /** The link sent to a new address: works without signing in. */
  confirmEmail(token: string) {
    return this.call<{ email: string }>('POST', '/api/email/confirm', { token });
  }

  deleteAccount(proof: Proof) {
    return this.call<void>('DELETE', '/api/account', proof);
  }

  // Passkeys (docs/protocol.md, Passkeys).

  passkeyLoginStart() {
    return this.call<PasskeyOptions>('POST', '/api/passkey/login/start', {});
  }

  /** browser: what this browser calls itself, if it kept a key for the passkey. */
  passkeyLogin(credential: Record<string, unknown>, browser?: string) {
    return this.call<PasskeyLogin>('POST', '/api/passkey/login', { credential, browser });
  }

  /** Keeps the content key wrapped with the key this browser has for a passkey. */
  passkeyBrowser(credentialId: string, browser: string, wrappedKey: string) {
    return this.call<void>('POST', '/api/passkey/browser', { credentialId, browser, wrappedKey });
  }

  /** Asks for a phone to unlock this browser; the QR code names the request. */
  unlockStart() {
    return this.call<{ id: string; expiresIn: number }>('POST', '/api/unlock', {});
  }

  /** The phone's answer; undefined until there is one. 404: expired; 410: refused. */
  unlockAnswer(id: string) {
    return this.call<{ publicKey: string; wrappedKey: string } | undefined>(
      'GET',
      `/api/unlock/${id}`,
    );
  }

  unlockCancel(id: string) {
    return this.call<void>('DELETE', `/api/unlock/${id}`);
  }

  /** Options for confirming something with one of the account's passkeys. */
  passkeyConfirmStart(purpose: Purpose) {
    return this.call<PasskeyOptions>('POST', '/api/passkey/confirm/start', { purpose });
  }

  passkeys() {
    return this.call<PasskeyList>('GET', '/api/passkeys');
  }

  /** Options for a new passkey, after a fresh proof (the password, or another passkey). */
  addPasskeyStart(proof: Proof) {
    return this.call<PasskeyOptions>('POST', '/api/passkeys/start', proof);
  }

  addPasskey(credential: Record<string, unknown>, wrappedKey?: string) {
    return this.call<{ passkey: Passkey }>('POST', '/api/passkeys', { credential, wrappedKey });
  }

  removePasskey(id: string) {
    return this.call<void>('DELETE', `/api/passkeys/${encodeURIComponent(id)}`);
  }

  private async call<T>(method: string, path: string, body?: unknown): Promise<T> {
    let res: Response;
    try {
      res = await fetch(path, {
        method,
        headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
        body: body === undefined ? undefined : JSON.stringify(body),
        credentials: 'same-origin',
        cache: 'no-store',
      });
    } catch {
      throw new ApiError(0, "Can't reach the server. Check your connection.");
    }
    if (res.status === 204) return undefined as T;
    let data: unknown = null;
    let json = true;
    try {
      data = await res.json();
    } catch {
      json = false; // not JSON, e.g. a proxy's error page
    }
    if (!res.ok) {
      const msg = (data as { error?: string } | null)?.error;
      const suspended =
        res.status === 403 && (data as { suspended?: unknown } | null)?.suspended === true;
      if (suspended) this.onSuspended?.();
      throw new ApiError(
        res.status,
        msg ? sentence(msg) : `The server answered ${res.status}.`,
        suspended,
      );
    }
    // Not the server's answer: a Wi-Fi sign-in page, say.
    if (!json) throw new ApiError(0, "Can't reach the server. Check your connection.");
    return data as T;
  }
}

/** What asks for an email code: the first time without an attempt. */
function withAttempt(email: string, attempt?: string): { email: string; attempt?: string } {
  return attempt === undefined ? { email } : { email, attempt };
}

/** "that secret doesn't match" → "That secret doesn't match." */
function sentence(s: string): string {
  const t = s.charAt(0).toUpperCase() + s.slice(1);
  return /[.!?]$/.test(t) ? t : t + '.';
}
