import { Injectable, signal } from '@angular/core';

export type Theme = 'dark' | 'light';

const KEY = 'ccopy-theme-picked';
const BACKGROUND: Record<Theme, string> = { dark: '#0F0D0A', light: '#FFFBF3' };

/**
 * Follows the device's theme, also while the page is open (public/theme.js
 * applies it early). The button picks the other one, remembered in this
 * browser; picking the device's own again goes back to following it.
 */
@Injectable({ providedIn: 'root' })
export class ThemeService {
  private readonly light = matchMedia('(prefers-color-scheme: light)');
  readonly theme = signal<Theme>(
    document.documentElement.dataset['theme'] === 'light' ? 'light' : 'dark',
  );

  constructor() {
    const follow = () => this.show(picked() ?? this.device());
    this.light.addEventListener('change', follow);
    // Picked in another tab.
    window.addEventListener('storage', (e) => {
      if (e.key === KEY || e.key === null) follow();
    });
  }

  toggle(): void {
    const next: Theme = this.theme() === 'dark' ? 'light' : 'dark';
    this.show(next);
    try {
      if (next === this.device()) localStorage.removeItem(KEY);
      else localStorage.setItem(KEY, next);
    } catch {
      // storage blocked: it lasts until the page reloads
    }
  }

  private device(): Theme {
    return this.light.matches ? 'light' : 'dark';
  }

  private show(theme: Theme): void {
    this.theme.set(theme);
    document.documentElement.dataset['theme'] = theme;
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', BACKGROUND[theme]);
  }
}

function picked(): Theme | null {
  try {
    const p = localStorage.getItem(KEY);
    return p === 'light' || p === 'dark' ? p : null;
  } catch {
    return null;
  }
}
