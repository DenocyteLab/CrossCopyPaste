import { ChangeDetectionStrategy, Component, DestroyRef, inject, signal } from '@angular/core';
import { Router } from '@angular/router';
import { Session } from '../../core/session';
import { DashedPage } from '../../ui/dashed-page';
import { ThemeToggle } from '../../ui/theme-toggle';

/** How often it tries again by itself (ms). */
const RETRY_EVERY = 5000;

/**
 * The server's status can't be loaded, so nothing else can be shown. The
 * address bar still has the page that was wanted: once the server answers,
 * that page opens.
 */
@Component({
  selector: 'ccopy-offline',
  imports: [DashedPage, ThemeToggle],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    main {
      align-items: center;
      gap: 14px;
      max-width: 420px;
      text-align: center;
    }
    h1 {
      margin-top: 8px;
      font-size: 28px;
      text-wrap: balance;
    }
    .btn {
      margin-top: 14px;
    }
  `,
  template: `
    <div class="center-page">
      <ccopy-theme-toggle class="corner" />
      <main>
        <ccopy-dashed-page crossed />
        <h1>Can’t connect</h1>
        <p class="muted">Check your internet connection.<br />This page keeps trying by itself.</p>
        <button
          type="button"
          class="btn btn-primary btn-lg btn-block"
          [disabled]="trying()"
          (click)="retry()"
        >
          Try again
        </button>
      </main>
    </div>
  `,
})
export class Offline {
  private readonly session = inject(Session);
  private readonly router = inject(Router);
  protected readonly trying = signal(false);

  constructor() {
    const again = () => void this.retry();
    const timer = setInterval(again, RETRY_EVERY);
    addEventListener('online', again);
    inject(DestroyRef).onDestroy(() => {
      clearInterval(timer);
      removeEventListener('online', again);
    });
  }

  protected async retry(): Promise<void> {
    if (this.trying()) return;
    this.trying.set(true);
    try {
      if (await this.session.ready())
        await this.router.navigateByUrl(location.pathname + location.search + location.hash, {
          replaceUrl: true,
        });
    } finally {
      this.trying.set(false);
    }
  }
}
