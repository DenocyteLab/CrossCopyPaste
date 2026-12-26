import { Dialog } from '@angular/cdk/dialog';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  Injector,
  computed,
  inject,
  signal,
} from '@angular/core';
import { Api, Device, Via } from '../../core/api';
import {
  DeviceKind,
  ago,
  agoShort,
  appInfo,
  chars,
  duration,
  versionLabel,
  viaLabel,
  when,
} from '../../core/format';
import { poll, ticker } from '../../core/poll';
import { Session } from '../../core/session';
import { AddDeviceDialog } from '../../dialogs/add-device-dialog';
import { ChangeSecretDialog } from '../../dialogs/change-secret-dialog';
import { DeviceLimitDialog } from '../../dialogs/device-limit-dialog';
import { unlocked } from '../../dialogs/open-unlock';
import { openUpgrade } from '../../dialogs/open-upgrade';
import { RevokeDialog, RevokeDialogData } from '../../dialogs/revoke-dialog';
import { dialogOptions } from '../../dialogs/options';
import { Icon } from '../../ui/icon';
import { BrowsersList } from './browsers-list';
import { DevicesStore } from './devices-store';

const ACTIVE_FOR = 5 * 60_000;

interface Row {
  device: Device;
  name: string;
  kind: DeviceKind;
  app: string;
  /** The app's version as it last connected: "v0.5.12". */
  version: string;
  seen: string;
  /** seen, short, beside the name on a phone: "12m ago". */
  seenShort: string;
  when: string;
  action: string;
  actionIcon: 'arrow-up-right' | 'arrow-down-left' | 'x' | null;
  actionLabel: string;
  dot: 'ok' | 'warn' | 'idle';
  pending: boolean;
  /** How it connects (none until it has). */
  via: Via | null;
  viaLabel: string;
}

@Component({
  selector: 'ccopy-devices-card',
  imports: [BrowsersList, Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './devices-card.css',
  templateUrl: './devices-card.html',
})
export class DevicesCard {
  private readonly api = inject(Api);
  protected readonly session = inject(Session);
  private readonly dialog = inject(Dialog);
  // So the dialogs see this dashboard's DevicesStore.
  private readonly injector = inject(Injector);
  protected readonly store = inject(DevicesStore);

  private readonly now = signal(Date.now());
  protected readonly editing = signal<string | null>(null);
  protected readonly draftName = signal('');
  protected readonly menu = signal<string | null>(null);
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  private readonly refresh: () => void;

  /** Cloud: how many devices the plan allows (self-hosted shows just the count). */
  protected readonly limit = computed(() =>
    this.session.cloud ? (this.session.status()?.limits?.devices ?? 0) : 0,
  );
  protected readonly rows = computed<Row[]>(() => {
    const now = this.now() + this.store.offset();
    return this.store.devices().map((d) => {
      const info = appInfo(d.app);
      if (d.pending) {
        const left = d.setupExpires ? Date.parse(d.setupExpires) - now : 0;
        return {
          device: d,
          name: d.name,
          kind: info.kind,
          app: 'Not set up yet',
          version: '',
          seen: 'Waiting for setup',
          seenShort: 'Waiting for setup',
          when: `Code expires in ${duration(left)}`,
          action: '—',
          actionIcon: null,
          actionLabel: '',
          dot: 'warn',
          pending: true,
          via: null,
          viaLabel: '',
        };
      }
      const seen = d.lastSeen ? Date.parse(d.lastSeen) : 0;
      return {
        device: d,
        name: d.name,
        kind: info.kind,
        app: info.label,
        version: versionLabel(info.version),
        seen: seen ? ago(seen, now) : 'Never',
        seenShort: seen ? agoShort(seen, now) : 'Never',
        when: seen ? when(seen, now) : '',
        ...action(d),
        dot: seen && now - seen < ACTIVE_FOR ? 'ok' : 'idle',
        pending: false,
        via: d.via ?? null,
        viaLabel: d.via ? viaLabel(d.via, d.host) : '',
      };
    });
  });

  constructor() {
    const destroyRef = inject(DestroyRef);
    this.refresh = poll(() => this.load(), 5000, destroyRef);
    ticker(15_000, destroyRef, (t) => this.now.set(t));
  }

  private async load(): Promise<void> {
    try {
      await this.store.load();
      this.now.set(Date.now());
      if (!this.busy()) this.error.set('');
    } catch (e) {
      this.error.set(message(e));
    }
  }

  protected toggleMenu(id: string): void {
    this.menu.set(this.menu() === id ? null : id);
  }

  protected startRename(row: Row): void {
    this.menu.set(null);
    this.draftName.set(row.name);
    this.editing.set(row.device.id);
    setTimeout(() => {
      const input = document.getElementById(`rename-${row.device.id}`) as HTMLInputElement | null;
      input?.focus();
      input?.select();
    });
  }

  protected cancelRename(): void {
    const id = this.editing();
    this.editing.set(null);
    this.error.set('');
    if (id) setTimeout(() => document.getElementById(`rename-btn-${id}`)?.focus());
  }

  protected onRenameKey(event: KeyboardEvent): void {
    if (event.key === 'Enter') {
      event.preventDefault();
      void this.saveRename();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      this.cancelRename();
    }
  }

  protected async saveRename(): Promise<void> {
    const id = this.editing();
    if (!id || this.busy()) return;
    const name = this.draftName().trim();
    if (!name || name === this.store.find(id)?.name) {
      this.cancelRename();
      return;
    }
    this.busy.set(true);
    try {
      const { device } = await this.session.authed(() => this.api.renameDevice(id, name));
      this.store.devices.update((list) => list.map((d) => (d.id === id ? device : d)));
      this.editing.set(null);
      this.error.set('');
    } catch (e) {
      this.error.set(message(e));
    } finally {
      this.busy.set(false);
    }
  }

  protected revoke(row: Row): void {
    this.menu.set(null);
    const data: RevokeDialogData = {
      name: row.name,
      pending: row.pending,
      cloud: this.session.cloud,
    };
    const ref = this.dialog.open<boolean>(RevokeDialog, {
      ...dialogOptions,
      injector: this.injector,
      data,
      role: 'alertdialog',
      ariaLabelledBy: 'revoke-title',
      ariaDescribedBy: 'revoke-text',
    });
    ref.closed.subscribe(async (confirmed) => {
      if (!confirmed) return;
      try {
        await this.session.authed(() => this.api.removeDevice(row.device.id));
        this.store.devices.update((list) => list.filter((d) => d.id !== row.device.id));
        this.refresh();
      } catch (e) {
        this.error.set(message(e));
      }
    });
  }

  protected async add(): Promise<void> {
    const limit = this.limit();
    if (limit && this.store.devices().length >= limit) {
      const full = this.dialog.open<'upgrade'>(DeviceLimitDialog, {
        ...dialogOptions,
        injector: this.injector,
        ariaLabelledBy: 'limit-title',
        ariaDescribedBy: 'limit-text',
      });
      full.closed.subscribe((next) => {
        if (next === 'upgrade') openUpgrade(this.dialog, this.injector);
      });
      return;
    }
    // Its setup code opens the key to the clips.
    if (!(await unlocked(this.session, this.dialog, this.injector))) return;
    const ref = this.dialog.open(AddDeviceDialog, {
      ...dialogOptions,
      injector: this.injector,
      autoFocus: '#device-name',
      ariaLabelledBy: 'add-title',
    });
    ref.closed.subscribe(() => this.refresh());
  }

  protected changeSecret(): void {
    const ref = this.dialog.open(ChangeSecretDialog, {
      ...dialogOptions,
      injector: this.injector,
      ariaLabelledBy: 'secret-title',
    });
    ref.closed.subscribe(() => this.refresh());
  }
}

/** What a device did last: an arrow for sent or received, then how much. */
function action(d: Device): Pick<Row, 'action' | 'actionIcon' | 'actionLabel'> {
  const n = chars(d.lastChars ?? 0);
  switch (d.lastAction) {
    case 'sent':
      return { action: n, actionIcon: 'arrow-up-right', actionLabel: 'Sent' };
    case 'received':
      return { action: n, actionIcon: 'arrow-down-left', actionLabel: 'Received' };
    case 'cleared':
      return { action: 'Cleared the clip', actionIcon: 'x', actionLabel: '' };
    default:
      return { action: '—', actionIcon: null, actionLabel: '' };
  }
}

function message(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
