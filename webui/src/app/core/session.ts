import { Injectable, inject, signal } from '@angular/core';
import { Router } from '@angular/router';
import { Api, ApiError, Kdf, NewKeys, Passkey, PasskeyList, Promo, Proof, Status } from './api';
import { approveLink } from './approve';
import { Bytes, fromBase64Url, toBase64Url } from './bytes';
import {
  Keys,
  deriveKeys,
  newBrowserKey,
  newContentKey,
  newKdf,
  newUnlockKeys,
  passkeyWrapKey,
  passwordUnlock,
  phoneWrapKey,
  Purpose,
  signChallenge,
  unlockNumber,
  unwrapContentKey,
  wrapContentKey,
} from './keys';
import {
  forgetBrowserKey,
  forgetKeys,
  loadBrowserKey,
  loadKeys,
  saveBrowserKey,
  saveKeys,
} from './key-store';
import { createPasskey, signalAccepted, signalUnknown, usePasskey } from './passkeys';

const LOCKED = 'ccopy-locked';

function wait(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(resolve, ms);
    signal.addEventListener('abort', () => {
      clearTimeout(timer);
      reject(signal.reason);
    });
  });
}

/** The passkey whose password was skipped in this tab (its credential ID), if one was. */
function lockedBy(): string | null {
  try {
    return sessionStorage.getItem(LOCKED);
  } catch {
    return null;
  }
}

/**
 * Who's signed in, and the keys that go with it. Being signed in takes both
 * a server session (a cookie) and the keys in this tab: the cookie alone
 * can't decrypt anything. If the keys are remembered but the session is
 * gone (it timed out), this signs in again by itself, unless the browser was
 * signed out elsewhere meanwhile.
 *
 * The content key is random. The server keeps it wrapped with a key from the
 * secret (self-hosted) or the password (Cloud), and hands it back when the
 * browser signs in. A Cloud passkey with PRF wraps it too, so it can unlock
 * on its own; a session started with a passkey has no password key, so it
 * can't sign in again by itself.
 */
@Injectable({ providedIn: 'root' })
export class Session {
  private readonly api = inject(Api);
  private readonly router = inject(Router);

  private keys: Keys | null = null;
  private remembered = false;
  /** Cloud: the signed-in account's address, to sign in again by itself. */
  private email = '';
  private started: Promise<void> | null = null;
  /** Signed in with a passkey that can't unlock: the password still has to. */
  private pendingUnlock: {
    email: string;
    kdf: Kdf;
    wrappedKey: string;
    remember: boolean;
    credentialId: string;
  } | null = null;

  readonly status = signal<Status | null>(null);
  readonly version = signal('');

  /** Signing out in one tab signs out the others, which share its cookie. */
  private readonly tabs =
    typeof BroadcastChannel === 'function' ? new BroadcastChannel('ccopy-session') : null;

  constructor() {
    this.api.onSuspended = () => void this.suspendedNow();
    if (this.tabs)
      this.tabs.onmessage = (e) => {
        if (e.data === 'signed-out') void this.signedOutElsewhere();
      };
  }

  /**
   * Cloud: signed in with a passkey that can't unlock, and the password skipped
   * for now. Devices and the account work; clips don't, until unlock().
   */
  readonly locked = signal(false);

  /** Came from the website's Go Premium (?upgrade=1): the dashboard opens it once. */
  wantsPremium = new URLSearchParams(location.search).has('upgrade');

  /**
   * Loads the server's status and any remembered keys, once. False when the
   * server can't be reached: nothing is guessed then, and the next call tries again.
   */
  ready(): Promise<boolean> {
    const started = (this.started ??= this.start());
    return started.then(
      () => {
        this.offline.set(false);
        return true;
      },
      () => {
        if (this.started === started) this.started = null;
        this.offline.set(true);
        return false;
      },
    );
  }

  /** The last try to load the server's status failed. */
  readonly offline = signal(false);

  get setUp(): boolean {
    return this.status()?.setUp ?? false;
  }

  /** Cross Copy Paste Cloud (accounts), not a self-hosted server. */
  get cloud(): boolean {
    return this.status()?.mode === 'cloud';
  }

  /**
   * How far a clip's time may be from this browser's (ms). On the Cloud clips
   * wait 10 minutes; on a server of your own, a day at most. The rest is for
   * clocks that are off.
   */
  get maxClipAge(): number {
    return (this.cloud ? 30 : 25 * 60) * 60_000;
  }

  /** Where the dashboard is: on the Cloud the website has "/". */
  get home(): string {
    return this.cloud ? '/app' : '/';
  }

  get signedIn(): boolean {
    return (!!this.keys || this.locked()) && (this.status()?.signedIn ?? false);
  }

  /** Cloud: signed in to a suspended account. Only its own page works then. */
  get suspended(): boolean {
    return (this.status()?.signedIn ?? false) && (this.status()?.suspended ?? false);
  }

  /** The server just said the account is suspended: show its page. */
  private async suspendedNow(): Promise<void> {
    this.status.update((s) => (s ? { ...s, suspended: true } : s));
    await this.router.navigateByUrl('/suspended');
  }

  /** The key clips are encrypted with. Only valid while signed in. */
  get contentKey(): CryptoKey {
    if (!this.keys) throw new ApiError(401, 'Sign in first.');
    return this.keys.content;
  }

  async setup(code: string, secret: Bytes): Promise<void> {
    const unlocked = await deriveKeys(secret);
    const content = await newContentKey();
    await this.api.setup(code, unlocked.publicKey, await wrapContentKey(content, unlocked.wrap));
    this.keys = { signing: unlocked.signing, content };
    this.remembered = false;
    await forgetKeys();
    await this.refreshStatus();
  }

  async signIn(secret: Bytes, remember: boolean): Promise<void> {
    const unlocked = await deriveKeys(secret);
    const { wrappedKey } = await this.signInWith(unlocked.signing);
    const keys: Keys = {
      signing: unlocked.signing,
      content: await unwrapContentKey(wrappedKey, unlocked.wrap),
    };
    this.keys = keys;
    this.remembered = remember;
    if (remember) {
      await saveKeys(keys);
      await this.keepBrowser();
    } else await forgetKeys();
    await this.refreshStatus();
  }

  /** The server lets this browser sign in again by itself. Best effort: without it, a person has to. */
  private async keepBrowser(): Promise<void> {
    await this.api.keepBrowser().catch(() => undefined);
  }

  async signOut(): Promise<void> {
    this.forget();
    this.tabs?.postMessage('signed-out');
    await forgetKeys();
    await this.api.logout().catch(() => undefined);
    await this.refreshStatus().catch(() => undefined);
    await this.router.navigateByUrl('/login');
  }

  /**
   * Switches to a new secret, with a new content key. The server wants a
   * fresh signature with the current secret, and removes every device: they
   * only know the old content key.
   */
  async changeSecret(secret: Bytes): Promise<void> {
    const current = this.keys;
    if (!current) throw new ApiError(401, 'Sign in first.');
    const unlocked = await deriveKeys(secret);
    const content = await newContentKey();
    const wrappedKey = await wrapContentKey(content, unlocked.wrap);
    await this.authed(async () => {
      const { challenge } = await this.api.loginStart();
      const signed = {
        challenge,
        signature: await signChallenge(current.signing!, 'change-secret', challenge),
      };
      return this.api.changeSecret(signed, unlocked.publicKey, wrappedKey);
    });
    const keys: Keys = { signing: unlocked.signing, content };
    this.keys = keys;
    if (this.remembered) await saveKeys(keys);
  }

  // ---- Cross Copy Paste Cloud: accounts with an email address and a password ----

  /** Signs in to a Cloud account with its password. */
  async signInCloud(email: string, password: string, remember: boolean): Promise<void> {
    const start = await this.api.loginStart(email);
    const unlocked = await deriveKeys(await passwordUnlock(password, start.kdf));
    const { wrappedKey } = await this.api.login({
      challenge: start.challenge,
      signature: await signChallenge(unlocked.signing, 'login', start.challenge),
    });
    await this.signedInWith(
      { signing: unlocked.signing, content: await unwrapContentKey(wrappedKey, unlocked.wrap) },
      email,
      remember,
    );
  }

  /** Emails a code to confirm the address, for a new account. */
  async startSignUp(email: string): Promise<void> {
    await this.api.signup(email);
  }

  /** Creates the account: new keys from the password, a new content key. */
  async finishSignUp(
    email: string,
    code: string,
    password: string,
    remember: boolean,
  ): Promise<void> {
    const { keys, newKeys } = await this.keysForPassword(password, await newContentKey());
    await this.api.signupFinish(email, code, newKeys);
    await this.signedInWith(keys, email, remember);
  }

  /** Emails a code to reset the password. */
  async startReset(email: string): Promise<void> {
    await this.api.reset(email);
  }

  /** Resets the password with the emailed code: a new content key, so devices sign in again. */
  async finishReset(
    email: string,
    code: string,
    password: string,
    remember: boolean,
  ): Promise<void> {
    const { keys, newKeys } = await this.keysForPassword(password, await newContentKey());
    await this.api.resetFinish(email, code, newKeys);
    await this.signedInWith(keys, email, remember);
  }

  /**
   * Changes the password: the same content key, wrapped again, so devices
   * and passkeys carry on. current is the old password, or null to confirm
   * with a passkey instead.
   */
  async changePassword(current: string | null, next: string): Promise<void> {
    const keys = this.keys;
    if (!keys) throw new ApiError(401, 'Sign in first.');
    const { keys: fresh, newKeys } = await this.keysForPassword(next, keys.content);
    const proof =
      current === null
        ? await this.passkeyProof('change-password')
        : await this.signedByPassword('change-password', current);
    await this.authed(() => this.api.changePassword(proof, newKeys));
    this.keys = fresh;
    if (this.remembered) await saveKeys(fresh, this.email);
    await this.refreshStatus().catch(() => undefined); // when it changed
  }

  /**
   * Starts moving the account to a new address, after checking the password
   * (or, with null, a passkey). A link goes there; nothing changes until it's opened.
   */
  async changeEmail(email: string, password: string | null): Promise<void> {
    const proof =
      password === null
        ? await this.passkeyProof('change-email')
        : await this.signedByPassword('change-email', password);
    await this.authed(() => this.api.changeEmail(proof, email));
    await this.refreshStatus();
  }

  /** Deletes the account, after checking the password (or, with null, a passkey). */
  async deleteAccount(password: string | null): Promise<void> {
    const proof =
      password === null
        ? await this.passkeyProof('delete-account')
        : await this.signedByPassword('delete-account', password);
    await this.authed(() => this.api.deleteAccount(proof));
    this.keys = null;
    this.setLocked(false);
    this.remembered = false;
    this.email = '';
    await forgetKeys();
  }

  // ---- Passkeys (Cloud) ----

  /**
   * Signs in with a passkey. Resolves false if the passkey can't unlock the
   * clips (no PRF): then unlock() takes the password, without signing in
   * again. conditional: offered in the email field's autofill. stay: whether
   * to stay signed in, asked once a passkey has been picked (picked says when).
   */
  async signInWithPasskey(
    stay: () => boolean,
    conditional?: AbortSignal,
    picked?: () => void,
  ): Promise<boolean> {
    const { publicKey } = await this.api.passkeyLoginStart();
    const answer = await usePasskey(publicKey, conditional);
    picked?.();
    const remember = stay();
    const credentialId = answer.credential['id'] as string;
    const browser = await loadBrowserKey(credentialId);
    let login;
    try {
      login = await this.api.passkeyLogin(answer.credential, browser?.id);
    } catch (e) {
      // Removed, or its account deleted: the password manager can hide it.
      if (e instanceof ApiError && e.status === 401)
        signalUnknown(publicKey['rpId'] as string, credentialId);
      throw e;
    }
    if (login.passkeyWrappedKey && answer.prf) {
      try {
        const content = await unwrapContentKey(
          login.passkeyWrappedKey,
          await passkeyWrapKey(answer.prf),
        );
        this.pendingUnlock = null;
        await this.signedInWith({ content }, login.email, remember);
        return true;
      } catch {
        // fall back to the password
      }
    }
    if (login.browserWrappedKey && browser) {
      try {
        const content = await unwrapContentKey(login.browserWrappedKey, browser.key);
        await this.signedInWith({ content }, login.email, remember);
        return true;
      } catch {
        // fall back to the password
      }
    }
    this.keys = null;
    this.setLocked(false);
    this.email = login.email;
    this.pendingUnlock = {
      email: login.email,
      kdf: login.kdf,
      wrappedKey: login.wrappedKey,
      remember,
      credentialId,
    };
    await this.refreshStatus();
    return false;
  }

  /** After a passkey that can't unlock: the address it signed in to. */
  get unlockFor(): string | null {
    return this.pendingUnlock?.email ?? (this.locked() ? this.email : null);
  }

  /** Carries on without the password: the clips stay locked. */
  skipUnlock(): void {
    this.setLocked(true, this.pendingUnlock?.credentialId);
  }

  /** Remembered in this tab, so that reloading the page doesn't sign out. */
  private setLocked(locked: boolean, credentialId = ''): void {
    this.locked.set(locked);
    try {
      if (locked) sessionStorage.setItem(LOCKED, credentialId);
      else sessionStorage.removeItem(LOCKED);
    } catch {
      // storage blocked: just for this page
    }
  }

  /**
   * Unlocks the clips with the password, after a passkey that can't (see
   * signInWithPasskey). With remember, this browser won't ask again: the
   * passkey is enough here from then on.
   */
  async unlock(password: string, remember: boolean): Promise<void> {
    const p = this.pendingUnlock;
    const credentialId = p?.credentialId ?? lockedBy();
    if (p) {
      const unlocked = await deriveKeys(await passwordUnlock(password, p.kdf));
      const content = await unwrapContentKey(p.wrappedKey, unlocked.wrap);
      await this.signedInWith({ signing: unlocked.signing, content }, p.email, remember);
    } else {
      // The page was reloaded since the passkey: sign in with the password.
      if (!this.locked()) throw new ApiError(401, 'Sign in again.');
      await this.signInCloud(this.email, password, remember);
    }
    await this.rememberOrForget(credentialId, remember);
  }

  private async rememberOrForget(credentialId: string | null, remember: boolean): Promise<void> {
    if (!credentialId) return;
    if (remember) await this.rememberBrowser(credentialId);
    else await forgetBrowserKey(credentialId);
  }

  /**
   * Unlocks the clips with a phone on the same account, after a passkey that
   * can't. show gets what the QR code says, and the number to compare; resolves
   * once the phone has sent the content key, locked so that only this browser
   * can open it. Rejects with an ApiError: 404 if nobody did in time, 410 if the
   * phone said no.
   */
  async unlockWithPhone(
    remember: boolean,
    show: (link: string, number: string) => void,
    signal: AbortSignal,
  ): Promise<void> {
    const credentialId = this.pendingUnlock?.credentialId ?? lockedBy();
    const email = this.pendingUnlock?.email ?? this.email;
    const keys = await newUnlockKeys();
    const { id } = await this.api.unlockStart();
    show(approveLink(id, toBase64Url(keys.publicKey)), await unlockNumber(keys.publicKey));
    try {
      for (;;) {
        await wait(2000, signal);
        const answer = await this.api.unlockAnswer(id).catch((e) => {
          if (e instanceof ApiError && e.status === 0) return undefined; // offline: try again
          throw e;
        });
        signal.throwIfAborted();
        if (!answer) continue;
        const key = await phoneWrapKey(
          keys.privateKey,
          keys.publicKey,
          fromBase64Url(answer.publicKey),
        );
        const content = await unwrapContentKey(answer.wrappedKey, key);
        await this.signedInWith({ content }, email, remember);
        await this.rememberOrForget(credentialId, remember);
        return;
      }
    } catch (e) {
      if (signal.aborted) await this.api.unlockCancel(id).catch(() => undefined);
      throw e;
    }
  }

  /**
   * Keeps a key in this browser, and gives the server the content key wrapped
   * with it, to get back when the passkey next signs in here. Neither opens
   * anything alone. Best effort: without it, the password is asked again.
   */
  private async rememberBrowser(credentialId: string): Promise<void> {
    try {
      const id = toBase64Url(crypto.getRandomValues(new Uint8Array(16)));
      const key = await newBrowserKey();
      const wrapped = await wrapContentKey(this.contentKey, key);
      await saveBrowserKey(credentialId, { id, key });
      await this.api.passkeyBrowser(credentialId, id, wrapped);
    } catch {
      await forgetBrowserKey(credentialId);
    }
  }

  /** The account's passkeys; also tells the password manager which still work. */
  async passkeys(): Promise<PasskeyList> {
    const list = await this.authed(() => this.api.passkeys());
    signalAccepted(
      list.rpId,
      list.userId,
      list.passkeys.map((p) => p.credentialId),
    );
    return list;
  }

  /**
   * Makes a passkey and adds it, after checking the password (or, with null,
   * another passkey). With PRF it can unlock, so it wraps the content key too.
   */
  async addPasskey(password: string | null): Promise<Passkey> {
    const content = this.contentKey;
    const proof =
      password === null
        ? await this.passkeyProof('add-passkey')
        : await this.signedByPassword('add-passkey', password);
    const { publicKey } = await this.authed(() => this.api.addPasskeyStart(proof));
    const made = await createPasskey(publicKey);
    const wrapped = made.prf
      ? await wrapContentKey(content, await passkeyWrapKey(made.prf))
      : undefined;
    made.prf?.fill(0);
    return (await this.authed(() => this.api.addPasskey(made.credential, wrapped))).passkey;
  }

  async removePasskey(id: string): Promise<void> {
    await this.authed(() => this.api.removePasskey(id));
  }

  /** A fresh answer from one of the account's passkeys, in place of the password. */
  private async passkeyProof(purpose: Purpose): Promise<Proof> {
    const { publicKey } = await this.authed(() => this.api.passkeyConfirmStart(purpose));
    const answer = await usePasskey(publicKey);
    answer.prf?.fill(0);
    return { passkey: answer.credential };
  }

  /** A fresh challenge signed with the key the password makes (proving it's right). */
  private async signedByPassword(
    purpose: Purpose,
    password: string,
  ): Promise<{ challenge: string; signature: string }> {
    const start = await this.api.loginStart(this.email);
    const unlocked = await deriveKeys(await passwordUnlock(password, start.kdf));
    return {
      challenge: start.challenge,
      signature: await signChallenge(unlocked.signing, purpose, start.challenge),
    };
  }

  /** New keys for a password: its sign-in key, and the content key wrapped with it. */
  private async keysForPassword(
    password: string,
    content: CryptoKey,
  ): Promise<{ keys: Keys; newKeys: NewKeys }> {
    const kdf = newKdf();
    const unlocked = await deriveKeys(await passwordUnlock(password, kdf));
    const wrappedKey = await wrapContentKey(content, unlocked.wrap);
    return {
      keys: { signing: unlocked.signing, content },
      newKeys: { kdf, publicKey: unlocked.publicKey, wrappedKey },
    };
  }

  private async signedInWith(keys: Keys, email: string, remember: boolean): Promise<void> {
    this.keys = keys;
    this.pendingUnlock = null;
    this.setLocked(false);
    this.email = email;
    this.remembered = remember;
    if (remember) {
      await saveKeys(keys, email);
      // After a passkey there's no key to sign in again with.
      if (keys.signing) await this.keepBrowser();
    } else await forgetKeys();
    await this.refreshStatus();
  }

  /** Nothing of the account stays in this tab. */
  private forget(): void {
    this.keys = null;
    this.pendingUnlock = null;
    this.setLocked(false);
    this.remembered = false;
    this.email = '';
  }

  private async signedOutElsewhere(): Promise<void> {
    if (!this.keys && !this.pendingUnlock && !this.locked()) return;
    this.forget();
    this.status.update((s) => (s ? { ...s, signedIn: false } : s));
    await this.router.navigateByUrl('/login');
  }

  /**
   * Runs an API call that needs a session. If the session has gone but the
   * keys are here, signs in again and retries once; otherwise sends the
   * person to the sign-in page.
   */
  async authed<T>(call: () => Promise<T>): Promise<T> {
    try {
      return await call();
    } catch (e) {
      if (!(e instanceof ApiError) || e.status !== 401 || !this.keys) throw this.signedOutIf(e);
    }
    try {
      // After a passkey there's no password key: it has to be asked for again.
      if (!this.keys.signing) throw new Error('no password key');
      // Signed out in another tab that this one didn't hear from.
      if (this.remembered && !(await loadKeys())) throw new Error('signed out');
      await this.signInWith(this.keys.signing, true);
    } catch (e) {
      // Signed out from another browser's list, or the password was changed, or
      // there's no key to sign in again with: nothing to keep. (Not if offline.)
      if (!(e instanceof ApiError) || e.status === 401) await forgetKeys();
      throw this.signedOutIf(new ApiError(401, 'Sign in again.'));
    }
    return await call();
  }

  private signedOutIf(e: unknown): unknown {
    if (e instanceof ApiError && e.status === 401) {
      this.keys = null;
      this.pendingUnlock = null;
      this.setLocked(false);
      this.status.update((s) => (s ? { ...s, signedIn: false } : s));
      void this.router.navigateByUrl('/login');
    }
    return e;
  }

  /** Checks a promo code for Premium, without using it. */
  checkPromo(code: string): Promise<Promo> {
    return this.authed(() => this.api.promo(code));
  }

  /** Gets Premium with a promo code that covers the whole price. */
  async getPremium(code: string): Promise<void> {
    try {
      await this.authed(() => this.api.premium(code));
    } catch (e) {
      // 409: it already has Premium (an answer that got lost, or another tab).
      if (!(e instanceof ApiError && e.status === 409)) throw e;
    }
    await this.refreshStatus();
  }

  /** Signs a fresh challenge; the answer has the wrapped content key. */
  private async signInWith(signing: CryptoKey, again = false): Promise<{ wrappedKey: string }> {
    const { challenge } = await this.api.loginStart(this.cloud ? this.email : undefined);
    return this.api.login(
      { challenge, signature: await signChallenge(signing, 'login', challenge) },
      again,
    );
  }

  /** Loads the server's status again (after a change made elsewhere, say). */
  async refreshStatus(): Promise<void> {
    const s = await this.api.status();
    this.status.set(s);
    this.version.set(s.version);
    if (s.email && s.signedIn && s.email !== this.email) {
      this.email = s.email;
      // The address changed: this browser signs in again by itself with the new one.
      if (this.remembered && this.keys) await saveKeys(this.keys, s.email).catch(() => undefined);
    }
  }

  private async start(): Promise<void> {
    await this.refreshStatus(); // when that fails, ready() says so
    const s = this.status();
    if (!s?.setUp) return;
    const stored = await loadKeys();
    if (!stored) {
      if (s.signedIn && this.cloud && lockedBy() !== null) this.locked.set(true);
      return;
    }
    this.keys = { signing: stored.signing, content: stored.content };
    this.email = stored.email ?? this.email;
    this.remembered = true;
    if (s.signedIn) {
      // The account's address changed since: sign in again by itself with the new one.
      if (s.email && s.email !== this.email) {
        this.email = s.email;
        await saveKeys(this.keys, s.email).catch(() => undefined);
      }
      return;
    }
    try {
      // Signed in with a passkey: that session has ended, so ask for it again.
      if (!stored.signing) throw new ApiError(401, 'Sign in again.');
      await this.signInWith(stored.signing, true);
      await this.refreshStatus();
    } catch (e) {
      // A different secret now, or this browser was signed out elsewhere: forget the old keys.
      if (e instanceof ApiError && e.status === 401) await forgetKeys();
      this.keys = null;
    }
  }
}
