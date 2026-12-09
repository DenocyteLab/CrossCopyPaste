import { ChangeDetectionStrategy, Component, computed, inject, input, signal } from '@angular/core';
import { ClipboardService } from '../core/clipboard';
import { Icon } from './icon';

/**
 * A code box with a copy button inside it, on the right. One line (cut off
 * with "…" if it's too long) or, with `multiline`, a scrolling block.
 */
@Component({
  selector: 'ccopy-code-box',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    :host {
      display: block;
    }
    .box {
      display: flex;
      align-items: center;
      gap: 4px;
      min-height: 48px;
      padding: 4px 4px 4px 14px;
      border: 1px solid var(--border);
      border-radius: 12px;
      background: var(--code-box-bg, var(--code));
    }
    .box.multiline {
      align-items: flex-start;
    }
    .box.large {
      padding: 10px 6px 10px 18px;
      border-radius: 16px;
    }
    code,
    pre {
      flex: 1 1 auto;
      min-width: 0;
      margin: 0;
      color: var(--text);
      font-size: 13px;
    }
    code.line {
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .large code {
      font-size: 18px;
      letter-spacing: 0.02em;
      white-space: normal;
      overflow-wrap: break-word;
    }
    pre {
      padding: 8px 0;
      overflow-x: auto;
      line-height: 1.6;
    }
    button {
      display: inline-flex;
      flex: none;
      align-items: center;
      justify-content: center;
      width: 40px;
      height: 40px;
      padding: 0;
      border: 0;
      border-radius: 9px;
      background: transparent;
      color: var(--text-2);
      cursor: pointer;
    }
    .large button {
      width: 44px;
      height: 44px;
    }
    button:hover {
      background: var(--hover);
      color: var(--text);
    }
    button.done {
      color: var(--ok-text);
    }
  `,
  template: `
    <div class="box" [class.multiline]="multiline()" [class.large]="large()">
      @if (multiline()) {
        <pre><code>{{ text() }}</code></pre>
      } @else {
        <code class="line" [attr.aria-label]="what()" [title]="large() ? '' : text()">{{ text() }}</code>
      }
      <button
        type="button"
        [class.done]="copied()"
        (click)="copy()"
        [attr.aria-label]="label()"
        [title]="copied() ? 'Copied' : 'Copy'"
      >
        <ccopy-icon [name]="copied() ? 'check' : 'copy'" [size]="large() ? 20 : 18" [stroke]="copied() ? 2.4 : 2" />
      </button>
      <span class="visually-hidden" role="status">{{ copied() ? 'Copied' : '' }}</span>
    </div>
  `,
})
export class CodeBox {
  private readonly clipboard = inject(ClipboardService);

  readonly text = input.required<string>();
  /** What it is, for screen readers: "Copy command", "Copy setup code". */
  readonly what = input('code');
  readonly multiline = input(false);
  readonly large = input(false);

  protected readonly copied = signal(false);
  protected readonly label = computed(() => (this.copied() ? 'Copied' : `Copy ${this.what()}`));
  private timer?: ReturnType<typeof setTimeout>;

  protected async copy(): Promise<void> {
    if (await this.clipboard.copy(this.text())) {
      this.copied.set(true);
      clearTimeout(this.timer);
      this.timer = setTimeout(() => this.copied.set(false), 1600);
    }
  }
}
