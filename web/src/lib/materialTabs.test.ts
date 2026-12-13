import { describe, expect, it } from 'vitest';
import {
  closeTab,
  keepTabs,
  loadTabs,
  moveTab,
  type OpenTab,
  type OpenTabs,
  saveTabs,
  showTab,
  tabHref,
  tabKey,
} from './materialTabs.ts';

const m = (id: number, name = `m${id}`): OpenTab => ({ kind: 'material', id, name });
const p = (id: number, name = `p${id}`): OpenTab => ({ kind: 'past', id, name });
const tabs = (active: string, ...list: OpenTab[]): OpenTabs => ({ tabs: list, active });
const keys = (open: OpenTabs) => open.tabs.map(tabKey);

function memoryStore() {
  const items = new Map<string, string>();
  return {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => void items.set(key, value),
  };
}

describe('tab keys and addresses', () => {
  it('tells a material from a past exam of the same number', () => {
    expect(tabKey(m(5))).toBe('m5');
    expect(tabKey(p(5))).toBe('p5');
    expect(tabHref(m(5))).toBe('#/materials/5');
    expect(tabHref(p(5))).toBe('#/past/5');
  });
});

describe('showTab', () => {
  it('opens a tab not open yet at the end and shows it, a past exam among materials', () => {
    const open = showTab(tabs('m1', m(1), m(2)), p(1));
    expect(keys(open)).toEqual(['m1', 'm2', 'p1']);
    expect(open.active).toBe('p1');
  });

  it('shows an open tab in its place, its name brought up to date', () => {
    const open = showTab(tabs('m1', m(1), p(2), m(3)), p(2, '2023 기말 운영체제'));
    expect(keys(open)).toEqual(['m1', 'p2', 'm3']);
    expect(open.active).toBe('p2');
    expect(open.tabs[1]?.name).toBe('2023 기말 운영체제');
  });

  it('keeps the name it has while what it shows is still being read', () => {
    const before = tabs('m2', m(1), m(2));
    expect(showTab(before, m(2, ''))).toBe(before);
  });
});

describe('closeTab', () => {
  it('closing the tab on screen shows the one to its right, at the end the one to its left', () => {
    expect(closeTab(tabs('p2', m(1), p(2), m(3)), 'p2')).toEqual(tabs('m3', m(1), m(3)));
    expect(closeTab(tabs('m3', m(1), p(2), m(3)), 'm3')).toEqual(tabs('p2', m(1), p(2)));
  });

  it('closing the last tab leaves none on screen', () => {
    expect(closeTab(tabs('m5', m(5)), 'm5')).toEqual({ tabs: [], active: '' });
  });

  it('closing another tab keeps the one on screen', () => {
    expect(closeTab(tabs('m3', p(1), m(2), m(3)), 'p1')).toEqual(tabs('m3', m(2), m(3)));
  });
});

describe('moveTab', () => {
  it('puts a dragged tab where the tab it is dragged onto stands, whatever their kinds', () => {
    expect(keys(moveTab(tabs('m1', m(1), m(2), p(3), m(4)), 'm1', 'p3'))).toEqual(['m2', 'p3', 'm1', 'm4']);
    expect(keys(moveTab(tabs('m1', m(1), m(2), p(3), m(4)), 'm4', 'm2'))).toEqual(['m1', 'm4', 'm2', 'p3']);
  });
});

describe('keepTabs', () => {
  it('drops what is no longer in the course and renames the rest, keeping the one on screen', () => {
    const names = {
      material: new Map([
        [1, '1주차'],
        [3, 'm3'],
      ]),
      past: new Map([[4, '2024 중간 운영체제']]),
    };
    const open = keepTabs(tabs('m7', m(1), m(2), p(4), p(5), m(3), m(7)), names, 'm7');
    expect(open.tabs).toEqual([m(1, '1주차'), p(4, '2024 중간 운영체제'), m(3), m(7)]);
    expect(open.active).toBe('m7');
  });

  it('leaves the tabs of a kind not read yet as they are', () => {
    const before = tabs('p9', m(1), p(9, '기출'));
    const open = keepTabs(before, { material: new Map([[1, 'm1']]), past: null }, 'm1');
    expect(open).toBe(before);
  });
});

describe('loadTabs and saveTabs', () => {
  it('keeps the tabs of each course apart', () => {
    const store = memoryStore();
    saveTabs(1, tabs('p2', m(1), p(2)), store);
    saveTabs(4, tabs('m8', m(8)), store);
    expect(loadTabs(1, store)).toEqual(tabs('p2', m(1), p(2)));
    expect(loadTabs(4, store)).toEqual(tabs('m8', m(8)));
    expect(loadTabs(5, store)).toEqual({ tabs: [], active: '' });
  });

  it('reads tabs kept before past exams could be open as materials', () => {
    const store = memoryStore();
    store.setItem('mentora.lecture.tabs.1', '{"tabs":[{"id":2,"name":"a"},{"id":3,"name":"b"}],"active":3}');
    expect(loadTabs(1, store)).toEqual(tabs('m3', m(2, 'a'), m(3, 'b')));
  });

  it('reads past what it cannot use', () => {
    const store = memoryStore();
    store.setItem(
      'mentora.lecture.tabs.1',
      '{"tabs":[{"id":2,"name":"a"},{"id":2},{"kind":"past","id":2},{"kind":"video","id":4},{"id":-1},"x",{"id":3}],"active":"m9"}',
    );
    expect(loadTabs(1, store)).toEqual({ tabs: [m(2, 'a'), p(2, ''), m(3, '')], active: '' });
    store.setItem('mentora.lecture.tabs.1', 'not json');
    expect(loadTabs(1, store)).toEqual({ tabs: [], active: '' });
  });
});
