import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { Api, ApiError, Status } from './api';
import { Session } from './session';

describe('the session', () => {
  it('guesses nothing when the server can’t be reached, and tries again next time', async () => {
    const answers: (Status | Error)[] = [
      new ApiError(0, 'Can’t reach the server.'),
      { mode: 'cloud', setUp: false, signedIn: false, version: '0.3.0' },
    ];
    let calls = 0;
    const api = {
      status: async () => {
        const a = answers[calls++];
        if (a instanceof Error) throw a;
        return a;
      },
    };
    TestBed.configureTestingModule({
      providers: [provideRouter([]), { provide: Api, useValue: api }],
    });
    const session = TestBed.inject(Session);

    expect(await session.ready()).toBe(false);
    expect(session.status()).toBeNull();
    expect(session.offline()).toBe(true);

    expect(await session.ready()).toBe(true);
    expect(session.cloud).toBe(true);
    expect(session.offline()).toBe(false);

    expect(await session.ready()).toBe(true);
    expect(calls).toBe(2);
  });
});
