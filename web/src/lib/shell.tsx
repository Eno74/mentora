import { createContext } from 'react';
import type { CourseHomeDetail } from './model.ts';

/**
 * A page tells the app which course it belongs to when its address does not say (a lecture: #/materials/7), so the
 * course's channel list is shown beside it.
 */
export const ShellCourse = createContext<(courseId: number) => void>(() => {});

/**
 * The lecture folds the channel list away so the PDF and the note have the window; `open` brings it back. Null where
 * the list is never folded.
 */
export const SidebarFold = createContext<{ folded: boolean; open: () => void } | null>(null);

/**
 * The course of the lecture on screen with its materials by week, as the app read it for the channel list: the
 * lecture's tabs name their materials from it and offer its other materials. Null until read, and off the lecture.
 */
export const LectureCourse = createContext<CourseHomeDetail | null>(null);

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

const glyphs = {
  file: (
    <>
      <path d="M5.5 2.5h6l4 4v10a1 1 0 0 1-1 1h-9a1 1 0 0 1-1-1v-13a1 1 0 0 1 1-1z" />
      <path d="M11.5 2.5v4h4" />
    </>
  ),
  note: (
    <>
      <path d="M3.5 5h9M3.5 9h7M3.5 13h4" />
      <path d="M11 16.5l.6-2.6 4.6-4.6 2 2-4.6 4.6z" />
    </>
  ),
  transcript: (
    <>
      <rect x="7.5" y="2.5" width="5" height="9" rx="2.5" />
      <path d="M4.5 9.5a5.5 5.5 0 0 0 11 0M10 15v2.5" />
    </>
  ),
  assignment: (
    <>
      <rect x="4" y="3.5" width="12" height="14" rx="2" />
      <path d="M7.5 3.5v-1h5v1M7 10.5l2 2 4-4" />
    </>
  ),
  exam: <path d="M5 17.5V3M5 3.5h9.5l-2 3.25 2 3.25H5" />,
  syllabus: (
    <>
      <rect x="3.5" y="2.5" width="13" height="15" rx="2" />
      <path d="M7 6.5h6M7 10h6M7 13.5h3.5" />
    </>
  ),
  bell: (
    <>
      <path d="M5.5 13V9a4.5 4.5 0 0 1 9 0v4l1.5 2h-12z" />
      <path d="M8.5 17.5h3" />
    </>
  ),
  chat: <path d="M4 4.5h12a1 1 0 0 1 1 1v7a1 1 0 0 1-1 1H9l-3.5 3v-3H4a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1z" />,
  memory: <path d="M10 2.5v3M10 14.5v3M2.5 10h3M14.5 10h3M5 5l2 2M13 13l2 2M15 5l-2 2M7 13l-2 2" />,
  video: (
    <>
      <rect x="2.5" y="4.5" width="15" height="11" rx="2" />
      <path d="M8.5 7.5v5l4-2.5z" />
    </>
  ),
  check: <path d="M5 10.5l3.2 3.2L15 7" />,
  home: (
    <>
      <path d="M3.5 9 10 3.5 16.5 9v7a1 1 0 0 1-1 1h-3v-5h-5v5h-3a1 1 0 0 1-1-1z" />
    </>
  ),
  inbox: (
    <>
      <path d="M3 11.5 5 4.5h10l2 7v4a1.5 1.5 0 0 1-1.5 1.5h-11A1.5 1.5 0 0 1 3 15.5z" />
      <path d="M3 11.5h4l1 2h4l1-2h4" />
    </>
  ),
  calendar: (
    <>
      <rect x="3" y="4" width="14" height="13" rx="2.5" />
      <path d="M3 8.5h14M7 2.5v3M13 2.5v3" />
    </>
  ),
  today: (
    <>
      <rect x="3" y="4" width="14" height="13" rx="2.5" />
      <path d="M3 8.5h14M7 2.5v3M13 2.5v3M7.5 12.5l1.8 1.8 3.4-3.4" />
    </>
  ),
  clock: (
    <>
      <circle cx="10" cy="10" r="7" />
      <path d="M10 6v4l2.5 2" />
    </>
  ),
  settings: (
    <>
      <path d="M3 6h7M14 6h3M3 14h2M9 14h8" />
      <circle cx="12" cy="6" r="2" />
      <circle cx="7" cy="14" r="2" />
    </>
  ),
  hash: <path d="M8 3.5 6.5 16.5M13.5 3.5 12 16.5M4 7.5h12.5M3.5 12.5H16" />,
  list: <path d="M8 5.5h9M8 10h9M8 14.5h9M3.5 5.5h1M3.5 10h1M3.5 14.5h1" />,
  mic: (
    <>
      <rect x="7.5" y="2.5" width="5" height="9" rx="2.5" />
      <path d="M4.5 9.5a5.5 5.5 0 0 0 11 0M10 15v2.5" />
    </>
  ),
  question: (
    <>
      <circle cx="10" cy="10" r="7" />
      <path d="M8 8a2 2 0 1 1 2.8 1.8c-.5.3-.8.7-.8 1.2v.5M10 14v.01" />
    </>
  ),
  back: <path d="M15.5 10h-11M9 5.5 4.5 10 9 14.5" />,
  menu: <path d="M3.5 5.5h13M3.5 10h13M3.5 14.5h13" />,
  /** More of an item: the menu of what can be done to it. */
  more: (
    <g fill="currentColor">
      <circle cx="4.5" cy="10" r="1" />
      <circle cx="10" cy="10" r="1" />
      <circle cx="15.5" cy="10" r="1" />
    </g>
  ),
  panelLeft: (
    <>
      <rect x="3" y="4" width="14" height="12" rx="2.5" />
      <path d="M8 4v12" />
    </>
  ),
  panelRight: (
    <>
      <rect x="3" y="4" width="14" height="12" rx="2.5" />
      <path d="M12 4v12" />
    </>
  ),
  sun: (
    <>
      <circle cx="10" cy="10" r="3.25" />
      <path d="M10 2.5v1.5M10 16v1.5M2.5 10H4M16 10h1.5M4.7 4.7l1 1M14.3 14.3l1 1M15.3 4.7l-1 1M5.7 14.3l-1 1" />
    </>
  ),
  moon: <path d="M15.5 12.5A6.5 6.5 0 0 1 7.5 4.5a6.5 6.5 0 1 0 8 8z" />,
  monitor: (
    <>
      <rect x="2.5" y="3.5" width="15" height="10" rx="2" />
      <path d="M7 17h6M10 13.5V17" />
    </>
  ),
  logout: <path d="M8 4H5a1.5 1.5 0 0 0-1.5 1.5v9A1.5 1.5 0 0 0 5 16h3M12.5 6.5 16 10l-3.5 3.5M16 10H8" />,
  chevron: <path d="M6 8l4 4 4-4" />,
  plus: <path d="M10 4.5v11M4.5 10h11" />,
  minus: <path d="M4.5 10h11" />,
  close: <path d="M5 5l10 10M15 5L5 15" />,
  arrow: <path d="M4.5 10h11M11 5.5l4.5 4.5-4.5 4.5" />,
  send: <path d="M15.5 4.5v5a2 2 0 0 1-2 2h-9M8 8l-3.5 3.5L8 15" />,
  stop: <rect x="6" y="6" width="8" height="8" rx="1.5" />,
  upload: <path d="M10 13V3.5M6 7.5l4-4 4 4M3.5 13.5v2a2 2 0 0 0 2 2h9a2 2 0 0 0 2-2v-2" />,
  region: <path d="M3.5 6.5v-3h3M13.5 3.5h3v3M16.5 13.5v3h-3M6.5 16.5h-3v-3M9 3.5h2M9 16.5h2M3.5 9v2M16.5 9v2" />,
  pencil: <path d="M12.5 4.5l3 3M4 16l1-4L13.5 3.5a1.4 1.4 0 0 1 2 0l1 1a1.4 1.4 0 0 1 0 2L8 15z" />,
  copy: (
    <>
      <rect x="7" y="7" width="9.5" height="9.5" rx="2" />
      <path d="M13 7V5a1.5 1.5 0 0 0-1.5-1.5H5A1.5 1.5 0 0 0 3.5 5v6.5A1.5 1.5 0 0 0 5 13h2" />
    </>
  ),
  reply: <path d="M8 5.5 3.5 10 8 14.5M3.5 10H12a4.5 4.5 0 0 1 4.5 4.5V16" />,
  retry: <path d="M16.5 10a6.5 6.5 0 1 1-6.5-6.5c1.8 0 3.5.7 4.75 2l1.75 1.7M16.5 3.5v3.7h-3.7" />,
  /** A branch of a conversation, like a fork of a repository. */
  fork: (
    <>
      <circle cx="6" cy="4.5" r="1.75" />
      <circle cx="14" cy="4.5" r="1.75" />
      <circle cx="10" cy="15.5" r="1.75" />
      <path d="M6 6.25v1.25a2 2 0 0 0 2 2h4a2 2 0 0 0 2-2V6.25M10 9.5v4.25" />
    </>
  ),
};

export type GlyphName = keyof typeof glyphs;

/** A small line icon of the course home: what an item is, and the controls beside it. */
export function Glyph({ name, size = 18 }: { name: GlyphName; size?: number }) {
  return (
    <svg className="icon" width={size} height={size} viewBox="0 0 20 20" aria-hidden="true" {...stroke}>
      {glyphs[name]}
    </svg>
  );
}
