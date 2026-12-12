import { createContext } from 'react';

/**
 * A place in the app's sidebar a page can fill with a list of its own (the lecture's pages). Null on a narrow screen's
 * top bar and before the sidebar is mounted.
 */
export const SidebarSlot = createContext<HTMLElement | null>(null);

/**
 * The lecture folds the sidebar away so the PDF and the note have the whole window; `open` brings it back. Null where
 * the sidebar is never folded.
 */
export const SidebarFold = createContext<{ folded: boolean; open: () => void } | null>(null);

export function PanelIcon() {
  return (
    <svg className="icon" width="18" height="18" viewBox="0 0 20 20" aria-hidden="true" {...stroke}>
      <rect x="3" y="4" width="14" height="12" rx="2.5" />
      <path d="M8 4v12" />
    </svg>
  );
}

const stroke = {
  fill: 'none',
  stroke: 'currentColor',
  strokeWidth: 1.7,
  strokeLinecap: 'round',
  strokeLinejoin: 'round',
} as const;

/** The app's mark: an open book on a rounded square. */
export function LogoMark() {
  return (
    <svg className="logo-mark" width="28" height="28" viewBox="0 0 28 28" aria-hidden="true">
      <rect width="28" height="28" rx="8" fill="currentColor" />
      <path d="M7 9.2c2.6-.9 4.9-.6 7 1v10c-2.1-1.6-4.4-1.9-7-1z" />
      <path d="M21 9.2c-2.6-.9-4.9-.6-7 1v10c2.1-1.6 4.4-1.9 7-1z" opacity=".72" />
    </svg>
  );
}

export function CoursesIcon() {
  return (
    <svg className="icon" width="20" height="20" viewBox="0 0 20 20" aria-hidden="true" {...stroke}>
      <path d="M3 4.5c2.4-.8 4.7-.5 7 1.2v10.5c-2.3-1.7-4.6-2-7-1.2z" />
      <path d="M17 4.5c-2.4-.8-4.7-.5-7 1.2v10.5c2.3-1.7 4.6-2 7-1.2z" />
    </svg>
  );
}

export function PlannerIcon() {
  return (
    <svg className="icon" width="20" height="20" viewBox="0 0 20 20" aria-hidden="true" {...stroke}>
      <rect x="3" y="4" width="14" height="13" rx="2.5" />
      <path d="M3 8.5h14M7 2.5v3M13 2.5v3M7.5 12.5l1.8 1.8 3.4-3.4" />
    </svg>
  );
}

export function SettingsIcon() {
  return (
    <svg className="icon" width="20" height="20" viewBox="0 0 20 20" aria-hidden="true" {...stroke}>
      <path d="M3 6h7M14 6h3M3 14h2M9 14h8" />
      <circle cx="12" cy="6" r="2" />
      <circle cx="7" cy="14" r="2" />
    </svg>
  );
}
