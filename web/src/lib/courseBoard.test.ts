import { describe, expect, it } from 'vitest';
import { boardSections, currentWeek, itemMatches, nextExam, semesterText, upcomingEvents } from './courseBoard.ts';
import type { CourseEvent, CourseHomeDetail, Job, Material } from './model.ts';

const material = (id: number): Material => ({
  id,
  name: `m${id}.pdf`,
  kind: 'pdf',
  size: 1,
  pages: 10,
  text_pages: 10,
  chars: 100,
  category: 'lecture',
  course_by: '',
  week_by: '',
  created_at: 0,
});

const event = (id: number, kind: CourseEvent['kind'], date: string): CourseEvent => ({
  id,
  course_id: 1,
  kind,
  title: `e${id}`,
  date,
  time: '',
  scope_from: 0,
  scope_to: 0,
  scope_text: '',
  minutes: 0,
  place: '',
  format: '',
  weight: 0,
  source_url: '',
  source_title: '',
  source_at: '',
  edited: false,
  created_at: 0,
});

const job = (id: number, kind: string, materials: number[], status: Job['status']): Job => ({
  id,
  kind,
  course_id: 1,
  provider: 'fake',
  material_ids: materials,
  status,
  created_at: 0,
  started_at: 0,
  finished_at: 0,
});

function course(over: Partial<CourseHomeDetail> = {}): CourseHomeDetail {
  return {
    id: 1,
    name: '통계',
    created_at: 0,
    materials: 0,
    material_list: [material(1), material(2), material(3)],
    transcripts: [],
    jobs: [],
    info: { code: '', professor: '', overview: '', textbook: '', importance: 3, grading: [], meetings: [] },
    weeks: [
      { week: 1, date: '2026-09-01', topic: '개요', question: '', material_ids: [1] },
      { week: 2, date: '2026-09-08', topic: '분포', question: '', material_ids: [2] },
    ],
    events: [
      event(10, 'assignment', '2026-09-07'),
      event(11, 'quiz', '2026-09-08'),
      event(12, 'exam', '2026-10-20'),
      event(13, 'other', ''),
    ],
    changes: [],
    marks: { materials: [], events: [] },
    last_place: null,
    lms_videos: [],
    week_pages: [],
    notice_exams: [],
    ...over,
  };
}

const keys = (c: CourseHomeDetail) => boardSections(c).map((s) => [s.week, s.items.map((i) => i.key)]);

describe('boardSections', () => {
  it('puts an event in the week its date falls in, and what no week holds last', () => {
    expect(keys(course())).toEqual([
      [1, ['1:m1', 'e10']],
      [2, ['2:m2', 'e11']],
      [0, ['0:m3', 'e12', 'e13']],
    ]);
  });

  it('places a done summary with the week of its materials, and reads note and transcript state into the types', () => {
    const c = course({
      jobs: [job(5, 'summary', [2], 'done'), job(6, 'lecture_note', [1], 'running'), job(7, 'summary', [1], 'failed')],
      transcripts: [{ id: 3, materials: [{ id: 2, name: 'w2.pdf' }] } as CourseHomeDetail['transcripts'][number]],
    });
    const [w1, w2] = boardSections(c);
    expect(w2?.items.map((i) => i.key)).toEqual(['2:m2', '2:j5', 'e11']);
    expect(w2?.items[0]?.types).toEqual(['material', 'transcript']);
    expect(w1?.items[0]?.active).toBe(true);
    expect(w1?.items[0]?.types).toEqual(['material']);
  });

  it('puts an LMS online lecture in its week, adding a week the table lacks', () => {
    const c = course({
      lms_videos: [
        { week: 2, title: '2주 영상' },
        { week: 4, title: '4주 영상' },
        { week: 0, title: '주차 없는 영상' },
      ],
    });
    expect(keys(c)).toEqual([
      [1, ['1:m1', 'e10']],
      [2, ['2:m2', 'e11', '2:v0']],
      [4, ['4:v1']],
      [0, ['0:m3', 'e12', 'e13', '0:v2']],
    ]);
  });

  it('shows a PDF that runs over weeks in each week it has pages in, with those pages, and only there', () => {
    const pages = (week: number, from: number, to: number) =>
      ({ material_id: 1, week, from, to, by: '', basis: 'transcript', reason: `${week}주차 녹취 기준` }) as const;
    const c = course({
      week_pages: [pages(2, 4, 10)],
      weeks: [...course().weeks, { week: 3, date: '', topic: '', question: '', material_ids: [1] }],
    });
    // Week 1 lists it but has no pages of it; week 2 does not list it but has pages; week 3 lists it without pages.
    expect(keys(c)).toEqual([
      [1, ['e10']],
      [2, ['2:m2', '2:m1', 'e11']],
      [3, []],
      [0, ['0:m3', 'e12', 'e13']],
    ]);
    const item = boardSections(c)[1]?.items[1];
    expect(item?.kind === 'material' && item.pages?.from).toBe(4);
  });

  it('has only the last section without weeks, and none at all for an empty course', () => {
    expect(keys(course({ weeks: [] })).map(([week]) => week)).toEqual([0]);
    expect(boardSections(course({ weeks: [], material_list: [], events: [] }))).toEqual([]);
  });
});

describe('itemMatches', () => {
  const c = course({ marks: { materials: [1], events: [11] } });
  const items = boardSections(c).flatMap((s) => s.items);
  const pick = (types: string[], statuses: string[]) =>
    items.filter((i) => itemMatches(i, new Set(types as never[]), new Set(statuses as never[]))).map((i) => i.key);

  it('passes everything without chips', () => {
    expect(pick([], [])).toHaveLength(items.length);
  });

  it('keeps any of the chosen types', () => {
    expect(pick(['exam'], [])).toEqual(['e11', 'e12']);
    expect(pick(['exam', 'assignment'], [])).toEqual(['e10', 'e11', 'e12']);
  });

  it('drops what is checked off for "not done", and a type and a status must both hold', () => {
    expect(pick([], ['open'])).toEqual(['e10', '2:m2', '0:m3', 'e12', 'e13']);
    expect(pick(['material'], ['open'])).toEqual(['2:m2', '0:m3']);
    expect(pick([], ['active'])).toEqual([]);
  });
});

describe('dates of the home', () => {
  it('finds the week holding today, 0 outside every week', () => {
    const sections = boardSections(course());
    expect(currentWeek(sections, '2026-09-14')).toBe(2);
    expect(currentWeek(sections, '2026-09-15')).toBe(0);
  });

  it('lists what is due in the next two weeks and not checked off', () => {
    const c = course({ marks: { materials: [], events: [11] } });
    expect(upcomingEvents(c, '2026-09-01').map((e) => e.id)).toEqual([10]);
    expect(upcomingEvents(c, '2026-10-06').map((e) => e.id)).toEqual([12]);
  });

  it('skips a checked-off quiz for the next exam', () => {
    expect(nextExam(course(), '2026-09-02')?.id).toBe(11);
    expect(nextExam(course({ marks: { materials: [], events: [11] } }), '2026-09-02')?.id).toBe(12);
  });

  it('names the semester from the first week, January in the year before', () => {
    expect(semesterText(course(), '2026-03-02')).toBe('2026년 2학기');
    expect(semesterText(course({ weeks: [] }), '2026-03-02')).toBe('2026년 1학기');
    expect(semesterText(course({ weeks: [] }), '2027-01-10')).toBe('2026년 2학기');
  });
});
