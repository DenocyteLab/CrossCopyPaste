import { DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { ApiError } from '../core/api';
import { formatSecret, generateSecret } from '../core/secret';
import { Session } from '../core/session';
import { Icon } from '../ui/icon';
import { SecretBox } from '../ui/secret-box';

type Step = 'confirm' | 'save' | 'done';

/** Makes a new secret. Every device has to be added again afterwards. */
@Component({
  selector: 'ccopy-change-secret-dialog',
  imports: [Icon, SecretBox],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .text {
      display: flex;
      flex-direction: column;
      gap: 6px;
    }
    ul {
      display: flex;
      flex-direction: column;
      gap: 6px;
      margin: 0;
      padding-left: 20px;
      color: var(--text-2);
      font-size: 14px;
    }
    .result {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 10px;
      padding: 8px 12px 16px;
      text-align: center;
    }
    .result strong {
      font-size: 18px;
      font-weight: 600;
    }
    .badge {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: 64px;
      height: 64px;
      border-radius: 50%;
      background: var(--ok-soft);
      color: var(--ok-text);
    }
  `,
  template: `
    <div class="dialog">
      <div class="dialog-head">
        <h2 id="secret-title">{{ step() === 'done' ? 'Secret changed' : 'Change the secret' }}</h2>
        <button type="button" class="btn btn-icon btn-ghost" (click)="ref.close(step() === 'done')" aria-label="Close" [disabled]="busy()">
          <ccopy-icon name="x" [size]="20" />
        </button>
      </div>
      @switch (step()) {
        @case ('confirm') {
          <div class="text">
            <p class="muted">This browser makes a new secret, and the old one stops working. Then:</p>
            <ul>
              <li>every device is removed, and has to be added again;</li>
              <li>other browsers are signed out;</li>
              <li>the current clip is cleared.</li>
            </ul>
          </div>
          <div class="dialog-actions">
            <button type="button" class="btn" (click)="ref.close(false)">Cancel</button>
            <button type="button" class="btn btn-primary" (click)="step.set('save')">Make a new secret</button>
          </div>
        }
        @case ('save') {
          <p class="muted">Save it before you go on: it's the only way to sign in once the old one stops working.</p>
          <ccopy-secret-box [secret]="secret" />
          <label class="checkbox">
            <input type="checkbox" [checked]="saved()" (change)="saved.set($any($event.target).checked)" />
            <span>I've saved my new secret somewhere safe</span>
          </label>
          @if (error()) {
            <p class="error" role="alert"><ccopy-icon name="alert" [size]="16" /> {{ error() }}</p>
          }
          <div class="dialog-actions">
            <button type="button" class="btn" (click)="ref.close(false)" [disabled]="busy()">Cancel</button>
            <button type="button" class="btn btn-danger" [disabled]="!saved() || busy()" (click)="change()">
              {{ busy() ? 'Changing…' : 'Change the secret' }}
            </button>
          </div>
        }
        @case ('done') {
          <div class="result" role="status">
            <span class="badge"><ccopy-icon name="check" [size]="32" [stroke]="2.4" /></span>
            <strong>Your new secret is in use</strong>
            <span class="muted">Now add your devices again.</span>
          </div>
          <div class="dialog-actions">
            <button type="button" class="btn btn-primary" (click)="ref.close(true)">Done</button>
          </div>
        }
      }
    </div>
  `,
})
export class ChangeSecretDialog {
  protected readonly ref = inject<DialogRef<boolean>>(DialogRef);
  private readonly session = inject(Session);

  protected readonly step = signal<Step>('confirm');
  protected readonly saved = signal(false);
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  private readonly secretBytes = generateSecret();
  protected readonly secret = formatSecret(this.secretBytes);

  constructor() {
    this.ref.disableClose = false;
  }

  protected async change(): Promise<void> {
    if (!this.saved() || this.busy()) return;
    this.busy.set(true);
    this.ref.disableClose = true;
    this.error.set('');
    try {
      await this.session.changeSecret(this.secretBytes);
      this.secretBytes.fill(0);
      this.step.set('done');
    } catch (e) {
      this.error.set(
        e instanceof ApiError && e.status === 429
          ? 'Too many tries. Wait a moment and try again.'
          : e instanceof Error
            ? e.message
            : String(e),
      );
    } finally {
      this.busy.set(false);
      this.ref.disableClose = false;
    }
  }
}
