import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal,
} from '@angular/core';
import { Api, BrowserInfo } from '../../core/api';
import { ago, sinceDay, when } from '../../core/format';
import { poll, ticker } from '../../core/poll';
import { Session } from '../../core/session';
import { Icon } from '../../ui/icon';

const ACTIVE_FOR = 5 * 60_000;

/** The browsers signed in to the web UI, in the Devices card: each can be signed out from here. */
@Component({
  selector: 'ccopy-browsers-list',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './browsers-list.css',
  template: `
    @if (rows().length) {
      <section aria-labelledby="browsers-title">
        <div class="head">
          <h3 id="browsers-title">Browsers</h3>
          <span class="chip count">{{ rows().length }}</span>
          <span class="spacer"></span>
          @if (rows().length > 1) {
            <button type="button" class="btn" (click)="endOthers()" [disabled]="busy()">
              Sign out the others
            </button>
          }
        </div>
        <div class="row header" aria-hidden="true">
          <span>Browser</span><span>Last seen</span><span>Signed in</span><span></span>
        </div>
        <ul>
          @for (row of rows(); track row.id) {
            <li class="row">
              <div class="browser">
                <span class="icon-chip"><ccopy-icon name="globe" [size]="20" /></span>
                <div class="who">
                  <span class="name">{{ row.name }}</span>
                  @if (row.host) {
                    <span class="sub host" [title]="'Signed in at ' + row.host">{{
                      row.host
                    }}</span>
                  }
                  <span class="sub narrow"
                    ><span class="dot" [class]="'dot-' + row.dot"></span>{{ row.seen }} · since
                    {{ row.since }}</span
                  >
                </div>
              </div>
              <div class="seen wide">
                <span class="seen-line"
                  ><span class="dot" [class]="'dot-' + row.dot"></span>{{ row.seen }}</span
                >
                <span class="sub">{{ row.when }}</span>
              </div>
              <span class="signed-in wide">{{ row.signedIn }}</span>
              <div class="end">
                @if (row.current) {
                  <span class="chip this">This browser</span>
                } @else {
                  <button
                    type="button"
                    class="btn btn-danger-outline"
                    (click)="end(row.id)"
                    [disabled]="busy()"
                    [attr.aria-label]="'Sign out ' + row.name"
                  >
                    Sign out
                  </button>
                }
              </div>
            </li>
          }
        </ul>
        @if (error()) {
          <p class="error" role="alert"><ccopy-icon name="alert" [size]="16" /> {{ error() }}</p>
        }
        <p class="footnote">
          Browsers don’t count as devices. A browser signs out by itself after 12 hours without use,
          or after 90 days if you stay signed in with your password.
        </p>
      </section>
    }
  `,
})
export class BrowsersList {
  private readonly api = inject(Api);
  private readonly session = inject(Session);

  private readonly browsers = signal<BrowserInfo[]>([]);
  private readonly now = signal(Date.now());
  /** Server clock minus this one, in ms. */
  private readonly offset = signal(0);
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  private readonly refresh: () => void;

  protected readonly rows = computed(() => {
    const now = this.now() + this.offset();
    return this.browsers().map((b) => {
      const seen = b.current ? now : Date.parse(b.lastSeen);
      const signedIn = Date.parse(b.signedIn);
      return {
        id: b.id,
        name: b.browser,
        host: b.host ?? '',
        current: b.current,
        seen: b.current ? 'Now' : ago(seen, now),
        when: when(seen, now),
        signedIn: when(signedIn, now),
        since: sinceDay(signedIn, now),
        dot: now - seen < ACTIVE_FOR ? 'ok' : 'idle',
      };
    });
  });

  constructor() {
    const destroyRef = inject(DestroyRef);
    this.refresh = poll(() => this.load(), 30_000, destroyRef);
    ticker(15_000, destroyRef, (t) => this.now.set(t));
  }

  private async load(): Promise<void> {
    try {
      const list = await this.session.authed(() => this.api.browsers());
      this.offset.set(Date.parse(list.now) - Date.now());
      this.now.set(Date.now());
      this.browsers.set(list.browsers);
      if (!this.busy()) this.error.set('');
    } catch (e) {
      this.error.set(e instanceof Error ? e.message : String(e));
    }
  }

  protected end(id: string): Promise<void> {
    return this.ending(
      () => this.api.endBrowser(id),
      (b) => b.id !== id,
    );
  }

  protected endOthers(): Promise<void> {
    return this.ending(
      () => this.api.endOtherBrowsers(),
      (b) => b.current,
    );
  }

  private async ending(
    call: () => Promise<void>,
    left: (b: BrowserInfo) => boolean,
  ): Promise<void> {
    if (this.busy()) return;
    this.busy.set(true);
    try {
      await this.session.authed(call);
      this.browsers.update((list) => list.filter(left));
      this.error.set('');
    } catch (e) {
      this.error.set(e instanceof Error ? e.message : String(e));
    } finally {
      this.busy.set(false);
      this.refresh();
    }
  }
}
