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
const WRONG_CODE =
  "That isn't this server's setup code. Check it against the log and try again. The code stays the same until setup is done.";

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
  // The code without dashes: 12 letters and numbers (Crockford's base 32; the
  // server reads O, I and L as 0, 1 and 1).
  protected readonly chars = computed(() => this.code().replace(/[^0-9A-Z]/g, ''));

  protected onCode(value: string): void {
    // Typed or pasted, show it as 7KQM-2XPD-HN4R.
    const c = value
      .toUpperCase()
      .replace(/[^0-9A-Z]/g, '')
      .slice(0, 12);
    this.code.set(c.match(/.{1,4}/g)?.join('-') ?? '');
    this.error.set('');
  }

  protected async paste(): Promise<void> {
    const text = await this.clipboard.paste();
    if (text) this.onCode(text);
    document.getElementById('setup-code')?.focus();
  }

  protected next(event: Event): void {
    event.preventDefault();
    if (this.chars().length !== 12) {
      this.error.set(WRONG_CODE);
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
      await this.session.setup(this.chars(), this.secretBytes);
      await this.router.navigateByUrl(this.session.home);
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        await this.router.navigateByUrl('/login');
        return;
      }
      const wrongCode = e instanceof ApiError && e.status === 400;
      this.error.set(
        wrongCode
          ? WRONG_CODE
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
