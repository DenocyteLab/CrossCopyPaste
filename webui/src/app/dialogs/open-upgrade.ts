import { Dialog } from '@angular/cdk/dialog';
import { Injector } from '@angular/core';
import { dialogOptions } from './options';
import { UpgradeDialog } from './upgrade-dialog';

/** Opens Go Premium, unless it's open already. */
export function openUpgrade(dialog: Dialog, injector: Injector): void {
  if (dialog.openDialogs.some((d) => d.componentInstance instanceof UpgradeDialog)) return;
  dialog.open(UpgradeDialog, { ...dialogOptions, injector, ariaLabelledBy: 'upgrade-title' });
}
