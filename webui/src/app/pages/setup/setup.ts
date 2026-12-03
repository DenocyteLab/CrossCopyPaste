import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { ApiError } from '../../core/api';
import { ClipboardService } from '../../core/clipboard';
import { formatSecret, generateSecret } from '../../core/secret';
import { Session } from '../../core/session';
import { CodeBox } from '../../ui/code-box';
import { Icon } from '../../ui/icon';
import { Logo } from '../../ui/logo';
import { SecretBox } from '../../ui/secret-box';
import { ThemeToggle } from '../../ui/theme-toggle';

/**
 * First run: 1. the setup code from the server's log, 2. save the secret this
 * browser makes. The code is only checked when both are sent, at the end; if
 * it's wrong, step 1 comes back with the same secret, so the saved copy stays
 * good.
 */
@Component({
  selector: 'ccopy-setup',
  imports: [CodeBox, Icon, Logo, SecretBox, ThemeToggle, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './setup.css',
  templateUrl: './setup.html',
})
export class Setup {
  private readonly session = inject(Session);
  private readonly router = inject(Router);
  protected readonly clipboard = inject(ClipboardService);

  protected readonly step = signal<1 | 2>(1);
  protected readonly code = signal('');
  protected readonly saved = signal(false);
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  private readonly secretBytes = generateSecret();
  protected readonly secret = formatSecret(this.secretBytes);
  protected readonly digits = computed(() => this.code().replace(/\D/g, ''));

  protected onCode(value: string): void {
    // Typed or pasted, show it as 1234-5678.
    const d = value.replace(/\D/g, '').slice(0, 8);
    this.code.set(d.length > 4 ? `${d.slice(0, 4)}-${d.slice(4)}` : d);
    this.error.set('');
  }

  protected async paste(): Promise<void> {
    const text = await this.clipboard.paste();
    if (text) this.onCode(text);
    document.getElementById('setup-code')?.focus();
  }

  protected next(event: Event): void {
    event.preventDefault();
    if (this.digits().length !== 8) {
      this.error.set('The setup code is 8 digits, like 1234-5678.');
      return;
    }
    this.error.set('');
    this.step.set(2);
  }

  protected async finish(): Promise<void> {
    if (!this.saved() || this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    try {
      await this.session.setup(this.digits(), this.secretBytes);
      await this.router.navigateByUrl(this.session.home);
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        await this.router.navigateByUrl('/login');
        return;
      }
      const wrongCode = e instanceof ApiError && e.status === 400;
      this.error.set(
        wrongCode
          ? "That setup code isn't right. Check the server's log: after 5 wrong tries it prints a new one."
          : e instanceof ApiError && e.status === 429
            ? 'Too many tries. Wait a moment and try again.'
            : e instanceof Error
              ? e.message
              : String(e),
      );
      if (wrongCode) this.step.set(1);
    } finally {
      this.busy.set(false);
    }
  }
}
