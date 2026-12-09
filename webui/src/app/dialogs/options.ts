import { DialogConfig } from '@angular/cdk/dialog';

/** Shared look and behaviour for the CDK dialogs (styles.css has the classes). */
export const dialogOptions: Pick<DialogConfig, 'panelClass' | 'backdropClass' | 'autoFocus' | 'restoreFocus' | 'maxWidth'> = {
  panelClass: 'ccopy-dialog-panel',
  backdropClass: 'ccopy-backdrop',
  autoFocus: 'first-tabbable',
  restoreFocus: true,
  maxWidth: 'calc(100vw - 24px)',
};
