import { ChangeDetectionStrategy, Component, input } from '@angular/core';

export type IconName =
  | 'alert'
  | 'android'
  | 'arrow-down-left'
  | 'arrow-left'
  | 'arrow-right'
  | 'arrow-up-right'
  | 'ban'
  | 'check'
  | 'chevron-down'
  | 'clipboard'
  | 'clock'
  | 'copy'
  | 'desktop'
  | 'devices'
  | 'download'
  | 'external'
  | 'eye'
  | 'eye-off'
  | 'globe'
  | 'home'
  | 'inbox'
  | 'iphone'
  | 'key'
  | 'laptop'
  | 'lock'
  | 'logout'
  | 'mail'
  | 'moon'
  | 'more'
  | 'pencil'
  | 'phone'
  | 'plus'
  | 'send'
  | 'star'
  | 'sun'
  | 'terminal'
  | 'tag'
  | 'trash'
  | 'user'
  | 'wifi'
  | 'words'
  | 'x';

/** Stroke icons, drawn inline so they take the text colour. Decorative: label the button instead. */
@Component({
  selector: 'ccopy-icon',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { 'aria-hidden': 'true' },
  // A block SVG has no baseline gap under it, so it sits in the middle of buttons and rows.
  styles: ':host { display: inline-flex; flex: none; } svg { display: block; }',
  template: `
    <svg
      [attr.width]="size()"
      [attr.height]="size()"
      viewBox="0 0 24 24"
      [attr.fill]="name() === 'more' ? 'currentColor' : 'none'"
      stroke="currentColor"
      [attr.stroke-width]="stroke()"
      stroke-linecap="round"
      stroke-linejoin="round"
    >
      @switch (name()) {
        @case ('alert') {
          <circle cx="12" cy="12" r="9" />
          <path d="M12 7v6M12 16.5h.01" />
        }
        @case ('arrow-down-left') {
          <path d="M17 7L7 17" />
          <path d="M16 17H7V8" />
        }
        @case ('arrow-up-right') {
          <path d="M7 17L17 7" />
          <path d="M8 7h9v9" />
        }
        @case ('arrow-left') {
          <path d="M19 12H5" />
          <path d="M11 18l-6-6 6-6" />
        }
        @case ('arrow-right') {
          <path d="M5 12h14" />
          <path d="M13 6l6 6-6 6" />
        }
        @case ('ban') {
          <circle cx="12" cy="12" r="9" />
          <path d="M5.6 5.6l12.8 12.8" />
        }
        @case ('check') {
          <path d="M5 12l5 5L20 7" />
        }
        @case ('chevron-down') {
          <path d="M6 9l6 6 6-6" />
        }
        @case ('devices') {
          <rect x="2" y="4" width="14" height="10" rx="2" />
          <rect x="17" y="8" width="5" height="12" rx="1" />
          <path d="M6 18h6" />
        }
        @case ('key') {
          <circle cx="8" cy="15" r="4" />
          <path d="M11 12l9-9M17 6l3 3" />
        }
        @case ('mail') {
          <rect x="3" y="5" width="18" height="14" rx="2" />
          <path d="M3 7l9 6 9-6" />
        }
        @case ('star') {
          <path d="M12 3l2.7 5.6 6.1.9-4.4 4.3 1 6.1L12 17l-5.4 2.9 1-6.1-4.4-4.3 6.1-.9z" />
        }
        @case ('tag') {
          <path d="M20.6 13.4l-7.2 7.2a2 2 0 0 1-2.8 0L3 13V3h10l7.6 7.6a2 2 0 0 1 0 2.8z" />
          <path d="M7.5 7.5h.01" />
        }
        @case ('trash') {
          <path d="M4 7h16M10 11v6M14 11v6M6 7l1 13a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-13M9 7V4h6v3" />
        }
        @case ('words') {
          <path d="M4 6h16M4 10h16M4 14h10M4 18h7" />
        }
        @case ('clipboard') {
          <rect x="6" y="4" width="12" height="17" rx="2" />
          <path d="M9 4V3h6v1" />
          <path d="M9 11h6M9 15h4" />
        }
        @case ('clock') {
          <circle cx="12" cy="12" r="9" />
          <path d="M12 7v5l3 2" />
        }
        @case ('copy') {
          <rect x="9" y="9" width="11" height="11" rx="2" />
          <path d="M5 15V6a2 2 0 0 1 2-2h8" />
        }
        @case ('desktop') {
          <rect x="2" y="4" width="20" height="13" rx="2" />
          <path d="M8 21h8M12 17v4" />
        }
        @case ('download') {
          <path d="M12 3v12" />
          <path d="M7 10l5 5 5-5" />
          <path d="M5 21h14" />
        }
        @case ('external') {
          <path d="M7 17L17 7" />
          <path d="M8 7h9v9" />
        }
        @case ('eye') {
          <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z" />
          <circle cx="12" cy="12" r="3" />
        }
        @case ('eye-off') {
          <path d="M3 3l18 18" />
          <path d="M10.6 5.1A10.6 10.6 0 0 1 12 5c6.5 0 10 7 10 7a17 17 0 0 1-3.2 4.1" />
          <path d="M6.6 6.6C3.9 8.4 2 12 2 12s3.5 7 10 7c1.9 0 3.6-.6 5-1.5" />
          <path d="M9.9 9.9a3 3 0 0 0 4.2 4.2" />
        }
        @case ('inbox') {
          <path d="M22 12h-6l-2 3h-4l-2-3H2" />
          <path
            d="M5.5 5.1L2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.5-6.9A2 2 0 0 0 16.7 4H7.3a2 2 0 0 0-1.8 1.1z"
          />
        }
        @case ('laptop') {
          <rect x="4" y="5" width="16" height="11" rx="1.5" />
          <path d="M2 19h20" />
        }
        @case ('lock') {
          <rect x="5" y="11" width="14" height="10" rx="2" />
          <path d="M8 11V7a4 4 0 0 1 8 0v4" />
        }
        @case ('logout') {
          <path d="M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3" />
          <path d="M10 17l-5-5 5-5" />
          <path d="M5 12h11" />
        }
        @case ('moon') {
          <path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8z" />
        }
        @case ('more') {
          <circle cx="5" cy="12" r="1.8" stroke="none" />
          <circle cx="12" cy="12" r="1.8" stroke="none" />
          <circle cx="19" cy="12" r="1.8" stroke="none" />
        }
        @case ('pencil') {
          <path d="M12 20h9" />
          <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4 12.5-12.5z" />
        }
        @case ('iphone') {
          <rect x="6" y="2" width="12" height="20" rx="3" />
          <rect x="9.5" y="4.6" width="5" height="2" rx="1" fill="currentColor" stroke="none" />
        }
        @case ('android') {
          <rect x="5.5" y="2" width="12" height="20" rx="2.4" />
          <circle cx="11.5" cy="5.7" r="1.15" fill="currentColor" stroke="none" />
          <path d="M18.9 8.6v2.6" stroke-width="1.3" />
        }
        @case ('phone') {
          <rect x="7" y="2" width="10" height="20" rx="2" />
          <path d="M11 18h2" />
        }
        @case ('plus') {
          <path d="M12 5v14M5 12h14" />
        }
        @case ('send') {
          <path d="M22 2L11 13" />
          <path d="M22 2l-7 20-4-9-9-4 20-7z" />
        }
        @case ('sun') {
          <circle cx="12" cy="12" r="4" />
          <path
            d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"
          />
        }
        @case ('terminal') {
          <rect x="3" y="4" width="18" height="16" rx="2" />
          <path d="M7 9l3 3-3 3M13 15h4" />
        }
        @case ('home') {
          <path d="M3.5 10.6 12 3.5l8.5 7.1V19a1.5 1.5 0 0 1-1.5 1.5H5A1.5 1.5 0 0 1 3.5 19z" />
          <path d="M9.5 20.5V14h5v6.5" />
        }
        @case ('globe') {
          <circle cx="12" cy="12" r="9" />
          <path d="M3 12h18" />
          <path d="M12 3a14 14 0 0 1 3.6 9A14 14 0 0 1 12 21a14 14 0 0 1-3.6-9A14 14 0 0 1 12 3z" />
        }
        @case ('user') {
          <circle cx="12" cy="8" r="4" />
          <path d="M4 21a8 8 0 0 1 16 0" />
        }
        @case ('wifi') {
          <path d="M3 9.2a12.73 12.73 0 0 1 18 0" />
          <path d="M6.5 12.7a7.78 7.78 0 0 1 11 0" />
          <path d="M12 18.2h.01" />
        }
        @case ('x') {
          <path d="M6 6l12 12M18 6L6 18" />
        }
      }
    </svg>
  `,
})
export class Icon {
  readonly name = input.required<IconName>();
  readonly size = input(18);
  readonly stroke = input(2);
}
