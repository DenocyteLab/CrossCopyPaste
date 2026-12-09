import { DIALOG_DATA, DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { Icon } from '../ui/icon';

export interface RemovePasskeyDialogData {
  name: string;
}

/** Asks before removing a passkey. Closes with true to remove it. */
@Component({
  selector: 'ccopy-remove-passkey-dialog',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .dialog {
      width: 460px;
      gap: 16px;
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
    b {
      color: var(--text);
    }
  `,
  template: `
    <div class="dialog">
      <span class="badge"><ccopy-icon name="key" [size]="24" /></span>
      <h2 id="remove-passkey-title">Remove this passkey?</h2>
      <p id="remove-passkey-text" class="muted">
        You won’t be able to sign in with the passkey in <b>{{ data.name }}</b> any more. Your
        password and your other passkeys still work.
      </p>
      <div class="dialog-actions">
        <button type="button" class="btn" (click)="ref.close(false)">Cancel</button>
        <button type="button" class="btn btn-danger-outline" (click)="ref.close(true)">
          Remove passkey
        </button>
      </div>
    </div>
  `,
})
export class RemovePasskeyDialog {
  protected readonly ref = inject<DialogRef<boolean>>(DialogRef);
  protected readonly data = inject<RemovePasskeyDialogData>(DIALOG_DATA);
}
