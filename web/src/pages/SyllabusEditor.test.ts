import { describe, expect, it } from 'vitest';
import type { CourseEvent } from '../lib/model.ts';
import { eventNotes } from './SyllabusEditor.tsx';

const event = (patch: Partial<CourseEvent>): CourseEvent => ({
  id: 0,
  course_id: 1,
  kind: 'exam',
  title: '중간고사',
  date: '',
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
  ...patch,
});

describe('eventNotes', () => {
  // The confirm screen must say what the server will do: a different date is a change to approve, not an overwrite.
  it('tells new, unchanged, filled-in and moved dates apart the way the server matches them', () => {
    const saved = [
      event({ id: 1, date: '2026-04-20', time: '10:00' }),
      event({ id: 2, kind: 'assignment', title: '과제 1', date: '' }),
      event({ id: 3, kind: 'quiz', title: '퀴즈', date: '2026-04-01' }),
    ];
    const read = [
      event({ title: '중간 고사', date: '2026-04-22', time: '10:00' }),
      event({ kind: 'assignment', title: '과제 1.', date: '2026-04-05' }),
      event({ kind: 'quiz', title: '퀴즈', date: '2026-04-01' }),
      event({ kind: 'exam', title: '기말고사', date: '2026-06-15' }),
    ];
    expect(eventNotes(read, saved)).toEqual(['moved', 'filled', 'same', 'new']);
  });
});
