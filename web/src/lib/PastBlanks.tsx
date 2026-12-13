import type { ReactNode } from 'react';
import { MARK } from './pastMarks.ts';

/**
 * Code of a past exam question with its blanks out of the way of the highlighter: each becomes one character of the
 * private use area, which no highlighter splits or colours, and comes back as a box (blankBoxes).
 */
export function codeWithBlanks(code: string): { code: string; blanks: string[] } {
  const blanks: string[] = [];
  const kept = code.replace(MARK, (mark, label: string) => {
    if (blanks.length >= 256) return mark;
    blanks.push(label.trim());
    return String.fromCharCode(0xe000 + blanks.length - 1);
  });
  return { code: kept, blanks };
}

/** Text of code with the blanks codeWithBlanks kept out, as boxes again. */
export function blankBoxes(text: string, blanks: string[]): ReactNode[] {
  return text.split(/([\ue000-\ue0ff])/).map((part, i) =>
    i % 2 === 1 ? (
      // biome-ignore lint/suspicious/noArrayIndexKey: the pieces of one text, which never reorder
      <span key={i} className="past-blank">
        {blanks[part.charCodeAt(0) - 0xe000] || '\u00a0'}
      </span>
    ) : (
      part
    ),
  );
}
