import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import encodeQR from 'qr';

/** A QR code, drawn as one SVG path. Always dark on white, so every camera can read it. */
@Component({
  selector: 'ccopy-qr-code',
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    :host {
      display: inline-flex;
      padding: 12px;
      border: 1px solid var(--border);
      border-radius: 16px;
      background: #fff;
    }
    svg {
      display: block;
    }
  `,
  template: `
    <svg
      [attr.width]="size()"
      [attr.height]="size()"
      [attr.viewBox]="qr().viewBox"
      shape-rendering="crispEdges"
      role="img"
      [attr.aria-label]="label()"
    >
      <path fill="#231E17" [attr.d]="qr().path" />
    </svg>
  `,
})
export class QrCode {
  readonly text = input.required<string>();
  readonly label = input.required<string>();
  readonly size = input(208);

  protected readonly qr = computed(() => {
    const rows = encodeQR(this.text(), 'raw', { ecc: 'medium', border: 2 });
    let path = '';
    rows.forEach((row, y) => {
      for (let x = 0; x < row.length; x++) {
        if (!row[x]) continue;
        let end = x;
        while (end < row.length && row[end]) end++;
        path += `M${x} ${y}h${end - x}v1h-${end - x}z`;
        x = end;
      }
    });
    return { path, viewBox: `0 0 ${rows[0]?.length ?? 0} ${rows.length}` };
  });
}
