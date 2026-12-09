import { ChangeDetectionStrategy, Component, booleanAttribute, input } from '@angular/core';

/**
 * The app's logo with an empty, dashed page in front: nothing to paste here.
 * Crossed out in red: no connection.
 */
@Component({
  selector: 'ccopy-dashed-page',
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    :host {
      display: flex;
    }
    .front {
      fill: var(--bg);
      stroke: var(--text-2);
    }
    .cross {
      fill: none;
      stroke: var(--bad);
    }
  `,
  template: `
    <svg width="104" height="104" viewBox="-16 -16 544 544" aria-hidden="true">
      <path
        fill="#FEA001"
        d="M54.3 102.1L234.7 73.5A64.4 64.4 0 0 1 308.3 127L351.9 401.8A64.4 64.4 0 0 1 298.4 475.4L117.9 504A64.4 64.4 0 0 1 44.3 450.5L0.8 175.7A64.4 64.4 0 0 1 54.3 102.1Z"
      />
      <path
        d="M85.3 271.7L202.2 253.1M99.9 363.9L216.8 345.4"
        fill="none"
        stroke="#383838"
        stroke-linecap="round"
        stroke-width="35.3"
      />
      <path
        class="front"
        d="M261.1 7.5L415.9 23.8L512 142.5L486.2 388.2A64.4 64.4 0 0 1 415.4 445.4L217.2 424.6A64.4 64.4 0 0 1 160 353.9L190.3 64.8A64.4 64.4 0 0 1 261.1 7.5Z"
        stroke-width="16"
        stroke-dasharray="44 36"
        stroke-linecap="round"
      />
      @if (crossed()) {
        <!-- Four arms out from the middle, so the dashes meet there. -->
        <path
          class="cross"
          d="M334 236L410.8 330.8M334 236L239.2 312.8M334 236L257.2 141.2M334 236L428.8 159.2"
          stroke-width="30"
          stroke-dasharray="34 46"
          stroke-linecap="round"
        />
      }
    </svg>
  `,
})
export class DashedPage {
  readonly crossed = input(false, { transform: booleanAttribute });
}
