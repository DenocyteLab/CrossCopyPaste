import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { DomSanitizer } from '@angular/platform-browser';
import { approveAppLink } from '../../core/approve';
import { Icon } from '../../ui/icon';
import { Logo } from '../../ui/logo';

/**
 * What a phone opens after scanning the code on the unlock page. The code is
 * in the link's #fragment, which browsers never send to the server; this page
 * hands it to the app through a ccopy:// link.
 */
@Component({
  selector: 'ccopy-approve',
  imports: [Icon, Logo],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: '../join/join.css',
  template: `
    <div class="center-page">
      <main>
        <ccopy-logo [size]="72" />
        @if (link) {
          <div class="heading">
            <h1>Unlock a browser</h1>
            <p class="muted">Carry on in the app, then check the other screen.</p>
          </div>
          <div class="open">
            <a class="btn btn-primary btn-lg btn-block" [href]="link">Open Cross Copy Paste</a>
          </div>
          <p class="muted small">
            This phone needs the app, signed in to the same account.
            <a href="/download">Download it</a>
          </p>
        } @else {
          <div class="heading">
            <h1>This link is incomplete</h1>
            <p class="muted">Scan the code on the other screen again.</p>
          </div>
        }
        <p class="footnote">
          <ccopy-icon name="lock" [size]="15" />
          <span>Only the browser showing the code can open what your phone sends.</span>
        </p>
      </main>
    </div>
  `,
})
export class Approve {
  private readonly app = approveAppLink(location.hash.slice(1));
  // A ccopy: link isn't one Angular lets through on its own; approveAppLink checked the code.
  protected readonly link = this.app && inject(DomSanitizer).bypassSecurityTrustUrl(this.app);

  constructor() {
    // Keep the code out of the browser's history.
    history.replaceState(history.state, '', '/approve');
  }
}
