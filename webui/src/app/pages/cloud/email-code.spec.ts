import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { ApiError } from '../../core/api';
import { Session } from '../../core/session';
import { CloudReset } from './cloud-reset';
import { CloudSignup } from './cloud-signup';

/** What the pages have in common, to drive them without a screen. */
interface Page {
  email: { set(v: string): void };
  code: { set(v: string): void };
  password: { set(v: string): void };
  submit(event: Event): Promise<void>;
  resend(): Promise<void>;
  restart?(): void;
  ngOnDestroy(): void;
}

describe('an emailed code', () => {
  let finished: unknown[];
  /** The attempt each request for a code was sent with. */
  let sentWith: (string | undefined)[];
  /** What finishing answers, if not OK. */
  let refuse: ApiError | null;

  function page<T>(type: new () => T): Page {
    // As the server: a new attempt the first time, then the same one.
    const ask = async (_email: string, attempt?: string) => {
      sentWith.push(attempt);
      return attempt ?? `attempt-${sentWith.length}`;
    };
    const session = {
      home: '/app',
      startSignUp: ask,
      startReset: ask,
      finishSignUp: async (...args: unknown[]) => {
        finished = args;
        if (refuse) throw refuse;
      },
      finishReset: async (...args: unknown[]) => void (finished = args),
    };
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Session, useValue: session }],
    });
    vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    return TestBed.runInInjectionContext(() => new type()) as unknown as Page;
  }

  beforeEach(() => {
    finished = [];
    sentWith = [];
    refuse = null;
  });
  afterEach(() => TestBed.resetTestingModule());

  it('keeps one attempt for a new account, also for a new code', async () => {
    const signup = page(CloudSignup);
    signup.email.set('a@example.com');
    await signup.submit(new Event('submit'));
    await signup.resend(); // "Send a new one"
    signup.code.set('123456');
    await signup.submit(new Event('submit'));
    signup.password.set('Correct-Horse-9');
    await signup.submit(new Event('submit'));
    expect(sentWith).toEqual([undefined, 'attempt-1']);
    expect(finished).toEqual(['a@example.com', 'attempt-1', '123456', 'Correct-Horse-9', true]);
    signup.ngOnDestroy();
  });

  it('goes back to the code, where a new one can be sent, when it’s wrong or ran out', async () => {
    for (const status of [400, 410]) {
      const signup = page(CloudSignup);
      const step = (signup as unknown as { step: () => string }).step;
      signup.email.set('a@example.com');
      await signup.submit(new Event('submit'));
      signup.code.set('123456');
      await signup.submit(new Event('submit'));
      signup.password.set('Correct-Horse-9');
      refuse = new ApiError(status, 'This code expired: ask for a new one.');
      await signup.submit(new Event('submit'));
      expect(step()).toBe('code');
      signup.ngOnDestroy();
      TestBed.resetTestingModule();
    }
  });

  it('starts a new attempt for another address', async () => {
    const signup = page(CloudSignup);
    signup.email.set('a@example.com');
    await signup.submit(new Event('submit'));
    signup.restart?.(); // "Use a different address"
    signup.email.set('b@example.com');
    await signup.submit(new Event('submit'));
    await signup.resend();
    expect(sentWith).toEqual([undefined, undefined, 'attempt-2']);
    signup.ngOnDestroy();
  });

  it('keeps one attempt to reset the password, also for new codes', async () => {
    const reset = page(CloudReset);
    reset.email.set(' a@example.com ');
    await reset.submit(new Event('submit'));
    await reset.resend();
    await reset.resend();
    reset.code.set('654321');
    reset.password.set('Correct-Horse-9');
    await reset.submit(new Event('submit'));
    expect(sentWith).toEqual([undefined, 'attempt-1', 'attempt-1']);
    expect(finished).toEqual(['a@example.com', 'attempt-1', '654321', 'Correct-Horse-9', false]);
    reset.ngOnDestroy();
  });
});
