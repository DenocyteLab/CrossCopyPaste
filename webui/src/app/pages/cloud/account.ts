import { Dialog } from '@angular/cdk/dialog';
import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  Injector,
  signal,
} from '@angular/core';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { Api, Passkey } from '../../core/api';
import { day, usedOn } from '../../core/format';
import { passkeysSupported } from '../../core/passkeys';
import { Session } from '../../core/session';
import { clipWords } from '../../core/words';
import { ChangeEmailDialog } from '../../dialogs/change-email-dialog';
import { ChangePasswordDialog } from '../../dialogs/change-password-dialog';
import { ConfirmPasskeyDialog } from '../../dialogs/confirm-passkey-dialog';
import { DeleteAccountDialog } from '../../dialogs/delete-account-dialog';
import { dialogOptions } from '../../dialogs/options';
import { RemovePasskeyDialog } from '../../dialogs/remove-passkey-dialog';
import { unlocked } from '../../dialogs/open-unlock';
import { openUpgrade } from '../../dialogs/open-upgrade';
import { Icon } from '../../ui/icon';
import { ThemeToggle } from '../../ui/theme-toggle';
import { cloudError } from './errors';

/** A Cloud account: the address, the plan, the password, passkeys, and deleting it. */
@Component({
  selector: 'ccopy-account',
  imports: [Icon, ThemeToggle, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    :host {
      display: flex;
      flex-direction: column;
      min-height: 100dvh;
    }
    header {
      background: var(--surface);
      border-bottom: 1px solid var(--border);
    }
    .bar {
      max-width: 1200px;
      margin: 0 auto;
      padding: 12px 24px;
      display: flex;
      align-items: center;
      gap: 12px;
    }
    .back {
      display: inline-flex;
      align-items: center;
      gap: 8px;
      min-height: 44px;
      color: var(--text-2);
      text-decoration: none;
      font-weight: 600;
    }
    .back:hover {
      color: var(--text);
    }
    .spacer {
      flex: 1;
    }
    main {
      width: 100%;
      max-width: 760px;
      margin: 0 auto;
      padding: 32px 24px 48px;
      display: flex;
      flex-direction: column;
      gap: 20px;
    }
    h1 {
      font-size: 32px;
    }
    @media (max-width: 640px) {
      .bar {
        padding: 10px 8px 10px 16px;
      }
      main {
        padding: 24px 16px 40px;
        gap: 16px;
      }
      h1 {
        font-size: 28px;
      }
    }
    section {
      display: flex;
      flex-direction: column;
      gap: 14px;
      padding: 24px;
    }
    section.danger {
      border-color: var(--bad);
    }
    h2 {
      font-size: 20px;
    }
    section.danger h2 {
      color: var(--bad);
    }
    .row {
      display: flex;
      align-items: center;
      gap: 16px;
      flex-wrap: wrap;
    }
    .row > div,
    .row > .text {
      flex: 1;
      min-width: 200px;
    }
    .label {
      font-size: 13px;
      color: var(--text-2);
    }
    .value {
      font-weight: 600;
      display: inline-flex;
      align-items: center;
      gap: 8px;
      overflow-wrap: anywhere;
    }
    .text {
      margin: 0;
      font-size: 14px;
      color: var(--text-2);
    }
    .ok {
      margin: 0;
      font-size: 14px;
      color: var(--ok-text);
      display: flex;
      gap: 6px;
      align-items: center;
    }
    .error {
      margin: 0;
    }
    .waiting {
      display: flex;
      gap: 12px;
      align-items: flex-start;
      padding: 14px 16px;
      border-radius: 16px;
      background: var(--warn-soft);
      border: 1px solid var(--warn-border);
      font-size: 14px;
    }
    .waiting > ccopy-icon {
      color: var(--warn-text);
      margin-top: 1px;
    }
    .waiting strong {
      overflow-wrap: anywhere;
    }
    .switch {
      position: relative;
      flex: none;
      width: 48px;
      height: 28px;
      padding: 0;
      border: 1px solid var(--border);
      border-radius: 999px;
      background: var(--chip);
      cursor: pointer;
      transition: background-color 0.15s;
    }
    .switch .knob {
      position: absolute;
      top: 3px;
      left: 3px;
      width: 20px;
      height: 20px;
      border-radius: 50%;
      background: var(--text-2);
      transition: transform 0.15s;
    }
    .switch[aria-checked='true'] {
      border-color: var(--accent);
      background: var(--accent);
    }
    .switch[aria-checked='true'] .knob {
      background: var(--on-accent);
      transform: translateX(20px);
    }
    .switch:disabled {
      opacity: 0.6;
      cursor: default;
    }
    .text-block {
      display: flex;
      flex-direction: column;
      gap: 4px;
    }
    .actions {
      display: flex;
      flex-wrap: wrap;
      gap: 10px;
    }
    .passkey {
      display: flex;
      align-items: center;
      gap: 12px;
      padding: 12px 14px;
      border-radius: 14px;
      background: var(--field);
      border: 1px solid var(--border);
    }
    .passkey > ccopy-icon {
      color: var(--accent-text);
    }
    .passkey .about {
      flex: 1;
      min-width: 0;
    }
    .passkey .name {
      font-weight: 600;
      overflow-wrap: anywhere;
    }
    .passkey .meta {
      font-size: 13px;
      color: var(--text-2);
    }
  `,
  template: `
    <header>
      <div class="bar">
        <a class="back" [routerLink]="session.home"
          ><ccopy-icon name="arrow-left" [size]="20" />Dashboard</a
        >
        <span class="spacer"></span>
        <ccopy-theme-toggle />
      </div>
    </header>
    <main>
      <h1>Account</h1>

      <section class="card" aria-labelledby="account-title">
        <h2 id="account-title">Your account</h2>
        <div class="row">
          <div>
            <div class="label">Email</div>
            <div class="value">{{ email() }}</div>
          </div>
          <button
            type="button"
            class="btn"
            [disabled]="!!nextEmailChange()"
            [attr.aria-describedby]="nextEmailChange() ? 'email-next' : null"
            (click)="changeEmail()"
          >
            <ccopy-icon name="mail" [size]="18" />Change email
          </button>
          <button type="button" class="btn" (click)="session.signOut()">
            <ccopy-icon name="logout" [size]="18" />Sign out
          </button>
        </div>
        @if (emailChange(); as change) {
          <div class="waiting" role="status">
            <ccopy-icon name="mail" [size]="20" />
            <span
              >Waiting for you to confirm <strong>{{ change.email }}</strong>. Open the link we sent
              there, within 24 hours.</span
            >
          </div>
          <div class="actions">
            <button type="button" class="btn" [disabled]="emailBusy()" (click)="resendEmail()">
              Send again
            </button>
            <button
              type="button"
              class="btn btn-ghost"
              [disabled]="emailBusy()"
              (click)="cancelEmailChange()"
            >
              Cancel the change
            </button>
          </div>
        } @else if (nextEmailChange(); as next) {
          <p id="email-next" class="text">
            You can change your email once a month. Next change: {{ next }}.
          </p>
        }
        @if (emailSent()) {
          <p class="ok" role="status">
            <ccopy-icon name="check" [size]="16" />Sent. Check that inbox.
          </p>
        }
        @if (emailError()) {
          <p class="error" role="alert">
            <ccopy-icon name="alert" [size]="16" /><span>{{ emailError() }}</span>
          </p>
        }
      </section>

      <section class="card" aria-labelledby="plan-title">
        <h2 id="plan-title">Plan</h2>
        <div class="row">
          <div>
            <div class="label">Your plan</div>
            <div class="value">
              {{ planName() }} <span class="chip">{{ deviceCount() }}</span>
            </div>
          </div>
          @if (free()) {
            <button type="button" class="btn btn-primary" (click)="upgrade()">
              <ccopy-icon name="star" [size]="18" />Go Premium
            </button>
          }
        </div>
        <p class="text">{{ planText() }}</p>
      </section>

      <section class="card" aria-labelledby="password-title-section">
        <h2 id="password-title-section">Password</h2>
        <div class="row">
          @if (passwordChanged()) {
            <div>
              <div class="label">Last changed</div>
              <div class="value">{{ passwordChanged() }}</div>
            </div>
          }
          <button type="button" class="btn" (click)="changePassword()">Change password</button>
        </div>
        <p class="text">
          Your devices stay signed in when you change it. Other browsers are signed out.
        </p>
        @if (changed()) {
          <p class="ok" role="status"><ccopy-icon name="check" [size]="16" />Password changed.</p>
        }
      </section>

      @if (passkeysOn) {
        <section class="card" id="passkeys" aria-labelledby="passkeys-title">
          <h2 id="passkeys-title">Passkeys</h2>
          <p class="text">
            Sign in with your fingerprint, face or your device’s PIN instead of typing your
            password.
          </p>
          @for (p of passkeys(); track p.id) {
            <div class="passkey">
              <ccopy-icon name="key" [size]="20" />
              <div class="about">
                <div class="name">{{ p.name }}</div>
                <div class="meta">Added {{ added(p) }} · {{ lastUsed(p) }}</div>
                @if (!p.unlocks) {
                  <div class="meta">
                    Signs you in, then asks for your password once in each browser, to unlock your
                    clips.
                  </div>
                }
              </div>
              <button
                type="button"
                class="btn btn-ghost"
                (click)="removePasskey(p)"
                [attr.aria-label]="'Remove ' + p.name"
              >
                Remove
              </button>
            </div>
          }
          @if (passkeyAdded()) {
            <p class="ok" role="status">
              <ccopy-icon name="check" [size]="16" />Passkey added. Next time, sign in with it.
            </p>
          }
          @if (passkeyError()) {
            <p class="error" role="alert">
              <ccopy-icon name="alert" [size]="16" /><span>{{ passkeyError() }}</span>
            </p>
          }
          @if (canMakePasskeys) {
            <div>
              <button type="button" class="btn" (click)="addPasskey()">
                <ccopy-icon name="plus" [size]="18" />Add a passkey
              </button>
            </div>
          } @else {
            <p class="text">This browser can’t make passkeys. Try another, or your phone.</p>
          }
        </section>
      }

      <section class="card" aria-labelledby="reports-title">
        <h2 id="reports-title">Problem reports</h2>
        <div class="row">
          <div class="text-block">
            <div class="value" id="reports-label">Send problem reports</div>
            <p class="text" id="reports-text">
              If something goes wrong on one of your devices, like a clip that couldn’t be
              decrypted, the app reports what kind of problem it was. Never what you copied. This
              setting covers all your devices.
            </p>
          </div>
          <button
            type="button"
            class="switch"
            role="switch"
            [attr.aria-checked]="reportsOn()"
            aria-labelledby="reports-label"
            aria-describedby="reports-text"
            [disabled]="reportsBusy()"
            (click)="toggleReports()"
          >
            <span class="knob"></span>
          </button>
        </div>
        @if (reportsError()) {
          <p class="error" role="alert">
            <ccopy-icon name="alert" [size]="16" /><span>{{ reportsError() }}</span>
          </p>
        }
      </section>

      <section class="card danger" aria-labelledby="delete-title-section">
        <h2 id="delete-title-section">Delete account</h2>
        <p class="text">
          Deletes your account with its devices and passkeys, at once. It can’t be undone.
        </p>
        <div>
          <button type="button" class="btn btn-danger" (click)="deleteAccount()">
            <ccopy-icon name="trash" [size]="18" />Delete account…
          </button>
        </div>
      </section>
    </main>
  `,
})
export class Account {
  protected readonly session = inject(Session);
  private readonly dialog = inject(Dialog);
  private readonly injector = inject(Injector);
  private readonly api = inject(Api);
  protected readonly changed = signal(false);
  private readonly devices = signal<number | null>(null);

  private readonly status = this.session.status;
  protected readonly email = computed(() => this.status()?.email ?? '');
  protected readonly free = computed(() => this.status()?.plan === 'free');
  protected readonly planName = computed(() => (this.free() ? 'Free' : 'Premium'));
  protected readonly deviceCount = computed(() => {
    const limit = this.status()?.limits?.devices;
    const n = this.devices();
    if (n === null) return limit ? `${limit} devices` : '';
    return limit ? `${n} of ${limit} devices` : `${n} devices`;
  });
  protected readonly planText = computed(() => {
    const s = this.status();
    const mine = `${s?.limits?.devices ?? 0} devices, clips up to ${clipWords(s?.limits?.clipBytes ?? 0)}.`;
    if (!this.free() || !s?.premium) return mine;
    return `${mine} Premium: ${s.premium.devices} devices and ${clipWords(s.premium.clipBytes)} a clip, for a one-time payment of ${s.price || '$4.99'}. No subscription.`;
  });

  protected readonly passkeysOn = this.status()?.passkeys ?? false;
  protected readonly canMakePasskeys = passkeysSupported();
  protected readonly passkeys = signal<Passkey[]>([]);
  private readonly serverNow = signal(Date.now());
  protected readonly passkeyAdded = signal(false);
  protected readonly passkeyError = signal('');
  /** A new address waiting for its link to be opened. */
  protected readonly emailChange = computed(() => this.status()?.emailChange ?? null);
  /** When the address may change again, if not yet (once a month). */
  protected readonly nextEmailChange = computed(() => {
    const t = this.status()?.emailChangeAfter;
    return t
      ? new Date(t).toLocaleDateString(undefined, {
          day: 'numeric',
          month: 'long',
          year: 'numeric',
        })
      : '';
  });
  /** Whether the account's apps send problem reports (on unless turned off). */
  protected readonly reportsOn = computed(() => this.status()?.reports !== false);
  protected readonly reportsBusy = signal(false);
  protected readonly reportsError = signal('');
  protected readonly emailBusy = signal(false);
  protected readonly emailSent = signal(false);
  protected readonly emailError = signal('');
  protected readonly passwordChanged = computed(() => {
    const t = this.status()?.passwordChanged;
    return t ? day(Date.parse(t)) : '';
  });

  constructor() {
    void this.countDevices();
    const passkeys = this.passkeysOn ? this.loadPasskeys() : undefined;
    // Change password, from the account menu: once, not again on a reload.
    const route = inject(ActivatedRoute);
    const router = inject(Router);
    if (route.snapshot.fragment !== 'password') return;
    afterNextRender(async () => {
      await router.navigate([], { relativeTo: route, replaceUrl: true });
      await passkeys; // one can stand in for the password
      await this.changePassword();
    });
  }

  private async loadPasskeys(): Promise<void> {
    try {
      const list = await this.session.passkeys();
      this.passkeys.set(list.passkeys);
      this.serverNow.set(Date.parse(list.now));
    } catch (e) {
      this.passkeyError.set(cloudError(e));
    }
  }

  protected added(p: Passkey): string {
    return day(Date.parse(p.created));
  }

  protected lastUsed(p: Passkey): string {
    return p.lastUsed
      ? `last used ${usedOn(Date.parse(p.lastUsed), this.serverNow())}`
      : 'not used yet';
  }

  protected async addPasskey(): Promise<void> {
    this.passkeyAdded.set(false);
    this.passkeyError.set('');
    // It may unlock the clips, and a new password has to: both need the key.
    if (!(await unlocked(this.session, this.dialog, this.injector))) return;
    const ref = this.dialog.open<Passkey>(ConfirmPasskeyDialog, {
      ...dialogOptions,
      injector: this.injector,
      ariaLabelledBy: 'confirm-passkey-title',
      ariaDescribedBy: 'confirm-passkey-text',
      data: { passkeys: this.canUsePasskeys() },
    });
    ref.closed.subscribe(async (added) => {
      if (!added) return;
      this.passkeyAdded.set(true);
      await this.loadPasskeys();
    });
  }

  protected removePasskey(p: Passkey): void {
    const ref = this.dialog.open<boolean>(RemovePasskeyDialog, {
      ...dialogOptions,
      injector: this.injector,
      role: 'alertdialog',
      ariaLabelledBy: 'remove-passkey-title',
      ariaDescribedBy: 'remove-passkey-text',
      data: { name: p.name },
    });
    ref.closed.subscribe(async (yes) => {
      if (!yes) return;
      this.passkeyAdded.set(false);
      this.passkeyError.set('');
      try {
        await this.session.removePasskey(p.id);
        await this.loadPasskeys();
      } catch (e) {
        this.passkeyError.set(cloudError(e));
      }
    });
  }

  private async countDevices(): Promise<void> {
    try {
      const { devices } = await this.session.authed(() => this.api.devices());
      this.devices.set(devices.length);
    } catch {
      // the count is a nicety
    }
  }

  protected upgrade(): void {
    void openUpgrade(this.dialog, this.injector);
  }

  protected async changePassword(): Promise<void> {
    this.changed.set(false);
    if (!(await unlocked(this.session, this.dialog, this.injector))) return;
    const ref = this.dialog.open<boolean>(ChangePasswordDialog, {
      ...dialogOptions,
      injector: this.injector,
      autoFocus: '#current',
      ariaLabelledBy: 'password-title',
      data: { passkeys: this.canUsePasskeys() },
    });
    ref.closed.subscribe(async (ok) => {
      this.changed.set(!!ok);
      if (ok && this.passkeysOn) await this.loadPasskeys(); // one may have been used
    });
  }

  protected changeEmail(): void {
    this.emailSent.set(false);
    this.emailError.set('');
    const ref = this.dialog.open<boolean>(ChangeEmailDialog, {
      ...dialogOptions,
      injector: this.injector,
      autoFocus: '#new-email',
      ariaLabelledBy: 'email-title',
      data: { passkeys: this.canUsePasskeys() },
    });
    ref.closed.subscribe((sent) => this.emailSent.set(!!sent));
  }

  /** Sends the waiting change's link again: the old link stops working. */
  protected async resendEmail(): Promise<void> {
    await this.emailStep(() => this.session.authed(() => this.api.resendEmailChange()), true);
  }

  /** Drops the waiting change: its link stops working. */
  protected async cancelEmailChange(): Promise<void> {
    await this.emailStep(() => this.session.authed(() => this.api.cancelEmailChange()), false);
  }

  private async emailStep(step: () => Promise<unknown>, sent: boolean): Promise<void> {
    if (this.emailBusy()) return;
    this.emailBusy.set(true);
    this.emailSent.set(false);
    this.emailError.set('');
    try {
      await step();
      await this.session.refreshStatus();
      this.emailSent.set(sent);
    } catch (e) {
      this.emailError.set(cloudError(e));
    } finally {
      this.emailBusy.set(false);
    }
  }

  protected async toggleReports(): Promise<void> {
    if (this.reportsBusy()) return;
    this.reportsBusy.set(true);
    this.reportsError.set('');
    try {
      await this.session.authed(() => this.api.setReports(!this.reportsOn()));
      await this.session.refreshStatus();
    } catch (e) {
      this.reportsError.set(cloudError(e));
    } finally {
      this.reportsBusy.set(false);
    }
  }

  protected deleteAccount(): void {
    const ref = this.dialog.open<boolean>(DeleteAccountDialog, {
      ...dialogOptions,
      injector: this.injector,
      role: 'alertdialog',
      autoFocus: '#delete-password',
      ariaLabelledBy: 'delete-title',
      ariaDescribedBy: 'delete-text',
      data: { passkeys: this.canUsePasskeys() },
    });
    ref.closed.subscribe((deleted) => {
      if (deleted) location.assign('/'); // the website
    });
  }

  /** A passkey can stand in for the password: the account has one, and this browser can use it. */
  private canUsePasskeys(): boolean {
    return this.passkeysOn && this.canMakePasskeys && this.passkeys().length > 0;
  }
}
