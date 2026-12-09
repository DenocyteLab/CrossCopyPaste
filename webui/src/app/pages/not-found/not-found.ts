import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Session } from '../../core/session';
import { DashedPage } from '../../ui/dashed-page';
import { HomeButton } from '../../ui/home-button';
import { ThemeToggle } from '../../ui/theme-toggle';

/** An address that isn't a page. */
@Component({
  selector: 'ccopy-not-found',
  imports: [DashedPage, HomeButton, ThemeToggle, RouterLink],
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
  `,
  template: `
    <div class="center-page">
      @if (session.cloud) {
        <ccopy-home-button class="corner left" />
      }
      <ccopy-theme-toggle class="corner" />
      <main>
        <ccopy-dashed-page />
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
