import { GlobalWorkerOptions, getDocument, type PDFDocumentProxy } from 'pdfjs-dist';
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { type PointerEvent, useEffect, useRef, useState } from 'react';
import { api } from './api.ts';
import { dragBox } from './ask.ts';
import { problemText } from './messages.ts';
import type { PastFile, PastRegion } from './model.ts';
import { pageFile } from './pastExams.ts';
import { trimBox } from './pastMarks.ts';

GlobalWorkerOptions.workerSrc = workerUrl;

/** A page of a past exam's source, drawn: what an area is cut out of. */
type Drawn = HTMLCanvasElement | ImageBitmap;

/** The widest a page is drawn, in pixels: enough for an area a third of a page wide to fill a wide screen. */
const PAGE_WIDTH = 2000;
/** Pages kept drawn; the ones used longest ago are let go. */
const KEPT_PAGES = 4;

const documents = new Map<string, Promise<PDFDocumentProxy>>();
const pictures = new Map<string, Promise<ImageBitmap>>();
const pages = new Map<string, Promise<Drawn>>();

function pdfOf(examId: number, file: PastFile): Promise<PDFDocumentProxy> {
  const key = `${examId}/${file.id}`;
  let doc = documents.get(key);
  if (!doc) {
    doc = api.pastExamFile(examId, file.id).then(
      (data) =>
        getDocument({
          data,
          cMapUrl: new URL('./pdfjs/cmaps/', document.baseURI).href,
          cMapPacked: true,
          standardFontDataUrl: new URL('./pdfjs/standard_fonts/', document.baseURI).href,
        }).promise,
    );
    doc.catch(() => documents.delete(key));
    documents.set(key, doc);
  }
  return doc;
}

/** Draws a page of a past exam (a page of its PDF, or the picture that is the page), once, and keeps a few. */
export function drawPastPage(examId: number, files: PastFile[], page: number): Promise<Drawn> {
  const at = pageFile(files, page);
  if (!at) return Promise.reject(new Error('no such page'));
  const key = `${examId}/${at.file.id}/${at.page}`;
  const kept = pages.get(key);
  if (kept) {
    // Used now: the last to be let go.
    pages.delete(key);
    pages.set(key, kept);
    return kept;
  }
  let drawn: Promise<Drawn>;
  if (at.file.kind === 'image') {
    let picture = pictures.get(key);
    if (!picture) {
      picture = api
        .pastExamFile(examId, at.file.id)
        .then((data) => createImageBitmap(new Blob([data], { type: at.file.media_type ?? 'image/png' })));
      pictures.set(key, picture);
    }
    drawn = picture;
  } else {
    drawn = pdfOf(examId, at.file).then(async (doc) => {
      const p = await doc.getPage(at.page);
      const base = p.getViewport({ scale: 1 });
      const viewport = p.getViewport({ scale: PAGE_WIDTH / base.width });
      const canvas = document.createElement('canvas');
      canvas.width = Math.floor(viewport.width);
      canvas.height = Math.floor(viewport.height);
      await p.render({ canvas, viewport }).promise;
      return canvas;
    });
  }
  drawn.catch(() => pages.delete(key));
  pages.set(key, drawn);
  while (pages.size > KEPT_PAGES) {
    const oldest = pages.keys().next().value;
    if (oldest === undefined) break;
    pages.delete(oldest);
  }
  return drawn;
}

/**
 * An area of a page of a past exam, cut out of the original and shown as the question was printed: its code as it was
 * set, its figure, its table. The page is drawn by pdf.js in this page (a picture by the browser) when the area comes
 * near the screen, and only the area's pixels are kept.
 */
export function PastRegionView({
  examId,
  files,
  region,
  label,
}: {
  examId: number;
  files: PastFile[];
  region: PastRegion;
  label: string;
}) {
  const box = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const [near, setNear] = useState(false);
  const [error, setError] = useState('');
  // The area's shape until it is drawn: of a page of the usual shape (A4, upright).
  const [ratio, setRatio] = useState((region.h * Math.SQRT2) / region.w);

  useEffect(() => {
    const target = box.current;
    if (!target || typeof IntersectionObserver === 'undefined') {
      setNear(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) setNear(true);
      },
      { rootMargin: '600px 0px' },
    );
    observer.observe(target);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    if (!near) return;
    let cancelled = false;
    drawPastPage(examId, files, region.page).then(
      (page) => {
        const target = canvas.current;
        if (cancelled || !target) return;
        const sx = Math.round(region.x * page.width);
        const sy = Math.round(region.y * page.height);
        const sw = Math.max(1, Math.round(region.w * page.width));
        const sh = Math.max(1, Math.round(region.h * page.height));
        target.width = sw;
        target.height = sh;
        const context = target.getContext('2d');
        if (!context) return;
        context.fillStyle = '#ffffff';
        context.fillRect(0, 0, sw, sh);
        context.drawImage(page, sx, sy, sw, sh, 0, 0, sw, sh);
        setRatio(sh / sw);
      },
      (failure) => {
        if (!cancelled) setError(problemText(failure));
      },
    );
    return () => {
      cancelled = true;
    };
  }, [near, examId, files, region.page, region.x, region.y, region.w, region.h]);

  if (error) return <p className="error">{error}</p>;
  return (
    // A narrow area (one column of two) is not blown up to the width of a whole page.
    <div
      className="past-region"
      ref={box}
      style={{ aspectRatio: `1 / ${ratio}`, maxWidth: `${Math.min(48, Math.ceil(region.w * 62))}rem` }}
    >
      <canvas ref={canvas} role="img" aria-label={label} />
    </div>
  );
}

/** Pixels of white kept around a figure trimmed to what it shows, on a page drawn PAGE_WIDTH wide (about 2 mm). */
const FIGURE_PAD = 20;

/**
 * A figure of a question, cut out of its page as PastRegionView cuts an area, and trimmed to what it shows: the white
 * around it goes, as the exam's own margin would. One on a dark ground is shown as cut. It is shown about as large as
 * it was printed, never larger than the page column.
 */
export function PastFigureView({
  examId,
  files,
  figure,
  label,
}: {
  examId: number;
  files: PastFile[];
  figure: PastRegion;
  label: string;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [error, setError] = useState('');
  const [size, setSize] = useState<{ ratio: number; share: number }>({
    ratio: (figure.h * Math.SQRT2) / figure.w,
    share: figure.w,
  });

  useEffect(() => {
    let cancelled = false;
    drawPastPage(examId, files, figure.page).then(
      (page) => {
        const target = canvas.current;
        if (cancelled || !target) return;
        const sx = Math.round(figure.x * page.width);
        const sy = Math.round(figure.y * page.height);
        const sw = Math.max(1, Math.round(figure.w * page.width));
        const sh = Math.max(1, Math.round(figure.h * page.height));
        const cut = document.createElement('canvas');
        cut.width = sw;
        cut.height = sh;
        const context = cut.getContext('2d', { willReadFrequently: true });
        if (!context) return;
        context.fillStyle = '#ffffff';
        context.fillRect(0, 0, sw, sh);
        context.drawImage(page, sx, sy, sw, sh, 0, 0, sw, sh);
        const trim = trimBox(context.getImageData(0, 0, sw, sh).data, sw, sh, FIGURE_PAD) ?? {
          x: 0,
          y: 0,
          w: sw,
          h: sh,
        };
        target.width = trim.w;
        target.height = trim.h;
        target.getContext('2d')?.drawImage(cut, trim.x, trim.y, trim.w, trim.h, 0, 0, trim.w, trim.h);
        setSize({ ratio: trim.h / trim.w, share: trim.w / page.width });
      },
      (failure) => {
        if (!cancelled) setError(problemText(failure));
      },
    );
    return () => {
      cancelled = true;
    };
  }, [examId, files, figure.page, figure.x, figure.y, figure.w, figure.h]);

  if (error) return <span className="error">{error}</span>;
  return (
    // A page column is about 48rem: a figure a fifth of the page wide is shown about a fifth of that, at least 6rem.
    <span
      className="past-figure"
      style={{ aspectRatio: `1 / ${size.ratio}`, maxWidth: `max(6rem, ${(size.share * 48).toFixed(2)}rem)` }}
    >
      <canvas ref={canvas} role="img" aria-label={label} />
    </span>
  );
}

/** What shows the figures of a question in its body (Notes `figure`): the Nth of figures, or nothing. */
export function figuresOf(examId: number, files: PastFile[], figures: PastRegion[], number: string) {
  return (n: number) => {
    const figure = figures[n - 1];
    if (!figure) return null;
    return <PastFigureView examId={examId} files={files} figure={figure} label={`${number}번 그림 ${n}`} />;
  };
}

/** The areas of a question in its original, one under the other, each named by its page. */
export function PastRegions({
  examId,
  files,
  regions,
  number,
}: {
  examId: number;
  files: PastFile[];
  regions: PastRegion[];
  number: string;
}) {
  if (regions.length === 0) return null;
  return (
    <div className="past-regions">
      {regions.map((r) => (
        <figure key={`${r.page}/${r.x}/${r.y}/${r.w}/${r.h}`}>
          <PastRegionView examId={examId} files={files} region={r} label={`${number}번 원본 ${r.page}쪽 영역`} />
          <figcaption className="muted">원본 {r.page}쪽</figcaption>
        </figure>
      ))}
    </div>
  );
}

/**
 * A page of a past exam with the areas of a question marked on it, to pick an area by dragging: the way the lecture's
 * "영역 선택" picks one to ask about. `onPick` gets the area dragged, in fractions of the page.
 */
export function PastPagePicker({
  examId,
  files,
  page,
  marked,
  onPick,
}: {
  examId: number;
  files: PastFile[];
  page: number;
  marked: PastRegion[];
  onPick: (region: PastRegion) => void;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [ratio, setRatio] = useState(Math.SQRT2);
  const [error, setError] = useState('');
  const [drag, setDrag] = useState<{ x0: number; y0: number; x1: number; y1: number } | null>(null);

  useEffect(() => {
    let cancelled = false;
    setError('');
    drawPastPage(examId, files, page).then(
      (drawn) => {
        const target = canvas.current;
        if (cancelled || !target) return;
        target.width = drawn.width;
        target.height = drawn.height;
        const context = target.getContext('2d');
        if (!context) return;
        context.fillStyle = '#ffffff';
        context.fillRect(0, 0, target.width, target.height);
        context.drawImage(drawn, 0, 0);
        setRatio(drawn.height / drawn.width);
      },
      (failure) => {
        if (!cancelled) setError(problemText(failure));
      },
    );
    return () => {
      cancelled = true;
    };
  }, [examId, files, page]);

  const at = (event: PointerEvent<HTMLDivElement>) => {
    const r = event.currentTarget.getBoundingClientRect();
    return {
      x: Math.min(Math.max(event.clientX - r.left, 0), r.width),
      y: Math.min(Math.max(event.clientY - r.top, 0), r.height),
      width: r.width,
      height: r.height,
    };
  };

  if (error) return <p className="error">{error}</p>;
  return (
    <div className="past-picker" style={{ aspectRatio: `1 / ${ratio}` }}>
      <canvas ref={canvas} role="img" aria-label={`원본 ${page}쪽`} />
      {marked
        .filter((r) => r.page === page)
        .map((r) => (
          <div
            key={`${r.x}/${r.y}/${r.w}/${r.h}`}
            className="pdf-region pdf-region-marked"
            style={{ left: `${r.x * 100}%`, top: `${r.y * 100}%`, width: `${r.w * 100}%`, height: `${r.h * 100}%` }}
          />
        ))}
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
        onPointerUp={(e) => {
          const d = drag;
          setDrag(null);
          if (!d) return;
          const p = at(e);
          const picked = dragBox(d, p.width, p.height);
          if (picked) onPick({ page, x: picked.x, y: picked.y, w: picked.width, h: picked.height });
        }}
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
    </div>
  );
}
