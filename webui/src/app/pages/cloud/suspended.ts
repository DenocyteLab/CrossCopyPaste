import { Dialog } from '@angular/cdk/dialog';
import { ChangeDetectionStrategy, Component, computed, inject, Injector } from '@angular/core';
import { Session } from '../../core/session';
import { DeleteAccountDialog } from '../../dialogs/delete-account-dialog';
import { dialogOptions } from '../../dialogs/options';
import { HomeButton } from '../../ui/home-button';
import { Icon } from '../../ui/icon';
import { ThemeToggle } from '../../ui/theme-toggle';

/**
 * After signing in to a suspended account (Cloud): nothing else works, but its
 * owner can write to support, sign out, or delete it.
 */
@Component({
  selector: 'ccopy-suspended',
  imports: [HomeButton, Icon, ThemeToggle],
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
    }
    /* A long address wraps on a phone, rather than running out of the button. */
    .write {
      padding-block: 10px;
      white-space: normal;
      overflow-wrap: anywhere;
      text-align: center;
    }
    .actions {
      display: flex;
      flex-wrap: wrap;
      gap: 10px;
      justify-content: space-between;
    }
  `,
  template: `
    <div class="center-page">
      <ccopy-home-button class="corner left" />
      <ccopy-theme-toggle class="corner" />
      <main>
        <div class="card">
          <span class="badge"><ccopy-icon name="ban" [size]="28" /></span>
          <h1>This account is suspended</h1>
          <p class="muted">
            You can’t use Cross Copy Paste with <strong>{{ email() }}</strong> for now, and its
            devices can’t send or receive.
          </p>
          @if (contact(); as contact) {
            <p class="muted">If you think this is a mistake, write to us.</p>
            <a class="btn btn-primary btn-lg btn-block write" [href]="'mailto:' + contact">
              <ccopy-icon name="mail" [size]="18" />Write to {{ contact }}
            </a>
          }
          <div class="actions">
            <button type="button" class="btn" (click)="signOut()">
              <ccopy-icon name="logout" [size]="18" />Sign out
            </button>
            <button type="button" class="btn btn-danger-outline" (click)="deleteAccount()">
              <ccopy-icon name="trash" [size]="18" />Delete my account…
            </button>
          </div>
          <p class="hint">
            Deleting removes the account and its devices at once. The address still can’t be used
            for a new account.
          </p>
        </div>
      </main>
    </div>
  `,
})
export class Suspended {
  private readonly session = inject(Session);
  private readonly dialog = inject(Dialog);
  private readonly injector = inject(Injector);

  protected readonly email = computed(() => this.session.status()?.email ?? '');
  protected readonly contact = computed(() => this.session.status()?.contact ?? '');

  protected signOut(): void {
    void this.session.signOut();
  }

  protected deleteAccount(): void {
    const ref = this.dialog.open<boolean>(DeleteAccountDialog, {
      ...dialogOptions,
      injector: this.injector,
      role: 'alertdialog',
      autoFocus: '#delete-password',
      ariaLabelledBy: 'delete-title',
      ariaDescribedBy: 'delete-text',
      // The password only: a suspended account can't list its passkeys.
      data: { passkeys: false },
    });
    ref.closed.subscribe((deleted) => {
      if (deleted) location.assign('/'); // the website
    });
  }
}
