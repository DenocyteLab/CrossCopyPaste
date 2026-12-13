import { Dialog } from '@angular/cdk/dialog';
import { Injector } from '@angular/core';
import { firstValueFrom } from 'rxjs';
import { Session } from '../core/session';
import { dialogOptions } from './options';
import { UnlockDialog } from './unlock-dialog';

/**
 * Asks for the password if the clips are locked (the password was skipped
 * after a passkey). Resolves true once they're unlocked.
 */
export async function unlocked(
  session: Session,
  dialog: Dialog,
  injector: Injector,
): Promise<boolean> {
  if (!session.locked()) return true;
  const ref = dialog.open<boolean>(UnlockDialog, {
    ...dialogOptions,
    injector,
    autoFocus: '#unlock-password', // not Forgot password?, which comes first
    ariaLabelledBy: 'unlock-title',
    ariaDescribedBy: 'unlock-text',
  });
  return (await firstValueFrom(ref.closed, { defaultValue: false })) === true;
}
