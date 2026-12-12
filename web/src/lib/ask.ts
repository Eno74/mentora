/** A rectangle on screen, in CSS pixels, as getBoundingClientRect gives it. */
export interface Box {
  left: number;
  top: number;
  right: number;
  bottom: number;
}

/**
 * A rectangle on a PDF page, in fractions of the page's width and height, so it stays on the same spot of the page
 * while the page is drawn at another size.
 */
export interface PageBox {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** A drag shorter than this either way, in CSS pixels, is a click and cuts out nothing. */
export const REGION_MIN = 8;
/** Room kept for the "질문하기" button at the right edge of the window, and how far above its target it sits. */
const BUTTON_WIDTH = 120;
const BUTTON_ABOVE = 48;
const BUTTON_GAP = 4;
const EDGE = 8;

/** The rectangle dragged from (x0, y0) to (x1, y1) on a page drawn `width` × `height` pixels; null for a click. */
export function dragBox(
  drag: { x0: number; y0: number; x1: number; y1: number },
  width: number,
  height: number,
): PageBox | null {
  const w = Math.abs(drag.x1 - drag.x0);
  const h = Math.abs(drag.y1 - drag.y0);
  if (w < REGION_MIN || h < REGION_MIN || width <= 0 || height <= 0) return null;
  return {
    x: Math.min(drag.x0, drag.x1) / width,
    y: Math.min(drag.y0, drag.y1) / height,
    width: w / width,
    height: h / height,
  };
}

/** Where `box` is on screen, on a page that is at `page` on screen. */
export function boxOnScreen(page: Box, box: PageBox): Box {
  const width = page.right - page.left;
  const height = page.bottom - page.top;
  const left = page.left + box.x * width;
  const top = page.top + box.y * height;
  return { left, top, right: left + box.width * width, bottom: top + box.height * height };
}

/**
 * Where the "질문하기" button goes: above the right end of what it asks about (`target`), inside the window. Null
 * while the target is out of sight: scrolled out of the pane it is in (`pane`; null for none) or out of the window,
 * or not on screen at all (a pane switched away to a tab, which leaves an empty rectangle).
 */
export function askButtonAt(
  target: Box,
  pane: Box | null,
  view: { width: number; height: number },
): { left: number; top: number } | null {
  if (target.right <= target.left && target.bottom <= target.top) return null;
  const top = Math.max(pane?.top ?? 0, 0);
  const bottom = Math.min(pane?.bottom ?? view.height, view.height);
  if (target.bottom <= top || target.top >= bottom) return null;
  return {
    left: Math.min(target.right + BUTTON_GAP, view.width - BUTTON_WIDTH),
    top: Math.max(EDGE, Math.max(target.top, top) - BUTTON_ABOVE),
  };
}
