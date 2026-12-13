import { type RefObject, useEffect, useRef } from 'react';
import { MAX_QUOTE } from './chat.ts';
import type { ChatSource, DraftAttachment } from './model.ts';

/** Text selected in something marked data-ask-source, to be asked about. */
export interface TextPick {
  attachment: DraftAttachment;
  /** A copy of the selection's range, which the browser may change. */
  range: Range;
}

/**
 * The text of a range as it reads, its formulas as their TeX between `$` signs (`$$` for one standing apart), as
 * a model reads them best: the typeset glyphs run together as text ("p1+p2"), and KaTeX also hides a second copy of
 * each for screen readers. A formula the range starts or ends in is taken whole. Null when the range has no formula,
 * for the caller to read it as it always does.
 */
export function readableText(range: Range): string | null {
  const elementOf = (node: Node) => (node instanceof Element ? node : node.parentElement);
  const within = elementOf(range.commonAncestorContainer);
  if (!within?.querySelector('[data-tex]') && !within?.closest('[data-tex]')) return null;
  const whole = range.cloneRange();
  const startIn = elementOf(whole.startContainer)?.closest('[data-tex]');
  const endIn = elementOf(whole.endContainer)?.closest('[data-tex]');
  if (startIn) whole.setStartBefore(startIn);
  if (endIn) whole.setEndAfter(endIn);
  const copy = document.createElement('div');
  copy.append(whole.cloneContents());
  for (const formula of copy.querySelectorAll<HTMLElement>('[data-tex]')) {
    const tex = formula.dataset.tex ?? '';
    formula.replaceWith(formula.dataset.display ? `$$${tex}$$` : `$${tex}$`);
  }
  // innerText keeps the breaks between paragraphs and items, and only an element on the page has it: the copy is put
  // there for the moment it is read, out of sight.
  copy.style.cssText = 'position:fixed;left:-10000px;top:0;width:40rem';
  document.body.append(copy);
  // biome-ignore lint/performance/useDomNodeTextContent: textContent runs paragraphs and items together
  const text = copy.innerText ?? copy.textContent ?? '';
  copy.remove();
  return text;
}

/** How long a selection made with no pointer down (a touch screen's handles, the keyboard) stays put before it is read. */
export const SELECTION_SETTLE_MS = 300;

/**
 * Reads text selected inside `root` in anything marked data-ask-source (a PDF page, a note block, the professor's
 * words, a message of the tutor's conversation) with its data-ask-page. The selection is read once the pointer or key
 * that made it is released, and, for a touch screen (a long press, then the handles), once it has stopped changing
 * with no pointer down. `onPick` gets null when what is selected is nothing of that. Typing in the tutor's box is not
 * picking.
 */
export function useTextPick(root: RefObject<HTMLElement | null>, onPick: (pick: TextPick | null) => void): void {
  const latest = useRef(onPick);
  latest.current = onPick;
  useEffect(() => {
    let pressing = false;
    let settle = 0;
    const read = () => {
      const selection = window.getSelection();
      const range = selection && selection.rangeCount > 0 ? selection.getRangeAt(0) : null;
      const text = ((range && readableText(range)) ?? selection?.toString() ?? '').trim();
      const start = range?.startContainer;
      const marked = (start instanceof Element ? start : start?.parentElement)?.closest<HTMLElement>(
        '[data-ask-source]',
      );
      if (!range || text === '' || !marked || !root.current?.contains(marked)) {
        latest.current(null);
        return;
      }
      latest.current({
        attachment: {
          kind: 'text',
          source: marked.dataset.askSource as ChatSource,
          page: Number(marked.dataset.askPage) || 0,
          text: text.slice(0, MAX_QUOTE),
        },
        range: range.cloneRange(),
      });
    };
    const onPress = () => {
      pressing = true;
    };
    const onRelease = (event: Event) => {
      if (event.type !== 'keyup') pressing = false;
      if ((event.target as Element | null)?.closest?.('.ask-button, .chat-composer')) return;
      window.setTimeout(read, 0);
    };
    const onSelectionChange = () => {
      window.clearTimeout(settle);
      if (!pressing) settle = window.setTimeout(read, SELECTION_SETTLE_MS);
    };
    document.addEventListener('pointerdown', onPress, true);
    document.addEventListener('pointerup', onRelease);
    document.addEventListener('pointercancel', onRelease);
    document.addEventListener('keyup', onRelease);
    document.addEventListener('selectionchange', onSelectionChange);
    return () => {
      window.clearTimeout(settle);
      document.removeEventListener('pointerdown', onPress, true);
      document.removeEventListener('pointerup', onRelease);
      document.removeEventListener('pointercancel', onRelease);
      document.removeEventListener('keyup', onRelease);
      document.removeEventListener('selectionchange', onSelectionChange);
    };
  }, [root]);
}
