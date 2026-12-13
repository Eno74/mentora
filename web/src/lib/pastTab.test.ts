import { describe, expect, it } from 'vitest';
import { followQuestion, loadPastTab, NEW_TAB, savePastTab, textPieces, withDraft } from './pastTab.ts';

function memoryStore() {
  const items = new Map<string, string>();
  return {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => void items.set(key, value),
  };
}

describe('a past exam tab’s state', () => {
  it('is kept per past exam and read back as it was', () => {
    const store = memoryStore();
    const state = { run: 21, at: 9, done: false, drafts: { 7: 'm[v[i]]++;' }, page: 7, within: 0.12, solveTop: 300 };
    savePastTab(5, state, store);
    expect(loadPastTab(5, store)).toEqual(state);
    expect(loadPastTab(6, store)).toEqual(NEW_TAB);
  });

  it('reads past what it cannot use', () => {
    const store = memoryStore();
    store.setItem(
      'mentora.past.tab.5',
      '{"run":-3,"at":"x","done":1,"drafts":{"7":"a","x":"b","8":3,"9":""},"page":0,"within":2,"solveTop":-1}',
    );
    expect(loadPastTab(5, store)).toEqual({ ...NEW_TAB, drafts: { 7: 'a' } });
    store.setItem('mentora.past.tab.5', 'not json');
    expect(loadPastTab(5, store)).toEqual(NEW_TAB);
  });

  it('keeps the shortest answers being written when all of them would be too many to keep', () => {
    const store = memoryStore();
    savePastTab(5, { ...NEW_TAB, drafts: { 1: 'x'.repeat(50_000), 2: 'y'.repeat(20_000), 3: 'short' } }, store);
    expect(Object.keys(loadPastTab(5, store).drafts)).toEqual(['2', '3']);
  });

  it('forgets an answer emptied', () => {
    const state = withDraft(withDraft(NEW_TAB, 3, 'fork'), 4, 'exec');
    expect(withDraft(state, 3, '').drafts).toEqual({ 4: 'exec' });
  });
});

describe('followQuestion', () => {
  it('goes to the page of the question’s first area, a little above it', () => {
    expect(followQuestion([{ page: 7, x: 0.1, y: 0.2, w: 0.5, h: 0.3 }])).toEqual({ page: 7, within: 0.2 - 0.03 });
    expect(followQuestion([{ page: 2, x: 0, y: 0.01, w: 1, h: 1 }])).toEqual({ page: 2, within: 0 });
    expect(followQuestion([])).toBeNull();
  });
});

describe('textPieces', () => {
  it('cuts a text at empty lines, but not inside a fenced code block, keeping each piece’s lines', () => {
    const text = '# 2024 중간\n\n1. 출력은?\n\n```cpp\nint x = 3;\n\ncout << x;\n```\n\n2. 차이를 쓰시오.';
    expect(textPieces(text)).toEqual([
      { from: 1, to: 1, markdown: '# 2024 중간' },
      { from: 3, to: 3, markdown: '1. 출력은?' },
      { from: 5, to: 9, markdown: '```cpp\nint x = 3;\n\ncout << x;\n```' },
      { from: 11, to: 11, markdown: '2. 차이를 쓰시오.' },
    ]);
  });
});
