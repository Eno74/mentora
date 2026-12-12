import { describe, expect, it } from 'vitest';
import {
  blockForPage,
  blocksOfPage,
  initialLecture,
  type LectureAction,
  type LectureState,
  lectureReducer,
  pageLabel,
} from './lecture.ts';
import type { NoteBlock } from './model.ts';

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
      { type: 'note-scrolled', place: { block: 5, paragraph: 0 } },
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
      { type: 'note-scrolled', place: { block: 4, paragraph: 2 } },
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
      { type: 'note-scrolled', place: { block: 2, paragraph: 1 } },
      { type: 'switch', to: 'pdf' },
    );
    expect(state.page).toBe(4);
  });

  it('goes to the new page when the PDF moved away from the paragraph', () => {
    const state = run(
      false,
      { type: 'switch', to: 'note' },
      { type: 'note-scrolled', place: { block: 4, paragraph: 2 } },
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
    let state = run(true, { type: 'lead', view: 'note' }, { type: 'note-scrolled', place: { block: 2, paragraph: 0 } });
    expect(state.page).toBe(3);
    expect(state.scroll?.pane).toBe('pdf');
    const seq = state.scroll?.seq;
    state = lectureReducer(blocks, true, state, { type: 'note-scrolled', place: { block: 2, paragraph: 1 } });
    expect(state.page).toBe(3);
    expect(state.scroll?.seq).toBe(seq);
  });

  it('does not move the other side while it is not following', () => {
    const state = run(false, { type: 'pdf-scrolled', page: 6 });
    expect(state.place).toBeNull();
    expect(state.scroll).toBeNull();
  });
});

describe('opening where the lecture was left', () => {
  it('moves both sides to the kept page and paragraph, in the kept view', () => {
    const state = run(true, { type: 'restore', page: 5, place: { block: 4, paragraph: 2 }, view: 'note' });
    expect(state).toMatchObject({ view: 'note', page: 5, place: { block: 4, paragraph: 2 }, scroll: { pane: 'both' } });
  });

  it("falls back to the page's own paragraph when the kept one is not in the note any more", () => {
    expect(run(false, { type: 'restore', page: 4, place: { block: 9, paragraph: 0 }, view: 'pdf' }).place).toEqual({
      block: 2,
      paragraph: 0,
    });
    expect(run(false, { type: 'restore', page: 6, place: null, view: 'pdf' }).place).toEqual({ block: 5, paragraph: 0 });
  });
});
