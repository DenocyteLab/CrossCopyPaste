import { DialogRef } from '@angular/cdk/dialog';
import { TestBed } from '@angular/core/testing';
import { ApiError } from '../core/api';
import { Session } from '../core/session';
import { ChangeSecretDialog } from './change-secret-dialog';

const SECRET = 'ABCD-EFGH-JKMN-PQRS-TVWX-YZ23';

describe('changing the secret', () => {
  afterEach(() => TestBed.resetTestingModule());

  function open(changeSecret: (current: Uint8Array, next: Uint8Array) => Promise<void>) {
    TestBed.configureTestingModule({
      providers: [
        { provide: DialogRef, useValue: { close: () => undefined, disableClose: false } },
        { provide: Session, useValue: { changeSecret } },
      ],
    });
    return TestBed.runInInjectionContext(() => new ChangeSecretDialog()) as unknown as {
      step: () => string;
      current: { set(v: string): void };
      currentError: () => string;
      saved: { set(v: boolean): void };
      next(): void;
      change(): Promise<void>;
    };
  }

  it('asks for the current secret first, and signs with it', async () => {
    let got: Uint8Array | undefined;
    const d = open(async (current) => {
      got = current;
    });
    d.next();
    expect(d.step()).toBe('confirm');
    expect(d.currentError()).toBe('Enter your secret.');
    d.current.set('not a secret');
    d.next();
    expect(d.currentError()).toContain("That isn't a secret");

    d.current.set(SECRET);
    d.next();
    expect(d.step()).toBe('save');
    d.saved.set(true);
    await d.change();
    expect(d.step()).toBe('done');
    expect(got?.length).toBeGreaterThan(0);
  });

  it('goes back to the field when the current secret is wrong', async () => {
    const d = open(async () => {
      throw new ApiError(403, "that secret doesn't match");
    });
    d.current.set(SECRET);
    d.next();
    d.saved.set(true);
    await d.change();
    expect(d.step()).toBe('confirm');
    expect(d.currentError()).toBe("That secret doesn't match.");
  });
});
