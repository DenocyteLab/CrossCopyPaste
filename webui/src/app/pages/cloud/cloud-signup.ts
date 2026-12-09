import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  OnDestroy,
  signal,
} from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { ApiError } from '../../core/api';
import { passwordOk } from '../../core/password';
import { Session } from '../../core/session';
import { CodeInput } from '../../ui/code-input';
import { HomeButton } from '../../ui/home-button';
import { Icon } from '../../ui/icon';
import { Logo } from '../../ui/logo';
import { PasswordRules } from '../../ui/password-rules';
import { ThemeToggle } from '../../ui/theme-toggle';
import { cloudError, countdown } from './errors';
import { PasswordField } from './password-field';

type Step = 'email' | 'code' | 'password';

/** Creating a Cloud account: the address, the code emailed to it, then a password. */
@Component({
  selector: 'ccopy-cloud-signup',
  imports: [
    HomeButton,
    Icon,
    Logo,
    ThemeToggle,
    RouterLink,
    CodeInput,
    PasswordRules,
    PasswordField,
  ],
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
            @switch (step()) {
              @case ('email') {
                <h1>Create your account</h1>
                <p class="muted">Copy on one device, paste on another</p>
              }
              @case ('code') {
                <h1>Check your email</h1>
                <p class="muted">Confirm it’s yours</p>
              }
              @case ('password') {
                <h1>Choose a password</h1>
                <p class="muted">For {{ email() }}</p>
              }
            }
          </div>
        </div>

        <form class="card" (submit)="submit($event)" novalidate>
          <div class="steps" aria-hidden="true">
            <span class="dots">
              @for (i of [1, 2, 3]; track i) {
                <span [class.done]="i < stepNumber()" [class.now]="i === stepNumber()"></span>
              }
            </span>
            Step {{ stepNumber() }} of 3
          </div>

          @switch (step()) {
            @case ('email') {
              <div class="stack">
                <label for="email" class="field-label">Email</label>
                <div class="input" [class.invalid]="!!error()">
                  <input
                    id="email"
                    type="email"
                    autocomplete="email"
                    [value]="email()"
                    (input)="email.set($any($event.target).value); error.set('')"
                    aria-describedby="email-hint signup-error"
                  />
                </div>
                <p id="email-hint" class="hint">A code to confirm it is sent there.</p>
              </div>
            }
            @case ('code') {
              <div class="sent-to">
                <span class="icon-chip"><ccopy-icon name="mail" [size]="22" /></span>
                <p>
                  Enter the 6-digit code sent to <strong>{{ email() }}</strong>.
                </p>
              </div>
              <ccopy-code-input [value]="code()" (valueChange)="code.set($event); error.set('')" />
              <p class="center small">
                It works for 15 minutes. Codes copied from Mail fill in by themselves.
              </p>
            }
            @case ('password') {
              <div class="stack">
                <label for="password" class="field-label">Password</label>
                <ccopy-password-field
                  [value]="password()"
                  (valueChange)="password.set($event); error.set('')"
                  autocomplete="new-password"
                  describedBy="signup-error"
                  [invalid]="!!error()"
                />
              </div>
              <ccopy-password-rules [password]="password()" />
              <p class="callout">
                <ccopy-icon name="key" [size]="20" />
                <span
                  ><strong>Keep it somewhere safe,</strong> like a password manager. Only your
                  password opens the key to your clips, so nobody can recover it. Forget it, and a
                  reset by email makes a new key: your devices sign in again.</span
                >
              </p>
              <label class="checkbox">
                <input
                  type="checkbox"
                  [checked]="remember()"
                  (change)="remember.set($any($event.target).checked)"
                />
                <span>Stay signed in on this browser</span>
              </label>
            }
          }

          @if (error()) {
            <p id="signup-error" class="error" role="alert">
              <ccopy-icon name="alert" [size]="16" /><span>{{ error() }}</span>
            </p>
          }
          <button type="submit" class="btn btn-primary btn-lg btn-block" [disabled]="busy()">
            {{ busy() ? busyLabel() : buttonLabel() }}
          </button>
        </form>

        @switch (step()) {
          @case ('email') {
            <p class="center">Already have an account? <a routerLink="/login">Sign in</a></p>
            <p class="footnote">
              <ccopy-icon name="star" [size]="15" /><span
                >Free for 3 devices. Premium is a one-time payment, never a subscription.</span
              >
            </p>
          }
          @case ('code') {
            <p class="center">
              @if (wait() > 0) {
                No email? Send a new one in {{ waitLabel() }}
              } @else {
                No email?
                <button type="button" class="link-button" (click)="resend()">Send a new one</button>
              }
              ·
              <button type="button" class="link-button" (click)="restart()">
                Use a different address
              </button>
            </p>
            <p class="footnote">
              <ccopy-icon name="mail" [size]="15" /><span>Not there? Check the spam folder.</span>
            </p>
          }
          @case ('password') {
            <p class="footnote">
              <ccopy-icon name="lock" [size]="15" /><span
                >Your password never leaves this browser.</span
              >
            </p>
          }
        }
      </main>
    </div>
  `,
})
export class CloudSignup implements OnDestroy {
  private readonly session = inject(Session);
  private readonly router = inject(Router);

  protected readonly step = signal<Step>('email');
  protected readonly email = signal('');
  protected readonly code = signal('');
  protected readonly password = signal('');
  protected readonly remember = signal(true);
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly wait = signal(0);
  private timer: ReturnType<typeof setInterval> | undefined;
  /** What the codes asked for work with (startSignUp): none until the first is asked for. */
  private attempt: string | undefined;

  protected readonly stepNumber = computed(() => ({ email: 1, code: 2, password: 3 })[this.step()]);
  protected readonly buttonLabel = computed(() =>
    this.step() === 'password' ? 'Create account' : 'Continue',
  );
  protected readonly busyLabel = computed(() =>
    this.step() === 'password'
      ? 'Creating your account…'
      : this.step() === 'email'
        ? 'Sending…'
        : 'Continue',
  );
  protected readonly waitLabel = computed(() => countdown(this.wait()));

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    this.error.set('');
    switch (this.step()) {
      case 'email':
        if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(this.email().trim())) {
          this.error.set('Enter your email address.');
          return;
        }
        await this.run(async () => {
          this.attempt = await this.session.startSignUp(this.email().trim());
          this.email.set(this.email().trim());
          this.step.set('code');
          this.startWait();
        });
        return;
      case 'code':
        if (!/^\d{6}$/.test(this.code())) {
          this.error.set('Enter the 6 digits from the email.');
          return;
        }
        // The code is checked with the password, when the account is made.
        this.step.set('password');
        return;
      case 'password':
        if (!passwordOk(this.password())) {
          this.error.set('Choose a password that meets all four rules.');
          return;
        }
        await this.run(async () => {
          try {
            await this.session.finishSignUp(
              this.email(),
              this.attempt ?? '',
              this.code(),
              this.password(),
              this.remember(),
            );
          } catch (e) {
            // The code is only checked now: if it's wrong (400) or ran out
            // (410), back to it, where a new one can be sent.
            if (e instanceof ApiError && (e.status === 400 || e.status === 410)) {
              this.step.set('code');
              this.code.set('');
            } else if (e instanceof ApiError && e.status === 409) {
              this.step.set('email'); // the address has an account already
            }
            throw e;
          }
          await this.router.navigateByUrl(this.session.home);
        });
        return;
    }
  }

  protected async resend(): Promise<void> {
    await this.run(async () => {
      this.attempt = await this.session.startSignUp(this.email(), this.attempt);
      this.startWait();
    });
  }

  protected restart(): void {
    this.attempt = undefined; // another address starts afresh
    this.step.set('email');
    this.code.set('');
    this.error.set('');
  }

  private async run(work: () => Promise<void>): Promise<void> {
    this.busy.set(true);
    try {
      await work();
    } catch (e) {
      this.error.set(cloudError(e));
    } finally {
      this.busy.set(false);
    }
  }

  private startWait(): void {
    clearInterval(this.timer);
    this.wait.set(60);
    this.timer = setInterval(() => {
      this.wait.update((s) => s - 1);
      if (this.wait() <= 0) clearInterval(this.timer);
    }, 1000);
  }

  ngOnDestroy(): void {
    clearInterval(this.timer);
  }
}
