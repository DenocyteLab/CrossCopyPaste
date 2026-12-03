import { DialogRef } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, computed, inject } from '@angular/core';
import { ago, appInfo } from '../core/format';
import { Session } from '../core/session';
import { DevicesStore } from '../pages/dashboard/devices-store';
import { Icon } from '../ui/icon';

/** Every device the plan allows is in use. Closes with 'upgrade' to go Premium. */
@Component({
  selector: 'ccopy-device-limit-dialog',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .dialog {
      width: 480px;
      gap: 18px;
    }
    .dialog-head {
      align-items: center;
    }
    p {
      margin: 0;
      line-height: 1.6;
    }
    .list {
      display: flex;
      flex-direction: column;
      gap: 8px;
      padding: 14px;
    }
    .list div {
      display: flex;
      align-items: center;
      gap: 10px;
      font-size: 14px;
    }
    .list span:first-child,
    .list .when {
      color: var(--text-2);
    }
    .list .name {
      flex: 1;
    }
    .actions {
      display: flex;
      gap: 10px;
    }
    .actions .btn {
      flex: 1;
    }
  `,
  template: `
    <div class="dialog">
      <div class="dialog-head">
        <span class="icon-chip"><ccopy-icon name="devices" [size]="22" /></span>
        <h2 id="limit-title">Room for {{ limit() }} devices</h2>
        <button
          type="button"
          class="btn btn-icon btn-ghost"
          (click)="ref.close()"
          aria-label="Close"
        >
          <ccopy-icon name="x" [size]="20" />
        </button>
      </div>
      @if (free()) {
        <p id="limit-text">
          Your free plan has room for {{ limit() }} devices, and they’re all in use. Remove one you
          don’t use any more, or go Premium for {{ premiumDevices() }}.
        </p>
      } @else {
        <p id="limit-text">
          Your plan has room for {{ limit() }} devices, and they’re all in use. Remove one you don’t
          use any more first.
        </p>
      }
      <div class="list box">
        @for (d of devices(); track d.id) {
          <div>
            <span><ccopy-icon [name]="d.kind" [size]="18" /></span
            ><span class="name">{{ d.name }}</span
            ><span class="when">{{ d.seen }}</span>
          </div>
        }
      </div>
      <div class="actions">
        <button type="button" class="btn btn-lg" (click)="ref.close()">Manage devices</button>
        @if (free()) {
          <button type="button" class="btn btn-primary btn-lg" (click)="ref.close('upgrade')">
            <ccopy-icon name="star" [size]="18" />Go Premium
          </button>
        }
      </div>
    </div>
  `,
})
export class DeviceLimitDialog {
  protected readonly ref = inject<DialogRef<'upgrade'>>(DialogRef);
  private readonly session = inject(Session);
  private readonly store = inject(DevicesStore);

  protected readonly limit = computed(() => this.session.status()?.limits?.devices ?? 0);
  protected readonly free = computed(() => this.session.status()?.plan === 'free');
  protected readonly premiumDevices = computed(() => this.session.status()?.premium?.devices ?? 0);
  protected readonly devices = computed(() =>
    this.store.devices().map((d) => ({
      id: d.id,
      name: d.name,
      kind: appInfo(d.app).kind,
      seen: d.pending
        ? 'Not set up yet'
        : d.lastSeen
          ? ago(Date.parse(d.lastSeen), Date.now())
          : '',
    })),
  );
}
