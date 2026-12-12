import type { KeyboardEvent, PointerEvent } from 'react';

/**
 * A bar between two columns that changes their widths: dragged with the pointer, moved by the arrow keys once it has
 * the focus (Shift for bigger steps), and back to the default on a double click. The columns follow `onMove` while it
 * is dragged; `onEnd` keeps the width it ended at.
 */
export function Splitter({
  label,
  controls,
  value,
  min,
  max,
  valueText,
  className,
  onStart,
  onMove,
  onEnd,
  onStep,
  onReset,
}: {
  label: string;
  /** The id of the column the bar sizes. */
  controls: string;
  value: number;
  min: number;
  max: number;
  valueText: string;
  className: string;
  onStart: () => void;
  /** The pointer is at `x` (from the window's left edge). */
  onMove: (x: number) => void;
  onEnd: () => void;
  /** The arrow keys: -1 to the left, 1 to the right; `big` with Shift. */
  onStep: (direction: -1 | 1, big: boolean) => void;
  onReset: () => void;
}) {
  const down = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    // No text is selected and the bar keeps getting the pointer while it is dragged past other elements.
    event.preventDefault();
    event.currentTarget.setPointerCapture(event.pointerId);
    event.currentTarget.focus({ preventScroll: true });
    document.documentElement.classList.add('resizing');
    onStart();
  };
  const move = (event: PointerEvent<HTMLDivElement>) => {
    if (event.currentTarget.hasPointerCapture(event.pointerId)) onMove(event.clientX);
  };
  const up = (event: PointerEvent<HTMLDivElement>) => {
    if (!event.currentTarget.hasPointerCapture(event.pointerId)) return;
    event.currentTarget.releasePointerCapture(event.pointerId);
    document.documentElement.classList.remove('resizing');
    onEnd();
  };
  const key = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
    event.preventDefault();
    onStep(event.key === 'ArrowLeft' ? -1 : 1, event.shiftKey);
  };

  return (
    // biome-ignore lint/a11y/useSemanticElements: a focusable separator that resizes has no HTML element of its own
    <div
      className={`splitter ${className}`}
      role="separator"
      aria-orientation="vertical"
      aria-label={label}
      aria-controls={controls}
      aria-valuenow={value}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-valuetext={valueText}
      tabIndex={0}
      title={`${label} · 두 번 누르면 처음 폭으로`}
      onPointerDown={down}
      onPointerMove={move}
      onPointerUp={up}
      onPointerCancel={up}
      onDoubleClick={onReset}
      onKeyDown={key}
    />
  );
}
