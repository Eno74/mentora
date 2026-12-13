import { Menu } from './Menu.tsx';
import { stepZoom, ZOOM_STEPS, type Zoom, zoomLabel, zoomScale } from './zoom.ts';

/**
 * The zoom of the original PDF, in its head line: − and + step through ZOOM_STEPS, and the percentage between them
 * opens the list of them, with the pane-wide fit (the default) first. The percentage is the scale shown, the fitted
 * one too.
 */
export function PdfZoom({ zoom, fit, onZoom }: { zoom: Zoom; fit: number | null; onZoom: (zoom: Zoom) => void }) {
  const scale = zoomScale(zoom, fit);
  const out = stepZoom(scale, -1, fit);
  const into = stepZoom(scale, 1, fit);
  const label = zoom === null && fit === null ? '폭 맞춤' : zoomLabel(scale);
  return (
    <fieldset className="pdf-zoom" aria-label="확대·축소">
      <button
        type="button"
        className="button button-quiet"
        data-tool="zoom-out"
        aria-label="축소"
        title="축소 (Ctrl −)"
        disabled={out === undefined}
        onClick={() => out !== undefined && onZoom(out)}
      >
        −
      </button>
      <Menu
        label={`배율 ${label}${zoom === null ? ' (폭 맞춤)' : ''}`}
        trigger={label}
        className="pdf-zoom-menu"
        items={[
          { label: '폭 맞춤', checked: zoom === null, onSelect: () => onZoom(null) },
          ...ZOOM_STEPS.map((step) => ({
            label: zoomLabel(step),
            checked: zoom !== null && zoomLabel(zoom) === zoomLabel(step),
            onSelect: () => onZoom(step),
          })),
        ]}
      />
      <button
        type="button"
        className="button button-quiet"
        data-tool="zoom-in"
        aria-label="확대"
        title="확대 (Ctrl +)"
        disabled={into === undefined}
        onClick={() => into !== undefined && onZoom(into)}
      >
        +
      </button>
    </fieldset>
  );
}
