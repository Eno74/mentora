import {
  GlobalWorkerOptions,
  getDocument,
  type PDFDocumentLoadingTask,
  type PDFDocumentProxy,
  type RenderTask,
  TextLayer,
} from 'pdfjs-dist';
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { type PointerEvent, useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { api } from './api.ts';
import { dragBox, type PageBox } from './ask.ts';
import { problemText } from './messages.ts';
import { CSS_PER_POINT, gestureZoom, spanAt, type Zoom, zoomScale } from './zoom.ts';

GlobalWorkerOptions.workerSrc = workerUrl;

/** Fraction of the pane's height, from its top, where the page on screen is read off. */
const READ_LINE = 0.3;
/** A cut-out region is sent at most this wide, in pixels. */
const REGION_MAX_WIDTH = 1600;
/** Base64 characters of a PNG region above which it is sent as JPEG instead (the server takes 2 MB). */
const REGION_PNG_LIMIT = 2_000_000;
/** A page whose width changed is drawn again once it has kept its width this long (a window being resized). */
const REDRAW_MS = 150;
/**
 * Pixels a page's drawing has at most (4096 × 4096, what Safari on a phone allows a canvas); a page zoomed beyond that
 * is drawn with fewer pixels than the screen has and stretched.
 */
const MAX_CANVAS_PIXELS = 4096 * 4096;
/** How fast Ctrl and the wheel (or a touchpad's pinch) zoom: the scale is multiplied by e^(-rate × pixels scrolled). */
const WHEEL_RATE = 0.002;
/** Pixels a wheel's line is taken for, when it scrolls by lines. */
const WHEEL_LINE = 33;
/** A gesture's zoom is told to the page (to show and keep it) once the gesture has rested this long. */
const GESTURE_REST_MS = 200;

/** A region of a page cut out as a picture. */
export interface Region {
  page: number;
  mediaType: 'image/png' | 'image/jpeg';
  /** Base64, without the data: prefix. */
  data: string;
  /** Where it is on the page. */
  box: PageBox;
}

/** A cut-out region kept marked on its page until it is asked about or let go. */
export interface RegionMark {
  page: number;
  box: PageBox;
}

/** Where a point of the pane is in the pages: a page, how far down it, and how far across the column of pages. */
interface Focus {
  page: HTMLElement;
  within: number;
  across: number;
}

/**
 * The original PDF of a material, drawn by pdf.js in this page, one canvas per page in a scrolling column. Pages are
 * drawn when they come near the screen, and their drawings are let go when they are far from it. The file is parsed in
 * pdf.js's worker and never opened by the browser as a document of its own. Each page has pdf.js's text layer over it,
 * so its text can be selected; in region mode a drag cuts a rectangle out of the drawn page instead, and the region
 * picked (`mark`) stays marked on its page after the drag, whether region mode is still on or not. A page that changes
 * width is drawn again at its new width, after the width settles, or (`hold`) once a drag of the column's width is
 * over; meanwhile the old drawing is stretched and the text layer follows at once. The page at the top stays at the
 * top while the pages change size.
 *
 * The pages are as wide as the pane, or `zoom` times their own size, scrolling across when wider than the pane. A
 * change of zoom keeps the point in the middle of the pane where it is; Ctrl and the wheel, a touchpad's pinch, and a
 * pinch of two fingers zoom about the pointer or the fingers, at once, and tell `onZoom` when they rest.
 */
export function PdfView({
  materialId,
  load,
  pages,
  page,
  within = 0,
  scroll,
  onPage,
  regionMode = false,
  onRegion,
  mark = null,
  hold = false,
  zoom = null,
  onZoom,
  onFit,
  onBase,
}: {
  materialId: number;
  /**
   * Reads another PDF than the material's (a past exam's): the same for as long as the file is the same, as a new one
   * reads the file again.
   */
  load?: () => Promise<ArrayBuffer>;
  /** Pages of the material, known before the file has loaded, so the column has its length at once. */
  pages: number;
  /** The page to show when `scroll` changes, and how far down it (0 to 1) the top of the pane goes. */
  page: number;
  within?: number;
  scroll: number;
  /**
   * The reader scrolled: the page being read, and the page at the pane's top with how far down it the top is (what
   * `page` and `within` bring back).
   */
  onPage: (page: number, top: { page: number; within: number }) => void;
  /** A drag cuts out a region instead of selecting text. */
  regionMode?: boolean;
  onRegion?: (region: Region) => void;
  /** The region picked, marked on its page. */
  mark?: RegionMark | null;
  /** The column's width is being dragged: pages are drawn again only once it ends. */
  hold?: boolean;
  /** The pages' scale of their own size; null: as wide as the pane. */
  zoom?: Zoom;
  /** A gesture in the pane zoomed to this. */
  onZoom?: (zoom: Zoom) => void;
  /** The scale at which the pages are as wide as the pane, once it is known, and whenever it changes. */
  onFit?: (fit: number) => void;
  /** The first page's width at its own size (scale 1), in CSS pixels, once the file is read. */
  onBase?: (width: number) => void;
}) {
  const pane = useRef<HTMLDivElement>(null);
  const column = useRef<HTMLDivElement>(null);
  const [doc, setDoc] = useState<PDFDocumentProxy | null>(null);
  const [ratio, setRatio] = useState(0.75); // slides are landscape; the real ratio comes with the file
  // The first page's width at scale 1, in CSS pixels: what a zoom multiplies. 0 until the file is read.
  const [base, setBase] = useState(0);
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    let task: PDFDocumentLoadingTask | null = null;
    (load ? load() : api.materialFile(materialId))
      .then((data) => {
        if (cancelled) throw new Error('closed');
        task = getDocument({
          data,
          cMapUrl: new URL('./pdfjs/cmaps/', document.baseURI).href,
          cMapPacked: true,
          standardFontDataUrl: new URL('./pdfjs/standard_fonts/', document.baseURI).href,
        });
        return task.promise;
      })
      .then(async (pdf) => {
        const first = await pdf.getPage(1);
        const viewport = first.getViewport({ scale: 1 });
        if (cancelled) return;
        setRatio(viewport.height / viewport.width);
        setBase(viewport.width * CSS_PER_POINT);
        setDoc(pdf);
      })
      .catch((failure) => {
        if (!cancelled) setError(problemText(failure));
      });
    return () => {
      cancelled = true;
      void task?.destroy();
    };
  }, [materialId, load]);

  // The page asked for stays at the top until the reader scrolls: the pages change size while the screen settles
  // (side by side or not, the real page shape once the file is read), and the page must not slip meanwhile.
  const pinned = useRef<{ page: number; within: number } | null>(null);
  // Otherwise the point the reader is at (a page, and how far down it the pane's top is) is kept when pages resize, as
  // a zoom keeps its point; `height` is the page's height when the point was read.
  const anchor = useRef<{ page: number; within: number; height: number } | null>(null);
  const place = useCallback(() => {
    const at = pinned.current;
    const target = at && pane.current?.querySelector<HTMLElement>(`[data-page="${at.page}"]`);
    if (pane.current && at && target) pane.current.scrollTop = target.offsetTop + at.within * target.offsetHeight;
  }, []);
  // The page at the pane's top, and how far down it the top is.
  const readTop = useCallback(() => {
    const box = pane.current;
    if (!box) return;
    let top: HTMLElement | null = null;
    for (const el of box.querySelectorAll<HTMLElement>('[data-page]')) {
      if (el.offsetTop <= box.scrollTop) top = el;
    }
    anchor.current =
      top && top.offsetHeight > 0
        ? {
            page: Number(top.dataset.page),
            within: (box.scrollTop - top.offsetTop) / top.offsetHeight,
            height: top.offsetHeight,
          }
        : null;
  }, []);
  // Whether the pages changed size since the reader's point was read.
  const resized = useCallback(() => {
    const at = anchor.current;
    const target = at && pane.current?.querySelector<HTMLElement>(`[data-page="${at.page}"]`);
    return !!at && !!target && target.offsetHeight !== at.height;
  }, []);
  // Puts the place back after the pages changed size (the pane's width, the file's page shape): the page asked for
  // while it is pinned, else the reader's point.
  const keep = useCallback(() => {
    if (pinned.current !== null) {
      place();
      readTop();
      return;
    }
    const box = pane.current;
    const at = anchor.current;
    const target = at && box?.querySelector<HTMLElement>(`[data-page="${at.page}"]`);
    if (!box || !at || !target || target.offsetHeight === 0) return; // hidden behind the other tab
    box.scrollTop = target.offsetTop + at.within * target.offsetHeight;
    at.height = target.offsetHeight;
  }, [place, readTop]);

  // The zoom on screen, which a gesture changes before the page hears of it; and the scale that fits the pane.
  const shown = useRef<Zoom | undefined>(undefined);
  const fit = useRef<number | null>(null);
  const reportZoom = useRef(onZoom);
  reportZoom.current = onZoom;
  const reportFit = useRef(onFit);
  reportFit.current = onFit;
  const reportBase = useRef(onBase);
  reportBase.current = onBase;
  useEffect(() => {
    if (base > 0) reportBase.current?.(base);
  }, [base]);

  // Where the point `at` of the pane (from its top left corner) is in the pages.
  const focusAt = useCallback((at: { x: number; y: number }): Focus | null => {
    const box = pane.current;
    const col = column.current;
    if (!box || !col) return null;
    const pages = [...box.querySelectorAll<HTMLElement>('[data-page]')];
    const y = box.scrollTop + at.y;
    const down = spanAt(
      pages.map((el) => ({ start: el.offsetTop, size: el.offsetHeight })),
      y,
    );
    const page = pages[down.index];
    if (!page) return null;
    const across = spanAt([{ start: col.offsetLeft, size: col.offsetWidth }], box.scrollLeft + at.x).within;
    return { page, within: down.within, across };
  }, []);

  // Shows the pages at `next`; with `at` (a point of the pane), the point of the pages there stays there.
  const apply = useCallback(
    (next: Zoom, at: { x: number; y: number } | null) => {
      const box = pane.current;
      const col = column.current;
      if (!box || !col) return;
      shown.current = next;
      const width = next === null || base === 0 ? '' : `${Math.round(base * next)}px`;
      if (col.style.width === width) return;
      const focus = at && focusAt(at);
      col.style.width = width;
      if (focus && at) {
        box.scrollLeft = col.offsetLeft + focus.across * col.offsetWidth - at.x;
        box.scrollTop = focus.page.offsetTop + focus.within * focus.page.offsetHeight - at.y;
        readTop();
      } else {
        keep();
      }
    },
    [base, focusAt, readTop, keep],
  );

  // A zoom asked for from outside (the buttons, the keys) keeps the middle of the pane in place, and lets go of a
  // page asked for; the first one, and the file's size arriving, only set the width.
  useLayoutEffect(() => {
    const box = pane.current;
    const asked = shown.current !== undefined && shown.current !== zoom;
    if (asked) pinned.current = null;
    apply(zoom, asked && box ? { x: box.clientWidth / 2, y: box.clientHeight / 2 } : null);
  }, [zoom, apply]);

  // The scale that fits the pane follows the pane's width.
  useEffect(() => {
    const box = pane.current;
    if (!box || base === 0) return;
    const observer = new ResizeObserver(() => {
      const style = getComputedStyle(box);
      const room = box.clientWidth - Number.parseFloat(style.paddingLeft) - Number.parseFloat(style.paddingRight);
      if (room <= 0) return; // hidden behind the other tab
      const next = room / base;
      if (fit.current !== null && Math.abs(fit.current - next) < 0.001) return;
      fit.current = next;
      reportFit.current?.(next);
    });
    observer.observe(box);
    return () => observer.disconnect();
  }, [base]);

  // Ctrl and the wheel (a touchpad's pinch comes so too) and a pinch of two fingers zoom at once, about the pointer or
  // the middle of the fingers; the page hears of the zoom once the gesture rests.
  useEffect(() => {
    const box = pane.current;
    if (!box) return;
    let rest = 0;
    let frame = 0;
    let wanted: { zoom: Zoom; at: { x: number; y: number } } | null = null;
    const zoomTo = (next: number, clientX: number, clientY: number) => {
      const r = box.getBoundingClientRect();
      wanted = { zoom: gestureZoom(next, fit.current), at: { x: clientX - r.left, y: clientY - r.top } };
      pinned.current = null;
      if (frame === 0) {
        frame = window.requestAnimationFrame(() => {
          frame = 0;
          if (wanted) apply(wanted.zoom, wanted.at);
          wanted = null;
        });
      }
      window.clearTimeout(rest);
      rest = window.setTimeout(() => {
        if (shown.current !== undefined) reportZoom.current?.(wanted ? wanted.zoom : shown.current);
      }, GESTURE_REST_MS);
    };
    const onWheel = (event: WheelEvent) => {
      if (!event.ctrlKey) return;
      event.preventDefault();
      const unit = event.deltaMode === 1 ? WHEEL_LINE : event.deltaMode === 2 ? box.clientHeight : 1;
      const from = zoomScale(wanted ? wanted.zoom : (shown.current ?? null), fit.current);
      zoomTo(from * Math.exp(-event.deltaY * unit * WHEEL_RATE), event.clientX, event.clientY);
    };
    let pinch: { distance: number; scale: number } | null = null;
    const fingers = (event: TouchEvent) => {
      const [a, b] = [event.touches[0], event.touches[1]];
      if (!a || !b) return null;
      return {
        distance: Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY),
        x: (a.clientX + b.clientX) / 2,
        y: (a.clientY + b.clientY) / 2,
      };
    };
    const onTouchStart = (event: TouchEvent) => {
      const f = event.touches.length === 2 ? fingers(event) : null;
      pinch =
        f && f.distance > 0 ? { distance: f.distance, scale: zoomScale(shown.current ?? null, fit.current) } : null;
    };
    const onTouchMove = (event: TouchEvent) => {
      const f = pinch && event.touches.length === 2 ? fingers(event) : null;
      if (!pinch || !f) return;
      event.preventDefault();
      zoomTo((pinch.scale * f.distance) / pinch.distance, f.x, f.y);
    };
    const onTouchEnd = (event: TouchEvent) => {
      if (event.touches.length < 2) pinch = null;
    };
    box.addEventListener('wheel', onWheel, { passive: false });
    box.addEventListener('touchstart', onTouchStart, { passive: true });
    box.addEventListener('touchmove', onTouchMove, { passive: false });
    box.addEventListener('touchend', onTouchEnd, { passive: true });
    box.addEventListener('touchcancel', onTouchEnd, { passive: true });
    return () => {
      window.clearTimeout(rest);
      window.cancelAnimationFrame(frame);
      box.removeEventListener('wheel', onWheel);
      box.removeEventListener('touchstart', onTouchStart);
      box.removeEventListener('touchmove', onTouchMove);
      box.removeEventListener('touchend', onTouchEnd);
      box.removeEventListener('touchcancel', onTouchEnd);
    };
  }, [apply]);

  // Bring the wanted page to the top when asked to. 0 asks for nothing: the request went to the note.
  // biome-ignore lint/correctness/useExhaustiveDependencies: moves only when `scroll` changes, not on every page report
  useEffect(() => {
    if (scroll === 0) return;
    pinned.current = { page, within };
    place();
  }, [scroll]);

  useEffect(() => {
    const box = pane.current;
    const first = box?.querySelector('[data-page]');
    if (!box || !first) return;
    const observer = new ResizeObserver(keep);
    observer.observe(first);
    // The reader scrolling (wheel, touch, scrollbar, keys) lets go of the page.
    const release = () => {
      pinned.current = null;
    };
    const events = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const;
    for (const name of events) box.addEventListener(name, release, { passive: true });
    return () => {
      observer.disconnect();
      for (const name of events) box.removeEventListener(name, release);
    };
  }, [keep]);

  const onScroll = () => {
    const box = pane.current;
    if (!box) return;
    // The browser scrolls the pane itself as its pages change size (keeping the scroll in range as they shrink, or
    // anchoring it), and that scroll can come before the resize is observed: the place is put back, not read from it.
    if (pinned.current === null && resized()) keep();
    else readTop();
    const line = box.scrollTop + box.clientHeight * READ_LINE;
    let current = 1;
    for (const el of box.querySelectorAll<HTMLElement>('[data-page]')) {
      if (el.offsetTop <= line) current = Number(el.dataset.page);
    }
    const at = anchor.current ?? { page: current, within: 0 };
    onPage(current, { page: at.page, within: Math.min(1, Math.max(0, at.within)) });
  };

  return (
    <div className="pdf-pane" ref={pane} onScroll={onScroll}>
      {error && <p className="error">{error}</p>}
      {/* Its width is set in `apply`, so that a zoom can keep its point in place before the screen is drawn. */}
      <div className="pdf-pages" ref={column}>
        {Array.from({ length: pages }, (_, i) => (
          <PdfPage
            // A page's number is its identity; the list never reorders.
            // biome-ignore lint/suspicious/noArrayIndexKey: see above
            key={i}
            doc={doc}
            number={i + 1}
            ratio={ratio}
            regionMode={regionMode}
            onRegion={onRegion}
            mark={mark?.page === i + 1 ? mark.box : null}
            hold={hold}
          />
        ))}
      </div>
    </div>
  );
}

function PdfPage({
  doc,
  number,
  ratio,
  regionMode,
  onRegion,
  mark,
  hold,
}: {
  doc: PDFDocumentProxy | null;
  number: number;
  ratio: number;
  regionMode: boolean;
  onRegion?: (region: Region) => void;
  mark: PageBox | null;
  hold: boolean;
}) {
  const box = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const text = useRef<HTMLDivElement>(null);
  const [near, setNear] = useState(false);
  // The width the page is drawn at; it follows the page's own width, late (REDRAW_MS, or the end of a `hold`).
  const [width, setWidth] = useState(0);
  const held = useRef(hold);
  held.current = hold;
  // The page's width at scale 1, once known: the text layer is kept at the page's width while it changes.
  const baseWidth = useRef(0);
  const measure = useCallback(() => {
    const now = box.current?.clientWidth ?? 0;
    if (now > 0) setWidth(now);
  }, []);
  const [drag, setDrag] = useState<{ x0: number; y0: number; x1: number; y1: number } | null>(null);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const observer = new IntersectionObserver((entries) => setNear(entries.some((e) => e.isIntersecting)), {
      rootMargin: '100% 0px',
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    let timer = 0;
    const observer = new ResizeObserver(() => {
      // pdf.js lays its text layer out in percentages of the page and one scale factor, so it follows the width now.
      if (baseWidth.current > 0) {
        text.current?.style.setProperty('--total-scale-factor', String(el.clientWidth / baseWidth.current));
      }
      window.clearTimeout(timer);
      if (held.current) return;
      timer = window.setTimeout(measure, REDRAW_MS);
    });
    observer.observe(el);
    measure();
    return () => {
      observer.disconnect();
      window.clearTimeout(timer);
    };
  }, [measure]);

  // A drag of the column's width is over: draw at the width it ended at.
  useEffect(() => {
    if (!hold) measure();
  }, [hold, measure]);

  // The text layer, laid out in CSS pixels over the canvas.
  useEffect(() => {
    if (!doc || !near || !text.current || !box.current) return;
    let layer: TextLayer | null = null;
    let cancelled = false;
    const textBox = text.current;
    const page = box.current;
    void doc.getPage(number).then((p) => {
      if (cancelled) return;
      baseWidth.current = p.getViewport({ scale: 1 }).width;
      const cssViewport = p.getViewport({ scale: page.clientWidth / baseWidth.current });
      textBox.replaceChildren();
      textBox.style.setProperty('--total-scale-factor', String(cssViewport.scale));
      layer = new TextLayer({ textContentSource: p.streamTextContent(), container: textBox, viewport: cssViewport });
      layer.render().catch(() => {});
    });
    return () => {
      cancelled = true;
      layer?.cancel();
    };
  }, [doc, near, number]);

  // A page far from the screen lets its drawing go (a zoomed page's is large); it is drawn again when it comes near.
  useEffect(() => {
    const target = canvas.current;
    if (near || !target || target.width === 0) return;
    target.width = 0;
    target.height = 0;
  }, [near]);

  // The drawing, at `width`, with a pixel for each of the screen's. It is drawn aside and copied in when done, so the
  // old one stays until then.
  useEffect(() => {
    if (!doc || !near || !canvas.current || width === 0) return;
    let task: RenderTask | null = null;
    let cancelled = false;
    const target = canvas.current;
    void doc.getPage(number).then((p) => {
      if (cancelled) return;
      const base = p.getViewport({ scale: 1 });
      const wanted = (width / base.width) * window.devicePixelRatio;
      const most = Math.sqrt(MAX_CANVAS_PIXELS / (base.width * base.height));
      const viewport = p.getViewport({ scale: Math.min(wanted, most) });
      const aside = document.createElement('canvas');
      aside.width = Math.floor(viewport.width);
      aside.height = Math.floor(viewport.height);
      task = p.render({ canvas: aside, viewport });
      task.promise.then(
        () => {
          if (!cancelled) {
            target.width = aside.width;
            target.height = aside.height;
            target.getContext('2d')?.drawImage(aside, 0, 0);
          }
          aside.width = 0;
          aside.height = 0;
        },
        () => {},
      );
    });
    return () => {
      cancelled = true;
      task?.cancel();
    };
  }, [doc, near, number, width]);

  const at = (event: PointerEvent<HTMLDivElement>) => {
    const r = event.currentTarget.getBoundingClientRect();
    return {
      x: Math.min(Math.max(event.clientX - r.left, 0), r.width),
      y: Math.min(Math.max(event.clientY - r.top, 0), r.height),
    };
  };

  // Cuts the dragged rectangle out of the drawn page.
  const cut = () => {
    const d = drag;
    setDrag(null);
    const source = canvas.current;
    const page = box.current;
    if (!d || !source || !page || source.width === 0 || !onRegion) return;
    const picked = dragBox(d, page.clientWidth, page.clientHeight);
    if (!picked) return;
    const sx = Math.round(picked.x * source.width);
    const sy = Math.round(picked.y * source.height);
    const sw = Math.max(1, Math.round(picked.width * source.width));
    const sh = Math.max(1, Math.round(picked.height * source.height));
    const shrink = Math.min(1, REGION_MAX_WIDTH / sw);
    const out = document.createElement('canvas');
    out.width = Math.max(1, Math.round(sw * shrink));
    out.height = Math.max(1, Math.round(sh * shrink));
    const context = out.getContext('2d');
    if (!context) return;
    context.fillStyle = '#ffffff';
    context.fillRect(0, 0, out.width, out.height);
    context.drawImage(source, sx, sy, sw, sh, 0, 0, out.width, out.height);
    let url = out.toDataURL('image/png');
    let mediaType: Region['mediaType'] = 'image/png';
    if (url.length > REGION_PNG_LIMIT) {
      url = out.toDataURL('image/jpeg', 0.85);
      mediaType = 'image/jpeg';
    }
    onRegion({ page: number, mediaType, data: url.slice(url.indexOf(',') + 1), box: picked });
  };

  return (
    <div
      className="pdf-page"
      ref={box}
      data-page={number}
      data-ask-source="pdf"
      data-ask-page={number}
      style={{ aspectRatio: `1 / ${ratio}` }}
    >
      <canvas ref={canvas} aria-label={`${number}쪽`} />
      <div className="textLayer" ref={text} />
      {mark && !drag && (
        <div
          className="pdf-region pdf-region-marked"
          style={{
            left: `${mark.x * 100}%`,
            top: `${mark.y * 100}%`,
            width: `${mark.width * 100}%`,
            height: `${mark.height * 100}%`,
          }}
        />
      )}
      {regionMode && (
        <div
          className="pdf-region-layer"
          onPointerDown={(e) => {
            e.currentTarget.setPointerCapture(e.pointerId);
            // A text selection left from before would be taken for what the region is cut for.
            window.getSelection()?.removeAllRanges();
            const p = at(e);
            setDrag({ x0: p.x, y0: p.y, x1: p.x, y1: p.y });
          }}
          onPointerMove={(e) => {
            if (!drag) return;
            const p = at(e);
            setDrag({ ...drag, x1: p.x, y1: p.y });
          }}
          onPointerUp={cut}
          onPointerCancel={() => setDrag(null)}
        >
          {drag && (
            <div
              className="pdf-region"
              style={{
                left: Math.min(drag.x0, drag.x1),
                top: Math.min(drag.y0, drag.y1),
                width: Math.abs(drag.x1 - drag.x0),
                height: Math.abs(drag.y1 - drag.y0),
              }}
            />
          )}
        </div>
      )}
    </div>
  );
}
