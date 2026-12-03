import { Injectable, inject, signal } from '@angular/core';
import { Api, Device } from '../../core/api';
import { Session } from '../../core/session';

/** The device list, shared by the dashboard's cards. */
@Injectable()
export class DevicesStore {
  private readonly api = inject(Api);
  private readonly session = inject(Session);

  readonly devices = signal<Device[]>([]);
  readonly loaded = signal(false);
  /** Server clock minus this one, in ms. */
  readonly offset = signal(0);

  async load(): Promise<Device[]> {
    const list = await this.session.authed(() => this.api.devices());
    this.offset.set(Date.parse(list.now) - Date.now());
    this.devices.set(list.devices);
    this.loaded.set(true);
    return list.devices;
  }

  find(id: string | undefined): Device | undefined {
    return id ? this.devices().find((d) => d.id === id) : undefined;
  }
}
