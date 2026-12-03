import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Session } from '../../core/session';
import { HomeButton } from '../../ui/home-button';
import { ThemeToggle } from '../../ui/theme-toggle';

/** An address that isn't a page. */
@Component({
  selector: 'ccopy-not-found',
  imports: [HomeButton, ThemeToggle, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    main {
      align-items: center;
      gap: 14px;
      max-width: 420px;
      text-align: center;
    }
    span {
      margin-top: 8px;
      font-size: 14px;
      font-weight: 600;
    }
    h1 {
      font-size: 28px;
      text-wrap: balance;
    }
    .btn {
      margin-top: 14px;
    }
    .front {
      fill: var(--bg);
      stroke: var(--text-2);
    }
  `,
  template: `
    <div class="center-page">
      @if (session.cloud) {
        <ccopy-home-button class="corner left" />
      }
      <ccopy-theme-toggle class="corner" />
      <main>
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
        </svg>
        <span class="muted">404 · Page not found</span>
        <h1>There’s nothing to paste here</h1>
        <p class="muted">This page doesn’t exist, or it has moved.</p>
        <a class="btn btn-primary btn-lg btn-block" [routerLink]="next.to">{{ next.label }}</a>
      </main>
    </div>
  `,
})
export class NotFound {
  protected readonly session = inject(Session);
  protected readonly next = this.session.signedIn
    ? { to: this.session.home, label: 'Open your clips' }
    : this.session.setUp
      ? { to: '/login', label: 'Sign in' }
      : { to: '/setup', label: 'Set up' };
}
