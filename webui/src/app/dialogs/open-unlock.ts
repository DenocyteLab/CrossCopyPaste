import { Dialog } from '@angular/cdk/dialog';
import { Injector } from '@angular/core';
import { firstValueFrom } from 'rxjs';
import { lazy } from '../core/lazy';
import { Session } from '../core/session';
import { dialogOptions } from './options';

/**
 * Asks for the password if the clips are locked (the password was skipped
 * after a passkey). Resolves true once they're unlocked; the window is only
 * loaded if it's needed.
 */
export async function unlocked(
  session: Session,
  dialog: Dialog,
  injector: Injector,
): Promise<boolean> {
  if (!session.locked()) return true;
  const { UnlockDialog } = await lazy(import('./unlock-dialog'));
  const ref = dialog.open<boolean>(UnlockDialog, {
    ...dialogOptions,
    injector,
    autoFocus: '#unlock-password', // not Forgot password?, which comes first
    ariaLabelledBy: 'unlock-title',
    ariaDescribedBy: 'unlock-text',
  });
  return (await firstValueFrom(ref.closed, { defaultValue: false })) === true;
}
