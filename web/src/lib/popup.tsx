// What every popup of the app does to close: the ⋯ menus, the dialogs, the sheets. A press outside closes it (one
// that started inside and was let go outside does not), so does Esc, and the focus goes back to what opened it.
// Dialogs and sheets also have a × at the top right.
import { type ReactNode, type RefObject, useEffect, useId, useRef } from 'react';
import { Glyph } from './shell.tsx';

/**
 * Asked before a popup with something typed or picked in it closes on a press outside or on Esc. The × and the
 * popup's own buttons close it without asking: those are pressed on purpose.
 */
export const DISCARD_QUESTION = '입력한 내용이 사라집니다. 닫을까요?';

/** The open popups, innermost last. A press outside or Esc closes only the innermost. */
const layers: object[] = [];

/** The press landed outside `box`. A modal dialog takes the presses on its backdrop itself, outside its own box. */
function outside(box: HTMLElement, event: MouseEvent): boolean {
  const target = event.target as Node | null;
  // A control floating over popups (the lecture's "질문하기") acts on the popup under it.
  if (target instanceof Element && target.closest('[data-over-popups]')) return false;
  if (target === null || !box.contains(target)) return true;
  if (target !== box) return false;
  const r = box.getBoundingClientRect();
  return event.clientX < r.left || event.clientX > r.right || event.clientY < r.top || event.clientY > r.bottom;
}

/**
 * Closes the popup in `box` while `open`: on a press that starts and ends outside it, and on Esc. `dirty`: something
 * is typed in it, so the student is asked first. Returns the same closing, for other ways a popup is asked to close.
 */
export function useDismiss(
  box: RefObject<HTMLElement | null>,
  open: boolean,
  onDismiss: () => void,
  dirty = false,
): () => void {
  const latest = useRef({ onDismiss, dirty });
  latest.current = { onDismiss, dirty };
  const dismiss = useRef(() => {
    if (latest.current.dirty && !window.confirm(DISCARD_QUESTION)) return;
    latest.current.onDismiss();
  }).current;
  // What had the focus as the popup was asked to open, before the opening hid or removed it.
  const focusedBefore = useRef<Element | null>(null);
  const wasOpen = useRef(false);
  if (open && !wasOpen.current && typeof document !== 'undefined') focusedBefore.current = document.activeElement;
  wasOpen.current = open;

  useEffect(() => {
    if (!open) return;
    const layer = {};
    layers.push(layer);
    const usable = (el: Element | null) =>
      el instanceof HTMLElement && el !== document.body && !box.current?.contains(el) ? el : null;
    // The focus now, unless the popup took it or it was lost: a menu item that opened a dialog and went with the menu
    // has given it back to the menu's button by now.
    const opener = usable(document.activeElement) ?? usable(focusedBefore.current);
    let pressedOutside = false;

    const onPointerDown = (event: PointerEvent) => {
      pressedOutside = layers.at(-1) === layer && box.current !== null && outside(box.current, event);
    };
    const onClick = (event: MouseEvent) => {
      const started = pressedOutside;
      pressedOutside = false;
      if (started && box.current !== null && outside(box.current, event)) dismiss();
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented || layers.at(-1) !== layer) return;
      // Also keeps a modal dialog from closing itself, so the question above can be asked first.
      event.preventDefault();
      dismiss();
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    document.addEventListener('click', onClick, true);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true);
      document.removeEventListener('click', onClick, true);
      document.removeEventListener('keydown', onKeyDown);
      layers.splice(layers.indexOf(layer), 1);
      // The focus was in the popup and went with it: it goes back to what opened the popup.
      const now = document.activeElement;
      if (opener?.isConnected && (now === null || now === document.body || box.current?.contains(now))) opener.focus();
    };
  }, [open, box, dismiss]);

  return dismiss;
}

/** The × at the top right of a dialog or a sheet. */
export function CloseButton({ onClick }: { onClick: () => void }) {
  return (
    <button type="button" className="button button-quiet popup-close" aria-label="닫기" onClick={onClick}>
      <Glyph name="close" />
    </button>
  );
}

/**
 * A modal dialog, open while it is shown; on a phone its class may make it a sheet at the bottom. `onClose` is called
 * for the ×, a press on the backdrop and Esc; the parent then stops showing it.
 */
export function Dialog({
  title,
  className,
  dirty = false,
  onClose,
  children,
}: {
  title: ReactNode;
  className: string;
  /** Something is typed or picked in it that closing would lose. */
  dirty?: boolean;
  onClose: () => void;
  children: ReactNode;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const dismiss = useDismiss(dialog, true, onClose, dirty);

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);

  return (
    <dialog
      ref={dialog}
      className={`popup ${className}`}
      aria-labelledby={titleId}
      onCancel={(event) => {
        // A close request that is not an Esc key (the back gesture on a phone) is asked about the same way.
        event.preventDefault();
        dismiss();
      }}
      onClose={onClose}
    >
      <h2 id={titleId} className="popup-title">
        {title}
      </h2>
      {children}
      {/* Last, so the dialog's first control takes the focus when it opens; it is drawn at the top right. */}
      <CloseButton onClick={onClose} />
    </dialog>
  );
}
