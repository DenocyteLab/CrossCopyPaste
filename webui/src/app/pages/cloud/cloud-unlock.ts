import { ChangeDetectionStrategy, Component, OnDestroy, inject, signal } from '@angular/core';
import { Router } from '@angular/router';
import { ApiError } from '../../core/api';
import { WrongKeyError } from '../../core/keys';
import { Session } from '../../core/session';
import { HomeButton } from '../../ui/home-button';
import { Icon } from '../../ui/icon';
import { Logo } from '../../ui/logo';
import { QrCode } from '../../ui/qr-code';
import { ThemeToggle } from '../../ui/theme-toggle';
import { cloudError } from './errors';
import { PasswordField } from './password-field';

/**
 * After signing in with a passkey that can't unlock the clips (no PRF): the
 * password, once, on this browser. It's checked here, by unwrapping the
 * content key; the browser is already signed in.
 */
@Component({
  selector: 'ccopy-cloud-unlock',
  imports: [HomeButton, Icon, Logo, QrCode, ThemeToggle, PasswordField],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './auth.css',
  styles: `
    .phone {
      display: flex;
      flex-direction: column;
      align-items: stretch;
      gap: 18px;
    }
    .phone ccopy-qr-code {
      align-self: center;
    }
    ol {
      display: flex;
      flex-direction: column;
      gap: 10px;
      margin: 0;
      padding: 0;
      list-style: none;
    }
    li {
      display: flex;
      gap: 12px;
      align-items: flex-start;
    }
    .num {
      display: inline-flex;
      flex: none;
      align-items: center;
      justify-content: center;
      width: 24px;
      height: 24px;
      border-radius: 50%;
      background: var(--chip);
      color: var(--accent-text);
      font-size: 13px;
      font-weight: 700;
    }
    .number {
      align-self: center;
      margin: 0;
      padding: 6px 24px;
      border: 1px solid var(--border);
      border-radius: 14px;
      background: var(--code);
      font-size: 30px;
      font-weight: 700;
      font-variant-numeric: tabular-nums;
      letter-spacing: 3px;
    }
    .waiting {
      display: flex;
      align-items: center;
      justify-content: center;
      gap: 10px;
      color: var(--accent-text);
      font-size: 14px;
      font-weight: 600;
    }
  `,
  template: `
    <div class="center-page">
      <ccopy-home-button class="corner left" />
      <ccopy-theme-toggle class="corner" />
      <main>
        <div class="title">
          <ccopy-logo [size]="52" />
          <div>
            <h1>{{ phone() ? 'Unlock with your phone' : 'Unlock your clips' }}</h1>
            <p class="muted">{{ email }}</p>
          </div>
        </div>

        @if (phone()) {
          <div class="card phone">
            @if (link()) {
              <ccopy-qr-code [text]="link()" label="QR code to scan with your phone" [size]="196" />
              <ol>
                <li>
                  <span class="num">1</span>
                  <span
                    >Open the camera on a phone that has Cross Copy Paste, scan this code, and open
                    the app.</span
                  >
                </li>
                <li>
                  <span class="num">2</span>
                  <span>Check that your phone shows the same number:</span>
                </li>
              </ol>
              <p class="number">{{ number() }}</p>
              <p class="waiting" role="status">
                <span class="ring" aria-hidden="true"></span>Waiting for your phone…
              </p>
            } @else if (error()) {
              <p class="error" role="alert">
                <ccopy-icon name="alert" [size]="16" /><span>{{ error() }}</span>
              </p>
              <button type="button" class="btn btn-lg btn-block" (click)="startPhone()">
                Show a new code
              </button>
            }
          </div>
          <p class="center">
            <a href="" (click)="usePassword($event)">Use your password instead</a>
          </p>
        } @else {
          <form class="card" (submit)="submit($event)" novalidate>
            <p class="callout">
              <ccopy-icon name="key" [size]="18" />
              <span
                >Your passkey signed you in, but it can’t unlock your clips. Enter your password
                once on this browser.</span
              >
            </p>
            <div class="stack">
              <div class="label-row">
                <label for="password" class="field-label">Password</label>
                <a href="/reset" (click)="forgot($event)">Forgot password?</a>
              </div>
              <ccopy-password-field
                inputId="password"
                [value]="password()"
                (valueChange)="password.set($event); error.set('')"
                autocomplete="current-password"
                [invalid]="!!error()"
                describedBy="unlock-error"
              />
              @if (error()) {
                <p id="unlock-error" class="error" role="alert">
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
              {{ busy() ? 'Unlocking…' : 'Unlock' }}
            </button>
            <button
              type="button"
              class="btn btn-lg btn-block"
              (click)="startPhone()"
              [disabled]="busy()"
            >
              Unlock with your phone
            </button>
            <button type="button" class="btn btn-lg btn-block" (click)="skip()" [disabled]="busy()">
              Skip for now
            </button>
          </form>

          <p class="center"><a href="" (click)="signOut($event)">Sign out</a></p>
        }
        <p class="footnote">
          <ccopy-icon name="lock" [size]="15" /><span
            >Your password never leaves this browser.</span
          >
        </p>
      </main>
    </div>
  `,
})
export class CloudUnlock implements OnDestroy {
  private readonly session = inject(Session);
  private readonly router = inject(Router);

  protected readonly email = this.session.unlockFor ?? '';
  protected readonly password = signal('');
  /** Starts as chosen on the sign-in page. */
  protected readonly remember = signal(this.session.stayAfterUnlock);
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  /** Showing the code for a phone, rather than the password. */
  protected readonly phone = signal(false);
  protected readonly link = signal('');
  /** To compare with the phone's. */
  protected readonly number = signal('');
  private waiting: AbortController | null = null;

  ngOnDestroy(): void {
    this.waiting?.abort();
  }

  /** Shows a code, and waits for a phone to unlock this browser. */
  protected async startPhone(): Promise<void> {
    this.waiting?.abort();
    const waiting = (this.waiting = new AbortController());
    this.phone.set(true);
    this.link.set('');
    this.error.set('');
    try {
      await this.session.unlockWithPhone(
        this.remember(),
        (link, number) => {
          this.number.set(number);
          this.link.set(link);
        },
        waiting.signal,
      );
      await this.router.navigateByUrl(this.session.home);
    } catch (e) {
      if (waiting.signal.aborted) return;
      this.link.set('');
      this.error.set(phoneError(e));
    }
  }

  protected usePassword(event: Event): void {
    event.preventDefault();
    this.waiting?.abort();
    this.phone.set(false);
    this.error.set('');
  }

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    if (!this.password()) {
      this.error.set('Enter your password.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      await this.session.unlock(this.password(), this.remember());
      await this.router.navigateByUrl(this.session.home);
    } catch (e) {
      this.error.set(e instanceof WrongKeyError ? 'That isn’t your password.' : cloudError(e));
    } finally {
      this.busy.set(false);
    }
  }

  /** To the dashboard, with the clips locked. */
  protected async skip(): Promise<void> {
    this.session.skipUnlock(this.remember());
    await this.router.navigateByUrl(this.session.home);
  }

  protected signOut(event: Event): void {
    event.preventDefault();
    void this.session.signOut();
  }

  /** Resetting the password takes being signed out (the clips may be locked otherwise). */
  protected forgot(event: Event): void {
    event.preventDefault();
    void this.session.signOut('/reset');
  }
}

function phoneError(e: unknown): string {
  if (e instanceof ApiError && e.status === 404) return 'The code expired.';
  if (e instanceof ApiError && e.status === 410) return 'Your phone said no.';
  if (e instanceof WrongKeyError) return 'What your phone sent doesn’t open here. Try again.';
  return cloudError(e);
}
