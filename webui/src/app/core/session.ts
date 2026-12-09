import { Dialog } from '@angular/cdk/dialog';
import { Injectable, OnDestroy, computed, inject, signal } from '@angular/core';
import { Router } from '@angular/router';
import { Api, ApiError, NewKeys, Passkey, PasskeyList, PROTOCOL, Promo, Proof, Status } from './api';
import { approveLink } from './approve';
import { Bytes, fromBase64Url, toBase64Url } from './bytes';
import {
  Keys,
  deriveKeys,
  newBrowserKey,
  newContentKey,
  newKdf,
  newOwnKey,
  newUnlockKeys,
  passkeyWrapKey,
  passwordUnlock,
  phoneWrapKey,
  publicKeyOf,
  Purpose,
  signChallenge,
  unlockNumber,
  unwrapContentKey,
  WrongKeyError,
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
import { whenLoadFails } from './lazy';
import { createPasskey, signalAccepted, signalUnknown, usePasskey } from './passkeys';

const LOCKED = 'ccopy-locked';
/** With LOCKED: whether "Stay signed in" was ticked, for the password later. */
const LOCKED_STAY = 'ccopy-locked-stay';
/** A sign-out the server didn't hear (offline, say): the cookie works until it does. */
const SIGN_OUT_OWED = 'ccopy-sign-out-owed';
/** Signing in again by itself, in one tab at a time (they share the cookie). */
const SIGN_IN_LOCK = 'ccopy-sign-in';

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

/** Runs fn in one tab at a time, where the browser can say (Web Locks); else just runs it. */
function oneAtATime(name: string, fn: () => Promise<void>): Promise<void> {
  const locks = typeof navigator === 'object' ? navigator.locks : undefined;
  return locks ? locks.request(name, () => fn()) : fn();
}

function sameAddress(a: string | undefined, b: string): boolean {
  return (a ?? '').trim().toLowerCase() === b.trim().toLowerCase();
}

/**
 * What this tab does when another one says something: after "signed-out", it
 * forgets its keys too; after a sign-in ({signedIn: address}) to another
 * account, its keys are for the wrong one, so it starts again (reloads); and
 * so it does after "keys-changed" (a new secret, or a password reset: a new
 * content key). holding: this tab has keys, or is signed in with its clips
 * locked.
 */
export function tabAction(
  message: unknown,
  email: string,
  holding: boolean,
): 'sign-out' | 'reload' | null {
  if (!holding) return null;
  if (message === 'signed-out') return 'sign-out';
  if (message === 'keys-changed') return 'reload';
  const to = (message as { signedIn?: unknown } | null)?.signedIn;
  return typeof to === 'string' && !sameAddress(to, email) ? 'reload' : null;
}

/**
 * Who's signed in, and the keys that go with it. Being signed in takes both
 * a server session (a cookie) and the keys in this tab: the cookie alone
 * can't decrypt anything. If the keys are remembered but the session is
 * gone (it timed out), this signs in again by itself, with a key of the
 * browser's own, unless the browser was signed out elsewhere meanwhile.
 *
 * The content key is random. The server keeps it wrapped with a key from the
 * secret (self-hosted) or the password (Cloud), and hands it back when the
 * browser signs in. A Cloud passkey with PRF wraps it too, so it can unlock
 * on its own; a session started with a passkey has no password key, so it
 * can't sign in again by itself.
 */
@Injectable({ providedIn: 'root' })
export class Session implements OnDestroy {
  private readonly api = inject(Api);
  private readonly router = inject(Router);
  private readonly dialog = inject(Dialog);

  private keys: Keys | null = null;
  /** Staying signed in: this browser's own key pair, also in IndexedDB (key-store.ts). */
  private own: CryptoKeyPair | null = null;
  /** Cloud: the signed-in account's address, to sign in again by itself. */
  private email = '';
  private started: Promise<void> | null = null;
  /** Signed in with a passkey that can't unlock: the password still has to. */
  private pendingUnlock: {
    email: string;
    remember: boolean;
    credentialId: string;
  } | null = null;
  /** Signing in again by itself, if it's under way: the polls share it. */
  private again: Promise<void> | null = null;
  /** No localStorage: whether a sign-out is owed, in this tab only. */
  private owedHere = false;
  private paying: Promise<void> | null = null;
  private payTimer?: ReturnType<typeof setTimeout>;
  private payTries = 0;

  readonly status = signal<Status | null>(null);
  /** The server was updated since this page loaded (refreshStatus). */
  private readonly stale = signal(false);
  /** The server speaks a newer API than this page, or was updated since it loaded. */
  readonly outdated = computed(
    () => this.stale() || (this.status()?.protocol ?? PROTOCOL) > PROTOCOL,
  );
  readonly version = signal('');
  /** The server's version when this page loaded. */
  private loadedVersion: string | null = null;

  /**
   * Signing out in one tab signs out the others, which share its cookie; so
   * does signing in to another account (tabAction).
   */
  private readonly tabs =
    typeof BroadcastChannel === 'function' ? new BroadcastChannel('ccopy-session') : null;

  constructor() {
    this.api.onSuspended = () => void this.suspendedNow();
    whenLoadFails(() => void this.loadFailed());
    if (this.tabs)
      this.tabs.onmessage = (e) => {
        const holding = !!this.keys || !!this.pendingUnlock || this.locked();
        const action = tabAction(e.data, this.email, holding);
        if (action === 'sign-out') void this.signedOutElsewhere();
        else if (action === 'reload') location.reload();
      };
  }

  /** Only in tests: the app's lives as long as the page. */
  ngOnDestroy(): void {
    this.tabs?.close();
    clearTimeout(this.payTimer);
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
   * How far a clip's time may be from this browser's (ms): clips wait a day at
   * most, on the Cloud or a server of your own. The rest is for clocks that
   * are off.
   */
  get maxClipAge(): number {
    return 25 * 60 * 60_000;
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
    await this.payOwedSignOut();
    await this.api.setup(code, unlocked.publicKey, await wrapContentKey(content, unlocked.wrap));
    this.owe(false);
    this.keys = { content };
    this.own = null;
    await forgetKeys();
    await this.refreshStatus();
  }

  async signIn(secret: Bytes, remember: boolean): Promise<void> {
    const unlocked = await deriveKeys(secret);
    await this.payOwedSignOut();
    const { wrappedKey } = await this.signInWith(unlocked.signing);
    this.owe(false);
    const keys: Keys = { content: await unwrapContentKey(wrappedKey, unlocked.wrap) };
    this.keys = keys;
    await this.keep(remember);
    await this.refreshStatus();
  }

  /**
   * With remember, this browser stays signed in: it keeps the content key and
   * a new key pair of its own, and the server gets the public half (best
   * effort: without it, a person has to sign in again). If the browser won't
   * make or store them (site data blocked, some private windows), it stays
   * signed in in this tab only. Without remember, nothing is kept.
   */
  private async keep(remember: boolean): Promise<void> {
    this.own = null;
    let publicKey = '';
    if (remember && this.keys) {
      try {
        const own = await newOwnKey();
        publicKey = await publicKeyOf(own);
        await saveKeys({ content: this.keys.content, own, email: this.email || undefined });
        this.own = own;
      } catch {
        // this tab only
      }
    }
    if (!this.own) {
      await forgetKeys();
      return;
    }
    await this.api.keepBrowser(publicKey).catch(() => undefined);
  }

  /** Keeps what's stored up to date (a new content key, or a new address). */
  private async saveKept(): Promise<void> {
    if (!this.own || !this.keys) return;
    const email = this.email || undefined;
    await saveKeys({ content: this.keys.content, own: this.own, email }).catch(() => undefined);
  }

  /** Signs out, then goes to the sign-in page (or to, like /reset). */
  async signOut(to = '/login'): Promise<void> {
    this.forget();
    this.tabs?.postMessage('signed-out');
    await forgetKeys();
    // Until the server hears it, the cookie still works: it's sent again till then.
    this.owe(true);
    await this.payOwedSignOut();
    await this.refreshStatus().catch(() => undefined);
    await this.router.navigateByUrl(to);
  }

  /** Whether a sign-out is owed: for every tab in localStorage, else for this one. */
  private get owesSignOut(): boolean {
    try {
      return localStorage.getItem(SIGN_OUT_OWED) !== null;
    } catch {
      return this.owedHere;
    }
  }

  /** Whether a sign-out is still owed: not once the server heard it, or after a new sign-in. */
  private owe(owed: boolean): void {
    this.owedHere = owed;
    try {
      if (owed) localStorage.setItem(SIGN_OUT_OWED, '1');
      else localStorage.removeItem(SIGN_OUT_OWED);
    } catch {
      // storage blocked: this tab still sends it again
    }
    clearTimeout(this.payTimer);
    this.payTries = 0;
  }

  /**
   * Sends a sign-out that the server didn't hear, if one is owed; if it still
   * can't, again later (sooner at first). Before a new sign-in too, which would
   * otherwise get a cookie it then ends. Never throws.
   */
  private payOwedSignOut(): Promise<void> {
    if (!this.owesSignOut) return Promise.resolve();
    this.paying ??= this.api
      .logout()
      .then(
        () => this.owe(false),
        () => {
          clearTimeout(this.payTimer);
          const wait = Math.min(60_000, 5000 * 2 ** this.payTries++);
          this.payTimer = setTimeout(() => void this.payOwedSignOut(), wait);
        },
      )
      .finally(() => (this.paying = null));
    return this.paying;
  }

  /**
   * Switches to a new secret, with a new content key. The server wants a
   * fresh signature with the current secret, and removes every device: they
   * only know the old content key.
   */
  async changeSecret(currentSecret: Bytes, secret: Bytes): Promise<void> {
    if (!this.keys) throw new ApiError(401, 'Sign in first.');
    // The proof comes from the secret typed now: a browser that stays signed
    // in keeps a key of its own, never the account's (docs/protocol.md).
    const current = await deriveKeys(currentSecret);
    const unlocked = await deriveKeys(secret);
    const content = await newContentKey();
    const wrappedKey = await wrapContentKey(content, unlocked.wrap);
    await this.authed(async () => {
      const { challenge } = await this.api.loginStart();
      const signed = {
        challenge,
        signature: await signChallenge(current.signing, 'change-secret', challenge),
      };
      return this.api.changeSecret(signed, unlocked.publicKey, wrappedKey);
    });
    this.keys = { content };
    await this.saveKept();
    this.tabs?.postMessage('keys-changed');
  }

  // ---- Cross Copy Paste Cloud: accounts with an email address and a password ----

  /** Signs in to a Cloud account with its password. */
  async signInCloud(email: string, password: string, remember: boolean): Promise<void> {
    await this.payOwedSignOut();
    const start = await this.api.loginStart(email);
    const unlocked = await deriveKeys(await passwordUnlock(password, start.kdf));
    const { wrappedKey } = await this.api.login({
      challenge: start.challenge,
      signature: await signChallenge(unlocked.signing, 'login', start.challenge),
    });
    await this.signedInWith(
      { content: await unwrapContentKey(wrappedKey, unlocked.wrap) },
      email,
      remember,
    );
  }

  /**
   * Emails a code to confirm the address, for a new account. Resolves to the
   * attempt that the code works with (finishSignUp). For a new code, attempt is
   * the one from before: the new code joins it, so the earlier one still works.
   */
  async startSignUp(email: string, attempt?: string): Promise<string> {
    return (await this.api.signup(email, attempt)).attempt;
  }

  /** Creates the account: new keys from the password, a new content key. */
  async finishSignUp(
    email: string,
    attempt: string,
    code: string,
    password: string,
    remember: boolean,
  ): Promise<void> {
    const { keys, newKeys } = await this.keysForPassword(password, await newContentKey());
    await this.payOwedSignOut();
    await this.api.signupFinish(email, attempt, code, newKeys);
    await this.signedInWith(keys, email, remember);
  }

  /** Emails a code to reset the password; resolves to its attempt, as startSignUp. */
  async startReset(email: string, attempt?: string): Promise<string> {
    return (await this.api.reset(email, attempt)).attempt;
  }

  /** Resets the password with the emailed code: a new content key, so devices sign in again. */
  async finishReset(
    email: string,
    attempt: string,
    code: string,
    password: string,
    remember: boolean,
  ): Promise<void> {
    const { keys, newKeys } = await this.keysForPassword(password, await newContentKey());
    await this.payOwedSignOut();
    await this.api.resetFinish(email, attempt, code, newKeys);
    await this.signedInWith(keys, email, remember);
    this.tabs?.postMessage('keys-changed');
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
    // The content key is the same, and so is what this browser keeps.
    this.keys = fresh;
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
    this.own = null;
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
    await this.payOwedSignOut();
    let login;
    try {
      login = await this.api.passkeyLogin(answer.credential, browser?.id);
    } catch (e) {
      // Removed, or its account deleted: the password manager can hide it.
      if (e instanceof ApiError && e.status === 401)
        signalUnknown(publicKey['rpId'] as string, credentialId);
      throw e;
    }
    this.owe(false);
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
    this.pendingUnlock = { email: login.email, remember, credentialId };
    // Keys kept here for another account (from another tab) are no use now.
    const stored = await loadKeys();
    if (stored && !sameAddress(stored.email, login.email)) await forgetKeys();
    this.tabs?.postMessage({ signedIn: login.email });
    await this.refreshStatus();
    return false;
  }

  /** After a passkey that can't unlock: the address it signed in to. */
  get unlockFor(): string | null {
    return this.pendingUnlock?.email ?? (this.locked() ? this.email : null);
  }

  /**
   * After a passkey that can't unlock: whether to stay signed in, as chosen
   * when signing in (or when skipping the password, after a reload).
   */
  get stayAfterUnlock(): boolean {
    if (this.pendingUnlock) return this.pendingUnlock.remember;
    try {
      return sessionStorage.getItem(LOCKED_STAY) !== '0';
    } catch {
      return true;
    }
  }

  /** Carries on without the password: the clips stay locked. stay: "Stay signed in" for later. */
  skipUnlock(stay = this.stayAfterUnlock): void {
    if (this.pendingUnlock) this.pendingUnlock.remember = stay;
    this.setLocked(true, this.pendingUnlock?.credentialId ?? lockedBy() ?? '', stay);
  }

  /** Remembered in this tab, so that reloading the page doesn't sign out. */
  private setLocked(locked: boolean, credentialId = '', stay = true): void {
    this.locked.set(locked);
    try {
      if (locked) {
        sessionStorage.setItem(LOCKED, credentialId);
        sessionStorage.setItem(LOCKED_STAY, stay ? '1' : '0');
      } else {
        sessionStorage.removeItem(LOCKED);
        sessionStorage.removeItem(LOCKED_STAY);
      }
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
      // Signed in already: proving the password gets the content key wrapped with its key.
      const start = await this.api.loginStart(p.email);
      const unlocked = await deriveKeys(await passwordUnlock(password, start.kdf));
      const signed = {
        challenge: start.challenge,
        signature: await signChallenge(unlocked.signing, 'get-key', start.challenge),
      };
      const { wrappedKey } = await this.api.key(signed).catch(async (e: unknown) => {
        if (!(e instanceof ApiError) || e.status !== 401) throw e;
        // A wrong password, or the session ended meanwhile (the page was left
        // open): then it's the sign-in page, not "that isn't your password".
        const signedIn = await this.api.status().then(
          (s) => s.signedIn,
          () => true,
        );
        throw signedIn ? new WrongKeyError() : this.signedOutIf(e);
      });
      const content = await unwrapContentKey(wrappedKey, unlocked.wrap);
      await this.signedInWith({ content }, p.email, remember);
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
      keys: { content },
      newKeys: { kdf, publicKey: unlocked.publicKey, wrappedKey },
    };
  }

  private async signedInWith(keys: Keys, email: string, remember: boolean): Promise<void> {
    this.owe(false);
    this.keys = keys;
    this.pendingUnlock = null;
    this.setLocked(false);
    this.email = email;
    await this.keep(remember);
    // A tab that has another account's keys starts again (tabAction).
    this.tabs?.postMessage({ signedIn: email });
    await this.refreshStatus();
  }

  /** Nothing of the account stays in this tab, nor on screen. */
  private forget(): void {
    this.keys = null;
    this.pendingUnlock = null;
    this.setLocked(false);
    this.own = null;
    this.email = '';
    this.dialog.closeAll();
  }

  private async signedOutElsewhere(): Promise<void> {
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
    // Not staying signed in: nothing to sign in again with.
    if (!this.own) throw this.signedOutIf(new ApiError(401, 'Sign in again.'));
    try {
      // What's stored: the newest key, if another tab signed in since; none if one signed out.
      const stored = await loadKeys();
      if (!stored) throw new Error('signed out');
      this.own = stored.own;
      await this.signInAgain(stored.own.privateKey);
    } catch (e) {
      // Signed out from another browser's list, or not used for 90 days: nothing
      // to keep. (Not if offline.)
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
      this.dialog.closeAll();
      this.status.update((s) => (s ? { ...s, signedIn: false } : s));
      void this.router.navigateByUrl('/login');
    }
    return e;
  }

  /**
   * Signs in again by itself with this browser's own key, once for all the
   * polls that found the session gone; and in one tab at a time, since they
   * share the cookie: if another tab just did it, there's nothing to do.
   */
  private signInAgain(own: CryptoKey): Promise<void> {
    this.again ??= oneAtATime(SIGN_IN_LOCK, async () => {
      if ((await this.api.status()).signedIn) return;
      const { challenge } = await this.api.loginStart(this.cloud ? this.email : undefined);
      const signature = await signChallenge(own, 'again', challenge);
      await this.api.loginAgain({ challenge, signature });
    }).finally(() => (this.again = null));
    return this.again;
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
  private async signInWith(signing: CryptoKey): Promise<{ wrappedKey: string }> {
    const { challenge } = await this.api.loginStart(this.cloud ? this.email : undefined);
    const signature = await signChallenge(signing, 'login', challenge);
    return this.api.login({ challenge, signature });
  }

  /** Loads the server's status again (after a change made elsewhere, say). */
  async refreshStatus(): Promise<void> {
    const s = await this.api.status();
    this.status.set(s);
    this.version.set(s.version);
    this.loadedVersion ??= s.version;
    // The server was updated since this page loaded: the parts it loads on
    // demand are gone, so say so before one is needed.
    if (s.version !== this.loadedVersion) this.stale.set(true);
    if (s.email && s.signedIn && s.email !== this.email) {
      this.email = s.email;
      // The address changed: this browser signs in again by itself with the new one.
      await this.saveKept();
    }
  }

  /**
   * A part of the page that loads on demand couldn't. If the server was
   * updated since this page loaded, that part is gone: the status says so
   * ("out of date"). (If it can't be reached, it's the connection, not the
   * page.)
   */
  private async loadFailed(): Promise<void> {
    await this.refreshStatus().catch(() => undefined);
  }

  private async start(): Promise<void> {
    await this.payOwedSignOut();
    await this.refreshStatus(); // when that fails, ready() says so
    const s = this.status();
    if (!s?.setUp) return;
    const stored = await loadKeys();
    if (!stored) {
      if (s.signedIn && this.cloud && lockedBy() !== null) this.locked.set(true);
      return;
    }
    this.keys = { content: stored.content };
    this.own = stored.own;
    this.email = stored.email ?? this.email;
    if (s.signedIn) {
      // The account's address changed since: sign in again by itself with the new one.
      if (s.email && s.email !== this.email) {
        this.email = s.email;
        await this.saveKept();
      }
      return;
    }
    try {
      await this.signInAgain(stored.own.privateKey);
      await this.refreshStatus();
    } catch (e) {
      // This browser was signed out elsewhere, or not used for 90 days: forget the keys.
      if (e instanceof ApiError && e.status === 401) await forgetKeys();
      this.keys = null;
      this.own = null;
    }
  }
}
