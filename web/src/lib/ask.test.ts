import { describe, expect, it } from 'vitest';
import { askButtonAt, boxOnScreen, dragBox, REGION_MIN } from './ask.ts';

const view = { width: 1440, height: 900 };

describe('a region dragged on a page', () => {
  it('is kept in fractions of the page, whichever way it was dragged', () => {
    const box = { x: 0.25, y: 0.1, width: 0.5, height: 0.2 };
    expect(dragBox({ x0: 100, y0: 30, x1: 300, y1: 90 }, 400, 300)).toEqual(box);
    expect(dragBox({ x0: 300, y0: 90, x1: 100, y1: 30 }, 400, 300)).toEqual(box);
  });

  it('is nothing for a click or a thin stroke', () => {
    expect(dragBox({ x0: 50, y0: 50, x1: 50, y1: 50 }, 400, 300)).toBeNull();
    expect(dragBox({ x0: 50, y0: 50, x1: 250, y1: 50 + REGION_MIN - 1 }, 400, 300)).toBeNull();
  });

  it('stays on the same spot of the page when the page is drawn at another size', () => {
    const box = dragBox({ x0: 100, y0: 30, x1: 300, y1: 90 }, 400, 300);
    if (!box) throw new Error('no box');
    expect(boxOnScreen({ left: 10, top: 20, right: 410, bottom: 320 }, box)).toEqual({
      left: 110,
      top: 50,
      right: 310,
      bottom: 110,
    });
    expect(boxOnScreen({ left: 10, top: -280, right: 810, bottom: 320 }, box)).toEqual({
      left: 210,
      top: -220,
      right: 610,
      bottom: -100,
    });
  });
});

describe('the 질문하기 button', () => {
  const pane = { left: 0, top: 200, right: 700, bottom: 900 };

  it('sits above the right end of what it asks about', () => {
    expect(askButtonAt({ left: 100, top: 400, right: 300, bottom: 460 }, pane, view)).toEqual({ left: 304, top: 352 });
  });

  it('stays inside the window', () => {
    expect(askButtonAt({ left: 1300, top: 30, right: 1440, bottom: 60 }, null, view)).toEqual({ left: 1320, top: 8 });
  });

  it('follows its target while that is scrolled within the pane, and waits while it is out of sight', () => {
    expect(askButtonAt({ left: 100, top: 150, right: 300, bottom: 260 }, pane, view)).toEqual({ left: 304, top: 152 });
    expect(askButtonAt({ left: 100, top: 100, right: 300, bottom: 190 }, pane, view)).toBeNull();
    expect(askButtonAt({ left: 100, top: 950, right: 300, bottom: 990 }, null, view)).toBeNull();
  });

  it('is not shown while its pane is switched away', () => {
    const gone = { left: 0, top: 0, right: 0, bottom: 0 };
    expect(askButtonAt(gone, gone, view)).toBeNull();
  });
});
