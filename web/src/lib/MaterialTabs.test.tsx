// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from './api.ts';
import { loadTabs, saveTabs } from './materialTabs.ts';
import { MaterialTabs } from './MaterialTabs.tsx';
import type { CourseHomeDetail, Material, PastExam } from './model.ts';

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

const pastExam = (id: number, label: string, questions: number): PastExam => ({
  id,
  course_id: 4,
  name: `${label}.pdf`,
  label,
  year: 2023,
  term: '2',
  kind: 'final',
  origin: 'upload',
  credit: '',
  created_at: 0,
  files: [],
  pictures: false,
  waiting: 0,
  wait_question: 0,
  questions,
  answered: 0,
  correct: 0,
  wrong: 0,
  job: null,
});

const overview = (exams: PastExam[]) => ({
  exams,
  runs: [],
  questions: 0,
  answered: 0,
  correct: 0,
  wrong: 0,
  topics: [],
  years: [],
});

let past: PastExam[] = [];
beforeEach(() => {
  past = [];
  vi.spyOn(api, 'pastExams').mockImplementation(async () => overview(past));
});
afterEach(() => {
  vi.restoreAllMocks();
});

const material1 = { kind: 'material', id: 1 } as const;
const tab = (kind: 'material' | 'past', id: number, name: string) => ({ kind, id, name });

describe('MaterialTabs', () => {
  it('shows the course’s open tabs with the material on screen added at the end, and remembers them', () => {
    saveTabs(4, { tabs: [tab('material', 2, '2주차 프로세스.pdf')], active: 'm2' });
    saveTabs(9, { tabs: [tab('material', 30, '다른 과목 자료')], active: 'm30' });
    render(<MaterialTabs courseId={4} current={material1} currentName="1주차 운영체제 소개.pdf" course={course} />);
    expect(tabNames()).toEqual(['2주차 프로세스.pdf', '1주차 운영체제 소개.pdf']);
    expect(screen.getByRole('link', { current: 'page' }).getAttribute('href')).toBe('#/materials/1');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('1주차 운영체제 소개.pdf');
    expect(loadTabs(4)).toEqual({
      tabs: [tab('material', 2, '2주차 프로세스.pdf'), tab('material', 1, '1주차 운영체제 소개.pdf')],
      active: 'm1',
    });
  });

  it('drops a tab whose material or past exam left the course once the course is read', async () => {
    past = [pastExam(8, '2023 기말', 12)];
    saveTabs(4, {
      tabs: [tab('material', 77, '지운 자료'), tab('past', 9, '지운 기출'), tab('past', 8, '')],
      active: 'm77',
    });
    const { rerender } = render(
      <MaterialTabs
        courseId={4}
        current={{ kind: 'material', id: 2 }}
        currentName="2주차 프로세스.pdf"
        course={null}
      />,
    );
    expect(tabNames()).toEqual(['지운 자료', '지운 기출', '불러오는 중…', '2주차 프로세스.pdf']);
    rerender(
      <MaterialTabs
        courseId={4}
        current={{ kind: 'material', id: 2 }}
        currentName="2주차 프로세스.pdf"
        course={course}
      />,
    );
    // The past exams' names come with the course's name, once both are read.
    await waitFor(() => expect(tabNames()).toEqual(['2023 기말 운영체제', '2주차 프로세스.pdf']));
    expect(loadTabs(4).tabs.map((t) => `${t.kind}:${t.id}`)).toEqual(['past:8', 'material:2']);
  });

  it('+ lists the course’s materials by week, narrows them by name, and opens the one picked as a new tab', () => {
    render(<MaterialTabs courseId={4} current={material1} currentName="1주차 운영체제 소개.pdf" course={course} />);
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
      tabs: [tab('material', 1, '1주차 운영체제 소개.pdf'), tab('material', 3, '2주차 스레드.pdf')],
      active: 'm3',
    });
  });

  it('+ has the course’s past exams under 기출, and one picked opens as a tab beside the materials', async () => {
    past = [pastExam(5, '2023 기말', 12), pastExam(6, '2022 중간', 0)];
    render(<MaterialTabs courseId={4} current={material1} currentName="1주차 운영체제 소개.pdf" course={course} />);
    fireEvent.click(screen.getByRole('button', { name: '자료 열기' }));
    const dialog = screen.getByRole('dialog', { name: '자료 열기' });
    const section = await within(dialog).findByRole('region', { name: '기출' });
    expect(
      within(section)
        .getAllByRole('button')
        .map((b) => b.textContent),
    ).toEqual(['2023 기말 운영체제12문항', '2022 중간 운영체제문항 없음']);
    fireEvent.click(within(section).getByRole('button', { name: /2023 기말/ }));
    expect(window.location.hash).toBe('#/past/5');
    expect(loadTabs(4)).toEqual({
      tabs: [tab('material', 1, '1주차 운영체제 소개.pdf'), tab('past', 5, '2023 기말 운영체제')],
      active: 'p5',
    });
  });

  it('a past exam on screen is its tab, among the materials; closing it goes to its neighbour', () => {
    saveTabs(4, {
      tabs: [tab('material', 1, 'a'), tab('past', 1, '2023 기말 운영체제'), tab('material', 3, 'c')],
      active: 'p1',
    });
    render(
      <MaterialTabs courseId={4} current={{ kind: 'past', id: 1 }} currentName="2023 기말 운영체제" course={null} />,
    );
    expect(screen.getByRole('link', { current: 'page' }).getAttribute('href')).toBe('#/past/1');
    // Material 1 and past exam 1 are two tabs.
    expect(tabNames()).toEqual(['a', '2023 기말 운영체제', 'c']);
    fireEvent.click(screen.getByRole('button', { name: '2023 기말 운영체제 닫기' }));
    expect(window.location.hash).toBe('#/materials/3');
    expect(loadTabs(4).active).toBe('m3');
  });

  it('Enter in the search box opens the first material found', () => {
    render(<MaterialTabs courseId={4} current={material1} currentName="1주차 운영체제 소개.pdf" course={course} />);
    fireEvent.click(screen.getByRole('button', { name: '자료 열기' }));
    const search = screen.getByRole('searchbox', { name: '자료 찾기' });
    fireEvent.change(search, { target: { value: '계획' } });
    fireEvent.submit(search);
    expect(window.location.hash).toBe('#/materials/5');
  });

  it('closing the tab on screen goes to its neighbour, and closing the last goes to the course’s home', () => {
    saveTabs(4, { tabs: [tab('material', 1, 'a'), tab('material', 2, 'b'), tab('material', 3, 'c')], active: 'm2' });
    const { unmount } = render(
      <MaterialTabs courseId={4} current={{ kind: 'material', id: 2 }} currentName="b" course={null} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'b 닫기' }));
    expect(window.location.hash).toBe('#/materials/3');
    // The closed tab is not opened again while the lecture is still on screen.
    expect(tabNames()).toEqual(['a', 'c']);
    expect(loadTabs(4)).toEqual({ tabs: [tab('material', 1, 'a'), tab('material', 3, 'c')], active: 'm3' });
    unmount();

    saveTabs(4, { tabs: [tab('material', 3, 'c')], active: 'm3' });
    render(<MaterialTabs courseId={4} current={{ kind: 'material', id: 3 }} currentName="c" course={null} />);
    fireEvent.click(screen.getByRole('button', { name: 'c 닫기' }));
    expect(window.location.hash).toBe('#/courses/4');
    expect(loadTabs(4)).toEqual({ tabs: [], active: '' });
  });

  it('a middle click closes a tab; closing one not on screen stays on the lecture', () => {
    saveTabs(4, { tabs: [tab('material', 1, 'a'), tab('material', 2, 'b')], active: 'm2' });
    render(<MaterialTabs courseId={4} current={{ kind: 'material', id: 2 }} currentName="b" course={null} />);
    window.location.hash = '#/materials/2';
    const tab1 = screen.getByRole('link', { name: 'a' }).closest('.doc-tab');
    if (!tab1) throw new Error('no tab');
    fireEvent(tab1, new MouseEvent('auxclick', { bubbles: true, cancelable: true, button: 1 }));
    expect(tabNames()).toEqual(['b']);
    expect(window.location.hash).toBe('#/materials/2');
  });

  it('a wheel turned over a row that overflows scrolls it sideways, and its hidden ends fade', () => {
    saveTabs(4, { tabs: [tab('material', 1, 'a'), tab('material', 2, 'b'), tab('material', 3, 'c')], active: 'm1' });
    render(<MaterialTabs courseId={4} current={material1} currentName="a" course={null} />);
    const row = document.querySelector<HTMLElement>('.doc-tabs-strip');
    if (!row) throw new Error('no row');
    // jsdom lays nothing out: the row is 300 wide and holds 600.
    Object.defineProperty(row, 'clientWidth', { value: 300 });
    Object.defineProperty(row, 'scrollWidth', { value: 600 });
    fireEvent.scroll(row);
    const nav = screen.getByRole('navigation', { name: '열린 자료' });
    expect(nav.className).toContain('doc-tabs-more-right');
    expect(nav.className).not.toContain('doc-tabs-more-left');
    fireEvent.wheel(row, { deltaY: 120 });
    expect(row.scrollLeft).toBe(120);
    fireEvent.scroll(row);
    expect(nav.className).toContain('doc-tabs-more-left');
  });
});
