import { Menu, type MenuItem } from './Menu.tsx';
import { NOTE_SCALES, stepNoteScale, stepZoom, ZOOM_STEPS, type Zoom, zoomLabel, zoomScale } from './zoom.ts';

/**
 * − and +, and the percentage between them, which opens the list of steps: the PDF's zoom and the note's text size,
 * the one in the place of the other in the head line. The buttons carry the same tool names in both, so that a
 * control keeps the focus where it is as the side on screen changes (see LecturePage).
 */
function ZoomTool({
  name,
  label,
  trigger,
  items,
  smaller,
  larger,
}: {
  name: string;
  label: string;
  trigger: string;
  items: MenuItem[];
  smaller: { label: string; onStep?: () => void };
  larger: { label: string; onStep?: () => void };
}) {
  return (
    <fieldset className="lecture-zoom" aria-label={name}>
      <button
        type="button"
        className="button button-quiet"
        data-tool="zoom-out"
        aria-label={smaller.label}
        title={`${smaller.label} (Ctrl −)`}
        disabled={!smaller.onStep}
        onClick={smaller.onStep}
      >
        −
      </button>
      <Menu label={label} trigger={trigger} className="lecture-zoom-menu" items={items} />
      <button
        type="button"
        className="button button-quiet"
        data-tool="zoom-in"
        aria-label={larger.label}
        title={`${larger.label} (Ctrl +)`}
        disabled={!larger.onStep}
        onClick={larger.onStep}
      >
        +
      </button>
    </fieldset>
  );
}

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
    <ZoomTool
      name="확대·축소"
      label={`배율 ${label}${zoom === null ? ' (폭 맞춤)' : ''}`}
      trigger={label}
      items={[
        { label: '폭 맞춤', checked: zoom === null, onSelect: () => onZoom(null) },
        ...ZOOM_STEPS.map((step) => ({
          label: zoomLabel(step),
          checked: zoom !== null && zoomLabel(zoom) === zoomLabel(step),
          onSelect: () => onZoom(step),
        })),
      ]}
      smaller={{ label: '축소', onStep: out === undefined ? undefined : () => onZoom(out) }}
      larger={{ label: '확대', onStep: into === undefined ? undefined : () => onZoom(into) }}
    />
  );
}

/** The size of the note's text, where the PDF has its zoom: − and + step through NOTE_SCALES, 100% the default. */
export function NoteZoom({ scale, onScale }: { scale: number; onScale: (scale: number) => void }) {
  const smaller = stepNoteScale(scale, -1);
  const larger = stepNoteScale(scale, 1);
  const label = zoomLabel(scale);
  return (
    <ZoomTool
      name="글자 크기"
      label={`글자 크기 ${label}`}
      trigger={label}
      items={NOTE_SCALES.map((step) => ({
        label: zoomLabel(step),
        checked: zoomLabel(scale) === zoomLabel(step),
        onSelect: () => onScale(step),
      }))}
      smaller={{ label: '글자 작게', onStep: smaller === undefined ? undefined : () => onScale(smaller) }}
      larger={{ label: '글자 크게', onStep: larger === undefined ? undefined : () => onScale(larger) }}
    />
  );
}
