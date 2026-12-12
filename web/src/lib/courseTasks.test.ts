import { describe, expect, it } from 'vitest';
import { courseTasks, taskKind } from './courseTasks.ts';
import type { CourseEvent, CourseHomeDetail, Material } from './model.ts';

const event = (id: number, kind: CourseEvent['kind'], title: string, date: string): CourseEvent => ({
  id,
  course_id: 1,
  kind,
  title,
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

const material = (id: number, eventId: number): Material => ({
  id,
  name: `m${id}.pdf`,
  kind: 'pdf',
  size: 1,
  pages: 1,
  text_pages: 1,
  chars: 1,
  category: 'other',
  course_by: '',
  week_by: '',
  event_id: eventId,
  event_by: '',
  pdf_state: '',
  created_at: 0,
});

const course = (over: Partial<CourseHomeDetail>): CourseHomeDetail =>
  ({
    id: 1,
    material_list: [],
    events: [],
    marks: { materials: [], events: [] },
    task_lms: [],
    ...over,
  }) as CourseHomeDetail;

describe('courseTasks', () => {
  it('names a project and a presentation by their title', () => {
    expect(taskKind({ kind: 'other', title: '기말 프로젝트 발표' })).toBe('발표');
    expect(taskKind({ kind: 'other', title: '팀 프로젝트 제안서' })).toBe('프로젝트');
    expect(taskKind({ kind: 'quiz', title: '퀴즈 2' })).toBe('퀴즈');
  });

  // The nearest first; the ones over or checked off folded below, latest first; an undated one after the dated.
  it('orders what is ahead by date and keeps what is over apart', () => {
    const c = course({
      events: [
        event(1, 'exam', '기말고사', '2026-12-17'),
        event(2, 'assignment', '과제 2', '2026-11-20'),
        event(3, 'assignment', '과제 1', '2026-10-01'),
        event(4, 'other', '발표', ''),
        event(5, 'quiz', '퀴즈 1', '2026-09-20'),
        event(6, 'quiz', '퀴즈 3', '2026-11-25'),
      ],
      marks: { materials: [], events: [6] },
    });
    const tasks = courseTasks(c, '2026-11-01');
    expect(tasks.map((t) => [t.event.id, t.past])).toEqual([
      [2, false],
      [1, false],
      [4, false],
      [6, true],
      [3, true],
      [5, true],
    ]);
  });

  it('reads the submission from the LMS, past ones without a word as over, and lists the files going with each', () => {
    const c = course({
      events: [
        event(1, 'assignment', '과제 1', '2026-10-01'),
        event(2, 'assignment', '과제 2', '2026-10-02'),
        event(3, 'assignment', '과제 3', '2026-11-20'),
        event(4, 'exam', '중간고사', '2026-10-20'),
      ],
      task_lms: [
        { event_id: 1, state: 'submitted', url: 'https://lms.example/1' },
        { event_id: 2, state: 'missing', url: '' },
        { event_id: 3, state: 'missing', url: '' },
      ],
      material_list: [material(7, 3), material(8, 0), material(9, 3)],
    });
    const byId = new Map(courseTasks(c, '2026-11-01').map((t) => [t.event.id, t]));
    expect([1, 2, 3, 4].map((id) => byId.get(id)?.state)).toEqual(['submitted', 'missing', 'missing', 'over']);
    expect(byId.get(1)?.lmsUrl).toBe('https://lms.example/1');
    expect(byId.get(3)?.files.map((m) => m.id)).toEqual([7, 9]);
  });
});
