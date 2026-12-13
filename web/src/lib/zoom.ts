/**
 * The magnification of a material's original PDF. A zoom is a scale of the page's own size (1 is the page at its size
 * in print, 96 CSS pixels to the inch, as pdf.js's own viewer has it), or null: the page as wide as its pane (the
 * default). Each material keeps its own, in the browser.
 */

export type Zoom = number | null;

/** The scales the − and + buttons step through, and the list under the percentage. */
export const ZOOM_STEPS = [0.5, 0.75, 1, 1.25, 1.5, 2, 2.5, 3] as const;
export const ZOOM_MIN = ZOOM_STEPS[0];
export const ZOOM_MAX = ZOOM_STEPS[7];
/** CSS pixels a PDF point (1/72 inch) takes at scale 1. */
export const CSS_PER_POINT = 96 / 72;

/** Scales this close are the same, so that a fitted 74.9% still steps up to 100% and not to 75%. */
const SAME = 0.005;

/** The scale the page is shown at: `zoom`, or the pane-wide `fit` (1 while it is not known yet). */
export function zoomScale(zoom: Zoom, fit: number | null): number {
  return zoom ?? fit ?? 1;
}

/**
 * The zoom one step from `scale` (1: in, -1: out): the next of ZOOM_STEPS past it. Stepping out of a page that is
 * narrower than ZOOM_MIN only fits it again; null when there is no step that way.
 */
export function stepZoom(scale: number, direction: 1 | -1, fit: number | null): Zoom | undefined {
  if (direction === 1) return ZOOM_STEPS.find((s) => s > scale + SAME);
  const below = ZOOM_STEPS.findLast((s) => s < scale - SAME);
  if (below !== undefined) return below;
  return fit !== null && fit < scale - SAME ? null : undefined;
}

/**
 * The zoom `scale` asks for from a gesture (a pinch, Ctrl and the wheel), held within ZOOM_MIN and ZOOM_MAX. A pane
 * narrower than ZOOM_MIN lowers the least to the pane-wide fit, and a scale at or below that is the fit.
 */
export function gestureZoom(scale: number, fit: number | null): Zoom {
  if (fit !== null && fit < ZOOM_MIN && scale <= fit + SAME) return null;
  return Math.min(ZOOM_MAX, Math.max(Math.min(ZOOM_MIN, fit ?? ZOOM_MIN), scale));
}

/** A stretch of a line (a page down the column, the column across the pane): where it starts and how long it is. */
export interface Span {
  start: number;
  size: number;
}

/**
 * Which of `spans` (in order along the line) `at` is in, and how far into it as a fraction of its size: the last one
 * starting at or before it (else the first). A zoom changes the spans' sizes and keeps that fraction where it was.
 */
export function spanAt(spans: readonly Span[], at: number): { index: number; within: number } {
  let index = 0;
  spans.forEach((span, i) => {
    if (span.start <= at) index = i;
  });
  const span = spans[index];
  return { index, within: span && span.size > 0 ? (at - span.start) / span.size : 0 };
}

/** "125%". */
export function zoomLabel(scale: number): string {
  return `${Math.round(scale * 100)}%`;
}

type Store = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

const zoomKey = (materialId: number) => `mentora.pdf.zoom.${materialId}`;

/** The zoom kept for a material: null (pane-wide) when none is, or what is kept is not a zoom. */
export function loadZoom(materialId: number, store: Store = localStorage): Zoom {
  const kept = store.getItem(zoomKey(materialId));
  if (kept === null) return null;
  const scale = Number(kept);
  return Number.isFinite(scale) && scale > 0 ? Math.min(ZOOM_MAX, scale) : null;
}

/** Keeps a material's zoom; null (pane-wide, the default) forgets it. */
export function saveZoom(materialId: number, zoom: Zoom, store: Store = localStorage): void {
  if (zoom === null) store.removeItem(zoomKey(materialId));
  else store.setItem(zoomKey(materialId), zoom.toFixed(4));
}

/**
 * The size of a note's text, a scale of the app's own (1, the default): the note's counterpart of the PDF's zoom, in
 * the same place of the head line. Each material keeps its own, in the browser.
 */
export const NOTE_SCALES = [0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2] as const;
const NOTE_SCALE_MIN = NOTE_SCALES[0];
const NOTE_SCALE_MAX = NOTE_SCALES[7];

/** The note's text size one step from `scale` (1: larger, -1: smaller); undefined when there is no step that way. */
export function stepNoteScale(scale: number, direction: 1 | -1): number | undefined {
  return direction === 1 ? NOTE_SCALES.find((s) => s > scale + SAME) : NOTE_SCALES.findLast((s) => s < scale - SAME);
}

const noteScaleKey = (materialId: number) => `mentora.note.scale.${materialId}`;

/** The note's text size kept for a material: 1 when none is, or what is kept is not a size; held within the steps. */
export function loadNoteScale(materialId: number, store: Store = localStorage): number {
  const scale = Number(store.getItem(noteScaleKey(materialId)) ?? '');
  return Number.isFinite(scale) && scale > 0 ? Math.min(NOTE_SCALE_MAX, Math.max(NOTE_SCALE_MIN, scale)) : 1;
}

/** Keeps a material's note text size; 1 (the default) forgets it. */
export function saveNoteScale(materialId: number, scale: number, store: Store = localStorage): void {
  if (Math.abs(scale - 1) < SAME) store.removeItem(noteScaleKey(materialId));
  else store.setItem(noteScaleKey(materialId), scale.toFixed(4));
}
