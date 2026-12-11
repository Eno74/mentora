import {
  GlobalWorkerOptions,
  getDocument,
  type PDFDocumentLoadingTask,
  type PDFDocumentProxy,
  type RenderTask,
} from 'pdfjs-dist';
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { useEffect, useRef, useState } from 'react';
import { api } from './api.ts';
import { problemText } from './messages.ts';

GlobalWorkerOptions.workerSrc = workerUrl;

/** Fraction of the pane's height, from its top, where the page on screen is read off. */
const READ_LINE = 0.3;

/**
 * The original PDF of a material, drawn by pdf.js in this page, one canvas per page in a scrolling column. Pages are
 * drawn when they come near the screen. The file is parsed in pdf.js's worker and never opened by the browser as a
 * document of its own.
 */
export function PdfView({
  materialId,
  pages,
  page,
  scroll,
  onPage,
}: {
  materialId: number;
  /** Pages of the material, known before the file has loaded, so the column has its length at once. */
  pages: number;
  /** The page to show when `scroll` changes. */
  page: number;
  scroll: number;
  /** The reader scrolled to another page. */
  onPage: (page: number) => void;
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

  // Bring the wanted page to the top when asked to.
  // biome-ignore lint/correctness/useExhaustiveDependencies: moves only when `scroll` changes, not on every page report
  useEffect(() => {
    const target = pane.current?.querySelector<HTMLElement>(`[data-page="${page}"]`);
    if (pane.current && target) pane.current.scrollTop = target.offsetTop;
  }, [scroll]);

  const onScroll = () => {
    const box = pane.current;
    if (!box) return;
    const line = box.scrollTop + box.clientHeight * READ_LINE;
    let current = 1;
    for (const el of box.querySelectorAll<HTMLElement>('[data-page]')) {
      if (el.offsetTop <= line) current = Number(el.dataset.page);
    }
    onPage(current);
  };

  return (
    <div className="pdf-pane" ref={pane} onScroll={onScroll}>
      {error && <p className="error">{error}</p>}
      {Array.from({ length: pages }, (_, i) => (
        // A page's number is its identity; the list never reorders.
        // biome-ignore lint/suspicious/noArrayIndexKey: see above
        <PdfPage key={i} doc={doc} number={i + 1} ratio={ratio} />
      ))}
    </div>
  );
}

function PdfPage({ doc, number, ratio }: { doc: PDFDocumentProxy | null; number: number; ratio: number }) {
  const box = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const [near, setNear] = useState(false);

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
    if (!doc || !near || !canvas.current || !box.current) return;
    let task: RenderTask | null = null;
    let cancelled = false;
    const target = canvas.current;
    const width = box.current.clientWidth;
    void doc.getPage(number).then((p) => {
      if (cancelled) return;
      const base = p.getViewport({ scale: 1 });
      const viewport = p.getViewport({ scale: (width / base.width) * window.devicePixelRatio });
      target.width = Math.floor(viewport.width);
      target.height = Math.floor(viewport.height);
      task = p.render({ canvas: target, viewport });
      task.promise.catch(() => {});
    });
    return () => {
      cancelled = true;
      task?.cancel();
    };
  }, [doc, near, number]);

  return (
    <div className="pdf-page" ref={box} data-page={number} style={{ aspectRatio: `1 / ${ratio}` }}>
      <canvas ref={canvas} aria-label={`${number}쪽`} />
    </div>
  );
}
