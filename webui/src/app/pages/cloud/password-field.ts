import { ChangeDetectionStrategy, Component, input, model, signal } from '@angular/core';
import { Icon } from '../../ui/icon';

/** A password box with a show/hide button. */
@Component({
  selector: 'ccopy-password-field',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './auth.css',
  styles: ':host { display: block; }',
  template: `
    <div class="input" [class.invalid]="invalid()">
      <input
        [id]="inputId()"
        [type]="show() ? 'text' : 'password'"
        [attr.autocomplete]="autocomplete()"
        [value]="value()"
        (input)="value.set($any($event.target).value)"
        [attr.aria-invalid]="invalid()"
        [attr.aria-describedby]="describedBy() || null"
      />
      <button
        type="button"
        class="btn btn-icon btn-ghost"
        (click)="show.set(!show())"
        [attr.aria-label]="show() ? 'Hide password' : 'Show password'"
      >
        <ccopy-icon [name]="show() ? 'eye-off' : 'eye'" [size]="20" />
      </button>
    </div>
  `,
})
export class PasswordField {
  readonly value = model('');
  readonly inputId = input('password');
  readonly autocomplete = input('current-password');
  readonly invalid = input(false);
  readonly describedBy = input('');
  protected readonly show = signal(false);
}
