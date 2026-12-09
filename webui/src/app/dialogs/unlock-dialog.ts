import { DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { ApiError } from '../core/api';
import { WrongKeyError } from '../core/keys';
import { Session } from '../core/session';
import { cloudError } from '../pages/cloud/errors';
import { PasswordField } from '../pages/cloud/password-field';
import { Icon } from '../ui/icon';

/** The password, to unlock the clips after skipping it. Closes with true once they are. */
@Component({
  selector: 'ccopy-unlock-dialog',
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
    .label-row a {
      font-size: 14px;
      font-weight: 600;
      color: var(--accent-text);
      text-decoration: none;
    }
  `,
  template: `
    <div class="dialog">
      <form (submit)="submit($event)" novalidate>
        <span class="badge"><ccopy-icon name="lock" [size]="24" /></span>
        <h2 id="unlock-title">Unlock your clips</h2>
        <p id="unlock-text" class="muted">
          Enter your password once on this browser.{{
            remember() ? ' Next time, your passkey is enough.' : ''
          }}
        </p>
        <div class="stack">
          <div class="label-row">
            <label for="unlock-password" class="field-label">Password</label>
            <a href="/reset" (click)="forgot($event)">Forgot password?</a>
          </div>
          <ccopy-password-field
            inputId="unlock-password"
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
        <div class="dialog-actions">
          <button type="button" class="btn" (click)="ref.close()">Cancel</button>
          <button type="submit" class="btn btn-primary" [disabled]="busy()">
            {{ busy() ? 'Unlocking…' : 'Unlock' }}
          </button>
        </div>
      </form>
    </div>
  `,
})
export class UnlockDialog {
  protected readonly ref = inject<DialogRef<boolean>>(DialogRef);
  private readonly session = inject(Session);
  protected readonly password = signal('');
  /** Starts as chosen on the sign-in page. */
  protected readonly remember = signal(this.session.stayAfterUnlock);
  protected readonly busy = signal(false);
  protected readonly error = signal('');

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
      this.ref.close(true);
    } catch (e) {
      const wrong = e instanceof WrongKeyError || (e instanceof ApiError && e.status === 401);
      this.error.set(wrong ? 'That isn’t your password.' : cloudError(e));
    } finally {
      this.busy.set(false);
    }
  }

  /** Resetting the password takes being signed out (while the clips are locked, say). */
  protected forgot(event: Event): void {
    event.preventDefault();
    void this.session.signOut('/reset');
  }
}
