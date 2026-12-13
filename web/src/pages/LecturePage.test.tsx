// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { setTimeout as sleep } from 'node:timers/promises';
import { useEffect, useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '../lib/api.ts';
import { loadTabs, saveTabs } from '../lib/materialTabs.ts';
import type {
  ChatMessage,
  ChatRef,
  ChatSession,
  Config,
  CourseHomeDetail,
  LectureNote,
  MaterialDetail,
  NoteBlock,
  ReadingPlace,
  StoredKey,
} from '../lib/model.ts';
import { parseRoute } from '../lib/route.ts';
import { LectureCourse, ShellCourse } from '../lib/shell.tsx';
import { LecturePage } from './LecturePage.tsx';

// jsdom lays nothing out: the PDF's pages are PAGE px tall and the note's blocks BLOCK px, one under the other.
const PAGE = 1000;
const BLOCK = 500;

// Pages 1, 2, 3–4 in one block, then one block a page: page 7 is block 5.
const blocks: NoteBlock[] = [1, 2, 3, 5, 6, 7, 8].map((from) => ({
  from,
  to: from === 3 ? 4 : from,
  markdown: `# ${from}쪽\n\n본문`,
}));

const config: Config = {
  providers: [],
  google_login: false,
  dev_login: false,
  desktop: false,
  upload_mb: 1,
  text_mb: 1,
  pdf_pages: 8,
  inbox_files: 1,
  materials_per_job: 1,
  transcript_mb: 1,
  transcript_materials: 1,
};

function note(over: Partial<LectureNote> = {}): LectureNote {
  return {
    id: 9,
    material_id: 1,
    version: 1,
    job_id: 1,
    status: 'done',
    title: '정리',
    pages: 8,
    pages_done: 8,
    provider: 'fake',
    model: 'fake-1',
    input_tokens: 0,
    output_tokens: 0,
    created_at: 0,
    finished_at: 0,
    blocks,
    ...over,
  };
}

function material(over: Partial<MaterialDetail> = {}): MaterialDetail {
  return {
    id: 1,
    name: '강의',
    kind: 'pdf',
    size: 1,
    pages: 8,
    text_pages: 0,
    chars: 0,
    created_at: 0,
    category: 'lecture',
    course_by: '',
    week_by: '',
    event_id: 0,
    event_by: '',
    pdf_state: '',
    course_id: 0,
    course_name: '',
    notes: [note()],
    transcripts: [],
    place: null,
    ...over,
  };
}

/** Observes once, as the element is first laid out. */
class Observer {
  constructor(private readonly callback: () => void) {}
  observe() {
    this.callback();
  }
  disconnect() {}
}

class Unobserved {
  observe() {}
  disconnect() {}
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubGlobal('ResizeObserver', Observer);
  vi.stubGlobal('IntersectionObserver', Unobserved);
  vi.spyOn(HTMLElement.prototype, 'offsetTop', 'get').mockImplementation(function (this: HTMLElement) {
    return this.dataset.page ? (Number(this.dataset.page) - 1) * PAGE : 0;
  });
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
    return this.dataset.page ? PAGE : 0;
  });
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const pane = this.closest<HTMLElement>('.note-pane');
    const top = this.dataset.block && pane ? Number(this.dataset.block) * BLOCK - pane.scrollTop : 0;
    return { top, bottom: top, left: 0, right: 0, width: 0, height: 0, x: 0, y: top, toJSON: () => ({}) };
  });
  // The file never arrives: these are the positions, not the drawing.
  vi.spyOn(api, 'materialFile').mockReturnValue(new Promise(() => {}));
  vi.spyOn(api, 'keys').mockResolvedValue([]);
  vi.spyOn(api, 'savePlace').mockResolvedValue(undefined);
  vi.spyOn(api, 'pastExams').mockResolvedValue({
    exams: [],
    runs: [],
    questions: 0,
    answered: 0,
    correct: 0,
    wrong: 0,
    topics: [],
    years: [],
  });
});

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** The lecture in a page wide enough for the PDF and the note side by side. */
function open(at?: number) {
  const main = document.createElement('main');
  Object.defineProperty(main, 'clientWidth', { value: 1400 });
  document.body.append(main);
  const { container } = render(<LecturePage id={1} config={config} at={at} />, { container: main });
  const pane = (selector: string) => {
    const el = container.querySelector<HTMLElement>(selector);
    if (!el) throw new Error(`no ${selector}`);
    return el;
  };
  return { pdf: () => pane('.pdf-pane'), note: () => pane('.note-pane'), noteSide: () => pane('.lecture-note') };
}

/** Lets what was asked for arrive, `ms` later. */
async function settle(ms = 0) {
  for (let i = 0; i < 5; i++) await act(() => vi.advanceTimersByTimeAsync(i === 0 ? ms : 0));
}

describe('the note side by side as the lecture opens', () => {
  it("goes to the address's page once the note is read, after the PDF went there", async () => {
    vi.spyOn(api, 'material').mockResolvedValue(material());
    const read = Promise.withResolvers<LectureNote>();
    vi.spyOn(api, 'note').mockReturnValue(read.promise);
    const lecture = open(7);
    await settle();
    expect(lecture.pdf().scrollTop).toBe(6 * PAGE);
    expect(lecture.note().scrollTop).toBe(0);

    await act(async () => read.resolve(note()));
    await settle();
    expect(lecture.note().scrollTop).toBe(5 * BLOCK);
    expect(lecture.pdf().scrollTop).toBe(6 * PAGE);
  });

  it('goes to the PDF page where the lecture was left, whatever paragraph was kept with it', async () => {
    // Kept while the note was left at its top with the PDF halfway down page 5.
    const place: ReadingPlace = {
      material_id: 1,
      page: 5,
      within: 0.5,
      block: 0,
      paragraph: 0,
      view: 'split',
      updated_at: 0,
    };
    vi.spyOn(api, 'material').mockResolvedValue(material({ place }));
    vi.spyOn(api, 'note').mockResolvedValue(note());
    const lecture = open();
    await settle();
    expect(lecture.pdf().scrollTop).toBe(4.5 * PAGE);
    expect(lecture.note().scrollTop).toBe(3 * BLOCK);
  });

  it("goes to the page's part of a note being written as it is written, until the reader moves the note", async () => {
    const writing = note({ status: 'running', pages_done: 4, blocks: blocks.slice(0, 3) });
    vi.spyOn(api, 'material').mockResolvedValue(material({ notes: [writing] }));
    const read = vi.spyOn(api, 'note').mockResolvedValue(writing);
    const lecture = open(7);
    await settle();
    // Page 7 is not written yet: the note is at the last part before it.
    expect(lecture.note().scrollTop).toBe(2 * BLOCK);

    read.mockResolvedValue(note({ status: 'running', pages_done: 7, blocks: blocks.slice(0, 6) }));
    await settle(2000);
    expect(lecture.note().scrollTop).toBe(5 * BLOCK);

    fireEvent.wheel(lecture.noteSide());
    lecture.note().scrollTop = 100;
    read.mockResolvedValue(note());
    await settle(2000);
    expect(lecture.note().scrollTop).toBe(100);
  });

  it('opens the PDF at the page of a material without a note', async () => {
    vi.spyOn(api, 'material').mockResolvedValue(material({ notes: [] }));
    const read = vi.spyOn(api, 'note');
    const lecture = open(7);
    await settle();
    expect(lecture.pdf().scrollTop).toBe(6 * PAGE);
    expect(lecture.note().scrollTop).toBe(0);
    expect(read).not.toHaveBeenCalled();
  });
});

const chipCourse = {
  id: 4,
  name: '자료구조',
  material_list: [
    { kind: 'material', id: 1, name: '강의.pdf' },
    { kind: 'material', id: 12, name: '3주차 스택.pdf' },
  ],
  weeks: [],
} as unknown as CourseHomeDetail;

/** The lecture as the app shows it: the address says the material on screen, and a new one is a new lecture. */
function Lectures({ onCourse }: { onCourse: (id: number) => void }) {
  const [route, setRoute] = useState(() => parseRoute(window.location.hash));
  useEffect(() => {
    const onHash = () => setRoute(parseRoute(window.location.hash));
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);
  if (route.page !== 'material') return null;
  return (
    <ShellCourse.Provider value={onCourse}>
      <LectureCourse.Provider value={chipCourse}>
        <LecturePage key={route.id} id={route.id} at={route.at} config={config} />
      </LectureCourse.Provider>
    </ShellCourse.Provider>
  );
}

describe("a source chip under the tutor's answer", () => {
  const stack: ChatRef = { material_id: 12, name: '3주차 스택.pdf', page: 5, source: 'note' };
  const moved: ChatRef = { material_id: 30, name: '트리.pdf', page: 2, source: 'material' };
  const materials = [
    material({ id: 1, name: '강의.pdf', course_id: 4, course_name: '자료구조' }),
    material({ id: 12, name: '3주차 스택.pdf', course_id: 4, course_name: '자료구조' }),
    // Moved to another course since it was cited.
    material({ id: 30, name: '트리.pdf', course_id: 5, course_name: '알고리즘' }),
  ];
  const key: StoredKey = {
    provider: 'openai',
    model: 'gpt',
    last4: '0000',
    updated_at: 0,
    checked_at: 0,
    images: true,
  };
  const chat: ChatSession = {
    id: 2,
    course_id: 4,
    material_id: 1,
    start_page: 1,
    title: '스택',
    named: true,
    parent_id: 0,
    branch_message_id: 0,
    collapsed: false,
    messages: 2,
    created_at: 0,
    updated_at: 0,
  };
  const message = (id: number, role: ChatMessage['role'], text: string, refs: ChatRef[] = []): ChatMessage => ({
    id,
    session_id: 2,
    role,
    text,
    page: 1,
    status: 'done',
    read_pages: [],
    cites: [],
    refs,
    ref_cites: refs,
    attachments: [],
    created_at: id,
  });

  /**
   * Material 1 of the course opened where it was left (page 3), side by side with its tutor docked, whose answer cites
   * `refs`. The server keeps the places it is sent.
   */
  async function lecture(refs: ChatRef[]) {
    Object.defineProperty(document.documentElement, 'clientWidth', { configurable: true, value: 1600 });
    const places = new Map<number, ReadingPlace>([
      [1, { material_id: 1, page: 3, within: 0, block: -1, paragraph: 0, view: 'split', updated_at: 0 }],
    ]);
    vi.spyOn(api, 'material').mockImplementation(async (id) => {
      const m = materials.find((x) => x.id === id);
      if (!m) throw new Error(`no material ${id}`);
      return { ...m, place: places.get(id) ?? null };
    });
    const savePlace = vi.spyOn(api, 'savePlace').mockImplementation(async (id, place) => {
      places.set(id, { ...place, material_id: id, updated_at: 0 });
    });
    vi.spyOn(api, 'note').mockResolvedValue(note());
    vi.spyOn(api, 'keys').mockResolvedValue([key]);
    vi.spyOn(api, 'chats').mockImplementation(async (id) => (id === 1 ? [chat] : []));
    vi.spyOn(api, 'chat').mockResolvedValue({
      session: chat,
      inherited: [],
      memory: [],
      messages: [message(20, 'user', '스택이 뭐야'), message(21, 'assistant', '지난주에 나왔다 [#12 p.5]', refs)],
    });
    const onCourse = vi.fn();
    window.location.hash = '#/materials/1';
    const main = document.createElement('main');
    Object.defineProperty(main, 'clientWidth', { value: 1400 });
    document.body.append(main);
    const { container } = render(<Lectures onCourse={onCourse} />, { container: main });
    await pass();
    const pane = (selector: string) => {
      const el = container.querySelector<HTMLElement>(selector);
      if (!el) throw new Error(`no ${selector}`);
      return el;
    };
    return { savePlace, onCourse, pdf: () => pane('.pdf-pane'), note: () => pane('.note-pane') };
  }

  const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: '질문' });

  /** Lets what was asked for arrive. Real timers: jsdom follows a link a few tasks later. */
  async function pass() {
    for (let i = 0; i < 5; i++) await act(() => sleep(0));
  }

  /** Clicks a link of the app and lets the lecture of its address come. */
  async function follow(link: HTMLElement) {
    const moved = Promise.withResolvers<void>();
    window.addEventListener('hashchange', () => moved.resolve(), { once: true });
    fireEvent.click(link);
    await act(() => moved.promise);
    await pass();
  }
  const tabs = () =>
    within(screen.getByRole('navigation', { name: '열린 자료' }))
      .getAllByRole('link')
      .map((a) => `${a.textContent}${a.getAttribute('aria-current') ? ' *' : ''}`);

  beforeEach(() => {
    vi.useRealTimers();
    sessionStorage.clear();
    // jsdom scrolls nothing into view (the panel's page list does).
    Element.prototype.scrollIntoView = () => {};
  });

  afterEach(() => {
    Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
    Reflect.deleteProperty(document.documentElement, 'clientWidth');
    window.location.hash = '';
  });

  it('opens the material on that page as a new tab of the lecture, and the lecture left keeps its draft and place', async () => {
    const shown = await lecture([stack]);
    fireEvent.change(box(), { target: { value: '이어서 물어볼 것' } });
    expect(tabs()).toEqual(['강의.pdf *']);

    const chip = screen.getByRole('link', { name: '3주차 스택 p.5' });
    // A plain link of the app: Ctrl/⌘-click and a middle click open it in a browser tab instead.
    expect(chip.getAttribute('href')).toBe('#/materials/12/5');
    expect(chip.getAttribute('target')).toBeNull();
    await follow(chip);

    expect(window.location.hash).toBe('#/materials/12/5');
    expect(tabs()).toEqual(['강의.pdf', '3주차 스택.pdf *']);
    expect(loadTabs(4).active).toBe('m12');
    // Page 5, and side by side the note at its part (page 5 is block 3).
    expect(shown.pdf().scrollTop).toBe(4 * PAGE);
    expect(shown.note().scrollTop).toBe(3 * BLOCK);
    expect(shown.savePlace).toHaveBeenCalledWith(1, expect.objectContaining({ page: 3 }), true);
    expect(box().value).toBe('');

    await follow(screen.getByRole('link', { name: '강의.pdf' }));
    expect(window.location.hash).toBe('#/materials/1');
    expect(tabs()).toEqual(['강의.pdf *', '3주차 스택.pdf']);
    expect(box().value).toBe('이어서 물어볼 것');
    expect(shown.pdf().scrollTop).toBe(2 * PAGE);
  });

  it('switches to the tab of a material already open, where it stands, and goes to the page', async () => {
    saveTabs(4, {
      tabs: [
        { kind: 'material', id: 12, name: '3주차 스택.pdf' },
        { kind: 'material', id: 1, name: '강의.pdf' },
      ],
      active: 'm1',
    });
    const shown = await lecture([stack]);
    expect(tabs()).toEqual(['3주차 스택.pdf', '강의.pdf *']);

    await follow(screen.getByRole('link', { name: '3주차 스택 p.5' }));
    expect(tabs()).toEqual(['3주차 스택.pdf *', '강의.pdf']);
    expect(shown.pdf().scrollTop).toBe(4 * PAGE);
    expect(shown.note().scrollTop).toBe(3 * BLOCK);
  });

  it("opens a material moved to another course among that course's tabs, beside that course", async () => {
    saveTabs(5, { tabs: [{ kind: 'material', id: 31, name: '그래프.pdf' }], active: 'm31' });
    const shown = await lecture([moved]);

    await follow(screen.getByRole('link', { name: '트리 p.2' }));
    expect(window.location.hash).toBe('#/materials/30/2');
    expect(tabs()).toEqual(['그래프.pdf', '트리.pdf *']);
    expect(loadTabs(4).tabs.map((t) => t.id)).toEqual([1]);
    expect(screen.getByRole('link', { name: /알고리즘/ }).getAttribute('href')).toBe('#/courses/5');
    expect(shown.onCourse).toHaveBeenLastCalledWith(5);
    expect(shown.pdf().scrollTop).toBe(PAGE);
  });
});
