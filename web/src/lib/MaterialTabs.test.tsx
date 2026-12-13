// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest';
import { loadTabs, saveTabs } from './materialTabs.ts';
import { MaterialTabs } from './MaterialTabs.tsx';
import type { CourseHomeDetail, Material } from './model.ts';

beforeAll(() => {
  // jsdom draws no modal dialogs; showing one only opens it.
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    this.open = true;
  };
  // jsdom lays nothing out.
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

beforeEach(() => {
  localStorage.clear();
  window.location.hash = '';
});

afterEach(cleanup);

const material = (id: number, name: string, category: Material['category'] = 'lecture') =>
  ({ id, name, category, kind: 'pdf', pages: 3 }) as Material;

const course = {
  id: 4,
  name: '운영체제',
  material_list: [
    material(1, '1주차 운영체제 소개.pdf'),
    material(2, '2주차 프로세스.pdf'),
    material(3, '2주차 스레드.pdf'),
    material(5, '강의계획서.pdf', 'syllabus'),
    material(6, '1주차 녹취.m4a', 'transcript'),
  ],
  weeks: [
    { week: 1, date: '', topic: '소개', question: '', material_ids: [1, 6] },
    { week: 2, date: '', topic: '', question: '', material_ids: [2, 3] },
  ],
} as unknown as CourseHomeDetail;

const tabNames = () =>
  within(screen.getByRole('navigation', { name: '열린 자료' }))
    .getAllByRole('link')
    .map((a) => a.textContent);

describe('MaterialTabs', () => {
  it('shows the course’s open tabs with the material on screen added at the end, and remembers them', () => {
    saveTabs(4, { tabs: [{ id: 2, name: '2주차 프로세스.pdf' }], active: 2 });
    saveTabs(9, { tabs: [{ id: 30, name: '다른 과목 자료' }], active: 30 });
    render(<MaterialTabs courseId={4} current={1} currentName="1주차 운영체제 소개.pdf" course={course} />);
    expect(tabNames()).toEqual(['2주차 프로세스.pdf', '1주차 운영체제 소개.pdf']);
    expect(screen.getByRole('link', { current: 'page' }).getAttribute('href')).toBe('#/materials/1');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('1주차 운영체제 소개.pdf');
    expect(loadTabs(4)).toEqual({
      tabs: [
        { id: 2, name: '2주차 프로세스.pdf' },
        { id: 1, name: '1주차 운영체제 소개.pdf' },
      ],
      active: 1,
    });
  });

  it('drops a tab whose material left the course once the course is read', () => {
    saveTabs(4, { tabs: [{ id: 77, name: '지운 자료' }], active: 77 });
    const { rerender } = render(
      <MaterialTabs courseId={4} current={2} currentName="2주차 프로세스.pdf" course={null} />,
    );
    expect(tabNames()).toEqual(['지운 자료', '2주차 프로세스.pdf']);
    rerender(<MaterialTabs courseId={4} current={2} currentName="2주차 프로세스.pdf" course={course} />);
    expect(tabNames()).toEqual(['2주차 프로세스.pdf']);
    expect(loadTabs(4).tabs.map((t) => t.id)).toEqual([2]);
  });

  it('+ lists the course’s materials by week, narrows them by name, and opens the one picked as a new tab', () => {
    render(<MaterialTabs courseId={4} current={1} currentName="1주차 운영체제 소개.pdf" course={course} />);
    fireEvent.click(screen.getByRole('button', { name: '자료 열기' }));
    const dialog = screen.getByRole('dialog', { name: '자료 열기' });
    expect(
      within(dialog)
        .getAllByRole('heading', { level: 3 })
        .map((h) => h.textContent),
    ).toEqual(['1주차 · 소개', '2주차', '그 밖의 자료']);
    // Class transcripts are not lectures to open.
    expect(within(dialog).queryByText('1주차 녹취.m4a')).toBeNull();
    expect(within(dialog).getByRole('button', { current: 'page' }).textContent).toContain('보는 중');

    fireEvent.change(within(dialog).getByRole('searchbox', { name: '자료 찾기' }), { target: { value: '스레드' } });
    expect(
      within(dialog)
        .getAllByRole('button', { name: /pdf/ })
        .map((b) => b.textContent),
    ).toEqual(['2주차 스레드.pdf']);
    fireEvent.click(within(dialog).getByRole('button', { name: '2주차 스레드.pdf' }));
    expect(window.location.hash).toBe('#/materials/3');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(loadTabs(4)).toEqual({
      tabs: [
        { id: 1, name: '1주차 운영체제 소개.pdf' },
        { id: 3, name: '2주차 스레드.pdf' },
      ],
      active: 3,
    });
  });

  it('Enter in the search box opens the first material found', () => {
    render(<MaterialTabs courseId={4} current={1} currentName="1주차 운영체제 소개.pdf" course={course} />);
    fireEvent.click(screen.getByRole('button', { name: '자료 열기' }));
    const search = screen.getByRole('searchbox', { name: '자료 찾기' });
    fireEvent.change(search, { target: { value: '계획' } });
    fireEvent.submit(search);
    expect(window.location.hash).toBe('#/materials/5');
  });

  it('closing the tab on screen goes to its neighbour, and closing the last goes to the course’s home', () => {
    saveTabs(4, {
      tabs: [
        { id: 1, name: 'a' },
        { id: 2, name: 'b' },
        { id: 3, name: 'c' },
      ],
      active: 2,
    });
    const { unmount } = render(<MaterialTabs courseId={4} current={2} currentName="b" course={null} />);
    fireEvent.click(screen.getByRole('button', { name: 'b 닫기' }));
    expect(window.location.hash).toBe('#/materials/3');
    // The closed tab is not opened again while the lecture is still on screen.
    expect(tabNames()).toEqual(['a', 'c']);
    expect(loadTabs(4)).toEqual({
      tabs: [
        { id: 1, name: 'a' },
        { id: 3, name: 'c' },
      ],
      active: 3,
    });
    unmount();

    saveTabs(4, { tabs: [{ id: 3, name: 'c' }], active: 3 });
    render(<MaterialTabs courseId={4} current={3} currentName="c" course={null} />);
    fireEvent.click(screen.getByRole('button', { name: 'c 닫기' }));
    expect(window.location.hash).toBe('#/courses/4');
    expect(loadTabs(4)).toEqual({ tabs: [], active: 0 });
  });

  it('a middle click closes a tab; closing one not on screen stays on the lecture', () => {
    saveTabs(4, {
      tabs: [
        { id: 1, name: 'a' },
        { id: 2, name: 'b' },
      ],
      active: 2,
    });
    render(<MaterialTabs courseId={4} current={2} currentName="b" course={null} />);
    window.location.hash = '#/materials/2';
    const tab = screen.getByRole('link', { name: 'a' }).closest('.doc-tab');
    if (!tab) throw new Error('no tab');
    fireEvent(tab, new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }));
    expect(tabNames()).toEqual(['b']);
    expect(window.location.hash).toBe('#/materials/2');
  });
});
