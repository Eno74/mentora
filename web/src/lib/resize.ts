/**
 * The widths of the lecture's columns, which the student drags: the original PDF against the note, and the chat panel
 * docked beside the lecture. Both are kept in the browser as shares, so they keep their proportion when the window
 * changes size. When a column cannot have its least width, the lecture falls back to tabs and the chat to a sheet.
 */

/** The bar between two columns, which is dragged; it is the gap between them (--lecture-gap in style.css). */
export const BAR_WIDTH = 2;
/** Least width of the PDF and of the note side by side. */
export const PANE_MIN = 360;
/** The PDF's share of the room for the two (less the bar) until it is dragged. */
export const SPLIT_DEFAULT = 0.5;
/** The chat panel's width until it is dragged, its least width, and its greatest share of the window. */
export const CHAT_DEFAULT = 440;
export const CHAT_MIN = 320;
export const CHAT_MAX_SHARE = 0.5;
/** Room the lecture keeps beside the docked chat; with less, the chat opens as a sheet over it. */
export const CONTENT_MIN = 960;

export const SPLIT_RATIO_KEY = 'mentora.lecture.splitRatio';
export const CHAT_KEY = 'mentora.chat.width';

/** The PDF's and the note's widths in a lecture area `area` wide, the PDF having `share` of it. */
export function paneWidths(area: number, share: number): [number, number] {
  const room = Math.max(0, area - BAR_WIDTH);
  const pdf = room * share;
  return [pdf, room - pdf];
}

/** Both columns have their least width: they can be side by side. */
export function panesFit(area: number, share: number): boolean {
  const [pdf, note] = paneWidths(area, share);
  return pdf >= PANE_MIN && note >= PANE_MIN;
}

/** The nearest share to `share` that leaves both columns their least width (the default when no share can). */
export function clampSplit(area: number, share: number): number {
  const room = area - BAR_WIDTH;
  if (room < 2 * PANE_MIN) return SPLIT_DEFAULT;
  const least = PANE_MIN / room;
  return Math.min(1 - least, Math.max(least, share));
}

/** The share that puts the middle of the bar at `x`, measured from the area's left edge. */
export function splitAt(area: number, x: number): number {
  return clampSplit(area, (x - BAR_WIDTH / 2) / (area - BAR_WIDTH));
}

/** The chat panel's width in a window `view` wide, from its kept share of the window (null: never dragged). */
export function chatWidth(view: number, share: number | null): number {
  const wanted = share === null ? CHAT_DEFAULT : share * view;
  return Math.round(Math.min(view * CHAT_MAX_SHARE, Math.max(CHAT_MIN, wanted)));
}

/** A chat panel `width` wide leaves the lecture its room beside it; otherwise it opens as a sheet. */
export function chatDocks(view: number, width: number): boolean {
  return view - width >= CONTENT_MIN;
}

/** The nearest width to `width` a drag can give the docked chat: at most half the window, and never so wide that it
 * would no longer leave the lecture its room. */
export function clampChat(view: number, width: number): number {
  const most = Math.min(view * CHAT_MAX_SHARE, view - CONTENT_MIN);
  return Math.round(Math.max(CHAT_MIN, Math.min(most, width)));
}

type Store = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

/** A share kept under `key`, or null when none is (or what is kept is not a share). */
export function loadShare(key: string, store: Store = localStorage): number | null {
  const kept = store.getItem(key);
  if (kept === null) return null;
  const share = Number(kept);
  return share > 0 && share < 1 ? share : null;
}

/** Keeps `share` under `key`; null (back to the default) forgets it. */
export function saveShare(key: string, share: number | null, store: Store = localStorage): void {
  if (share === null) store.removeItem(key);
  else store.setItem(key, share.toFixed(4));
}
