import { Dialog } from '@angular/cdk/dialog';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  Injector,
  computed,
  inject,
  signal,
} from '@angular/core';
import { Api, ApiError, ClipEnvelope } from '../../core/api';
import { ClipboardService } from '../../core/clipboard';
import { DeviceKind, ago, appInfo, chars, duration } from '../../core/format';
import { DecryptError, OpenClip, countChars, decryptClip, encryptClip } from '../../core/keys';
import { poll, ticker } from '../../core/poll';
import { Reports } from '../../core/reports';
import { Session } from '../../core/session';
import { clipWords } from '../../core/words';
import { unlocked } from '../../dialogs/open-unlock';
import { Icon } from '../../ui/icon';

const HIDE_KEY = 'ccopy-hide-clip';

/** The current clip, decrypted here, and a box to send one. */
@Component({
  selector: 'ccopy-clip-card',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrl: './clip-card.css',
  templateUrl: './clip-card.html',
})
export class ClipCard {
  private readonly api = inject(Api);
  private readonly session = inject(Session);
  protected readonly clipboard = inject(ClipboardService);
  private readonly reports = inject(Reports);
  private readonly dialog = inject(Dialog);
  private readonly injector = inject(Injector);
  protected readonly locked = this.session.locked;

  private readonly envelope = signal<ClipEnvelope | null>(null);
  private readonly fetchedAt = signal(Date.now());
  protected readonly loaded = signal(false);
  private readonly clip = signal<OpenClip | null>(null);
  protected readonly text = computed(() => this.clip()?.text ?? null);
  protected readonly decryptError = signal('');
  protected readonly hidden = signal(readHidden());
  protected readonly copied = signal(false);
  protected readonly draft = signal('');
  protected readonly sending = signal(false);
  protected readonly error = signal('');
  /** The last check for a clip failed: gone once one works. */
  protected readonly loadError = signal('');
  protected readonly notice = signal('');
  private readonly now = signal(Date.now());
  private readonly refresh: () => void;
  private copyTimer?: ReturnType<typeof setTimeout>;
  private noticeTimer?: ReturnType<typeof setTimeout>;

  protected readonly hasClip = computed(() => this.envelope() !== null);
  /** Cloud: how much a clip may hold, in words. */
  protected readonly sizeNote = computed(() => {
    const bytes = this.session.status()?.limits?.clipBytes;
    return this.session.cloud && bytes ? ` Up to ${clipWords(bytes)}.` : '';
  });
  protected readonly from = computed(() => this.clip()?.from || 'an unknown device');
  protected readonly fromKind = computed<DeviceKind>(() => {
    const app = this.clip()?.app;
    return app ? appInfo(app).kind : 'desktop';
  });
  protected readonly sentAgo = computed(() => {
    const clip = this.clip();
    return clip ? ago(clip.at, this.now()) : '';
  });
  protected readonly size = computed(() => chars(countChars(this.text() ?? '')));
  protected readonly expires = computed(() => {
    const env = this.envelope();
    if (!env) return '';
    return `Expires in ${duration(env.expiresIn * 1000 - (this.now() - this.fetchedAt()))}`;
  });
  protected readonly canSend = computed(() => this.draft().trim().length > 0 && !this.sending());

  constructor() {
    const destroyRef = inject(DestroyRef);
    this.refresh = poll(() => this.load(), 5000, destroyRef);
    ticker(15_000, destroyRef, (t) => this.now.set(t));
    destroyRef.onDestroy(() => {
      clearTimeout(this.copyTimer);
      clearTimeout(this.noticeTimer);
    });
  }

  private async load(): Promise<void> {
    if (this.locked()) return;
    try {
      const shown = this.envelope();
      // The clip shown (or found unreadable) isn't sent again while it's still the one waiting.
      const have = shown && (this.text() !== null || this.decryptError()) ? shown.iv : undefined;
      const answer = await this.session.authed(() => this.api.clip(have));
      this.loadError.set('');
      this.reports.online();
      this.fetchedAt.set(Date.now());
      this.now.set(Date.now());
      const prev = this.envelope();
      if (answer && 'unchanged' in answer) {
        if (prev && prev.iv === have) this.envelope.set({ ...prev, expiresIn: answer.expiresIn });
        return;
      }
      const env = answer;
      this.envelope.set(env);
      this.loaded.set(true);
      if (!env) {
        this.clip.set(null);
        this.decryptError.set('');
        return;
      }
      if (
        prev?.iv === env.iv &&
        prev.data === env.data &&
        (this.text() !== null || this.decryptError())
      )
        return;
      try {
        this.clip.set(
          await decryptClip(this.session.contentKey, env.iv, env.data, this.session.maxClipAge),
        );
        this.decryptError.set('');
      } catch (e) {
        this.clip.set(null);
        this.decryptError.set(e instanceof Error ? e.message : String(e));
        if (e instanceof DecryptError) this.reports.problem('decrypt-failed');
      }
    } catch (e) {
      if (e instanceof ApiError && e.status === 0) this.reports.offline();
      this.loadError.set(message(e));
    }
  }

  protected async unlock(): Promise<void> {
    if (await unlocked(this.session, this.dialog, this.injector)) this.refresh();
  }

  protected toggleHidden(): void {
    this.hidden.set(!this.hidden());
    try {
      localStorage.setItem(HIDE_KEY, this.hidden() ? '1' : '0');
    } catch {
      // storage blocked
    }
  }

  protected async copy(): Promise<void> {
    const text = this.text();
    if (text === null) return;
    this.error.set('');
    if (await this.clipboard.copy(text)) {
      this.copied.set(true);
      clearTimeout(this.copyTimer);
      this.copyTimer = setTimeout(() => this.copied.set(false), 1600);
    } else {
      this.error.set("Couldn't copy. Select the text and copy it yourself.");
      this.reports.problem('clipboard-failed');
    }
  }

  protected async clear(): Promise<void> {
    this.error.set('');
    try {
      await this.session.authed(() => this.api.clearClip());
      this.envelope.set(null);
      this.clip.set(null);
      this.decryptError.set('');
      this.refresh();
    } catch (e) {
      this.error.set(message(e));
    }
  }

  protected async paste(): Promise<void> {
    const text = await this.clipboard.paste();
    if (text) this.draft.set(text);
  }

  protected onKey(event: KeyboardEvent): void {
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      void this.send();
    }
  }

  protected async send(event?: Event): Promise<void> {
    event?.preventDefault();
    const text = this.draft();
    if (!text.trim() || this.sending()) return;
    this.sending.set(true);
    this.error.set('');
    try {
      const sealed = await encryptClip(this.session.contentKey, text);
      await this.session.authed(() => this.api.putClip(sealed));
      this.draft.set('');
      this.show(`Sent ${chars(sealed.chars)}.`);
      this.refresh();
    } catch (e) {
      const bytes = this.session.status()?.limits?.clipBytes;
      this.error.set(
        e instanceof ApiError && e.status === 413 && bytes
          ? `This clip is too long for ${this.session.status()?.mode === 'cloud' ? 'your plan' : 'your server'}, which takes clips of up to ${clipWords(bytes)}.`
          : message(e),
      );
    } finally {
      this.sending.set(false);
    }
  }

  private show(text: string): void {
    this.notice.set(text);
    clearTimeout(this.noticeTimer);
    this.noticeTimer = setTimeout(() => this.notice.set(''), 4000);
  }
}

function readHidden(): boolean {
  try {
    return localStorage.getItem(HIDE_KEY) === '1';
  } catch {
    return false;
  }
}

function message(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
