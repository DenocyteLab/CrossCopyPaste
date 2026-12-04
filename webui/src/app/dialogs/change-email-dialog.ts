import { DIALOG_DATA, DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { ApiError } from '../core/api';
import { PasskeyCancelled, PasskeyError } from '../core/passkeys';
import { Session } from '../core/session';
import { PasswordField } from '../pages/cloud/password-field';
import { cloudError } from '../pages/cloud/errors';
import { Icon } from '../ui/icon';

/**
 * Moving a Cloud account to a new address: a link goes there, after the
 * password. Closes with true once it's sent.
 */
@Component({
  selector: 'ccopy-change-email-dialog',
  imports: [Icon, PasswordField],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .dialog {
      width: 480px;
      gap: 18px;
    }
    form {
      display: contents;
    }
  `,
  template: `
    <div class="dialog">
      <form (submit)="submit($event)" novalidate>
        <div class="dialog-head">
          <h2 id="email-title">Change your email</h2>
          <button
            type="button"
            class="btn btn-icon btn-ghost"
            (click)="ref.close()"
            aria-label="Close"
          >
            <ccopy-icon name="x" [size]="20" />
          </button>
        </div>
        <div class="stack">
          <label for="new-email" class="field-label">New email</label>
          <input
            id="new-email"
            class="field"
            type="email"
            autocomplete="email"
            [value]="email()"
            (input)="email.set($any($event.target).value); error.set('')"
          />
        </div>
        <div class="stack">
          <div class="label-row">
            @if (usePasskey()) {
              <span class="field-label">Your password</span>
            } @else {
              <label for="email-password" class="field-label">Your password</label>
            }
            @if (data?.passkeys) {
              <button type="button" class="link-button" (click)="togglePasskey()">
                {{ usePasskey() ? 'Use your password instead' : 'Use a passkey instead' }}
              </button>
            }
          </div>
          @if (usePasskey()) {
            <p class="confirm-passkey">
              <ccopy-icon name="key" [size]="18" />You’ll confirm with a passkey when you send it.
            </p>
          } @else {
            <ccopy-password-field
              inputId="email-password"
              [value]="password()"
              (valueChange)="password.set($event); error.set('')"
              autocomplete="current-password"
            />
            <p class="hint">To check it’s you.</p>
          }
        </div>
        <p class="muted">
          We’ll send a link to the new address. Your email changes when you open it. We’ll also tell
          your old address. You can change it once a month.
        </p>
        @if (error()) {
          <p class="error" role="alert">
            <ccopy-icon name="alert" [size]="16" /><span>{{ error() }}</span>
          </p>
        }
        <div class="dialog-actions">
          <button type="button" class="btn" (click)="ref.close()">Cancel</button>
          <button type="submit" class="btn btn-primary" [disabled]="busy()">
            <ccopy-icon [name]="usePasskey() ? 'key' : 'mail'" [size]="18" />
            {{ busy() ? 'Sending…' : 'Send the link' }}
          </button>
        </div>
      </form>
    </div>
  `,
})
export class ChangeEmailDialog {
  protected readonly ref = inject<DialogRef<boolean>>(DialogRef);
  private readonly session = inject(Session);
  protected readonly data = inject<{ passkeys?: boolean } | null>(DIALOG_DATA, { optional: true });
  /** Confirm with a passkey instead of the password. */
  protected readonly usePasskey = signal(false);
  protected readonly email = signal('');
  protected readonly password = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    const email = this.email().trim();
    if (!email.includes('@')) {
      this.error.set('Enter the new email address.');
      return;
    }
    if (!this.usePasskey() && !this.password()) {
      this.error.set('Enter your password.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      await this.session.changeEmail(email, this.usePasskey() ? null : this.password());
      this.ref.close(true);
    } catch (e) {
      if (e instanceof PasskeyCancelled) return;
      this.error.set(
        e instanceof ApiError && e.status === 403
          ? 'That isn’t your password.'
          : e instanceof PasskeyError
            ? e.message
            : cloudError(e),
      );
    } finally {
      this.busy.set(false);
    }
  }

  protected togglePasskey(): void {
    this.usePasskey.set(!this.usePasskey());
    this.error.set('');
  }
}
