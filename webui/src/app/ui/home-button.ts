import { ChangeDetectionStrategy, Component } from '@angular/core';
import { Icon } from './icon';

/** To the website's home page. On the Cloud only: a self-hosted server has no website. */
@Component({
  selector: 'ccopy-home-button',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  // Not a routerLink: the server's "/" isn't part of the web app.
  template: `
    <a href="/" class="btn btn-icon" aria-label="Home" title="Home"><ccopy-icon name="home" /></a>
  `,
})
export class HomeButton {}
