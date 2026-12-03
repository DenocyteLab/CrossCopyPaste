import { Clipboard } from '@angular/cdk/clipboard';
import { Injectable, inject } from '@angular/core';

/** The system clipboard: the async API, with the CDK's older method as a fallback for copying. */
@Injectable({ providedIn: 'root' })
export class ClipboardService {
  private readonly cdk = inject(Clipboard);

  readonly canPaste = typeof navigator !== 'undefined' && !!navigator.clipboard?.readText;

  async copy(text: string): Promise<boolean> {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      return this.cdk.copy(text);
    }
  }

  /** Reads the clipboard, if the browser allows it (it may ask first). */
  async paste(): Promise<string | null> {
    try {
      return await navigator.clipboard.readText();
    } catch {
      return null;
    }
  }
}
