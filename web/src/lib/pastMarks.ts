import type { PastRegion } from './model.ts';

/**
 * The marks of a past exam question's body: ⟦그림 N⟧ stands where its Nth figure is shown, ⟦label⟧ (⟦(A)⟧, ⟦ ⟧) where
 * the exam printed a box to fill in.
 */
export const MARK = /⟦([^⟧\n]{0,40})⟧/g;
const FIGURE = /^그림\s*(\d{1,3})$/;

/** A piece of text between marks: text, a blank and its label, or the number of a figure. */
export type MarkPiece = { text: string } | { blank: string } | { figure: number };

/** Cuts text at its marks. */
export function markPieces(text: string): MarkPiece[] {
  const out: MarkPiece[] = [];
  let last = 0;
  for (const match of text.matchAll(MARK)) {
    if (match.index > last) out.push({ text: text.slice(last, match.index) });
    const figure = FIGURE.exec((match[1] ?? '').trim());
    out.push(figure ? { figure: Number(figure[1]) } : { blank: (match[1] ?? '').trim() });
    last = match.index + match[0].length;
  }
  if (last < text.length) out.push({ text: text.slice(last) });
  return out;
}

/**
 * A figure added to a question: at the end of its list, named at the end of its body. The body and the list as they
 * are when it already has as many figures as it may.
 */
export function addFigure(body: string, figures: PastRegion[], figure: PastRegion, most = 8) {
  if (figures.length >= most) return { body, figures };
  const list = [...figures, figure];
  return { body: `${body.trimEnd()}\n\n⟦그림 ${list.length}⟧`, figures: list };
}

/** A figure taken out of a question: its mark goes, and the figures after it are named one number lower. */
export function removeFigure(body: string, figures: PastRegion[], index: number) {
  const n = index + 1;
  const next = body.replace(MARK, (mark, inner: string) => {
    const figure = FIGURE.exec(inner.trim());
    if (!figure) return mark;
    const k = Number(figure[1]);
    if (k === n) return '';
    return k > n ? `⟦그림 ${k - 1}⟧` : mark;
  });
  return { body: next.replace(/\n{3,}/g, '\n\n').trim(), figures: figures.filter((_, i) => i !== index) };
}

/**
 * The part of a picture to show of a figure cut out of a page: what is not its white background, with `pad` pixels
 * around it. A picture whose edges are not white (a dark slide, a photo) is shown whole: null. `data` is RGBA.
 */
export function trimBox(
  data: Uint8ClampedArray,
  width: number,
  height: number,
  pad: number,
): { x: number; y: number; w: number; h: number } | null {
  const light = (i: number) => (data[i] ?? 0) > 235 && (data[i + 1] ?? 0) > 235 && (data[i + 2] ?? 0) > 235;
  // The background is what most of the edge is.
  let edge = 0;
  let white = 0;
  const step = Math.max(1, Math.floor(Math.max(width, height) / 200));
  for (let x = 0; x < width; x += step) {
    for (const y of [0, height - 1]) {
      edge++;
      if (light((y * width + x) * 4)) white++;
    }
  }
  for (let y = 0; y < height; y += step) {
    for (const x of [0, width - 1]) {
      edge++;
      if (light((y * width + x) * 4)) white++;
    }
  }
  if (white < edge * 0.9) return null;
  let x0 = width;
  let y0 = height;
  let x1 = -1;
  let y1 = -1;
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      if (light((y * width + x) * 4)) continue;
      if (x < x0) x0 = x;
      if (x > x1) x1 = x;
      if (y < y0) y0 = y;
      if (y > y1) y1 = y;
    }
  }
  if (x1 < 0) return null;
  const x = Math.max(0, x0 - pad);
  const y = Math.max(0, y0 - pad);
  return { x, y, w: Math.min(width, x1 + 1 + pad) - x, h: Math.min(height, y1 + 1 + pad) - y };
}
