import { Dialog } from '@angular/cdk/dialog';
import { Injector } from '@angular/core';
import { openUpgrade } from './open-upgrade';
import { UpgradeDialog } from './upgrade-dialog';

describe('Go Premium', () => {
  it('opens once, not again on top of itself', () => {
    const openDialogs: { componentInstance: unknown }[] = [];
    let opened = 0;
    const dialog = {
      openDialogs,
      open: () => {
        opened++;
        openDialogs.push({ componentInstance: Object.create(UpgradeDialog.prototype) });
      },
    } as unknown as Dialog;
    const injector = Injector.create({ providers: [] });
    openUpgrade(dialog, injector);
    openUpgrade(dialog, injector);
    expect(opened).toBe(1);
    // Closed, it opens again.
    openDialogs.length = 0;
    openUpgrade(dialog, injector);
    expect(opened).toBe(2);
  });
});
