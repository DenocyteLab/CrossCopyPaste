import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  OnDestroy,
  signal,
} from '@angular/core';
import { Router, RouterLink } from '@angular/router';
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

/** A forgotten password: a code by email, then a new password (and so a new content key). */
@Component({
  selector: 'ccopy-cloud-reset',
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
            @if (step() === 'email') {
              <h1>Forgot your password?</h1>
              <p class="muted">Reset it with a code by email</p>
            } @else {
              <h1>Reset your password</h1>
              <p class="muted">Choose a new one</p>
            }
          </div>
        </div>

        <form class="card" (submit)="submit($event)" novalidate>
          @if (step() === 'email') {
            <div class="stack">
              <label for="email" class="field-label">Email</label>
              <div class="input" [class.invalid]="!!error()">
                <input
                  id="email"
                  type="email"
                  autocomplete="username"
                  [value]="email()"
                  (input)="email.set($any($event.target).value); error.set('')"
                  aria-describedby="email-hint reset-error"
                />
              </div>
              <p id="email-hint" class="hint">
                A code to reset your password is sent there, if the address has an account.
              </p>
            </div>
          } @else {
            <p>
              Enter the code sent to <strong>{{ email() }}</strong>, then choose a new password.
            </p>
            <ccopy-code-input [value]="code()" (valueChange)="code.set($event); error.set('')" />
            <div class="stack">
              <label for="password" class="field-label">New password</label>
              <ccopy-password-field
                [value]="password()"
                (valueChange)="password.set($event); error.set('')"
                autocomplete="new-password"
                describedBy="reset-error"
                [invalid]="!!error()"
              />
            </div>
            <ccopy-password-rules [password]="password()" />
            <p class="callout warn">
              <ccopy-icon name="alert" [size]="20" />
              <span
                ><strong>Your devices will need to sign in again.</strong> Only your password opens
                the key to your clips, so a reset makes a new key: every device and passkey is
                signed out. Nothing else is lost.</span
              >
            </p>
          }
          @if (error()) {
            <p id="reset-error" class="error" role="alert">
              <ccopy-icon name="alert" [size]="16" /><span>{{ error() }}</span>
            </p>
          }
          <button type="submit" class="btn btn-primary btn-lg btn-block" [disabled]="busy()">
            @if (step() === 'email') {
              {{ busy() ? 'Sending…' : 'Send code' }}
            } @else {
              {{ busy() ? 'Resetting…' : 'Reset password' }}
            }
          </button>
        </form>

        @if (step() === 'code') {
          <p class="center">
            @if (wait() > 0) {
              No email? Send a new one in {{ waitLabel() }}
            } @else {
              No email?
              <button type="button" class="link-button" (click)="resend()">Send a new one</button>
            }
          </p>
        }
        <p class="center"><a routerLink="/login">Back to sign in</a></p>
      </main>
    </div>
  `,
})
export class CloudReset implements OnDestroy {
  private readonly session = inject(Session);
  private readonly router = inject(Router);

  protected readonly step = signal<'email' | 'code'>('email');
  protected readonly email = signal('');
  protected readonly code = signal('');
  protected readonly password = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly wait = signal(0);
  protected readonly waitLabel = computed(() => countdown(this.wait()));
  private timer: ReturnType<typeof setInterval> | undefined;
  /** What the codes asked for work with (startReset): none until the first is asked for. */
  private attempt: string | undefined;

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    this.error.set('');
    if (this.step() === 'email') {
      if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(this.email().trim())) {
        this.error.set('Enter your email address.');
        return;
      }
      await this.run(async () => {
        this.email.set(this.email().trim());
        this.attempt = await this.session.startReset(this.email());
        this.step.set('code');
        this.startWait();
      });
      return;
    }
    if (!/^\d{6}$/.test(this.code())) {
      this.error.set('Enter the 6 digits from the email.');
      return;
    }
    if (!passwordOk(this.password())) {
      this.error.set('Choose a password that meets all four rules.');
      return;
    }
    await this.run(async () => {
      await this.session.finishReset(
        this.email(),
        this.attempt ?? '',
        this.code(),
        this.password(),
        false,
      );
      await this.router.navigateByUrl(this.session.home);
    });
  }

  protected async resend(): Promise<void> {
    await this.run(async () => {
      this.attempt = await this.session.startReset(this.email(), this.attempt);
      this.startWait();
    });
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
