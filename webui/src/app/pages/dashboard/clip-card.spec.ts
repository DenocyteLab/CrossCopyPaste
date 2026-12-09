import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Api, ApiError, ClipEnvelope, ClipUnchanged } from '../../core/api';
import { encryptClip, newContentKey } from '../../core/keys';
import { Reports } from '../../core/reports';
import { Session } from '../../core/session';
import { ClipCard } from './clip-card';

describe('the clipboard card', () => {
  afterEach(() => TestBed.resetTestingModule());

  it('stops saying it can’t reach the server once a check works, and keeps other errors', async () => {
    let offline = true;
    TestBed.configureTestingModule({
      providers: [
        {
          provide: Api,
          useValue: {
            clip: async (): Promise<ClipEnvelope | null> => {
              if (offline) throw new ApiError(0, 'Can’t reach the server. Check your connection.');
              return null;
            },
          },
        },
        {
          provide: Session,
          useValue: {
            locked: signal(false),
            status: signal(null),
            cloud: false,
            authed: <T>(f: () => Promise<T>) => f(),
          },
        },
        {
          provide: Reports,
          useValue: { online: () => undefined, offline: () => undefined, problem: () => undefined },
        },
      ],
    });
    const card = TestBed.runInInjectionContext(() => new ClipCard()) as unknown as {
      error: { (): string; set(v: string): void };
      loadError: () => string;
      load(): Promise<void>;
    };
    // The first check, as the card opens, fails.
    await vi.waitFor(() =>
      expect(card.loadError()).toBe('Can’t reach the server. Check your connection.'),
    );

    card.error.set('This clip is too long for your plan, which takes clips of up to about 2,500 words.');
    offline = false;
    await card.load(); // nothing waiting
    expect(card.loadError()).toBe('');
    expect(card.error()).toBe('This clip is too long for your plan, which takes clips of up to about 2,500 words.');
  });

  it('doesn’t download the clip it shows again', async () => {
    const content = await newContentKey();
    const sealed = await encryptClip(content, 'Hello');
    const asked: (string | undefined)[] = [];
    TestBed.configureTestingModule({
      providers: [
        {
          provide: Api,
          useValue: {
            clip: async (have?: string): Promise<ClipEnvelope | ClipUnchanged | null> => {
              asked.push(have);
              return have === sealed.iv
                ? { unchanged: true, expiresIn: 60 }
                : { iv: sealed.iv, data: sealed.data, expiresIn: 90 };
            },
          },
        },
        {
          provide: Session,
          useValue: {
            locked: signal(false),
            status: signal(null),
            cloud: false,
            contentKey: content,
            maxClipAge: 25 * 60 * 60_000,
            authed: <T>(f: () => Promise<T>) => f(),
          },
        },
        {
          provide: Reports,
          useValue: { online: () => undefined, offline: () => undefined, problem: () => undefined },
        },
      ],
    });
    const card = TestBed.runInInjectionContext(() => new ClipCard()) as unknown as {
      text: () => string | null;
      envelope: () => ClipEnvelope | null;
      load(): Promise<void>;
    };
    await vi.waitFor(() => expect(card.text()).toBe('Hello'));
    await card.load();
    expect(asked).toEqual([undefined, sealed.iv]);
    expect(card.text()).toBe('Hello');
    expect(card.envelope()?.expiresIn).toBe(60);
  });
});
