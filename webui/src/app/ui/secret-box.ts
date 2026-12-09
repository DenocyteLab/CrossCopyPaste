import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { CodeBox } from './code-box';
import { Icon } from './icon';

/** Shows a new secret to copy or download, for saving it somewhere safe. */
@Component({
  selector: 'ccopy-secret-box',
  imports: [CodeBox, Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    :host {
      display: flex;
      flex-direction: column;
      align-items: flex-end;
      gap: 10px;
    }
    ccopy-code-box {
      align-self: stretch;
    }
  `,
  template: `
    <ccopy-code-box [text]="secret()" what="secret" [large]="true" />
    <button type="button" class="btn" (click)="download()">
      <ccopy-icon name="download" />
      Download
    </button>
  `,
})
export class SecretBox {
  readonly secret = input.required<string>();

  protected download(): void {
    const text =
      `Cross Copy Paste secret for ${location.host}\n\n${this.secret()}\n\n` +
      'Keep this safe. It signs you in to the web UI and is the key to your clips.\n';
    const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = `cross-copy-paste-secret-${location.hostname}.txt`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
}
