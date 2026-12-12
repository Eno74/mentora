/**
 * The colour theme: the system's (light or dark as the computer is set), or always light, or always dark. Kept in the
 * browser; the style sheet reads it as data-theme on <html> (none: the system's).
 */
export type Theme = 'system' | 'light' | 'dark';

const KEY = 'mentora.theme';
const ORDER: Theme[] = ['system', 'light', 'dark'];

export const THEME_LABEL: Record<Theme, string> = { system: '시스템 테마', light: '라이트 테마', dark: '다크 테마' };

type Store = Pick<Storage, 'getItem' | 'setItem'>;

export function loadTheme(store: Store = localStorage): Theme {
  const kept = store.getItem(KEY);
  return kept === 'light' || kept === 'dark' ? kept : 'system';
}

/** Puts `theme` on the page and keeps it. */
export function applyTheme(theme: Theme, root: HTMLElement = document.documentElement, store?: Store): void {
  if (theme === 'system') delete root.dataset.theme;
  else root.dataset.theme = theme;
  store?.setItem(KEY, theme);
}

/** The theme after `theme` in the button's cycle: system → light → dark → system. */
export function nextTheme(theme: Theme): Theme {
  return ORDER[(ORDER.indexOf(theme) + 1) % ORDER.length] ?? 'system';
}
