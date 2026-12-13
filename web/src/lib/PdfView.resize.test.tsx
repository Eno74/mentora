// @vitest-environment jsdom
import { cleanup, fireEvent, render } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from './api.ts';
import { PdfView } from './PdfView.tsx';

// jsdom lays nothing out: the pages are `height` px tall, one under the other, at the width the pane gives them.
let height = 1000;
// What the pages' resize observers were told to call; the test calls them as the browser would after a resize.
const resizes: (() => void)[] = [];

class Observer {
  constructor(private readonly callback: () => void) {}
  observe() {
    resizes.push(this.callback);
  }
  disconnect() {}
}

class Unobserved {
  observe() {}
  disconnect() {}
}

beforeEach(() => {
  height = 1000;
  resizes.length = 0;
  vi.stubGlobal('ResizeObserver', Observer);
  vi.stubGlobal('IntersectionObserver', Unobserved);
  vi.spyOn(HTMLElement.prototype, 'offsetTop', 'get').mockImplementation(function (this: HTMLElement) {
    return this.dataset.page ? (Number(this.dataset.page) - 1) * height : 0;
  });
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
    return this.dataset.page ? height : 0;
  });
  // The file never arrives: these are the positions, not the drawing.
  vi.spyOn(api, 'materialFile').mockReturnValue(new Promise(() => {}));
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function open(page = 1, scroll = 0) {
  const onPage = vi.fn();
  const { container } = render(<PdfView materialId={1} pages={12} page={page} scroll={scroll} onPage={onPage} />);
  const pane = container.querySelector<HTMLElement>('.pdf-pane');
  if (!pane) throw new Error('no pane');
  /** The pane scrolled to `top`, by the reader (`wheel`) or by the browser itself. */
  const scrollTo = (top: number, wheel = false) => {
    if (wheel) fireEvent.wheel(pane);
    pane.scrollTop = top;
    fireEvent.scroll(pane);
  };
  /** The pages `to` px tall now; the browser may scroll the pane (to `scrolled`) before the resize is observed. */
  const resize = (to: number, scrolled?: number) => {
    height = to;
    if (scrolled !== undefined) scrollTo(scrolled);
    for (const observed of resizes) observed();
  };
  return { pane, onPage, scrollTo, resize };
}

describe('PdfView as its pages change size', () => {
  it('keeps the page and the point on it, also when the browser scrolls the pane before the resize is seen', () => {
    const pdf = open();
    pdf.scrollTo(5400, true);
    expect(pdf.onPage).toHaveBeenLastCalledWith(6, { page: 6, within: 0.4 });

    // Side by side: the pages are 400 px tall, and the pane cannot scroll as far as it was; the browser brings the
    // scroll into range (page 11 now) before its resize observers run.
    pdf.resize(400, 4200);
    expect(pdf.pane.scrollTop).toBe(5 * 400 + 0.4 * 400);
    expect(pdf.onPage).toHaveBeenLastCalledWith(6, { page: 6, within: 0.4 });

    // Back to tabs, and the reader scrolls on from there.
    pdf.resize(1000);
    expect(pdf.pane.scrollTop).toBe(5400);
    pdf.scrollTo(2500, true);
    expect(pdf.pane.scrollTop).toBe(2500);
    expect(pdf.onPage).toHaveBeenLastCalledWith(3, { page: 3, within: 0.5 });
  });

  it('keeps the page asked for at the top, and lets the reader scroll away from it after', () => {
    const pdf = open(4, 1);
    expect(pdf.pane.scrollTop).toBe(3000);
    pdf.resize(400, 2000);
    expect(pdf.pane.scrollTop).toBe(1200);
    pdf.scrollTo(1500, true);
    expect(pdf.pane.scrollTop).toBe(1500);
    expect(pdf.onPage).toHaveBeenLastCalledWith(4, { page: 4, within: 0.75 });
  });
});
