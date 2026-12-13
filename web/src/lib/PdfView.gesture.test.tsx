// @vitest-environment jsdom
import { cleanup, render } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from './api.ts';
import { PdfView } from './PdfView.tsx';

class Unobserved {
  observe() {}
  disconnect() {}
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal('ResizeObserver', Unobserved);
  vi.stubGlobal('IntersectionObserver', Unobserved);
  // The file never arrives: these are the pane's gestures, not the drawing.
  vi.spyOn(api, 'materialFile').mockReturnValue(new Promise(() => {}));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function pane(onZoom: (zoom: number | null) => void): HTMLElement {
  const { container } = render(
    <PdfView materialId={1} pages={2} page={1} scroll={0} onPage={() => {}} onZoom={onZoom} />,
  );
  const el = container.querySelector<HTMLElement>('.pdf-pane');
  if (!el) throw new Error('no pane');
  return el;
}

/** Fingers `apart` pixels from each other, across. jsdom has no Touch, so the event carries plain points. */
function touch(el: HTMLElement, type: string, ...apart: number[]): Event {
  const event = new Event(type, { bubbles: true, cancelable: true });
  Object.defineProperty(event, 'touches', {
    value:
      apart.length === 0
        ? []
        : [{ clientX: 100, clientY: 200 }, ...apart.map((d) => ({ clientX: 100 + d, clientY: 200 }))],
  });
  el.dispatchEvent(event);
  return event;
}

describe('PdfView gestures', () => {
  it('zooms with a pinch of two fingers, and tells the page once the fingers rest', () => {
    const onZoom = vi.fn();
    const el = pane(onZoom);
    touch(el, 'touchstart', 100);
    expect(touch(el, 'touchmove', 150).defaultPrevented).toBe(true);
    vi.advanceTimersByTime(50);
    touch(el, 'touchmove', 200);
    touch(el, 'touchend');
    expect(onZoom).not.toHaveBeenCalled();
    vi.advanceTimersByTime(250);
    expect(onZoom.mock.calls).toEqual([[2]]);
  });

  it('leaves one finger to scroll', () => {
    const onZoom = vi.fn();
    const el = pane(onZoom);
    const one = (type: string, y: number) => {
      const event = new Event(type, { bubbles: true, cancelable: true });
      Object.defineProperty(event, 'touches', { value: [{ clientX: 100, clientY: y }] });
      el.dispatchEvent(event);
      return event;
    };
    one('touchstart', 200);
    expect(one('touchmove', 150).defaultPrevented).toBe(false);
    vi.advanceTimersByTime(500);
    expect(onZoom).not.toHaveBeenCalled();
  });

  it('zooms with Ctrl and the wheel, and leaves the wheel alone to scroll', () => {
    const onZoom = vi.fn();
    const el = pane(onZoom);
    const plain = new WheelEvent('wheel', { deltaY: 100, bubbles: true, cancelable: true });
    el.dispatchEvent(plain);
    expect(plain.defaultPrevented).toBe(false);
    const zoomIn = new WheelEvent('wheel', { deltaY: -100, ctrlKey: true, bubbles: true, cancelable: true });
    el.dispatchEvent(zoomIn);
    expect(zoomIn.defaultPrevented).toBe(true);
    vi.advanceTimersByTime(250);
    expect(onZoom).toHaveBeenCalledTimes(1);
    expect(onZoom.mock.calls[0]?.[0]).toBeCloseTo(Math.exp(0.2));
    // Far past the largest zoom, it stops there.
    el.dispatchEvent(new WheelEvent('wheel', { deltaY: -5000, ctrlKey: true, bubbles: true, cancelable: true }));
    vi.advanceTimersByTime(250);
    expect(onZoom.mock.calls[1]).toEqual([3]);
  });
});
