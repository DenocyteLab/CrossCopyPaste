import { DIALOG_DATA, DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { Icon } from '../ui/icon';

export interface RevokeDialogData {
  name: string;
  /** Not set up yet: removing it just cancels its setup code. */
  pending: boolean;
  /** Cross Copy Paste Cloud: no secret to change. */
  cloud?: boolean;
}

@Component({
  selector: 'ccopy-revoke-dialog',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .dialog {
      width: 440px;
      gap: 16px;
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
    .text {
      display: flex;
      flex-direction: column;
      gap: 6px;
    }
  `,
  template: `
    <div class="dialog">
      <span class="badge"><ccopy-icon name="ban" [size]="24" /></span>
      <div class="text">
        <h2 id="revoke-title">{{ data.pending ? 'Remove' : 'Revoke' }} {{ data.name }}?</h2>
        <p id="revoke-text" class="muted">
          @if (data.pending) {
            Its setup code stops working and it leaves this list.
          } @else {
            It stops working right away and leaves this list. To use it again, add it as a new device.
          }
        </p>
      </div>
      @if (!data.pending && !data.cloud) {
        <p class="note">
          <span><strong>Lost or stolen?</strong> Change the secret afterwards too. The device still holds the key that decrypts your clips.</span>
        </p>
      }
      <div class="dialog-actions">
        <button type="button" class="btn" (click)="ref.close(false)">Cancel</button>
        <button type="button" class="btn btn-danger" (click)="ref.close(true)">
          {{ data.pending ? 'Remove' : 'Revoke' }}
        </button>
      </div>
    </div>
  `,
})
export class RevokeDialog {
  protected readonly ref = inject<DialogRef<boolean>>(DialogRef);
  protected readonly data = inject<RevokeDialogData>(DIALOG_DATA);
}
