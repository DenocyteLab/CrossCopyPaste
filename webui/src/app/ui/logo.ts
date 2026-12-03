import { ChangeDetectionStrategy, Component, input } from '@angular/core';

/** The app icon (assets/icon-512.png) on its 512-unit grid. */
@Component({
  selector: 'ccopy-logo',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { 'aria-hidden': 'true' },
  // A block SVG has no baseline gap under it, so it sits in the middle of buttons and rows.
  styles: ':host { display: inline-flex; flex: none; } svg { display: block; }',
  template: `
    <svg [attr.width]="size()" [attr.height]="size()" viewBox="0 0 512 512">
      <path
        fill="#FEA001"
        d="M54.3 102.1L234.7 73.5A64.4 64.4 0 0 1 308.3 127L351.9 401.8A64.4 64.4 0 0 1 298.4 475.4L117.9 504A64.4 64.4 0 0 1 44.3 450.5L0.8 175.7A64.4 64.4 0 0 1 54.3 102.1Z"
      />
      <path
        d="M85.3 271.7L202.2 253.1"
        fill="none"
        stroke="#383838"
        stroke-linecap="round"
        stroke-width="35.3"
      />
      <path
        d="M99.9 363.9L216.8 345.4"
        fill="none"
        stroke="#383838"
        stroke-linecap="round"
        stroke-width="35.3"
      />
      <path
        fill="#FEE27B"
        d="M261.1 7.5L415.9 23.8L512 142.5L486.2 388.2A64.4 64.4 0 0 1 415.4 445.4L217.2 424.6A64.4 64.4 0 0 1 160 353.9L190.3 64.8A64.4 64.4 0 0 1 261.1 7.5Z"
      />
      <path fill="#FEA001" d="M415.9 23.8L512 142.5L449.7 135.9A45.3 45.3 0 0 1 409.4 86.1Z" />
      <path
        d="M248.1 210.8L427.7 229.6"
        fill="none"
        stroke="#383838"
        stroke-linecap="round"
        stroke-width="35.3"
      />
      <path
        d="M238.3 303.7L353.9 315.8"
        fill="none"
        stroke="#383838"
        stroke-linecap="round"
        stroke-width="35.3"
      />
    </svg>
  `,
})
export class Logo {
  readonly size = input(36);
}
