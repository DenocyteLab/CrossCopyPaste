import { DIALOG_DATA, DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { ApiError } from '../core/api';
import { PasskeyCancelled, PasskeyError } from '../core/passkeys';
import { Session } from '../core/session';
import { PasswordField } from '../pages/cloud/password-field';
import { cloudError } from '../pages/cloud/errors';
import { Icon } from '../ui/icon';

/** Deleting a Cloud account, after the password. Closes with true once it's gone. */
@Component({
  selector: 'ccopy-delete-account-dialog',
  imports: [Icon, PasswordField],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .dialog {
      width: 460px;
      gap: 16px;
    }
    form {
      display: contents;
    }
    .badge {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: 48px;
      height: 48px;
      border-radius: 14px;
      background: var(--bad-soft);
      color: var(--bad);
    }
    h2 {
      font-size: 22px;
    }
  `,
  template: `
    <div class="dialog">
      <form (submit)="submit($event)" novalidate>
        <span class="badge"><ccopy-icon name="trash" [size]="24" /></span>
        <h2 id="delete-title">Delete your account?</h2>
        <p id="delete-text" class="muted">
          Your account goes at once, with its devices and passkeys. It can’t be undone.
        </p>
        <div class="stack">
          <div class="label-row">
            @if (usePasskey()) {
              <span class="field-label">Your password</span>
            } @else {
              <label for="delete-password" class="field-label">Your password</label>
            }
            @if (data?.passkeys) {
              <button type="button" class="link-button" (click)="togglePasskey()">
                {{ usePasskey() ? 'Use your password instead' : 'Use a passkey instead' }}
              </button>
            }
          </div>
          @if (usePasskey()) {
            <p class="confirm-passkey">
              <ccopy-icon name="key" [size]="18" />You’ll confirm with a passkey when you delete it.
            </p>
          } @else {
            <ccopy-password-field
              inputId="delete-password"
              [value]="password()"
              (valueChange)="password.set($event); error.set('')"
              autocomplete="current-password"
              [invalid]="!!error()"
            />
          }
          @if (error()) {
            <p class="error" role="alert">
              <ccopy-icon name="alert" [size]="16" /><span>{{ error() }}</span>
            </p>
          }
        </div>
        <div class="dialog-actions">
          <button type="button" class="btn" (click)="ref.close(false)">Cancel</button>
          <button type="submit" class="btn btn-danger" [disabled]="busy()">
            {{ busy() ? 'Deleting…' : 'Delete account' }}
          </button>
        </div>
      </form>
    </div>
  `,
})
export class DeleteAccountDialog {
  protected readonly ref = inject<DialogRef<boolean>>(DialogRef);
  private readonly session = inject(Session);
  protected readonly data = inject<{ passkeys?: boolean } | null>(DIALOG_DATA, { optional: true });
  /** Confirm with a passkey instead of the password. */
  protected readonly usePasskey = signal(false);
  protected readonly password = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    if (!this.usePasskey() && !this.password()) {
      this.error.set('Enter your password.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      await this.session.deleteAccount(this.usePasskey() ? null : this.password());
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
