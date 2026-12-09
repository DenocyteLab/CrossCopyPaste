import { ApiError } from './api';

/**
 * Parts of the page that load only when needed. After a server update the
 * files this page knows are gone, so loading one fails: Session hears of it
 * and shows "This page is out of date".
 */
let failed: (() => void) | null = null;

/** Session: called when a part fails to load. */
export function whenLoadFails(fn: () => void): void {
  failed = fn;
}

/**
 * An import() of a part that loads on demand: a failure is heard, and passed
 * on as the server that can't be reached (not the browser's own words; if
 * the page is out of date, the banner says so).
 */
export function lazy<T>(load: Promise<T>): Promise<T> {
  return load.catch(() => {
    failed?.();
    throw new ApiError(0, "Can't reach the server. Check your connection.");
  });
}
