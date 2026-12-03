import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  computed,
  ElementRef,
  inject,
  Injector,
  signal,
} from '@angular/core';
import { Router } from '@angular/router';
import { Session } from '../../core/session';
import { Icon } from '../../ui/icon';
import { DevicesStore } from './devices-store';

/** The profile icon, and its menu: who's signed in, the plan, the account, signing out. */
@Component({
  selector: 'ccopy-account-menu',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    '(document:pointerdown)': 'outside($event)',
    '(focusout)': 'left($event)',
    '(keydown)': 'key($event)',
  },
  styles: `
    :host {
      position: relative;
      flex: none;
    }
    .avatar {
      width: 44px;
      height: 44px;
      padding: 0;
      border: 0;
      border-radius: 50%;
      background: var(--accent);
      color: var(--on-accent);
      font: inherit;
      font-size: 17px;
      font-weight: 700;
      cursor: pointer;
    }
    .avatar:hover {
      filter: brightness(1.08);
    }
    .avatar[aria-expanded='true'] {
      box-shadow:
        0 0 0 2px var(--surface),
        0 0 0 4px var(--accent);
    }
    .menu {
      position: absolute;
      top: calc(100% + 10px);
      right: 0;
      z-index: 5;
      width: 280px;
      max-width: calc(100vw - 24px);
      padding: 8px;
      border: 1px solid var(--border);
      border-radius: 16px;
      background: var(--surface);
      box-shadow: var(--dialog-shadow);
      font-size: 15px;
    }
    .who {
      display: flex;
      flex-direction: column;
      gap: 1px;
      padding: 8px 12px 10px;
    }
    .email {
      overflow: hidden;
      font-weight: 600;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .plan {
      font-size: 13px;
      color: var(--text-2);
    }
    .plan .star {
      display: inline-flex;
      align-items: center;
      gap: 5px;
      color: var(--accent-text);
      font-weight: 600;
      vertical-align: bottom;
    }
    .line {
      height: 1px;
      margin: 6px 4px;
      background: var(--divider);
    }
    .item {
      display: flex;
      align-items: center;
      gap: 12px;
      width: 100%;
      min-height: 44px;
      padding: 0 12px;
      border: 0;
      border-radius: 10px;
      background: none;
      color: var(--text);
      font: inherit;
      text-align: left;
      cursor: pointer;
    }
    .item:hover,
    .item:focus-visible {
      background: var(--hover);
    }
    .item ccopy-icon {
      color: var(--accent-text);
    }
  `,
  template: `
    <button
      type="button"
      class="avatar"
      aria-haspopup="menu"
      [attr.aria-expanded]="open()"
      [attr.aria-label]="'Account, ' + email()"
      [title]="email()"
      (click)="toggle()"
    >
      <span aria-hidden="true">{{ initial() }}</span>
    </button>
    @if (open()) {
      <div class="menu" role="menu" aria-label="Account">
        <div class="who">
          <span class="email">{{ email() }}</span>
          <span class="plan">
            @if (premium()) {
              <span class="star"><ccopy-icon name="star" [size]="14" [stroke]="2.2" />Premium</span
              >{{ devices() }}
            } @else {
              Free plan{{ devices() }}
            }
          </span>
        </div>
        <div class="line"></div>
        <button type="button" class="item" role="menuitem" tabindex="-1" (click)="go()">
          <ccopy-icon name="user" [size]="19" />Account
        </button>
        <button type="button" class="item" role="menuitem" tabindex="-1" (click)="go('password')">
          <ccopy-icon name="lock" [size]="19" />Change password
        </button>
        @if (passkeys()) {
          <button type="button" class="item" role="menuitem" tabindex="-1" (click)="go('passkeys')">
            <ccopy-icon name="key" [size]="19" />Passkeys
          </button>
        }
        <div class="line"></div>
        <button
          type="button"
          class="item"
          role="menuitem"
          tabindex="-1"
          (click)="session.signOut()"
        >
          <ccopy-icon name="logout" [size]="19" />Sign out
        </button>
      </div>
    }
  `,
})
export class AccountMenu {
  protected readonly session = inject(Session);
  private readonly store = inject(DevicesStore);
  private readonly router = inject(Router);

  private readonly status = this.session.status;
  protected readonly email = computed(() => this.status()?.email ?? '');
  protected readonly initial = computed(() => (this.email()[0] ?? '?').toUpperCase());
  protected readonly premium = computed(() => this.status()?.plan === 'premium');
  protected readonly passkeys = computed(() => this.status()?.passkeys ?? false);
  /** " · 2 of 3 devices", once they're known. */
  protected readonly devices = computed(() => {
    const limit = this.status()?.limits?.devices;
    return limit && this.store.loaded()
      ? ` · ${this.store.devices().length} of ${limit} devices`
      : '';
  });

  protected readonly open = signal(false);
  private readonly host: HTMLElement = inject(ElementRef).nativeElement;
  private readonly injector = inject(Injector);

  protected toggle(): void {
    this.open.update((o) => !o);
    if (this.open()) afterNextRender(() => this.items()[0]?.focus(), { injector: this.injector });
  }

  /** The account page; "password" opens Change password there, "passkeys" scrolls to them. */
  protected go(fragment?: 'password' | 'passkeys'): void {
    void this.router.navigate(['/account'], { fragment });
  }

  protected outside(e: Event): void {
    if (this.open() && !this.host.contains(e.target as Node)) this.open.set(false);
  }

  protected left(e: FocusEvent): void {
    // With nowhere to go (null), the window itself lost the focus: the menu stays.
    if (e.relatedTarget && !this.host.contains(e.relatedTarget as Node)) this.open.set(false);
  }

  protected key(e: KeyboardEvent): void {
    if (!this.open()) return;
    const items = this.items();
    const at = items.indexOf(document.activeElement as HTMLElement);
    const to = {
      ArrowDown: (at + 1) % items.length,
      ArrowUp: (at <= 0 ? items.length : at) - 1,
      Home: 0,
      End: items.length - 1,
    }[e.key];
    if (to !== undefined) {
      items[to].focus();
    } else if (e.key === 'Escape') {
      this.open.set(false);
      this.host.querySelector<HTMLElement>('.avatar')?.focus();
    } else {
      return;
    }
    e.preventDefault();
  }

  private items(): HTMLElement[] {
    return [...this.host.querySelectorAll<HTMLElement>('.item')];
  }
}
