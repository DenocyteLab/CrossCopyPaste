import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { RouterOutlet } from '@angular/router';
import { Session } from './core/session';
import { ThemeService } from './core/theme';
import { Icon } from './ui/icon';

@Component({
  selector: 'ccopy-root',
  imports: [RouterOutlet, Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .outdated { justify-content: center; align-items: center; margin: 0; padding: 10px 16px; }
  `,
  template: `
    @if (session.outdated()) {
      <p class="error outdated" role="alert">
        <ccopy-icon name="alert" [size]="16" /> This page is out of date.
        <button type="button" class="link-button" (click)="reload()">Reload</button>
      </p>
    }
    <router-outlet />
  `,
})
export class App {
  protected readonly session = inject(Session);

  constructor() {
    inject(ThemeService); // follows the device's theme on every page
  }

  protected reload(): void {
    location.reload();
  }
}
