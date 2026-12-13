// What a past exam open as a tab keeps while another tab is on screen, and for the next visit: its sitting, the
// question on screen, the answers being written and where the original and the questions were scrolled. Kept per past
// exam in localStorage.

import type { PastRegion } from './model.ts';

type Store = Pick<Storage, 'getItem' | 'setItem'>;

export interface PastTabState {
  /** The sitting the tab answers in; 0 before one is started. */
  run: number;
  /** The question on screen, from 0; `done`: the sitting's summary is. */
  at: number;
  done: boolean;
  /** Answers being written, not yet sent, by question. */
  drafts: Record<number, string>;
  /** The original as last scrolled: the page at its pane's top and how far down it (0 to 1). */
  page: number;
  within: number;
  /** The questions' pane as last scrolled, in pixels. */
  solveTop: number;
}

export const NEW_TAB: PastTabState = { run: 0, at: 0, done: false, drafts: {}, page: 1, within: 0, solveTop: 0 };

/** Characters of the answers kept for one tab at most; an answer is at most 6000. */
const MOST_DRAFTED = 60_000;

const key = (examId: number) => `mentora.past.tab.${examId}`;

const count = (v: unknown, least: number): number =>
  typeof v === 'number' && Number.isFinite(v) && v >= least ? Math.floor(v) : least;

export function loadPastTab(examId: number, store: Store = localStorage): PastTabState {
  const kept = store.getItem(key(examId));
  if (kept === null) return NEW_TAB;
  try {
    const v = JSON.parse(kept) as Partial<Record<keyof PastTabState, unknown>>;
    const drafts: Record<number, string> = {};
    if (v.drafts && typeof v.drafts === 'object') {
      for (const [id, text] of Object.entries(v.drafts)) {
        if (/^[1-9]\d*$/.test(id) && typeof text === 'string' && text !== '') drafts[Number(id)] = text;
      }
    }
    const within = typeof v.within === 'number' && v.within >= 0 && v.within <= 1 ? v.within : 0;
    return {
      run: count(v.run, 0),
      at: count(v.at, 0),
      done: v.done === true,
      drafts,
      page: count(v.page, 1),
      within,
      solveTop: count(v.solveTop, 0),
    };
  } catch {
    return NEW_TAB;
  }
}

export function savePastTab(examId: number, state: PastTabState, store: Store = localStorage): void {
  // The longest answers go first when they would make the tab too large to keep.
  let drafts = state.drafts;
  let size = Object.values(drafts).reduce((n, d) => n + d.length, 0);
  if (size > MOST_DRAFTED) {
    const kept = Object.entries(drafts).sort((a, b) => a[1].length - b[1].length);
    drafts = {};
    size = 0;
    for (const [id, text] of kept) {
      if (size + text.length > MOST_DRAFTED) break;
      drafts[Number(id)] = text;
      size += text.length;
    }
  }
  try {
    store.setItem(key(examId), JSON.stringify({ ...state, drafts }));
  } catch {
    // Storage full or blocked: the tab is only not kept for the next visit.
  }
}

/** A tab's state with the answer being written to a question changed; an empty answer is forgotten. */
export function withDraft(state: PastTabState, questionId: number, value: string): PastTabState {
  const drafts = { ...state.drafts };
  if (value === '') delete drafts[questionId];
  else drafts[questionId] = value;
  return { ...state, drafts };
}

/**
 * Where the original goes for a question: the page of its first area and a little above the area's top, to scroll to.
 * Null for a question that has no area.
 */
export function followQuestion(regions: readonly PastRegion[]): { page: number; within: number } | null {
  const first = regions[0];
  if (!first) return null;
  return { page: first.page, within: Math.max(0, first.y - 0.03) };
}

/**
 * A text past exam cut into the pieces it is shown in, each its lines (from 1, inclusive): a piece ends at an empty
 * line outside a fenced code block, so a piece is whole Markdown and a question's lines can be found in it.
 */
export function textPieces(text: string): { from: number; to: number; markdown: string }[] {
  const lines = text.split('\n');
  const out: { from: number; to: number; markdown: string }[] = [];
  let start = -1;
  let fence = false;
  const close = (end: number) => {
    if (start >= 0) out.push({ from: start + 1, to: end, markdown: lines.slice(start, end).join('\n') });
    start = -1;
  };
  lines.forEach((line, i) => {
    if (/^\s*(```|~~~)/.test(line)) fence = !fence;
    if (line.trim() === '' && !fence) {
      close(i);
      return;
    }
    if (start < 0) start = i;
  });
  close(lines.length);
  return out;
}
