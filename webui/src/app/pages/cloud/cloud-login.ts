import { ChangeDetectionStrategy, Component, OnDestroy, inject, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import {
  PasskeyCancelled,
  PasskeyError,
  autofillSupported,
  passkeysSupported,
} from '../../core/passkeys';
import { Session } from '../../core/session';
import { HomeButton } from '../../ui/home-button';
import { Icon } from '../../ui/icon';
import { Logo } from '../../ui/logo';
import { ThemeToggle } from '../../ui/theme-toggle';
import { ApiError } from '../../core/api';
import { cloudError } from './errors';

/** Signing in to a Cross Copy Paste Cloud account. */
@Component({
  selector: 'ccopy-cloud-login',
  imports: [HomeButton, Icon, Logo, ThemeToggle, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './auth.css',
  template: `
    <div class="center-page">
      <ccopy-home-button class="corner left" />
      <ccopy-theme-toggle class="corner" />
      <main>
        <div class="title">
          <ccopy-logo [size]="52" />
          <div>
            <h1>Sign in</h1>
            <p class="muted">to Cross Copy Paste</p>
          </div>
        </div>

        <form class="card" (submit)="submit($event)" novalidate>
          <div class="stack">
            <label for="email" class="field-label">Email</label>
            <div class="input">
              <input
                id="email"
                type="email"
                autocomplete="username webauthn"
                [value]="email()"
                (input)="email.set($any($event.target).value); error.set('')"
              />
            </div>
          </div>
          <div class="stack">
            <div class="label-row">
              <label for="password" class="field-label">Password</label>
              <a routerLink="/reset">Forgot password?</a>
            </div>
            <div class="input" [class.invalid]="!!error()">
              <input
                id="password"
                [type]="show() ? 'text' : 'password'"
                autocomplete="current-password"
                [value]="password()"
                (input)="password.set($any($event.target).value)"
                [attr.aria-invalid]="!!error()"
                aria-describedby="login-error"
              />
              <button
                type="button"
                class="btn btn-icon btn-ghost"
                (click)="show.set(!show())"
                [attr.aria-label]="show() ? 'Hide password' : 'Show password'"
              >
                <ccopy-icon [name]="show() ? 'eye-off' : 'eye'" [size]="20" />
              </button>
            </div>
            @if (error()) {
              <p id="login-error" class="error" role="alert">
                <ccopy-icon name="alert" [size]="16" /><span>{{ error() }}</span>
              </p>
            }
          </div>
          <label class="checkbox">
            <input
              type="checkbox"
              [checked]="remember()"
              (change)="remember.set($any($event.target).checked)"
            />
            <span>Stay signed in on this browser</span>
          </label>
          <button type="submit" class="btn btn-primary btn-lg btn-block" [disabled]="busy()">
            {{ busy() === 'password' ? 'Signing in…' : 'Sign in' }}
          </button>
          @if (passkeys) {
            <p class="or">or</p>
            <button
              type="button"
              class="btn btn-lg btn-block"
              (click)="passkey()"
              [disabled]="busy()"
            >
              <ccopy-icon name="key" [size]="20" />{{
                busy() === 'passkey' ? 'Waiting for your passkey…' : 'Sign in with a passkey'
              }}
            </button>
            @if (passkeyError()) {
              <p class="error" role="alert">
                <ccopy-icon name="alert" [size]="16" /><span>{{ passkeyError() }}</span>
              </p>
            }
          }
        </form>

        <p class="center">New here? <a routerLink="/signup">Create an account</a></p>
        <p class="footnote">
          <ccopy-icon name="lock" [size]="15" /><span
            >Your password never leaves this browser.</span
          >
        </p>
        <p class="footnote">Self-hosting? Open your own server’s address instead.</p>
      </main>
    </div>
  `,
})
export class CloudLogin implements OnDestroy {
  private readonly session = inject(Session);
  private readonly router = inject(Router);

  protected readonly email = signal('');
  protected readonly password = signal('');
  protected readonly show = signal(false);
  protected readonly remember = signal(true);
  protected readonly busy = signal<'' | 'password' | 'passkey'>('');
  protected readonly error = signal('');
  protected readonly passkeyError = signal('');
  /** Passkeys are on, and this browser can use them. */
  protected readonly passkeys = (this.session.status()?.passkeys ?? false) && passkeysSupported();
  /** Offers passkeys in the email field's autofill, except while a button is used. */
  private autofill: AbortController | null = null;
  /** When to offer again: a challenge works for three minutes; the page may stay open longer. */
  private offerAt = 0;
  /** Offers in a row that failed before a passkey was picked (no network, say). */
  private failures = 0;
  /** The last offer failed: the email field isn't offering anything. */
  private failed = false;
  private readonly offerAgain = () => {
    if (!this.autofill || document.hidden || !navigator.onLine || Date.now() < this.offerAt) return;
    // Not while the email field may be showing the passkeys: that would close them.
    if (!this.failed && document.activeElement?.id === 'email') return;
    void this.offerAutofill();
  };
  private readonly timer = setInterval(this.offerAgain, 10_000);

  constructor() {
    document.addEventListener('visibilitychange', this.offerAgain);
    if (this.passkeys) void this.offerAutofill();
  }

  ngOnDestroy(): void {
    clearInterval(this.timer);
    document.removeEventListener('visibilitychange', this.offerAgain);
    this.stopOffering();
  }

  private stopOffering(): void {
    this.autofill?.abort();
    this.autofill = null;
  }

  private async offerAutofill(): Promise<void> {
    if (!(await autofillSupported())) return;
    this.stopOffering();
    const mine = (this.autofill = new AbortController());
    this.offerAt = Date.now() + 2 * 60_000;
    this.failed = false;
    let picked = false;
    let again = false;
    try {
      const unlocked = await this.session.signInWithPasskey(
        () => this.remember(),
        mine.signal,
        () => {
          picked = true;
          this.failures = 0;
          this.busy.set('passkey');
        },
      );
      await this.router.navigateByUrl(unlocked ? this.session.home : '/unlock');
    } catch (e) {
      // Another offer, or a button; once a passkey was picked, its answer still counts.
      if (mine.signal.aborted && !picked) return;
      if (!(e instanceof PasskeyCancelled)) {
        this.passkeyError.set(passkeyMessage(e));
        // At once after a passkey was picked; otherwise later and later (the timer).
        if (picked) again = true;
        else {
          this.failed = true;
          this.offerAt = Date.now() + offerDelay(++this.failures);
        }
      }
    } finally {
      if (this.autofill === mine || picked) this.busy.set('');
    }
    if (again) void this.offerAutofill();
  }

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    if (!this.email().trim() || !this.password()) {
      this.error.set('Enter your email and password.');
      return;
    }
    this.busy.set('password');
    this.error.set('');
    this.passkeyError.set('');
    try {
      await this.session.signInCloud(this.email().trim(), this.password(), this.remember());
      this.stopOffering();
      await this.router.navigateByUrl(this.session.home);
    } catch (e) {
      this.error.set(cloudError(e));
    } finally {
      this.busy.set('');
    }
  }

  protected async passkey(): Promise<void> {
    if (this.busy()) return;
    // A browser asks for one passkey at a time: stop offering it in autofill.
    this.stopOffering();
    this.busy.set('passkey');
    this.error.set('');
    this.passkeyError.set('');
    try {
      const unlocked = await this.session.signInWithPasskey(() => this.remember());
      await this.router.navigateByUrl(unlocked ? this.session.home : '/unlock');
      return; // signed in: this page is gone, nothing to offer
    } catch (e) {
      if (!(e instanceof PasskeyCancelled)) this.passkeyError.set(passkeyMessage(e));
    } finally {
      this.busy.set('');
    }
    void this.offerAutofill();
  }
}

/**
 * How long to wait before offering passkeys again (ms), after failures offers
 * in a row that failed before one was picked: longer each time, up to two minutes.
 */
export function offerDelay(failures: number): number {
  return Math.min(2 * 60_000, 5000 * 2 ** Math.max(0, failures - 1));
}

/** What to say when signing in with a passkey fails. */
export function passkeyMessage(e: unknown): string {
  if (e instanceof PasskeyError) return e.message;
  if (e instanceof ApiError && e.status === 401) return e.message;
  return cloudError(e);
}
