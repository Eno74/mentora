// Where the lecture screen is, in the original PDF and in its note, and how a switch between the two keeps the place.
//
// The common position is the page of the original: every block of a note knows the pages it was written from. A place
// in the note is finer than a page (a page can have several paragraphs), so switching back to the note returns to the
// very paragraph that was being read, as long as the PDF is still on a page of that paragraph's block.
import type { NoteBlock } from './model.ts';

/** A paragraph of a note: the index of its block and of the paragraph within the block. */
export interface NotePlace {
  block: number;
  paragraph: number;
}

/** The block that holds `page`: the first whose pages include it, else the last one before it. -1 without blocks. */
export function blockForPage(blocks: readonly NoteBlock[], page: number): number {
  const exact = blocks.findIndex((b) => b.from <= page && page <= b.to);
  if (exact >= 0) return exact;
  let before = -1;
  blocks.forEach((b, i) => {
    if (b.to < page) before = i;
  });
  return before >= 0 ? before : blocks.length > 0 ? 0 : -1;
}

/** The pages of the original a block holds, for its label ("5쪽", "5–7쪽"). */
export function pageLabel(block: NoteBlock): string {
  return block.from === block.to ? `${block.from}쪽` : `${block.from}–${block.to}쪽`;
}

/** Every block that holds `page`, for showing which part of the note belongs to the PDF page on screen. */
export function blocksOfPage(blocks: readonly NoteBlock[], page: number): number[] {
  return blocks.flatMap((b, i) => (b.from <= page && page <= b.to ? [i] : []));
}

export type View = 'pdf' | 'note';

export interface LectureState {
  /** The tab shown on a narrow screen; on a wide screen, the side that leads (the other follows it). */
  view: View;
  /** The PDF page on screen, from 1. */
  page: number;
  /** The paragraph of the note on screen, or null before the note has been looked at. */
  place: NotePlace | null;
  /** Set when a side has to move to the state's position: the PDF to `page`, the note to `place`; 'both' moves both. */
  scroll: { pane: View | 'both'; seq: number } | null;
}

/** Whether the state asks `pane` to move to its position. */
export function scrollsPane(state: LectureState, pane: View): boolean {
  return state.scroll?.pane === pane || state.scroll?.pane === 'both';
}

export type LectureAction =
  /** The PDF was scrolled to a page by the reader. */
  | { type: 'pdf-scrolled'; page: number }
  /** The note was scrolled to a paragraph by the reader. */
  | { type: 'note-scrolled'; place: NotePlace }
  /** The other tab, at the same place (the shortcut, or a tab button). */
  | { type: 'switch'; to: View }
  /** A page label in the note was pressed: show that page of the PDF. */
  | { type: 'open-page'; page: number }
  /** Wide screen: the reader started using one side; the other side follows it from now on. */
  | { type: 'lead'; view: View }
  /** The lecture opens where it was left: a page, a paragraph of the note (null: the page's own), and the view. */
  | { type: 'restore'; page: number; place: NotePlace | null; view: View };

export function initialLecture(): LectureState {
  return { view: 'pdf', page: 1, place: null, scroll: null };
}

/** The note paragraph for a PDF page: the one last read if it is still on that page, else the page's first. */
export function placeForPage(blocks: readonly NoteBlock[], page: number, last: NotePlace | null): NotePlace | null {
  const lastBlock = last ? blocks[last.block] : undefined;
  if (last && lastBlock && lastBlock.from <= page && page <= lastBlock.to) return last;
  const block = blockForPage(blocks, page);
  return block < 0 ? null : { block, paragraph: 0 };
}

/** The PDF page of a note paragraph: `current` when its block holds that page, else the block's first page. */
export function pageForPlace(blocks: readonly NoteBlock[], place: NotePlace | null, current: number): number {
  const block = place ? blocks[place.block] : undefined;
  if (!block || (block.from <= current && current <= block.to)) return current;
  return block.from;
}

/**
 * The screen's position after an action. `split` says that both sides are on screen, so whichever side the reader
 * uses leads and the other one follows.
 */
export function lectureReducer(
  blocks: readonly NoteBlock[],
  split: boolean,
  state: LectureState,
  action: LectureAction,
): LectureState {
  const seq = (state.scroll?.seq ?? 0) + 1;
  switch (action.type) {
    case 'pdf-scrolled': {
      if (action.page === state.page) return state;
      const next = { ...state, page: action.page };
      if (split && state.view === 'pdf') {
        const place = placeForPage(blocks, action.page, state.place);
        return { ...next, place, scroll: { pane: 'note', seq } };
      }
      return next;
    }
    case 'note-scrolled': {
      if (state.place?.block === action.place.block && state.place.paragraph === action.place.paragraph) return state;
      const next = { ...state, place: action.place };
      if (split && state.view === 'note') {
        const page = pageForPlace(blocks, action.place, state.page);
        if (page !== state.page) return { ...next, page, scroll: { pane: 'pdf', seq } };
      }
      return next;
    }
    case 'switch': {
      if (action.to === 'note') {
        return {
          ...state,
          view: 'note',
          place: placeForPage(blocks, state.page, state.place),
          scroll: { pane: 'note', seq },
        };
      }
      return {
        ...state,
        view: 'pdf',
        page: pageForPlace(blocks, state.place, state.page),
        scroll: { pane: 'pdf', seq },
      };
    }
    case 'open-page':
      return { ...state, view: 'pdf', page: action.page, scroll: { pane: 'pdf', seq } };
    case 'lead':
      return action.view === state.view ? state : { ...state, view: action.view };
    case 'restore': {
      const kept = action.place && blocks[action.place.block] ? action.place : null;
      return {
        view: action.view,
        page: action.page,
        place: kept ?? placeForPage(blocks, action.page, null),
        scroll: { pane: 'both', seq },
      };
    }
  }
}
