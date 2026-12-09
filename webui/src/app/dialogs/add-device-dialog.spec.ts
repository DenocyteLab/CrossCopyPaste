import { DialogRef } from '@angular/cdk/dialog';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Api } from '../core/api';
import { fromBase64Url } from '../core/bytes';
import { newContentKey } from '../core/keys';
import { Session } from '../core/session';
import { DevicesStore } from '../pages/dashboard/devices-store';
import { AddDeviceDialog } from './add-device-dialog';

describe('a new device’s setup code', () => {
  afterEach(() => TestBed.resetTestingModule());

  it('runs out when the server says, even if this computer’s clock is off', async () => {
    const setupExpires = '2026-12-08T12:10:00Z';
    const offset = -15 * 60_000; // this computer is 15 minutes fast
    TestBed.configureTestingModule({
      providers: [
        { provide: DialogRef, useValue: { close: () => undefined } },
        {
          provide: Api,
          useValue: {
            addDevice: async (name: string) => ({
              device: { id: 'd1', name, created: '', pending: true, setupExpires },
              token: 'token',
            }),
          },
        },
        {
          provide: Session,
          useValue: { contentKey: await newContentKey(), authed: <T>(f: () => Promise<T>) => f() },
        },
        { provide: DevicesStore, useValue: { offset: signal(offset), load: async () => [] } },
      ],
    });
    const dialog = TestBed.runInInjectionContext(() => new AddDeviceDialog()) as unknown as {
      name: { set(v: string): void };
      code: () => string;
      expires: () => number;
      create(event: Event): Promise<void>;
    };
    dialog.name.set('Phone');
    await dialog.create(new Event('submit'));

    const json = new TextDecoder().decode(fromBase64Url(dialog.code().slice('ccopy2-'.length)));
    expect(JSON.parse(json).e * 1000).toBe(Date.parse(setupExpires));
    // The countdown here is in this computer's time.
    expect(dialog.expires()).toBe(Date.parse(setupExpires) - offset);
  });
});
