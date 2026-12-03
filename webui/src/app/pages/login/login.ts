import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { ApiError } from '../../core/api';
import { parseSecret } from '../../core/secret';
import { Session } from '../../core/session';
import { Icon } from '../../ui/icon';
import { Logo } from '../../ui/logo';
import { ThemeToggle } from '../../ui/theme-toggle';

@Component({
  selector: 'ccopy-login',
  imports: [Icon, Logo, ThemeToggle, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './login.css',
  templateUrl: './login.html',
})
export class Login {
  private readonly session = inject(Session);
  private readonly router = inject(Router);

  protected readonly host = location.host;
  protected readonly secret = signal('');
  protected readonly show = signal(false);
  protected readonly remember = signal(false);
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected async submit(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    const bytes = parseSecret(this.secret());
    if (!bytes) {
      this.error.set(
        this.secret().trim()
          ? "That isn't a secret: it's 24 letters and digits, like the one you saved at setup."
          : 'Enter your secret.',
      );
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      await this.session.signIn(bytes, this.remember());
      await this.router.navigateByUrl(this.session.home);
    } catch (e) {
      this.error.set(
        e instanceof ApiError && e.status === 401
          ? "That secret doesn't match."
          : e instanceof ApiError && e.status === 429
            ? 'Too many tries. Wait a moment and try again.'
            : e instanceof Error
              ? e.message
              : String(e),
      );
    } finally {
      bytes.fill(0);
      this.busy.set(false);
    }
  }
}
