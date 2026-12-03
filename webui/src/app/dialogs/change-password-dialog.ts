import { DIALOG_DATA, DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { ApiError } from '../core/api';
import { PasskeyCancelled, PasskeyError } from '../core/passkeys';
import { passwordOk } from '../core/password';
import { Session } from '../core/session';
import { PasswordField } from '../pages/cloud/password-field';
import { cloudError } from '../pages/cloud/errors';
import { Icon } from '../ui/icon';
import { PasswordRules } from '../ui/password-rules';

/** A new password for a Cloud account. Devices stay signed in: the content key doesn't change. */
@Component({
  selector: 'ccopy-change-password-dialog',
  imports: [Icon, PasswordField, PasswordRules],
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
          <h2 id="password-title">Change password</h2>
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
          <div class="label-row">
            @if (usePasskey()) {
              <span class="field-label">Current password</span>
            } @else {
              <label for="current" class="field-label">Current password</label>
            }
            @if (data?.passkeys) {
              <button type="button" class="link-button" (click)="togglePasskey()">
                {{ usePasskey() ? 'Use your password instead' : 'Use a passkey instead' }}
              </button>
            }
          </div>
          @if (usePasskey()) {
            <p class="confirm-passkey">
              <ccopy-icon name="key" [size]="18" />You’ll confirm with a passkey when you change it.
            </p>
          } @else {
            <ccopy-password-field
              inputId="current"
              [value]="current()"
              (valueChange)="current.set($event); error.set('')"
              autocomplete="current-password"
            />
          }
        </div>
        <div class="stack">
          <label for="next" class="field-label">New password</label>
          <ccopy-password-field
            inputId="next"
            [value]="next()"
            (valueChange)="next.set($event); error.set('')"
            autocomplete="new-password"
          />
        </div>
        <ccopy-password-rules [password]="next()" />
        <p class="hint">Your devices stay signed in.</p>
        @if (error()) {
          <p class="error" role="alert">
            <ccopy-icon name="alert" [size]="16" /><span>{{ error() }}</span>
          </p>
        }
        <div class="dialog-actions">
          <button type="button" class="btn" (click)="ref.close()">Cancel</button>
          <button type="submit" class="btn btn-primary" [disabled]="busy()">
            @if (usePasskey()) {
              <ccopy-icon name="key" [size]="18" />
            }
            {{ busy() ? 'Changing…' : 'Change password' }}
          </button>
        </div>
      </form>
    </div>
  `,
})
export class ChangePasswordDialog {
  protected readonly ref = inject<DialogRef<boolean>>(DialogRef);
  private readonly session = inject(Session);
  protected readonly data = inject<{ passkeys?: boolean } | null>(DIALOG_DATA, { optional: true });
  /** Confirm with a passkey instead of the current password. */
  protected readonly usePasskey = signal(false);
  protected readonly current = signal('');
  protected readonly next = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    if (!this.usePasskey() && !this.current()) {
      this.error.set('Enter your current password.');
      return;
    }
    if (!passwordOk(this.next())) {
      this.error.set('Choose a new password that meets all four rules.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      await this.session.changePassword(this.usePasskey() ? null : this.current(), this.next());
      this.ref.close(true);
    } catch (e) {
      if (e instanceof PasskeyCancelled) return;
      this.error.set(
        e instanceof ApiError && e.status === 403
          ? 'That isn’t your current password.'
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
