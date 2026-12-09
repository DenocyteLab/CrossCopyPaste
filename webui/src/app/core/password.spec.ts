import { checkPassword, passwordOk } from './password';

describe('password rules', () => {
  it('asks for 10 characters, upper and lower case, and a number', () => {
    expect(passwordOk('Correct horse 9')).toBe(true);
    expect(passwordOk('Áccented ñ 7x')).toBe(true);
    expect(checkPassword('short A1a')).toEqual({
      length: false,
      upper: true,
      lower: true,
      digit: true,
    });
    expect(checkPassword('all lowercase 123')).toEqual({
      length: true,
      upper: false,
      lower: true,
      digit: true,
    });
    expect(checkPassword('ALL UPPERCASE 123')).toEqual({
      length: true,
      upper: true,
      lower: false,
      digit: true,
    });
    expect(checkPassword('No digits here at all')).toEqual({
      length: true,
      upper: true,
      lower: true,
      digit: false,
    });
    // Symbols are allowed, never required.
    expect(passwordOk('Plain words 42 ok')).toBe(true);
    expect(passwordOk('Sym!bols #42 too')).toBe(true);
  });
});
