import { DestroyRef } from '@angular/core';

/**
 * Runs fn now and then every `ms` while the page is visible (and at once
 * when it becomes visible again), until destroyed. Calls never overlap.
 */
export function poll(fn: () => Promise<unknown>, ms: number, destroyRef: DestroyRef): () => void {
  let running = false;
  let stopped = false;
  const tick = async () => {
    if (running || stopped || document.visibilityState !== 'visible') return;
    running = true;
    try {
      await fn();
    } catch {
      // the caller shows its own errors
    } finally {
      running = false;
    }
  };
  const timer = setInterval(tick, ms);
  const onVisible = () => void tick();
  document.addEventListener('visibilitychange', onVisible);
  const stop = () => {
    stopped = true;
    clearInterval(timer);
    document.removeEventListener('visibilitychange', onVisible);
  };
  destroyRef.onDestroy(stop);
  void tick();
  return () => void tick();
}

/** A clock that ticks every `ms`, for "2 min ago" labels. */
export function ticker(ms: number, destroyRef: DestroyRef, onTick: (now: number) => void): void {
  const timer = setInterval(() => onTick(Date.now()), ms);
  destroyRef.onDestroy(() => clearInterval(timer));
}
