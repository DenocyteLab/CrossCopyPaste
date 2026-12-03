import { DialogRef } from '@angular/cdk/dialog';
import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  computed,
  ElementRef,
  inject,
  Injector,
  signal,
  viewChild,
} from '@angular/core';
import { ApiError, Promo } from '../core/api';
import { Session } from '../core/session';
import { clipWords, describeClipSize } from '../core/words';
import { cloudError } from '../pages/cloud/errors';
import { Icon } from '../ui/icon';

/**
 * Go Premium: what it gives and costs. Paying comes with the payment
 * provider (still to be chosen); until then, Premium takes a promo code that
 * covers the whole price, entered behind a quiet link.
 */
@Component({
  selector: 'ccopy-upgrade-dialog',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    .dialog {
      width: 520px;
      gap: 18px;
    }
    .dialog-head {
      align-items: center;
    }
    .price {
      display: flex;
      align-items: baseline;
      gap: 8px;
    }
    .price strong {
      font-family: var(--font-display);
      font-size: 44px;
      font-weight: 600;
      letter-spacing: -1px;
      line-height: 1.1;
    }
    .pills {
      display: flex;
      flex-wrap: wrap;
      gap: 8px;
    }
    .pill {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      padding: 6px 12px;
      border-radius: 999px;
      background: var(--chip);
      border: 1.5px solid var(--accent);
      color: var(--accent-text);
      font-size: 13.5px;
      font-weight: 700;
    }
    ul {
      margin: 0;
      padding: 0;
      list-style: none;
      display: flex;
      flex-direction: column;
      gap: 12px;
    }
    li {
      display: flex;
      gap: 12px;
      align-items: flex-start;
    }
    li ccopy-icon {
      color: var(--accent);
      margin-top: 2px;
    }
    .small {
      margin: 0;
      font-size: 13px;
      color: var(--text-2);
      text-align: center;
    }
    @media (max-width: 440px) {
      .pills {
        gap: 6px;
      }
      .pill {
        padding: 6px 9px;
        font-size: 13px;
      }
    }
    .price s {
      color: var(--text-2);
    }
    /* Quiet on purpose, but as easy to press as any button. */
    .have-code {
      align-self: center;
      min-height: 44px;
      margin: -8px 0;
      padding: 0 12px;
      border: 0;
      background: none;
      color: var(--text-2);
      font-size: 13px;
      text-decoration: underline;
      text-underline-offset: 3px;
      cursor: pointer;
    }
    .have-code:hover {
      color: var(--text);
    }
    form {
      display: flex;
      flex-direction: column;
      gap: 8px;
    }
    .code-row {
      display: flex;
      gap: 10px;
    }
    .code-row .field {
      flex: 1;
      min-width: 0;
      font-family: var(--font-mono);
    }
    .code-row .field::placeholder {
      text-transform: none;
    }
    .code-row .btn {
      min-height: 48px;
    }
    .applied {
      display: flex;
      align-items: center;
      gap: 12px;
      padding: 12px 14px;
      border: 1px solid var(--ok);
      border-radius: 12px;
      background: var(--field);
    }
    .applied > ccopy-icon {
      color: var(--ok);
    }
    .applied div {
      flex: 1;
      min-width: 0;
    }
    .applied code {
      font-family: var(--font-mono);
      font-size: 14px;
      font-weight: 600;
    }
    .applied span {
      display: block;
      font-size: 13.5px;
      color: var(--text-2);
    }
    .applied .link-button {
      min-height: 44px;
      padding: 0 8px;
    }
    .done {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 14px;
      padding: 12px 0 4px;
      text-align: center;
    }
    .done .badge {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: 64px;
      height: 64px;
      border-radius: 20px;
      background: var(--chip);
      color: var(--accent-text);
    }
    .done h2 {
      font-size: 26px;
    }
    .done p {
      margin: 0;
      max-width: 380px;
      color: var(--text-2);
    }
  `,
  template: `
    <div class="dialog">
      @if (done()) {
        <div class="done">
          <span class="badge"><ccopy-icon name="star" [size]="32" /></span>
          <h2 id="upgrade-title">You’re on Premium</h2>
          <p>It’s yours for good, on all your devices. They pick it up by themselves.</p>
        </div>
      } @else {
        <div class="dialog-head">
          <span class="icon-chip"><ccopy-icon name="star" [size]="22" /></span>
          <h2 id="upgrade-title">Go Premium</h2>
          <button
            type="button"
            class="btn btn-icon btn-ghost"
            (click)="ref.close()"
            aria-label="Close"
          >
            <ccopy-icon name="x" [size]="20" />
          </button>
        </div>
        <div class="price" aria-live="polite">
          @if (promo()?.price; as now) {
            <strong>{{ now }}</strong><span class="muted"
              ><s><span class="visually-hidden">instead of </span>{{ price() }}</s> once</span
            >
          } @else {
            <strong>{{ price() }}</strong><span class="muted">once</span>
          }
        </div>
        <div class="pills">
          <span class="pill"
            ><ccopy-icon name="check" [size]="14" [stroke]="2.8" />One-time payment</span
          >
          <span class="pill"
            ><ccopy-icon name="check" [size]="14" [stroke]="2.8" />No subscription</span
          >
        </div>
      }
      <ul>
        @if (premium(); as p) {
          <li>
            <ccopy-icon name="words" [size]="18" [stroke]="2.2" /><span
              >Clips up to {{ premiumWords() }}{{ done() ? '' : ', instead of ' + freeWords }}</span
            >
          </li>
          @if (p.devices) {
            <li>
              <ccopy-icon name="devices" [size]="18" [stroke]="2.2" /><span
                >{{ p.devices }} devices{{ done() ? '' : ', instead of ' + freeDevices }}</span
              >
            </li>
          }
        }
        @if (!done()) {
          <li>
            <ccopy-icon name="check" [size]="18" [stroke]="2.2" /><span
              >One purchase covers all your devices: iPhone, iPad, Android, Mac, Windows, Linux and
              the web</span
            >
          </li>
        }
      </ul>
      @if (done()) {
        <button type="button" class="btn btn-primary btn-lg btn-block" (click)="ref.close()">
          Done
        </button>
      } @else {
        @if (promo(); as p) {
          <div class="applied">
            <ccopy-icon name="tag" [size]="20" />
            <div>
              <code>{{ p.code }}</code><span>{{ p.percent }}% off</span>
            </div>
            <button type="button" class="link-button" (click)="remove()" [disabled]="busy()">
              Remove
            </button>
          </div>
        } @else if (entering()) {
          <form (submit)="apply($event)" novalidate>
            <label for="promo-code" class="field-label">Promo code</label>
            <div class="code-row">
              <input
                #codeInput
                id="promo-code"
                class="field"
                type="text"
                maxlength="100"
                autocapitalize="characters"
                autocomplete="off"
                spellcheck="false"
                placeholder="CCOPY-XXXX-XXXX-XXXX"
                [value]="code()"
                (input)="code.set(codeInput.value); error.set('')"
                [attr.aria-invalid]="!!error()"
                [attr.aria-describedby]="error() ? 'promo-error' : null"
              />
              <button type="submit" class="btn" [disabled]="busy()">
                {{ busy() ? 'Checking…' : 'Apply' }}
              </button>
            </div>
          </form>
        } @else {
          <button type="button" class="have-code" (click)="enterCode()">Have a promo code?</button>
        }
        @if (error()) {
          <p class="error" id="promo-error" role="alert">
            <ccopy-icon name="alert" [size]="16" /><span>{{ error() }}</span>
          </p>
        }
        @if (promo()?.percent === 100) {
          <button
            type="button"
            class="btn btn-primary btn-lg btn-block"
            (click)="getPremium()"
            [disabled]="busy()"
          >
            <ccopy-icon name="star" [size]="18" />{{ busy() ? 'One moment…' : 'Go Premium' }}
          </button>
          <p class="small">Nothing to pay, and no card needed.</p>
        } @else {
          <button type="button" class="btn btn-primary btn-lg btn-block" disabled>
            <ccopy-icon name="lock" [size]="18" />Continue to payment
          </button>
          <p class="small">
            {{
              promo()
                ? 'Paying opens soon. Keep this code: it will work then.'
                : 'Paying opens soon.'
            }}
          </p>
        }
      }
    </div>
  `,
})
export class UpgradeDialog {
  protected readonly ref = inject(DialogRef);
  private readonly session = inject(Session);
  private readonly injector = inject(Injector);
  private readonly status = this.session.status;
  private readonly codeInput = viewChild<ElementRef<HTMLInputElement>>('codeInput');

  protected readonly price = computed(() => this.status()?.price || '$4.99');
  protected readonly premium = computed(() => this.status()?.premium);
  protected readonly premiumWords = computed(() =>
    describeClipSize(this.premium()?.clipBytes ?? 0),
  );
  // The plan now: kept, since getting Premium changes the status.
  protected readonly freeWords = clipWords(this.status()?.limits?.clipBytes ?? 0).replace(
    ' words',
    '',
  );
  protected readonly freeDevices = this.status()?.limits?.devices ?? 0;

  protected readonly entering = signal(false);
  protected readonly code = signal('');
  protected readonly promo = signal<Promo | null>(null);
  protected readonly done = signal(false);
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected enterCode(): void {
    this.entering.set(true);
    this.focusCode();
  }

  protected async apply(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy()) return;
    if (!this.code().trim()) {
      this.error.set('Enter your promo code.');
      return;
    }
    await this.run(async () => this.promo.set(await this.session.checkPromo(this.code())));
  }

  protected remove(): void {
    this.promo.set(null);
    this.code.set('');
    this.error.set('');
    this.focusCode();
  }

  protected async getPremium(): Promise<void> {
    const promo = this.promo();
    if (!promo || this.busy()) return;
    await this.run(async () => {
      await this.session.getPremium(promo.code);
      this.done.set(true);
    });
  }

  private async run(what: () => Promise<void>): Promise<void> {
    this.busy.set(true);
    this.error.set('');
    try {
      await what();
    } catch (e) {
      // Used or expired since it was applied: back to the box.
      if (e instanceof ApiError && e.status === 404 && this.promo()) this.promo.set(null);
      this.error.set(cloudError(e));
      this.focusCode();
    } finally {
      this.busy.set(false);
    }
  }

  private focusCode(): void {
    afterNextRender(() => this.codeInput()?.nativeElement.focus(), { injector: this.injector });
  }
}
