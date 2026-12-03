import { ApiError } from '../../core/api';

/** What to say when a Cloud request fails. */
export function cloudError(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 401) return 'Wrong email or password.';
    if (e.status === 429) return 'Too many tries. Wait a moment and try again.';
    return e.message;
  }
  return e instanceof Error ? e.message : String(e);
}

/** Seconds as a countdown: 60 is "1:00", 42 is "0:42". */
export function countdown(seconds: number): string {
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
}
