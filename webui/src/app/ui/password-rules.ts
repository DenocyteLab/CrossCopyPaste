import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { checkPassword, passwordRuleLabels } from '../core/password';
import { Icon } from './icon';

/** A new password's rules, each ticked as it's met, with a bar of how many are. */
@Component({
  selector: 'ccopy-password-rules',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: `
    :host {
      display: flex;
      flex-direction: column;
      gap: 10px;
    }
    .bar {
      display: flex;
      gap: 6px;
    }
    .bar span {
      flex: 1;
      height: 6px;
      border-radius: 3px;
      background: var(--border);
      transition: background 0.15s;
    }
    .bar span.on {
      background: var(--accent);
    }
    ul {
      margin: 0;
      padding: 0;
      list-style: none;
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: 8px 12px;
    }
    li {
      display: flex;
      align-items: center;
      gap: 8px;
      font-size: 13px;
      color: var(--text-2);
    }
    li.met {
      color: var(--text);
    }
    .mark {
      width: 18px;
      height: 18px;
      flex: none;
      border-radius: 50%;
      border: 1.5px solid var(--field-border);
      display: inline-flex;
      align-items: center;
      justify-content: center;
    }
    li.met .mark {
      border: 0;
      background: var(--ok);
      color: #fff;
    }
    @media (max-width: 400px) {
      ul {
        grid-template-columns: 1fr;
      }
    }
  `,
  template: `
    <div class="bar" aria-hidden="true">
      @for (on of segments(); track $index) {
        <span [class.on]="on"></span>
      }
    </div>
    <ul aria-label="Password rules">
      @for (rule of rules(); track rule.key) {
        <li [class.met]="rule.met">
          <span class="mark">
            @if (rule.met) {
              <ccopy-icon name="check" [size]="12" [stroke]="3.4" />
            }
          </span>
          <span
            >{{ rule.label
            }}<span class="visually-hidden">{{ rule.met ? ': done' : ': not yet' }}</span></span
          >
        </li>
      }
    </ul>
  `,
})
export class PasswordRules {
  readonly password = input.required<string>();
  protected readonly rules = computed(() => {
    const met = checkPassword(this.password());
    return passwordRuleLabels.map((r) => ({ ...r, met: met[r.key] }));
  });
  protected readonly segments = computed(() => {
    const n = this.rules().filter((r) => r.met).length;
    return [0, 1, 2, 3].map((i) => i < n);
  });
}
