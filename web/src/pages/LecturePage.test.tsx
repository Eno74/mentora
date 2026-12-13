// @vitest-environment jsdom
import { act, cleanup, fireEvent, render } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '../lib/api.ts';
import type { Config, LectureNote, MaterialDetail, NoteBlock, ReadingPlace } from '../lib/model.ts';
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
