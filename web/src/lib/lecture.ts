// Where the lecture screen is, in the original PDF and in its note, and how a switch between the two keeps the place.
//
// The common position is the page of the original: every block of a note knows the pages it was written from. A place
// in the note is finer than a page (a page can have several paragraphs), so switching back to the note returns to the
// very paragraph that was being read, as long as the PDF is still on a page of that paragraph's block.
import type { NoteBlock } from './model.ts';
import { SPLIT_RATIO_KEY } from './resize.ts';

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

/**
 * The block of the note that is about `page` itself: in a note of a story and pages the page's own block, not the
 * story or the last page to review that share its page; else blockForPage.
 */
export function pageBlockFor(blocks: readonly NoteBlock[], page: number): number {
  const own = blocks.findIndex((b) => b.from <= page && page <= b.to && b.tag !== 'story' && b.tag !== 'closing');
  return own >= 0 ? own : blockForPage(blocks, page);
}

/** The pages of the original a block holds, for its label ("5쪽", "5–7쪽"). */
export function pageLabel(block: NoteBlock): string {
  return block.from === block.to ? `${block.from}쪽` : `${block.from}–${block.to}쪽`;
}

/**
 * How far down the note pane, as a fraction of its height, the line is that says which block is being read while the
 * note leads side by side (the PDF shows that block's page): a fifth of the way down, where the eye reads.
 */
export const NOTE_READ_LINE = 0.2;

/**
 * Where the reading line of a scrolling pane is, in the pane's scroll coordinates: `at` of the pane's height below its
 * top, except that it slides up to the very top of the content as the pane is scrolled to its top and down to the very
 * bottom as it is scrolled to its bottom. So the first and the last blocks are read too, even when they are shorter
 * than the part of the pane above or below the line, and every block between is passed by the line once.
 */
export function readingLine(scrollTop: number, height: number, scrollHeight: number, at = NOTE_READ_LINE): number {
  const end = Math.max(0, scrollHeight - height);
  // Browsers stop a fraction of a pixel short of the end.
  const top = end - scrollTop < 1 ? end : Math.max(0, scrollTop);
  const ramp = Math.min(height, end);
  if (ramp === 0) return top;
  const head = at * ramp;
  const tail = (1 - at) * ramp;
  if (top < head) return top + (top / head) * at * height;
  if (top > end - tail) return top + height - ((end - top) / tail) * (1 - at) * height;
  return top + at * height;
}

/** The block under `line`: the last whose top (in the same coordinates, in order) is on or above it; 0 for none. */
export function blockAtLine(tops: readonly number[], line: number): number {
  let block = 0;
  tops.forEach((top, i) => {
    if (top <= line) block = i;
  });
  return block;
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
  /**
   * Set when a side has to move to the state's position: the PDF to `page` (`within` of the way down it, 0 to 1, where
   * the lecture was left; else its top), the note to `place`; 'both' moves both.
   */
  scroll: { pane: View | 'both'; seq: number; within?: number } | null;
}

/** Whether the state asks `pane` to move to its position. */
export function scrollsPane(state: LectureState, pane: View): boolean {
  return state.scroll?.pane === pane || state.scroll?.pane === 'both';
}

export type LectureAction =
  /** The PDF was scrolled to a page by the reader. */
  | { type: 'pdf-scrolled'; page: number }
  /**
   * The note was scrolled by the reader: `place` is the paragraph at its top (kept, and kept at the top as the note
   * reflows), `reading` the block on its reading line (the one the PDF follows).
   */
  | { type: 'note-scrolled'; place: NotePlace; reading: number }
  /** The other tab, at the same place (the shortcut, or a tab button). */
  | { type: 'switch'; to: View }
  /**
   * A page was opened (the address, the page buttons, the page list, a source in the tutor's answer): show it in the
   * PDF, and side by side the note goes along to the page's part. `inNote`: the page label of a note block was pressed,
   * and the note stays where the reader is.
   */
  | { type: 'open-page'; page: number; inNote?: boolean }
  /**
   * A part of the note was asked for by its first page (a step of the lecture's story): the note goes to that page's own
   * block, and side by side the PDF to the page. The view stays.
   */
  | { type: 'open-part'; page: number }
  /** Wide screen: the reader started using one side; the other side follows it from now on. */
  | { type: 'lead'; view: View }
  /**
   * Side by side, the note may not be at the PDF's page although the PDF leads: it was just read in or written further
   * (it follows the PDF only as that is scrolled or a page is opened), or the sides just came side by side. The note
   * goes to the part of the PDF's page, unless it is there already. While the note leads it stays where the reader
   * moved it.
   */
  | { type: 'follow' }
  /**
   * The lecture opens where it was left: a page and how far down it, a paragraph of the note (null: the page's own),
   * and the view.
   */
  | { type: 'restore'; page: number; within: number; place: NotePlace | null; view: View };

export function initialLecture(view: View = 'pdf'): LectureState {
  return { view, page: 1, place: null, scroll: null };
}

/**
 * How the reader likes lectures shown, for every material alike and kept in the browser: the side on screen (as tabs;
 * the side that leads side by side) and whether the sides are wanted side by side. A screen too narrow for that, or a
 * material without a note, only shows otherwise; what is kept stays.
 */
export interface LectureLook {
  view: View;
  split: boolean;
}

type Store = Pick<Storage, 'getItem' | 'setItem'>;

const VIEW_KEY = 'mentora.lecture.view';
const SPLIT_KEY = 'mentora.lecture.splitOn';
/** Where both whether the sides are side by side ('0' or '1') and the PDF's share of them (resize.ts) were kept, the
 * one written last replacing the other. */
const OLD_SPLIT_KEY = 'mentora.lecture.split';

/**
 * Moves what was kept under the old shared key to the key of its own, by its form: '0' or '1' is side by side off or
 * on, a share is the PDF's share (kept only while side by side was on, which it still is by default). A key of its
 * own that is already kept is not replaced. Run once before either is read.
 */
export function moveOldSplit(store: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'> = localStorage): void {
  const old = store.getItem(OLD_SPLIT_KEY);
  if (old === null) return;
  store.removeItem(OLD_SPLIT_KEY);
  const key = old === '0' || old === '1' ? SPLIT_KEY : Number(old) > 0 && Number(old) < 1 ? SPLIT_RATIO_KEY : null;
  if (key !== null && store.getItem(key) === null) store.setItem(key, old);
}

/** The kept look: the PDF, side by side, for whatever is not kept (or not understood). */
export function loadLook(store: Store = localStorage): LectureLook {
  return { view: store.getItem(VIEW_KEY) === 'note' ? 'note' : 'pdf', split: store.getItem(SPLIT_KEY) !== '0' };
}

export function saveView(view: View, store: Store = localStorage): void {
  store.setItem(VIEW_KEY, view);
}

export function saveSplit(split: boolean, store: Store = localStorage): void {
  store.setItem(SPLIT_KEY, split ? '1' : '0');
}

/** The side a material opens on: the kept one, except the PDF for a material without a note. */
export function openingView(look: LectureLook, hasNote: boolean): View {
  return hasNote ? look.view : 'pdf';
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
      const same = state.place?.block === action.place.block && state.place.paragraph === action.place.paragraph;
      const next = same ? state : { ...state, place: action.place };
      if (split && state.view === 'note') {
        const page = pageForPlace(blocks, { block: action.reading, paragraph: 0 }, state.page);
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
    case 'open-page': {
      const next: LectureState = { ...state, view: 'pdf', page: action.page };
      if (!split || action.inNote) return { ...next, scroll: { pane: 'pdf', seq } };
      return { ...next, place: placeForPage(blocks, action.page, state.place), scroll: { pane: 'both', seq } };
    }
    case 'open-part': {
      const block = pageBlockFor(blocks, action.page);
      if (block < 0) return state;
      return {
        ...state,
        page: action.page,
        place: { block, paragraph: 0 },
        scroll: { pane: split ? 'both' : 'note', seq },
      };
    }
    case 'follow': {
      if (!split || state.view !== 'pdf') return state;
      const place = placeForPage(blocks, state.page, state.place);
      if (!place || (place.block === state.place?.block && place.paragraph === state.place.paragraph)) return state;
      return { ...state, place, scroll: { pane: 'note', seq } };
    }
    case 'lead':
      return action.view === state.view ? state : { ...state, view: action.view };
    case 'restore': {
      const kept = action.place && blocks[action.place.block] ? action.place : null;
      // While the PDF leads side by side, the note opens at the PDF's page: a paragraph kept off it gives way.
      const place =
        split && action.view === 'pdf'
          ? placeForPage(blocks, action.page, kept)
          : (kept ?? placeForPage(blocks, action.page, null));
      return { view: action.view, page: action.page, place, scroll: { pane: 'both', seq, within: action.within } };
    }
  }
}
