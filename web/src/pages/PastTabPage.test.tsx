// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '../lib/api.ts';
import { loadTabs } from '../lib/materialTabs.ts';
import type {
  ChatRef,
  Config,
  CourseHomeDetail,
  MaterialDetail,
  PastExam,
  PastExamDetail,
  PastSitting,
  PastSolveQuestion,
} from '../lib/model.ts';
import { loadPastTab } from '../lib/pastTab.ts';
import { LectureCourse, ShellCourse } from '../lib/shell.tsx';
import { PastTabPage } from './PastTabPage.tsx';

beforeAll(() => {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  globalThis.IntersectionObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
    takeRecords() {
      return [];
    }
  } as unknown as typeof IntersectionObserver;
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    this.open = true;
  };
});

const config = { providers: [] } as unknown as Config;
const course = {
  id: 2,
  name: '운영체제',
  material_list: [],
  weeks: [],
  last_place: null,
} as unknown as CourseHomeDetail;

const text = '# 2024 중간\n\n1. 프로세스를 만드는 호출은?\n\n2. 스레드가 나눠 쓰는 것은?';

const exam: PastExam = {
  id: 5,
  course_id: 2,
  name: '2024 중간',
  label: '2024 1학기 중간',
  year: 2024,
  term: '1',
  kind: 'midterm',
  origin: 'paste',
  credit: '',
  created_at: 0,
  files: [{ id: 1, name: '2024 중간.md', kind: 'text', pages: 0, size: 10 }],
  pictures: false,
  waiting: 0,
  wait_question: 0,
  questions: 2,
  answered: 0,
  correct: 0,
  wrong: 0,
  job: null,
};

const question = (id: number, body: string, line: number): PastSolveQuestion => ({
  id,
  exam_id: 5,
  position: id,
  number: String(id),
  kind: 'short',
  topic: '',
  points: 0,
  body,
  choices: [],
  regions: [],
  figures: [],
  line_from: line,
  line_to: line,
  edited: false,
  has_answer: true,
  instant: true,
  revealed: false,
  answer: '',
  explanation: '',
  est_answer: '',
  exam_label: '2024 1학기 중간',
  exam_name: '2024 중간',
  exam_origin: 'upload',
  refs: [],
  similar: [],
  files: exam.files,
  lines: '',
});

const questions = [question(1, '프로세스를 만드는 호출은?', 3), question(2, '스레드가 나눠 쓰는 것은?', 5)];
const detail: PastExamDetail = { exam, questions, text };
const sitting: PastSitting = {
  run: {
    id: 9,
    course_id: 2,
    mode: 'set',
    exam_id: 5,
    title: '2024 1학기 중간',
    questions: [1, 2],
    created_at: 0,
    answered: 0,
    correct: 0,
    partial: 0,
  },
  questions,
  attempts: [],
};

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  window.location.hash = '#/past/5';
  vi.spyOn(api, 'pastExam').mockResolvedValue(detail);
  vi.spyOn(api, 'keys').mockResolvedValue([]);
  vi.spyOn(api, 'pastExams').mockResolvedValue({
    exams: [exam],
    runs: [],
    questions: 2,
    answered: 0,
    correct: 0,
    wrong: 0,
    topics: [],
    years: [],
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function open(inCourse: CourseHomeDetail = course) {
  return render(
    <ShellCourse.Provider value={() => {}}>
      <LectureCourse.Provider value={inCourse}>
        <PastTabPage examId={5} config={config} />
      </LectureCourse.Provider>
    </ShellCourse.Provider>,
  );
}

const current = () => document.querySelector('.past-text-current')?.textContent ?? '';

describe('PastTabPage', () => {
  it('opens a set as a tab of the course beside its original, and keeps where it was while another tab is on screen', async () => {
    const start = vi.spyOn(api, 'startPastRun').mockResolvedValue(sitting.run);
    const read = vi.spyOn(api, 'pastRun').mockResolvedValue(sitting);
    const first = open();

    // A sitting of the set starts, at its first question, and the tab is the course's, beside its materials.
    expect(await screen.findByText('프로세스를 만드는 호출은?', { selector: '.past-question p' })).toBeTruthy();
    expect(start).toHaveBeenCalledWith(2, { mode: 'set', exam_id: 5 });
    await waitFor(() => expect(loadTabs(2).tabs).toEqual([{ kind: 'past', id: 5, name: '2024 1학기 중간 운영체제' }]));
    expect(screen.getByRole('link', { current: 'page' }).getAttribute('href')).toBe('#/past/5');
    // The original is the text, its question marked.
    expect(current()).toContain('프로세스를 만드는 호출은?');

    fireEvent.change(screen.getByRole('textbox', { name: '답' }), { target: { value: 'fork' } });
    fireEvent.click(screen.getByRole('button', { name: '2번째 문항' }));
    expect(await screen.findByText('스레드가 나눠 쓰는 것은?', { selector: '.past-question p' })).toBeTruthy();
    // The original follows the question.
    expect(current()).toContain('스레드가 나눠 쓰는 것은?');
    expect(current()).not.toContain('프로세스');

    // Another tab on screen: the tab goes, and keeps its sitting, its question and the answer being written.
    first.unmount();
    const kept = loadPastTab(5);
    expect(kept).toMatchObject({ run: 9, at: 1, drafts: { 1: 'fork' } });

    open();
    expect(await screen.findByText('스레드가 나눠 쓰는 것은?', { selector: '.past-question p' })).toBeTruthy();
    expect(start).toHaveBeenCalledTimes(1);
    expect(read).toHaveBeenLastCalledWith(9);
    fireEvent.click(screen.getByRole('button', { name: '1번째 문항' }));
    await waitFor(() => expect((screen.getByRole('textbox', { name: '답' }) as HTMLInputElement).value).toBe('fork'));
  });

  it('starts a new sitting where the one kept is gone or of another set', async () => {
    localStorage.setItem('mentora.past.tab.5', JSON.stringify({ run: 4, at: 1, drafts: { 2: 'old' } }));
    vi.spyOn(api, 'pastRun').mockImplementation(async (id) => {
      if (id === 4) return { ...sitting, run: { ...sitting.run, id: 4, exam_id: 77 } };
      return sitting;
    });
    const start = vi.spyOn(api, 'startPastRun').mockResolvedValue(sitting.run);
    open();
    expect(await screen.findByText('프로세스를 만드는 호출은?', { selector: '.past-question p' })).toBeTruthy();
    expect(start).toHaveBeenCalledTimes(1);
    await act(async () => {
      await new Promise((r) => setTimeout(r, 450));
    });
    expect(loadPastTab(5)).toMatchObject({ run: 9, at: 0, drafts: {} });
  });

  it("quotes the question on screen in its tutor's question, with no button to ask, and offers questions about it", async () => {
    // Made-up materials: the repository is public.
    const material = { id: 31, course_id: 2, name: '가짜 강의 3주차', pages: 12 } as unknown as MaterialDetail;
    const withMaterial = { ...course, material_list: [material] } as unknown as CourseHomeDetail;
    const refs: ChatRef[] = [{ material_id: 31, name: '가짜 강의 3주차', page: 4, source: 'material' }];
    vi.spyOn(api, 'startPastRun').mockResolvedValue(sitting.run);
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting);
    vi.spyOn(api, 'pastRefs').mockResolvedValue({ refs });
    vi.spyOn(api, 'material').mockResolvedValue(material);
    vi.spyOn(api, 'chats').mockResolvedValue([]);
    localStorage.setItem('mentora.past.panelTab', 'tutor');
    open(withMaterial);
    expect(await screen.findByText('프로세스를 만드는 호출은?', { selector: '.past-question p' })).toBeTruthy();
    const panel = screen.queryByRole('button', { name: '패널 열기' });
    if (panel && !panel.hidden) fireEvent.click(panel);

    // The tutor is the material the question is about, the question is quoted, and nothing asks to quote it.
    const chip = () => document.querySelector('.chat-composer')?.textContent ?? '';
    await waitFor(() => expect(chip()).toContain('프로세스를 만드는 호출은?'));
    expect(api.material).toHaveBeenCalledWith(31);
    expect(screen.queryByRole('button', { name: 'AI 튜터에 묻기' })).toBeNull();
    expect(screen.getByRole('button', { name: '이 문제 풀이 방향 알려 줘' })).toBeTruthy();
    expect(screen.queryByText(/쪽 핵심 개념/)).toBeNull();
    // The related pages are one line under the head.
    expect(document.querySelector('.past-related summary')?.textContent).toContain('관련 수업자료 1');

    // Another question takes the place of the first.
    fireEvent.click(screen.getByRole('button', { name: '2번째 문항' }));
    await waitFor(() => expect(sessionStorage.getItem('mentora.chat.draft.31')).toContain('스레드가 나눠 쓰는 것은?'));
    expect(sessionStorage.getItem('mentora.chat.draft.31')).not.toContain('프로세스를 만드는 호출은?');
    await waitFor(() => expect(chip()).toContain('스레드가 나눠 쓰는 것은?'));
    expect(document.querySelectorAll('.chat-composer .chat-reply, .chat-composer .chat-chip')).toHaveLength(1);
  });
});
