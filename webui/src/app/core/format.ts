/** Wording for numbers and times, as in the design. */

import { signal } from '@angular/core';

const phoneQuery = typeof matchMedia === 'function' ? matchMedia('(max-width: 640px)') : null;
/**
 * Phone-sized, as the layouts are from 640px down: times then take their
 * short form ("12m ago"). A signal, so they change with the screen (a tablet
 * turned).
 */
export const phoneSized = signal(phoneQuery?.matches ?? false);
phoneQuery?.addEventListener?.('change', (e) => phoneSized.set(e.matches));

/** How long a device's name may be, in characters (code points, as the server counts them). */
export const MAX_NAME = 24;

/** A name cut to MAX_NAME, without the spaces a cut can leave at its end: never refused (the server cuts too). */
export function cutName(s: string): string {
  const points = [...s];
  return points.length <= MAX_NAME ? s : points.slice(0, MAX_NAME).join('').trimEnd();
}

export function chars(n: number): string {
  return `${n.toLocaleString()} ${n === 1 ? 'character' : 'characters'}`;
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

function startOfDay(t: number): number {
  const d = new Date(t);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
}

/**
 * "Just now", "2 min ago", "3 h ago", "Yesterday", "3 days ago", "29 Nov"; on
 * a phone the short form (agoShort).
 */
export function ago(then: number, now: number): string {
  if (phoneSized()) return agoShort(then, now);
  const d = Math.max(0, now - then);
  if (d < MINUTE) return 'Just now';
  if (d < HOUR) return `${Math.floor(d / MINUTE)} min ago`;
  const days = Math.round((startOfDay(now) - startOfDay(then)) / DAY);
  if (days === 0) return `${Math.floor(d / HOUR)} h ago`;
  if (days === 1) return 'Yesterday';
  if (days < 7) return `${days} days ago`;
  return new Date(then).toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
}

/**
 * ago(), short, on a phone: "Now", "12m ago", "3h ago", "2d ago", "29 Nov".
 * Beside a device's name it's always this, as that line is short anywhere.
 */
export function agoShort(then: number, now: number): string {
  const d = Math.max(0, now - then);
  if (d < MINUTE) return 'Now';
  if (d < HOUR) return `${Math.floor(d / MINUTE)}m ago`;
  const days = Math.round((startOfDay(now) - startOfDay(then)) / DAY);
  if (days === 0) return `${Math.floor(d / HOUR)}h ago`;
  if (days < 7) return `${days}d ago`;
  return new Date(then).toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
}

/** "Today, 2:32 PM" or "29 Nov, 9:14 PM" (with the year if it isn't this one). */
export function when(then: number, now: number): string {
  const time = new Date(then).toLocaleTimeString(undefined, {
    hour: 'numeric',
    minute: '2-digit',
    hour12: true,
  });
  if (startOfDay(then) === startOfDay(now)) return `Today, ${time}`;
  const sameYear = new Date(then).getFullYear() === new Date(now).getFullYear();
  const date = new Date(then).toLocaleDateString(undefined, {
    day: 'numeric',
    month: 'short',
    year: sameYear ? undefined : 'numeric',
  });
  return `${date}, ${time}`;
}

/** "8 min", "45 s", "1 h 20 min". */
export function duration(ms: number): string {
  const s = Math.max(0, Math.ceil(ms / 1000));
  if (s < 60) return `${s} s`;
  const m = Math.ceil(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
}

/** "9:41" */
export function countdown(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

/** The server's version for the footer: "v0.2.0", or "edge 931e526" for a test build (the :edge image). */
export function serverVersion(v: string | undefined): string {
  if (!v) return '';
  const edge = /^edge-([0-9a-f]{7})/.exec(v);
  if (edge) return `edge ${edge[1]}`;
  return /^\d/.test(v) ? `v${v}` : v;
}

export type DeviceKind = 'android' | 'iphone' | 'desktop' | 'terminal' | 'laptop';

/** What the local / web badge on a device says (its tooltip and accessible name). */
export function viaLabel(via: 'local' | 'web', host: string | undefined): string {
  if (via === 'local') {
    return host
      ? `Local: connects at ${host}, only on your home network`
      : 'Local: only on your home network';
  }
  return host ? `Web: connects through ${host}, from anywhere` : 'Web: connects from anywhere';
}

/** From the app a device reports, like "android/0.2.0". */
export function appInfo(app: string | undefined): {
  label: string;
  kind: DeviceKind;
  version: string;
} {
  const [name = '', version = ''] = (app ?? '').split('/', 2);
  switch (name) {
    case 'android':
      return { label: 'Android app', kind: 'android', version };
    case 'ios':
      return { label: 'iPhone app', kind: 'iphone', version };
    case 'windows':
      return { label: 'Windows app', kind: 'desktop', version };
    case 'cli':
      return { label: 'Command line', kind: 'terminal', version };
    case 'macos':
      return { label: 'Mac app', kind: 'laptop', version };
    case '':
      return { label: 'Not connected yet', kind: 'laptop', version };
    default:
      return { label: name, kind: 'laptop', version };
  }
}

/** A date like "1 Dec 2026". */
export function day(t: number): string {
  return new Date(t).toLocaleDateString(undefined, {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
  });
}

/** The day something began: "today", "yesterday" or "28 Nov". */
export function sinceDay(then: number, now: number): string {
  const days = Math.round((startOfDay(now) - startOfDay(then)) / DAY);
  if (days <= 0) return 'today';
  if (days === 1) return 'yesterday';
  return new Date(then).toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
}

/** When something was last used: "today", "yesterday", "3 days ago" or "on 1 Dec 2026". */
export function usedOn(then: number, now: number): string {
  const days = Math.round((startOfDay(now) - startOfDay(then)) / DAY);
  if (days <= 0) return 'today';
  if (days === 1) return 'yesterday';
  if (days < 7) return `${days} days ago`;
  return `on ${day(then)}`;
}
