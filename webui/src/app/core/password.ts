/**
 * A new password's rules: at least 10 characters, an uppercase letter, a
 * lowercase letter and a number. Symbols are welcome but not asked for.
 * Only the browser can check: the password never leaves it.
 */
export interface PasswordRules {
  length: boolean;
  upper: boolean;
  lower: boolean;
  digit: boolean;
}

export const passwordRuleLabels: { key: keyof PasswordRules; label: string }[] = [
  { key: 'length', label: 'At least 10 characters' },
  { key: 'upper', label: 'An uppercase letter' },
  { key: 'lower', label: 'A lowercase letter' },
  { key: 'digit', label: 'A number' },
];

export function checkPassword(password: string): PasswordRules {
  return {
    length: [...password].length >= 10,
    upper: /\p{Lu}/u.test(password),
    lower: /\p{Ll}/u.test(password),
    digit: /\p{Nd}/u.test(password),
  };
}

export function passwordOk(password: string): boolean {
  return Object.values(checkPassword(password)).every(Boolean);
}
