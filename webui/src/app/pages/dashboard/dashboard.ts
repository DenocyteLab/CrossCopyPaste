import { Dialog } from '@angular/cdk/dialog';
import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  Injector,
} from '@angular/core';
import { Session } from '../../core/session';
import { openUpgrade } from '../../dialogs/open-upgrade';
import { serverVersion } from '../../core/format';
import { Icon } from '../../ui/icon';
import { Logo } from '../../ui/logo';
import { ThemeToggle } from '../../ui/theme-toggle';
import { AccountMenu } from './account-menu';
import { ClipCard } from './clip-card';
import { DevicesCard } from './devices-card';
import { DevicesStore } from './devices-store';

@Component({
  selector: 'ccopy-dashboard',
  imports: [AccountMenu, ClipCard, DevicesCard, Icon, Logo, ThemeToggle],
  providers: [DevicesStore],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './dashboard.css',
  template: `
    <header>
      <div class="bar">
        <div class="brand-block">
          <ccopy-logo />
          <div class="names">
            <span class="name">Cross Copy Paste</span>
            <span class="host">{{ session.cloud ? 'Cross Copy Paste Cloud' : host }}</span>
          </div>
        </div>
        <span class="chip e2e"><ccopy-icon name="lock" [size]="15" /> End-to-end encrypted</span>
        @if (session.cloud) {
          @if (premium()) {
            <span class="plan"
              ><ccopy-icon name="star" [size]="16" /><span class="premium-label"
                >Premium</span
              ></span
            >
          } @else {
            <span class="plan">
              <span class="plan-name">Free plan</span>
              <button
                type="button"
                class="btn btn-primary upgrade"
                (click)="upgrade()"
                aria-label="Go Premium"
              >
                <ccopy-icon name="star" [size]="15" /><span class="upgrade-label">Go Premium</span>
              </button>
            </span>
          }
        }
        <ccopy-theme-toggle />
        @if (session.cloud) {
          <ccopy-account-menu />
        } @else {
          <button
            type="button"
            class="btn sign-out"
            (click)="session.signOut()"
            aria-label="Sign out"
          >
            <ccopy-icon name="logout" />
            <span class="sign-out-label">Sign out</span>
          </button>
        }
      </div>
    </header>
    <main>
      <ccopy-clip-card />
      <ccopy-devices-card />
    </main>
    <footer>
      {{ session.cloud ? 'Cross Copy Paste Cloud' : 'Self-hosted'
      }}{{ version() ? ' · ' + version() : '' }} ·
      <a [href]="credits" rel="noopener">Credits</a>
    </footer>
  `,
})
export class Dashboard {
  protected readonly session = inject(Session);
  protected readonly host = location.host;
  protected readonly credits = this.session.cloud
    ? '/credits'
    : 'https://crosscopypaste.com/credits';
  protected readonly version = computed(() => serverVersion(this.session.version()));
  protected readonly premium = computed(() => this.session.status()?.plan === 'premium');
  private readonly dialog = inject(Dialog);
  private readonly injector = inject(Injector);

  constructor() {
    afterNextRender(() => {
      if (!this.session.wantsPremium) return;
      this.session.wantsPremium = false;
      if (this.session.cloud && !this.premium()) this.upgrade();
    });
  }

  protected upgrade(): void {
    void openUpgrade(this.dialog, this.injector);
  }
}
