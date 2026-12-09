import { DialogRef } from '@angular/cdk/dialog';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
} from '@angular/core';
import { Api, ApiError } from '../core/api';
import { toBase64Url } from '../core/bytes';
import { encodeDeviceCode, joinLink } from '../core/device-code';
import { countdown } from '../core/format';
import { newSetupSecret, setupWrapKey, wrapContentKey } from '../core/keys';
import { Session } from '../core/session';
import { DevicesStore } from '../pages/dashboard/devices-store';
import { CodeBox } from '../ui/code-box';
import { Icon } from '../ui/icon';
import { QrCode } from '../ui/qr-code';

type Step = 'name' | 'code' | 'connected' | 'expired';

/**
 * Adds a device: a name, then a QR code (phones) and a code to paste
 * (computers). The code's secret opens the content key for the device, so it's
 * made here and never sent to the server. Watches for the device to connect.
 */
@Component({
  selector: 'ccopy-add-device-dialog',
  imports: [CodeBox, Icon, QrCode],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './add-device-dialog.css',
  templateUrl: './add-device-dialog.html',
})
export class AddDeviceDialog {
  protected readonly ref = inject(DialogRef);
  private readonly api = inject(Api);
  private readonly session = inject(Session);
  private readonly store = inject(DevicesStore);
  private readonly destroyRef = inject(DestroyRef);

  protected readonly step = signal<Step>('name');
  protected readonly name = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly deviceName = signal('');
  protected readonly code = signal('');
  private readonly expires = signal(0);
  private readonly now = signal(Date.now());
  /** Once the device is connected: seconds until this window closes by itself. */
  protected readonly closesIn = signal(5);
  private deviceId = '';

  protected readonly link = computed(() => joinLink(this.code()));
  protected readonly left = computed(() => countdown(this.expires() - this.now()));

  protected async create(event: Event): Promise<void> {
    event.preventDefault();
    const name = this.name().trim();
    if (!name) {
      this.error.set('Give the device a name.');
      return;
    }
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    try {
      const secret = newSetupSecret();
      const wrapped = await wrapContentKey(this.session.contentKey, await setupWrapKey(secret));
      const { device, token, ca } = await this.session.authed(() =>
        this.api.addDevice(name, wrapped),
      );
      this.deviceId = device.id;
      this.deviceName.set(device.name);
      // The code has the server's time: other devices compare it with their own clocks.
      const expires = device.setupExpires ? Date.parse(device.setupExpires) : Date.now() + 600_000;
      // The countdown here is in this computer's time, which may be off.
      this.expires.set(device.setupExpires ? expires - this.store.offset() : expires);
      this.code.set(
        encodeDeviceCode({
          url: location.origin,
          token,
          secret: toBase64Url(secret),
          name: device.name,
          expires,
          ca,
        }),
      );
      this.step.set('code');
      this.watch();
    } catch (e) {
      this.error.set(e instanceof ApiError || e instanceof Error ? e.message : String(e));
    } finally {
      this.busy.set(false);
    }
  }

  /** Counts down on the Done button, then closes the window. */
  private closeSoon(): void {
    const timer = setInterval(() => {
      this.closesIn.update((s) => s - 1);
      if (this.closesIn() <= 0) {
        clearInterval(timer);
        this.ref.close();
      }
    }, 1000);
    this.destroyRef.onDestroy(() => clearInterval(timer));
  }

  /** Every couple of seconds: has it connected, or has the code run out? */
  private watch(): void {
    let checking = false;
    const timer = setInterval(async () => {
      this.now.set(Date.now());
      if (this.step() !== 'code' || checking) return;
      if (this.now() >= this.expires() + 2000) {
        this.step.set('expired');
        return;
      }
      checking = true;
      try {
        const device = (await this.store.load()).find((d) => d.id === this.deviceId);
        if (device && !device.pending) {
          this.step.set('connected');
          this.closeSoon();
        }
        else if (!device && this.now() >= this.expires()) this.step.set('expired');
      } catch {
        // try again next time
      } finally {
        checking = false;
      }
    }, 2000);
    const tick = setInterval(() => this.now.set(Date.now()), 1000);
    this.destroyRef.onDestroy(() => {
      clearInterval(timer);
      clearInterval(tick);
    });
  }
}
