import { describe, expect, it } from 'vitest';
import { closeTab, keepTabs, loadTabs, moveTab, type OpenTabs, saveTabs, showTab } from './materialTabs.ts';

const tabs = (active: number, ...ids: number[]): OpenTabs => ({
  tabs: ids.map((id) => ({ id, name: `m${id}` })),
  active,
});
const ids = (open: OpenTabs) => open.tabs.map((t) => t.id);

function memoryStore() {
  const items = new Map<string, string>();
  return {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => void items.set(key, value),
  };
}

describe('showTab', () => {
  it('opens a material not open yet at the end and shows it', () => {
    const open = showTab(tabs(1, 1, 2), 9, 'm9');
    expect(ids(open)).toEqual([1, 2, 9]);
    expect(open.active).toBe(9);
  });

  it('shows an open material in its place, its name brought up to date', () => {
    const open = showTab(tabs(1, 1, 2, 3), 2, '새 이름');
    expect(ids(open)).toEqual([1, 2, 3]);
    expect(open.active).toBe(2);
    expect(open.tabs[1]?.name).toBe('새 이름');
  });

  it('keeps the name it has while the material is still being read', () => {
    const before = tabs(2, 1, 2);
    expect(showTab(before, 2, '')).toBe(before);
  });
});

describe('closeTab', () => {
  it('closing the tab on screen shows the one to its right, at the end the one to its left', () => {
    expect(closeTab(tabs(2, 1, 2, 3), 2)).toEqual(tabs(3, 1, 3));
    expect(closeTab(tabs(3, 1, 2, 3), 3)).toEqual(tabs(2, 1, 2));
  });

  it('closing the last tab leaves none on screen', () => {
    expect(closeTab(tabs(5, 5), 5)).toEqual({ tabs: [], active: 0 });
  });

  it('closing another tab keeps the one on screen', () => {
    expect(closeTab(tabs(3, 1, 2, 3), 1)).toEqual(tabs(3, 2, 3));
  });
});

describe('moveTab', () => {
  it('puts a dragged tab where the tab it is dragged onto stands', () => {
    expect(ids(moveTab(tabs(1, 1, 2, 3, 4), 1, 3))).toEqual([2, 3, 1, 4]);
    expect(ids(moveTab(tabs(1, 1, 2, 3, 4), 4, 2))).toEqual([1, 4, 2, 3]);
  });
});

describe('keepTabs', () => {
  it('drops materials no longer in the course and renames the rest, keeping the one on screen', () => {
    const names = new Map([
      [1, '1주차'],
      [3, 'm3'],
    ]);
    const open = keepTabs(tabs(7, 1, 2, 3, 7), names, 7);
    expect(open.tabs).toEqual([
      { id: 1, name: '1주차' },
      { id: 3, name: 'm3' },
      { id: 7, name: 'm7' },
    ]);
    expect(open.active).toBe(7);
  });

  it('leaves the tabs as they are when nothing changed', () => {
    const before = tabs(1, 1, 2);
    expect(
      keepTabs(
        before,
        new Map([
          [1, 'm1'],
          [2, 'm2'],
        ]),
        1,
      ),
    ).toBe(before);
  });
});

describe('loadTabs and saveTabs', () => {
  it('keeps the tabs of each course apart', () => {
    const store = memoryStore();
    saveTabs(1, tabs(2, 1, 2), store);
    saveTabs(4, tabs(8, 8), store);
    expect(loadTabs(1, store)).toEqual(tabs(2, 1, 2));
    expect(loadTabs(4, store)).toEqual(tabs(8, 8));
    expect(loadTabs(5, store)).toEqual({ tabs: [], active: 0 });
  });

  it('reads past what it cannot use', () => {
    const store = memoryStore();
    store.setItem(
      'mentora.lecture.tabs.1',
      '{"tabs":[{"id":2,"name":"a"},{"id":2},{"id":-1},"x",{"id":3}],"active":9}',
    );
    expect(loadTabs(1, store)).toEqual({
      tabs: [
        { id: 2, name: 'a' },
        { id: 3, name: '' },
      ],
      active: 0,
    });
    store.setItem('mentora.lecture.tabs.1', 'not json');
    expect(loadTabs(1, store)).toEqual({ tabs: [], active: 0 });
  });
});
