import { describe, expect, it } from 'vitest';
import {
  blockAtLine,
  blockForPage,
  blocksOfPage,
  initialLecture,
  type LectureAction,
  type LectureState,
  lectureReducer,
  loadLook,
  moveOldSplit,
  openingView,
  pageLabel,
  readingLine,
  saveSplit,
  saveView,
} from './lecture.ts';
import type { NoteBlock } from './model.ts';
import { loadShare, SPLIT_RATIO_KEY, saveShare } from './resize.ts';

function memoryStore() {
  const kept = new Map<string, string>();
  return {
    kept,
    getItem: (key: string) => kept.get(key) ?? null,
    setItem: (key: string, value: string) => void kept.set(key, value),
    removeItem: (key: string) => void kept.delete(key),
  };
}

describe('the look kept for every lecture', () => {
  it('opens on the PDF side by side until something is kept', () => {
    expect(loadLook(memoryStore())).toEqual({ view: 'pdf', split: true });
  });

  it('keeps the side and side by side alike for every material', () => {
    const store = memoryStore();
    saveView('note', store);
    saveSplit(false, store);
    expect(loadLook(store)).toEqual({ view: 'note', split: false });
    expect(store.kept.size).toBe(2);
    saveSplit(true, store);
    saveView('pdf', store);
    expect(loadLook(store)).toEqual({ view: 'pdf', split: true });
  });

  it('reads what is not understood as the default', () => {
    const store = memoryStore();
    store.setItem('mentora.lecture.view', 'split');
    store.setItem('mentora.lecture.splitOn', 'yes');
    expect(loadLook(store)).toEqual({ view: 'pdf', split: true });
  });

  it('keeps the dragged share of the PDF when side by side is turned off and on', () => {
    const store = memoryStore();
    saveShare(SPLIT_RATIO_KEY, 0.375, store);
    saveSplit(false, store);
    expect(loadShare(SPLIT_RATIO_KEY, store)).toBe(0.375);
    saveSplit(true, store);
    expect(loadLook(store).split).toBe(true);
    expect(loadShare(SPLIT_RATIO_KEY, store)).toBe(0.375);
  });

  it('moves what the old shared key kept to its own key, by its form', () => {
    const off = memoryStore();
    off.setItem('mentora.lecture.split', '0');
    moveOldSplit(off);
    expect(loadLook(off).split).toBe(false);
    expect(loadShare(SPLIT_RATIO_KEY, off)).toBeNull();

    const share = memoryStore();
    share.setItem('mentora.lecture.split', '0.4123');
    moveOldSplit(share);
    expect(loadShare(SPLIT_RATIO_KEY, share)).toBe(0.4123);
    expect(loadLook(share).split).toBe(true);

    for (const store of [off, share]) expect(store.kept.has('mentora.lecture.split')).toBe(false);
  });

  it('never lets the old key replace what its own key already keeps', () => {
    const store = memoryStore();
    saveSplit(false, store);
    saveShare(SPLIT_RATIO_KEY, 0.3, store);
    store.setItem('mentora.lecture.split', '1');
    moveOldSplit(store);
    store.setItem('mentora.lecture.split', '0.6');
    moveOldSplit(store);
    expect(loadLook(store).split).toBe(false);
    expect(loadShare(SPLIT_RATIO_KEY, store)).toBe(0.3);
  });

  it('opens a material without a note on the PDF, keeping the note side for the next one', () => {
    const store = memoryStore();
    saveView('note', store);
    expect(openingView(loadLook(store), false)).toBe('pdf');
    expect(openingView(loadLook(store), true)).toBe('note');
    expect(loadLook(store).view).toBe('note');
  });

  it('starts the lecture on the kept side', () => {
    expect(initialLecture('note').view).toBe('note');
    expect(initialLecture().view).toBe('pdf');
  });
});

// Pages 1 (cover, skipped), 2, 3–4 in one block, 5 in two blocks, 6.
const blocks: NoteBlock[] = [
  { from: 1, to: 1, markdown: '', skipped: '표지' },
  { from: 2, to: 2, markdown: '# 2쪽' },
  { from: 3, to: 4, markdown: '# 3–4쪽\n\n첫 문단\n\n둘째 문단' },
  { from: 5, to: 5, markdown: '# 5쪽 앞' },
  { from: 5, to: 5, markdown: '# 5쪽 뒤\n\n문단 A\n\n문단 B' },
  { from: 6, to: 6, markdown: '# 6쪽' },
];

const run = (split: boolean, ...actions: LectureAction[]): LectureState =>
  actions.reduce((state, action) => lectureReducer(blocks, split, state, action), initialLecture());

describe('page ↔ block mapping', () => {
  it('finds the block of a page and the pages of a block', () => {
    expect(blockForPage(blocks, 1)).toBe(0);
    expect(blockForPage(blocks, 4)).toBe(2);
    expect(blockForPage(blocks, 5)).toBe(3);
    expect(blocksOfPage(blocks, 5)).toEqual([3, 4]);
    expect(blocksOfPage(blocks, 3)).toEqual([2]);
    expect(pageLabel({ from: 3, to: 4, markdown: '' })).toBe('3–4쪽');
    expect(pageLabel({ from: 6, to: 6, markdown: '' })).toBe('6쪽');
  });

  it('falls back to the nearest block before a page no block holds', () => {
    const gap: NoteBlock[] = [
      { from: 1, to: 2, markdown: 'a' },
      { from: 5, to: 5, markdown: 'b' },
    ];
    expect(blockForPage(gap, 3)).toBe(0);
    expect(blockForPage(gap, 9)).toBe(1);
    expect(blockForPage([], 3)).toBe(-1);
  });
});

describe('switching between the PDF and the note', () => {
  it('opens the note at the first paragraph of the PDF page', () => {
    const state = run(false, { type: 'pdf-scrolled', page: 5 }, { type: 'switch', to: 'note' });
    expect(state.view).toBe('note');
    expect(state.place).toEqual({ block: 3, paragraph: 0 });
    expect(state.scroll?.pane).toBe('note');
  });

  it('opens the PDF at the page of the paragraph being read', () => {
    const state = run(
      false,
      { type: 'switch', to: 'note' },
      { type: 'note-scrolled', place: { block: 5, paragraph: 0 }, reading: 5 },
      { type: 'switch', to: 'pdf' },
    );
    expect(state.view).toBe('pdf');
    expect(state.page).toBe(6);
    expect(state.scroll?.pane).toBe('pdf');
  });

  it('comes back to the very paragraph that was being read, not the first of its page', () => {
    const state = run(
      false,
      { type: 'pdf-scrolled', page: 5 },
      { type: 'switch', to: 'note' },
      { type: 'note-scrolled', place: { block: 4, paragraph: 2 }, reading: 4 },
      { type: 'switch', to: 'pdf' },
      { type: 'switch', to: 'note' },
    );
    expect(state.page).toBe(5);
    expect(state.place).toEqual({ block: 4, paragraph: 2 });
  });

  it('keeps the PDF on the page it was on when the paragraph spans several pages', () => {
    const state = run(
      false,
      { type: 'pdf-scrolled', page: 4 },
      { type: 'switch', to: 'note' },
      { type: 'note-scrolled', place: { block: 2, paragraph: 1 }, reading: 2 },
      { type: 'switch', to: 'pdf' },
    );
    expect(state.page).toBe(4);
  });

  it('goes to the new page when the PDF moved away from the paragraph', () => {
    const state = run(
      false,
      { type: 'switch', to: 'note' },
      { type: 'note-scrolled', place: { block: 4, paragraph: 2 }, reading: 4 },
      { type: 'switch', to: 'pdf' },
      { type: 'pdf-scrolled', page: 2 },
      { type: 'switch', to: 'note' },
    );
    expect(state.place).toEqual({ block: 1, paragraph: 0 });
  });

  it('opens the PDF at a page label pressed in the note', () => {
    const state = run(false, { type: 'switch', to: 'note' }, { type: 'open-page', page: 3 });
    expect(state).toMatchObject({ view: 'pdf', page: 3, scroll: { pane: 'pdf' } });
  });
});

describe('side by side', () => {
  it('moves the note along with the PDF while the PDF leads', () => {
    const state = run(true, { type: 'lead', view: 'pdf' }, { type: 'pdf-scrolled', page: 6 });
    expect(state.place).toEqual({ block: 5, paragraph: 0 });
    expect(state.scroll?.pane).toBe('note');
  });

  it('moves the PDF along with the note while the note leads, and only when the page changes', () => {
    let state = run(
      true,
      { type: 'lead', view: 'note' },
      { type: 'note-scrolled', place: { block: 2, paragraph: 0 }, reading: 2 },
    );
    expect(state.page).toBe(3);
    expect(state.scroll?.pane).toBe('pdf');
    const seq = state.scroll?.seq;
    state = lectureReducer(blocks, true, state, {
      type: 'note-scrolled',
      place: { block: 2, paragraph: 1 },
      reading: 2,
    });
    expect(state.page).toBe(3);
    expect(state.scroll?.seq).toBe(seq);
  });

  it('moves the PDF to the block on the reading line, not the one at the top of the note', () => {
    const state = run(
      true,
      { type: 'lead', view: 'note' },
      { type: 'note-scrolled', place: { block: 2, paragraph: 1 }, reading: 4 },
    );
    expect(state.place).toEqual({ block: 2, paragraph: 1 });
    expect(state.page).toBe(5);
    expect(state.scroll?.pane).toBe('pdf');
  });

  it('does not move the other side while it is not following', () => {
    const state = run(false, { type: 'pdf-scrolled', page: 6 }, { type: 'follow' });
    expect(state.place).toBeNull();
    expect(state.scroll).toBeNull();
  });

  it("takes the note along to a page opened, from its top, but not to one opened from the note's own label", () => {
    let state = run(true, { type: 'open-page', page: 4 });
    expect(state).toMatchObject({ view: 'pdf', page: 4, place: { block: 2, paragraph: 0 }, scroll: { pane: 'both' } });
    state = lectureReducer(blocks, true, state, { type: 'open-page', page: 6, inNote: true });
    expect(state).toMatchObject({ page: 6, place: { block: 2, paragraph: 0 }, scroll: { pane: 'pdf' } });
  });

  it("brings a note read in after the PDF went to a page to that page's part, once", () => {
    // The address's page is opened as the material is read; its note comes after.
    let state = lectureReducer([], true, initialLecture(), { type: 'open-page', page: 5 });
    expect(state.place).toBeNull();
    state = lectureReducer(blocks, true, state, { type: 'follow' });
    expect(state).toMatchObject({ page: 5, place: { block: 3, paragraph: 0 }, scroll: { pane: 'note' } });
    expect(lectureReducer(blocks, true, state, { type: 'follow' })).toBe(state);
  });

  it('keeps the paragraph read on the PDF page, and the note where the reader moved it', () => {
    const reading = run(
      true,
      { type: 'pdf-scrolled', page: 5 },
      { type: 'note-scrolled', place: { block: 4, paragraph: 2 }, reading: 4 },
    );
    expect(lectureReducer(blocks, true, reading, { type: 'follow' })).toBe(reading);
    // The note leads: its top paragraph is in block 2, the PDF at the page of block 4 on its reading line.
    const leading = run(
      true,
      { type: 'lead', view: 'note' },
      { type: 'note-scrolled', place: { block: 2, paragraph: 1 }, reading: 4 },
    );
    expect(leading.page).toBe(5);
    expect(lectureReducer(blocks, true, leading, { type: 'follow' })).toBe(leading);
  });
});

describe('the block being read in the note', () => {
  const height = 400;
  /** The block read at `scrollTop`, for blocks starting at `tops` in a note `scrollHeight` long. */
  const read = (tops: number[], scrollHeight: number, scrollTop: number) =>
    blockAtLine(tops, readingLine(scrollTop, height, scrollHeight));
  /** Every block read while the note is scrolled from its top to its bottom a pixel at a time, in order. */
  const sweep = (tops: number[], scrollHeight: number) => {
    const seen: number[] = [];
    for (let top = 0; top <= Math.max(0, scrollHeight - height); top++) {
      const block = read(tops, scrollHeight, top);
      if (seen.at(-1) !== block) seen.push(block);
    }
    return seen;
  };

  it('takes the block a fifth of the way down the pane, away from the ends', () => {
    const tops = [0, 500, 1000, 1500, 2000];
    expect(read(tops, 2500, 1000)).toBe(2);
    // Block 3 is on screen below the line, but block 2 still holds the line.
    expect(read(tops, 2500, 1250)).toBe(2);
    // The line is 80px (a fifth of 400) below the top: block 3 takes it as its top reaches the line.
    expect(read(tops, 2500, 1419)).toBe(2);
    expect(read(tops, 2500, 1420)).toBe(3);
  });

  it('reads the first block at the top even when it is shorter than the pane', () => {
    const tops = [0, 100, 200, 300, 1000];
    expect(read(tops, 2000, 0)).toBe(0);
    expect(sweep(tops, 2000)).toEqual([0, 1, 2, 3, 4]);
  });

  it('reads the last block at the bottom even when it is shorter than the pane', () => {
    const tops = [0, 1000, 1900, 1950];
    expect(read(tops, 2000, 1400)).toBe(1);
    expect(read(tops, 2000, 1600)).toBe(3);
    // A browser stops a fraction of a pixel short of the end.
    expect(read(tops, 2000, 1599.6)).toBe(3);
    expect(sweep(tops, 2000)).toEqual([0, 1, 2, 3]);
  });

  it('passes every block when the whole note is about as long as the pane', () => {
    expect(sweep([0, 150, 300, 450], 500)).toEqual([0, 1, 2, 3]);
    expect(read([0, 100, 200], 300, 0)).toBe(0);
  });
});

describe('opening where the lecture was left', () => {
  it('moves both sides to the kept page and paragraph, in the kept view', () => {
    const state = run(true, { type: 'restore', page: 5, within: 0.4, place: { block: 4, paragraph: 2 }, view: 'note' });
    expect(state).toMatchObject({
      view: 'note',
      page: 5,
      place: { block: 4, paragraph: 2 },
      scroll: { pane: 'both', within: 0.4 },
    });
  });

  it("falls back to the page's own paragraph when the kept one is not in the note any more", () => {
    const at = (page: number, place: { block: number; paragraph: number } | null) =>
      run(false, { type: 'restore', page, within: 0, place, view: 'pdf' }).place;
    expect(at(4, { block: 9, paragraph: 0 })).toEqual({ block: 2, paragraph: 0 });
    expect(at(6, null)).toEqual({ block: 5, paragraph: 0 });
  });

  it("opens the note at the PDF's page while the PDF leads side by side", () => {
    const at = (place: { block: number; paragraph: number }) =>
      run(true, { type: 'restore', page: 5, within: 0, place, view: 'pdf' }).place;
    // Kept while the note was left at its top with the PDF further on.
    expect(at({ block: 0, paragraph: 0 })).toEqual({ block: 3, paragraph: 0 });
    expect(at({ block: 4, paragraph: 2 })).toEqual({ block: 4, paragraph: 2 });
  });
});

describe('a note of a story and pages', () => {
  // The story at page 1, then pages 1 (cover), 2–3 and 4 one block each, and the page to review at page 4.
  const story: NoteBlock[] = [
    { from: 1, to: 1, markdown: '### 이 강의의 흐름', tag: 'story' },
    { from: 1, to: 1, markdown: '### 표지', tag: 'meta' },
    { from: 2, to: 2, markdown: '### 2쪽', tag: 'core' },
    { from: 3, to: 3, markdown: '### 3쪽', tag: 'support' },
    { from: 4, to: 4, markdown: '### 4쪽', tag: 'core' },
    { from: 4, to: 4, markdown: '### 시험 직전 한 장', tag: 'closing' },
  ];
  const press = (split: boolean, view: 'pdf' | 'note', page: number) =>
    lectureReducer(story, split, { ...initialLecture(view), page: 2 }, { type: 'open-part', page });

  it('opens a step of the story at its first page’s own block, not the story or the page to review', () => {
    expect(press(false, 'note', 1)).toMatchObject({
      view: 'note',
      page: 1,
      place: { block: 1, paragraph: 0 },
      scroll: { pane: 'note' },
    });
    expect(press(false, 'note', 4)).toMatchObject({ page: 4, place: { block: 4, paragraph: 0 } });
  });

  it('moves both sides side by side and keeps the side that leads', () => {
    expect(press(true, 'pdf', 3)).toMatchObject({
      view: 'pdf',
      page: 3,
      place: { block: 3, paragraph: 0 },
      scroll: { pane: 'both' },
    });
    expect(press(true, 'note', 3)).toMatchObject({ view: 'note', page: 3, scroll: { pane: 'both' } });
  });

  it('still opens the note at the story for the first page', () => {
    expect(blockForPage(story, 1)).toBe(0);
  });
});
