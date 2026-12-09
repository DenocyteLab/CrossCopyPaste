import { DIALOG_DATA, DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { ApiError, Passkey } from '../core/api';
import { PasskeyCancelled, PasskeyError } from '../core/passkeys';
import { Session } from '../core/session';
import { cloudError } from '../pages/cloud/errors';
import { PasswordField } from '../pages/cloud/password-field';
import { Icon } from '../ui/icon';

/**
 * Adding a passkey: the password first (or another passkey), since a passkey
 * can sign in and unlock. Then the browser makes it. Closes with the new
 * passkey, or nothing.
 */
@Component({
  selector: 'ccopy-confirm-passkey-dialog',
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
      background: var(--chip);
      color: var(--accent-text);
    }
    h2 {
      font-size: 22px;
    }
  `,
  template: `
    <div class="dialog">
      <form (submit)="submit($event)" novalidate>
        <span class="badge"><ccopy-icon name="key" [size]="24" /></span>
        <h2 id="confirm-passkey-title">Confirm it’s you</h2>
        <p id="confirm-passkey-text" class="muted">
          A passkey can sign in to your account and unlock your clips, so adding one takes your
          password first.
        </p>
        <div class="stack">
          <div class="label-row">
            @if (usePasskey()) {
              <span class="field-label">Your password</span>
            } @else {
              <label for="confirm-password" class="field-label">Your password</label>
            }
            @if (data?.passkeys) {
              <button type="button" class="link-button" (click)="togglePasskey()">
                {{ usePasskey() ? 'Use your password instead' : 'Use a passkey instead' }}
              </button>
            }
          </div>
          @if (usePasskey()) {
            <p class="confirm-passkey">
              <ccopy-icon name="key" [size]="18" />You’ll confirm with one of your passkeys first.
            </p>
          } @else {
            <ccopy-password-field
              inputId="confirm-password"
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
          <button type="button" class="btn" (click)="ref.close()">Cancel</button>
          <button type="submit" class="btn btn-primary" [disabled]="busy()">
            {{ busy() ? 'Waiting for your passkey…' : 'Continue' }}
          </button>
        </div>
      </form>
    </div>
  `,
})
export class ConfirmPasskeyDialog {
  protected readonly ref = inject<DialogRef<Passkey>>(DialogRef);
  protected readonly data = inject<{ passkeys?: boolean } | null>(DIALOG_DATA, { optional: true });
  private readonly session = inject(Session);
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
      this.ref.close(await this.session.addPasskey(this.usePasskey() ? null : this.password()));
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
