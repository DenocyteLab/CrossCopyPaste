import { Injectable, inject } from '@angular/core';
import { Api } from './api';
import { Session } from './session';

/** The kinds of problem the server takes reports about (server/internal/relay/reports.go). */
export type ProblemKind = 'decrypt-failed' | 'offline' | 'clipboard-failed';

/**
 * Tells the server what kind of problem happened here, never what was copied,
 * unless the account turned problem reports off. At most one of each kind
 * every 10 minutes.
 */
@Injectable({ providedIn: 'root' })
export class Reports {
  private readonly api = inject(Api);
  private readonly session = inject(Session);
  private readonly last = new Map<ProblemKind, number>();
  /** Couldn't reach the server: reported once it can be reached again. */
  private wasOffline = false;

  problem(kind: ProblemKind): void {
    if (!this.session.signedIn || this.session.status()?.reports === false) return;
    const now = Date.now();
    if (now - (this.last.get(kind) ?? 0) < 10 * 60_000) return;
    this.last.set(kind, now);
    this.api.report(kind).catch(() => undefined);
  }

  /** A request couldn't reach the server. */
  offline(): void {
    this.wasOffline = true;
  }

  /** A request reached the server: if one before couldn't, say so now. */
  online(): void {
    if (!this.wasOffline) return;
    this.wasOffline = false;
    this.problem('offline');
  }
}
