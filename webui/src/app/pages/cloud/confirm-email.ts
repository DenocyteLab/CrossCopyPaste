import { ChangeDetectionStrategy, Component, inject, OnInit, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Api, ApiError } from '../../core/api';
import { Session } from '../../core/session';
import { HomeButton } from '../../ui/home-button';
import { Icon } from '../../ui/icon';
import { ThemeToggle } from '../../ui/theme-toggle';

type Outcome = 'working' | 'done' | 'late' | 'taken' | 'offline';

/**
 * The link emailed to a new address (Cloud): opening it moves the account
 * there. It works without signing in, so it can be opened anywhere.
 */
@Component({
  selector: 'ccopy-confirm-email',
  imports: [HomeButton, Icon, RouterLink, ThemeToggle],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .card {
      display: flex;
      flex-direction: column;
      gap: 18px;
    }
    .badge {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: 56px;
      height: 56px;
      border-radius: 18px;
      background: var(--chip);
      color: var(--accent-text);
    }
    .badge.bad {
      background: var(--bad-soft);
      color: var(--bad);
    }
    h1 {
      font-size: 28px;
      line-height: 1.2;
      text-wrap: balance;
    }
    p {
      margin: 0;
    }
    strong {
      color: var(--text);
      overflow-wrap: anywhere;
    }
  `,
  template: `
    <div class="center-page">
      <ccopy-home-button class="corner left" />
      <ccopy-theme-toggle class="corner" />
      <main>
        <div class="card" aria-live="polite">
          @switch (outcome()) {
            @case ('working') {
              <h1>Changing your email…</h1>
            }
            @case ('done') {
              <span class="badge"><ccopy-icon name="check" [size]="28" /></span>
              <h1>Your email is changed</h1>
              <p class="muted">
                Your account now uses <strong>{{ email() }}</strong>. Sign in with it from now on.
                We let your old address know.
              </p>
              <a class="btn btn-primary btn-lg btn-block" [routerLink]="session.home"
                >Open the web app</a
              >
            }
            @case ('late') {
              <span class="badge bad"><ccopy-icon name="alert" [size]="28" /></span>
              <h1>This link has run out</h1>
              <p class="muted">
                Links work for 24 hours, and only once. Your email hasn’t changed. Ask for a new
                link on your Account page.
              </p>
              <a class="btn btn-primary btn-lg btn-block" routerLink="/account">Go to my account</a>
            }
            @case ('taken') {
              <span class="badge bad"><ccopy-icon name="alert" [size]="28" /></span>
              <h1>This address can’t be used</h1>
              <p class="muted">
                It already has a Cross Copy Paste account, or it can’t have one. Your email hasn’t
                changed.
              </p>
              <a class="btn btn-primary btn-lg btn-block" routerLink="/account">Go to my account</a>
            }
            @case ('offline') {
              <span class="badge bad"><ccopy-icon name="alert" [size]="28" /></span>
              <h1>Can’t reach the server</h1>
              <p class="muted">Check your connection, then try again.</p>
              <button type="button" class="btn btn-primary btn-lg btn-block" (click)="confirm()">
                Try again
              </button>
            }
          }
        </div>
      </main>
    </div>
  `,
})
export class ConfirmEmail implements OnInit {
  protected readonly session = inject(Session);
  private readonly api = inject(Api);
  protected readonly outcome = signal<Outcome>('working');
  protected readonly email = signal('');
  /** The link's token, from after the "#": kept out of the address bar and history once read. */
  private readonly token = location.hash.slice(1);

  ngOnInit(): void {
    history.replaceState(history.state, '', location.pathname);
    void this.confirm();
  }

  protected async confirm(): Promise<void> {
    if (!this.token) {
      this.outcome.set('late');
      return;
    }
    this.outcome.set('working');
    try {
      this.email.set((await this.api.confirmEmail(this.token)).email);
      this.outcome.set('done');
      // Signed in here too: the account page shows the new address.
      void this.session.refreshStatus().catch(() => undefined);
    } catch (e) {
      if (!(e instanceof ApiError) || e.status === 0) this.outcome.set('offline');
      else if (e.status === 409) this.outcome.set('taken');
      else this.outcome.set('late');
    }
  }
}
