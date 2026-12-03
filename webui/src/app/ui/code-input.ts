import {
  afterRenderEffect,
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  model,
  viewChildren,
} from '@angular/core';

/**
 * A 6-digit code from an email, in six boxes. Typing moves on, Backspace
 * goes back, and pasting (or the code suggested from Mail) fills them all.
 */
@Component({
  selector: 'ccopy-code-input',
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    :host {
      display: flex;
      gap: 8px;
      justify-content: center;
    }
    input {
      width: 48px;
      height: 58px;
      padding: 0;
      text-align: center;
      border-radius: 12px;
      border: 1px solid var(--field-border);
      background: var(--field);
      color: var(--text);
      font-family: var(--font-mono);
      font-size: 26px;
      font-weight: 600;
    }
    input:focus {
      outline: none;
      border: 2px solid var(--accent);
    }
    .gap {
      width: 10px;
      height: 2px;
      align-self: center;
      background: var(--border);
    }
    @media (max-width: 400px) {
      input {
        width: 40px;
        height: 52px;
        font-size: 22px;
      }
      :host {
        gap: 6px;
      }
    }
  `,
  host: { role: 'group', 'aria-label': 'Code from the email' },
  template: `
    @for (i of slots; track i) {
      @if (i === 3) {
        <span class="gap" aria-hidden="true"></span>
      }
      <input
        #box
        inputmode="numeric"
        [attr.autocomplete]="i === 0 ? 'one-time-code' : 'off'"
        maxlength="6"
        [attr.aria-label]="'Digit ' + (i + 1)"
        (input)="typed(i, $event)"
        (keydown)="key(i, $event)"
        (focus)="$any($event.target).select()"
        (paste)="paste($event)"
      />
    }
  `,
})
export class CodeInput {
  /** The digits typed so far. */
  readonly value = model('');
  protected readonly slots = [0, 1, 2, 3, 4, 5];
  private readonly boxes = viewChildren<ElementRef<HTMLInputElement>>('box');

  constructor() {
    // Each box shows its digit of the code, whatever was typed into it.
    afterRenderEffect(() => this.show(this.value()));
  }

  private show(code: string): void {
    this.boxes().forEach((b, i) => {
      const want = code[i] ?? '';
      if (b.nativeElement.value !== want) b.nativeElement.value = want;
    });
  }

  protected typed(i: number, event: Event): void {
    const input = event.target as HTMLInputElement;
    const digits = input.value.replace(/\D/g, '');
    if (digits.length > 1) {
      this.fill(digits); // a whole code, from autofill
      return;
    }
    // The code has no gaps: a digit goes in the first empty box at or before this one.
    const code = this.value();
    const at = Math.min(i, code.length);
    const next = digits
      ? code.slice(0, at) + digits + code.slice(at + 1)
      : code.slice(0, at) + code.slice(at + 1);
    this.value.set(next.slice(0, 6));
    this.show(this.value());
    if (digits) this.focus(Math.min(at + 1, 5));
  }

  protected key(i: number, event: KeyboardEvent): void {
    const input = event.target as HTMLInputElement;
    if (event.key === 'Backspace' && !input.value && i > 0) {
      event.preventDefault();
      this.value.set(this.value().slice(0, i - 1));
      this.show(this.value());
      this.focus(i - 1);
    } else if (event.key === 'ArrowLeft' && i > 0) {
      this.focus(i - 1);
    } else if (event.key === 'ArrowRight' && i < 5) {
      this.focus(i + 1);
    }
  }

  protected paste(event: ClipboardEvent): void {
    const digits = (event.clipboardData?.getData('text') ?? '').replace(/\D/g, '');
    if (!digits) return;
    event.preventDefault();
    this.fill(digits);
  }

  private fill(digits: string): void {
    const code = digits.slice(0, 6);
    this.value.set(code);
    this.show(code);
    this.focus(Math.min(code.length, 5));
  }

  focus(i = 0): void {
    this.boxes()[i]?.nativeElement.focus();
  }
}
