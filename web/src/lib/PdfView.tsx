import {
  GlobalWorkerOptions,
  getDocument,
  type PDFDocumentLoadingTask,
  type PDFDocumentProxy,
  type RenderTask,
  TextLayer,
} from 'pdfjs-dist';
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { type PointerEvent, useCallback, useEffect, useRef, useState } from 'react';
import { api } from './api.ts';
import { problemText } from './messages.ts';

GlobalWorkerOptions.workerSrc = workerUrl;

/** Fraction of the pane's height, from its top, where the page on screen is read off. */
const READ_LINE = 0.3;
/** A cut-out region is sent at most this wide, in pixels. */
const REGION_MAX_WIDTH = 1600;
/** Base64 characters of a PNG region above which it is sent as JPEG instead (the server takes 2 MB). */
const REGION_PNG_LIMIT = 2_000_000;
/** A page whose width changed is drawn again once it has kept its width this long (a window being resized). */
const REDRAW_MS = 150;

/** A region of a page cut out as a picture. */
export interface Region {
  page: number;
  mediaType: 'image/png' | 'image/jpeg';
  /** Base64, without the data: prefix. */
  data: string;
  /** Where it is on screen. */
  rect: DOMRect;
}

/**
 * The original PDF of a material, drawn by pdf.js in this page, one canvas per page in a scrolling column. Pages are
 * drawn when they come near the screen. The file is parsed in pdf.js's worker and never opened by the browser as a
 * document of its own. Each page has pdf.js's text layer over it, so its text can be selected; in region mode a drag
 * cuts a rectangle out of the drawn page instead. A page that changes width is drawn again at its new width, after the
 * width settles, or (`hold`) once a drag of the column's width is over; meanwhile the old drawing is stretched and the
 * text layer follows at once. The page at the top stays at the top while the pages change size.
 */
export function PdfView({
  materialId,
  pages,
  page,
  scroll,
  onPage,
  regionMode = false,
  onRegion,
  hold = false,
}: {
  materialId: number;
  /** Pages of the material, known before the file has loaded, so the column has its length at once. */
  pages: number;
  /** The page to show when `scroll` changes. */
  page: number;
  scroll: number;
  /** The reader scrolled to another page. */
  onPage: (page: number) => void;
  /** A drag cuts out a region instead of selecting text. */
  regionMode?: boolean;
  onRegion?: (region: Region) => void;
  /** The column's width is being dragged: pages are drawn again only once it ends. */
  hold?: boolean;
}) {
  const pane = useRef<HTMLDivElement>(null);
  const [doc, setDoc] = useState<PDFDocumentProxy | null>(null);
  const [ratio, setRatio] = useState(0.75); // slides are landscape; the real ratio comes with the file
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    let task: PDFDocumentLoadingTask | null = null;
    api
      .materialFile(materialId)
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
        setDoc(pdf);
      })
      .catch((failure) => {
        if (!cancelled) setError(problemText(failure));
      });
    return () => {
      cancelled = true;
      void task?.destroy();
    };
  }, [materialId]);

  // The page asked for stays at the top until the reader scrolls: the pages change size while the screen settles
  // (side by side or not, the real page shape once the file is read), and the page must not slip meanwhile.
  const pinned = useRef<number | null>(null);
  // Otherwise the point the reader is at (a page, and how far down it the pane's top is) is kept when pages resize.
  const anchor = useRef<{ page: number; within: number } | null>(null);
  const place = useCallback(() => {
    const target = pane.current?.querySelector<HTMLElement>(`[data-page="${pinned.current}"]`);
    if (pane.current && target) pane.current.scrollTop = target.offsetTop;
  }, []);
  // Bring the wanted page to the top when asked to.
  // biome-ignore lint/correctness/useExhaustiveDependencies: moves only when `scroll` changes, not on every page report
  useEffect(() => {
    pinned.current = page;
    place();
  }, [scroll]);

  useEffect(() => {
    const box = pane.current;
    const first = box?.querySelector('[data-page]');
    if (!box || !first) return;
    const observer = new ResizeObserver(() => {
      if (pinned.current !== null) {
        place();
        return;
      }
      const at = anchor.current;
      const target = at && box.querySelector<HTMLElement>(`[data-page="${at.page}"]`);
      if (at && target) box.scrollTop = target.offsetTop + at.within * target.offsetHeight;
    });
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
  }, [place]);

  const onScroll = () => {
    const box = pane.current;
    if (!box) return;
    const line = box.scrollTop + box.clientHeight * READ_LINE;
    let current = 1;
    let top: HTMLElement | null = null;
    for (const el of box.querySelectorAll<HTMLElement>('[data-page]')) {
      if (el.offsetTop <= line) current = Number(el.dataset.page);
      if (el.offsetTop <= box.scrollTop) top = el;
    }
    anchor.current =
      top && top.offsetHeight > 0
        ? { page: Number(top.dataset.page), within: (box.scrollTop - top.offsetTop) / top.offsetHeight }
        : null;
    onPage(current);
  };

  return (
    <div className="pdf-pane" ref={pane} onScroll={onScroll}>
      {error && <p className="error">{error}</p>}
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
          hold={hold}
        />
      ))}
    </div>
  );
}

function PdfPage({
  doc,
  number,
  ratio,
  regionMode,
  onRegion,
  hold,
}: {
  doc: PDFDocumentProxy | null;
  number: number;
  ratio: number;
  regionMode: boolean;
  onRegion?: (region: Region) => void;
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

  // The drawing, at `width`. It is drawn aside and copied in when done, so the old one stays until then.
  useEffect(() => {
    if (!doc || !near || !canvas.current || width === 0) return;
    let task: RenderTask | null = null;
    let cancelled = false;
    const target = canvas.current;
    void doc.getPage(number).then((p) => {
      if (cancelled) return;
      const base = p.getViewport({ scale: 1 });
      const viewport = p.getViewport({ scale: (width / base.width) * window.devicePixelRatio });
      const aside = document.createElement('canvas');
      aside.width = Math.floor(viewport.width);
      aside.height = Math.floor(viewport.height);
      task = p.render({ canvas: aside, viewport });
      task.promise.then(
        () => {
          if (cancelled) return;
          target.width = aside.width;
          target.height = aside.height;
          target.getContext('2d')?.drawImage(aside, 0, 0);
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
  const cut = (event: PointerEvent<HTMLDivElement>) => {
    const d = drag;
    setDrag(null);
    const source = canvas.current;
    if (!d || !source || !box.current || source.width === 0 || !onRegion) return;
    const left = Math.min(d.x0, d.x1);
    const top = Math.min(d.y0, d.y1);
    const w = Math.abs(d.x1 - d.x0);
    const h = Math.abs(d.y1 - d.y0);
    if (w < 8 || h < 8) return;
    const scale = source.width / box.current.clientWidth;
    const sw = Math.round(w * scale);
    const sh = Math.round(h * scale);
    const shrink = Math.min(1, REGION_MAX_WIDTH / sw);
    const out = document.createElement('canvas');
    out.width = Math.max(1, Math.round(sw * shrink));
    out.height = Math.max(1, Math.round(sh * shrink));
    const context = out.getContext('2d');
    if (!context) return;
    context.fillStyle = '#ffffff';
    context.fillRect(0, 0, out.width, out.height);
    context.drawImage(source, Math.round(left * scale), Math.round(top * scale), sw, sh, 0, 0, out.width, out.height);
    let url = out.toDataURL('image/png');
    let mediaType: Region['mediaType'] = 'image/png';
    if (url.length > REGION_PNG_LIMIT) {
      url = out.toDataURL('image/jpeg', 0.85);
      mediaType = 'image/jpeg';
    }
    const frame = event.currentTarget.getBoundingClientRect();
    onRegion({
      page: number,
      mediaType,
      data: url.slice(url.indexOf(',') + 1),
      rect: new DOMRect(frame.left + left, frame.top + top, w, h),
    });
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
      {regionMode && (
        <div
          className="pdf-region-layer"
          onPointerDown={(e) => {
            e.currentTarget.setPointerCapture(e.pointerId);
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
