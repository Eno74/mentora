import { describe, expect, it } from 'vitest';
import {
  gestureZoom,
  loadNoteScale,
  loadZoom,
  type Span,
  saveNoteScale,
  saveZoom,
  spanAt,
  stepNoteScale,
  stepZoom,
  ZOOM_MAX,
  zoomLabel,
} from './zoom.ts';

function memoryStore() {
  const kept = new Map<string, string>();
  return {
    kept,
    getItem: (key: string) => kept.get(key) ?? null,
    setItem: (key: string, value: string) => void kept.set(key, value),
    removeItem: (key: string) => void kept.delete(key),
  };
}

describe('stepZoom', () => {
  it('steps from the fitted scale to the steps on either side of it', () => {
    expect(stepZoom(0.62, 1, 0.62)).toBe(0.75);
    expect(stepZoom(0.62, -1, 0.62)).toBe(0.5);
    // A fit a hair under a step steps past it, not onto it.
    expect(stepZoom(0.749, 1, 0.749)).toBe(1);
    expect(stepZoom(1.25, -1, null)).toBe(1);
  });

  it('stops at the ends, and steps out of a page narrower than the least step only to the fit', () => {
    expect(stepZoom(ZOOM_MAX, 1, 0.6)).toBeUndefined();
    expect(stepZoom(0.5, -1, 0.6)).toBeUndefined();
    // A phone: the page fitted to the pane is under 50%.
    expect(stepZoom(0.36, -1, 0.36)).toBeUndefined();
    expect(stepZoom(0.36, 1, 0.36)).toBe(0.5);
    expect(stepZoom(0.5, -1, 0.36)).toBeNull();
  });
});

describe('gestureZoom', () => {
  it('holds a gesture within 50% and 300%', () => {
    expect(gestureZoom(5, 0.8)).toBe(ZOOM_MAX);
    expect(gestureZoom(0.2, 0.8)).toBe(0.5);
    expect(gestureZoom(1.37, 0.8)).toBe(1.37);
  });

  it('lets a pinch go below 50% down to a narrower fit, which it then is', () => {
    expect(gestureZoom(0.42, 0.36)).toBe(0.42);
    expect(gestureZoom(0.3, 0.36)).toBeNull();
  });
});

describe('loadZoom and saveZoom', () => {
  it('keeps a zoom for each material, and the fit by forgetting it', () => {
    const store = memoryStore();
    saveZoom(7, 2, store);
    saveZoom(8, 0.75, store);
    expect(loadZoom(7, store)).toBe(2);
    expect(loadZoom(8, store)).toBe(0.75);
    expect(loadZoom(9, store)).toBeNull();
    saveZoom(7, null, store);
    expect(loadZoom(7, store)).toBeNull();
    expect(store.kept.size).toBe(1);
  });

  it('reads what is not a zoom as the fit, and too large a one as the largest', () => {
    const store = memoryStore();
    for (const kept of ['abc', '0', '-1', 'Infinity']) {
      store.setItem('mentora.pdf.zoom.3', kept);
      expect(loadZoom(3, store)).toBeNull();
    }
    store.setItem('mentora.pdf.zoom.3', '12');
    expect(loadZoom(3, store)).toBe(ZOOM_MAX);
  });
});

describe('the note text size', () => {
  it('steps from 100% through its sizes and stops at their ends', () => {
    expect(stepNoteScale(1, 1)).toBe(1.1);
    expect(stepNoteScale(1, -1)).toBe(0.9);
    expect(stepNoteScale(2, 1)).toBeUndefined();
    expect(stepNoteScale(0.8, -1)).toBeUndefined();
    // A size kept between two steps (an older list of them) steps to the next one either way.
    expect(stepNoteScale(1.3, 1)).toBe(1.5);
    expect(stepNoteScale(1.3, -1)).toBe(1.25);
  });

  it('is kept for each material apart from its PDF zoom, 100% by forgetting it', () => {
    const store = memoryStore();
    saveNoteScale(7, 1.25, store);
    saveZoom(7, 2, store);
    expect(loadNoteScale(7, store)).toBe(1.25);
    expect(loadNoteScale(8, store)).toBe(1);
    expect(loadZoom(7, store)).toBe(2);
    saveNoteScale(7, 1, store);
    expect(loadNoteScale(7, store)).toBe(1);
    expect([...store.kept.keys()]).toEqual(['mentora.pdf.zoom.7']);
  });

  it('reads what is not a size as 100%, and one past the ends as the end', () => {
    const store = memoryStore();
    for (const kept of ['abc', '0', '-1', 'Infinity']) {
      store.setItem('mentora.note.scale.3', kept);
      expect(loadNoteScale(3, store)).toBe(1);
    }
    store.setItem('mentora.note.scale.3', '9');
    expect(loadNoteScale(3, store)).toBe(2);
    store.setItem('mentora.note.scale.3', '0.1');
    expect(loadNoteScale(3, store)).toBe(0.8);
  });
});

describe('spanAt', () => {
  /** Pages `height` tall with 16px between them, from 4px down. */
  const pages = (height: number): Span[] =>
    Array.from({ length: 4 }, (_, i) => ({ start: 4 + i * (height + 16), size: height }));

  it('finds the page a point is on and how far down it', () => {
    expect(spanAt(pages(100), 4)).toEqual({ index: 0, within: 0 });
    expect(spanAt(pages(100), 4 + 116 * 2 + 25)).toEqual({ index: 2, within: 0.25 });
    // Above the first page: the first page, before its top.
    expect(spanAt(pages(100), 0).index).toBe(0);
  });

  it('puts a point back on the same spot of its page after the pages are zoomed', () => {
    const before = pages(300);
    const point = 4 + 316 * 1 + 120; // 40% down the second page
    const at = spanAt(before, point);
    const after = pages(600);
    const page = after[at.index];
    expect(at).toEqual({ index: 1, within: 0.4 });
    expect(page && page.start + at.within * page.size).toBe(4 + 616 + 240);
  });
});

describe('zoomLabel', () => {
  it('rounds to a whole percent', () => {
    expect(zoomLabel(0.6234)).toBe('62%');
    expect(zoomLabel(1.25)).toBe('125%');
  });
});
