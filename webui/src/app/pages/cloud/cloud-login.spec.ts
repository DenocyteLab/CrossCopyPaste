import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { ApiError } from '../../core/api';
import { Session } from '../../core/session';
import { CloudLogin, offerDelay } from './cloud-login';

describe('offering passkeys on the sign-in page', () => {
  let calls: { picked?: () => void; ok: (unlocked: boolean) => void; fail: (e: unknown) => void }[];

  function page(): CloudLogin {
    const session = {
      status: signal({ passkeys: true }),
      home: '/app',
      signInWithPasskey: (_stay: () => boolean, _signal?: AbortSignal, picked?: () => void) =>
        new Promise<boolean>((ok, fail) => calls.push({ picked, ok, fail })),
    };
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Session, useValue: session }],
    });
    vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    return TestBed.runInInjectionContext(() => new CloudLogin());
  }

  beforeEach(() => {
    calls = [];
    vi.useFakeTimers();
    vi.stubGlobal('PublicKeyCredential', { isConditionalMediationAvailable: async () => true });
    Object.defineProperty(navigator, 'credentials', { value: {}, configurable: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    delete (navigator as { credentials?: unknown }).credentials;
  });

  it('waits longer each time, up to two minutes', () => {
    expect([1, 2, 3, 4, 5, 6, 10].map(offerDelay)).toEqual([
      5000, 10_000, 20_000, 40_000, 80_000, 120_000, 120_000,
    ]);
  });

  it('doesn’t ask again at once when the server can’t be reached', async () => {
    const login = page();
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.length).toBe(1);
    calls[0].fail(new ApiError(0, 'Can’t reach the server.'));
    await vi.advanceTimersByTimeAsync(1000);
    expect(calls.length).toBe(1);
    // The 10-second timer tries again, then waits longer each time.
    await vi.advanceTimersByTimeAsync(9000);
    expect(calls.length).toBe(2);
    calls[1].fail(new ApiError(502, 'The server answered 502.'));
    await vi.advanceTimersByTimeAsync(10_000);
    expect(calls.length).toBe(3);
    calls[2].fail(new ApiError(0, 'Can’t reach the server.'));
    await vi.advanceTimersByTimeAsync(10_000);
    expect(calls.length).toBe(3);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(calls.length).toBe(4);
    login.ngOnDestroy();
  });

  it('asks again at once after a picked passkey failed', async () => {
    const login = page();
    await vi.advanceTimersByTimeAsync(0);
    calls[0].picked?.();
    calls[0].fail(new ApiError(401, 'That passkey isn’t on any account.'));
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.length).toBe(2);
    login.ngOnDestroy();
  });

  it('offers passkeys again after the button failed, not after it signed in', async () => {
    const login = page();
    const press = () => (login as unknown as { passkey: () => Promise<void> }).passkey();
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.length).toBe(1); // in the email field
    let pressed = press();
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.length).toBe(2);
    calls[1].fail(new ApiError(401, 'That passkey isn’t on any account.'));
    await pressed;
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.length).toBe(3); // offered again

    pressed = press();
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.length).toBe(4);
    calls[3].ok(true);
    await pressed;
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.length).toBe(4); // signed in: the page is gone
    login.ngOnDestroy();
  });

  it('lets the buttons work again when a picked passkey fails after a new offer', async () => {
    const login = page();
    const busy = (login as unknown as { busy: () => string }).busy;
    await vi.advanceTimersByTimeAsync(0);
    calls[0].picked?.();
    expect(busy()).toBe('passkey');
    // A new challenge is asked for while the picked passkey's answer is on its way.
    await vi.advanceTimersByTimeAsync(2 * 60_000 + 10_000);
    expect(calls.length).toBe(2);
    calls[0].fail(new ApiError(401, 'That passkey isn’t on any account.'));
    await vi.advanceTimersByTimeAsync(0);
    expect(busy()).toBe('');
    login.ngOnDestroy();
  });

  it('doesn’t ask for a new challenge while the email field may be showing passkeys', async () => {
    const email = document.createElement('input');
    email.id = 'email';
    document.body.append(email);
    email.focus();
    const login = page();
    await vi.advanceTimersByTimeAsync(3 * 60_000);
    expect(calls.length).toBe(1);
    email.blur();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(calls.length).toBe(2);
    login.ngOnDestroy();
    email.remove();
  });
});
