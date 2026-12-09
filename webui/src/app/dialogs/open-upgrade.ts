import { Dialog } from '@angular/cdk/dialog';
import { Injector } from '@angular/core';
import { lazy } from '../core/lazy';
import { dialogOptions } from './options';

/** Opens Go Premium, which is only loaded then. */
export async function openUpgrade(dialog: Dialog, injector: Injector): Promise<void> {
  const { UpgradeDialog } = await lazy(import('./upgrade-dialog'));
  dialog.open(UpgradeDialog, { ...dialogOptions, injector, ariaLabelledBy: 'upgrade-title' });
}
