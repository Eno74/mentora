import { describe, expect, it } from 'vitest';
import type { CourseEvent, NoticeExam } from './model.ts';
import { changedFields, defaultTaken, mergeNotice, noticeChanged } from './noticeExams.ts';

const event = (patch: Partial<CourseEvent> = {}): CourseEvent => ({
  id: 1,
  course_id: 3,
  kind: 'exam',
  title: '중간고사',
  date: '2026-10-20',
  time: '10:00',
  scope_from: 1,
  scope_to: 8,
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

const notice = (patch: Partial<NoticeExam> = {}): NoticeExam => ({
  id: 9,
  course_id: 3,
  event_id: 1,
  notice_title: '중간시험 공지',
  notice_url: 'https://lms.example/notice',
  posted: '2026-10-01 10:00',
  kind: 'exam',
  title: '중간시험',
  date: '2026-10-22',
  time: '',
  place: '미래관 101호',
  scope_from: 1,
  scope_to: 7,
  scope_text: '',
  format: '',
  weight: 0,
  estimated: false,
  status: 'pending',
  created_at: 0,
  recommend: true,
  why: 'newer',
  ...patch,
});

describe('notice exams', () => {
  it('lists only what the notice says differently', () => {
    expect(changedFields(notice(), event())).toEqual(['date', 'place', 'scope']);
    expect(changedFields(notice({ date: '2026-10-20', scope_to: 8 }), event())).toEqual(['place']);
  });

  // A value the student set by hand is never taken by default; a blank of it is filled, as that overwrites nothing.
  it('takes only blanks of an event edited by hand, everything of a newer notice', () => {
    expect([...defaultTaken(notice(), event())]).toEqual(['date', 'place', 'scope']);
    const edited = notice({ recommend: false, why: 'edited' });
    expect([...defaultTaken(edited, event({ edited: true }))]).toEqual(['place']);
  });

  it('keeps the event and its time where the notice gives none, and names a new event as the notice does', () => {
    const merged = mergeNotice(notice(), event(), new Set(['date', 'place']));
    expect(merged).toMatchObject({
      id: 1,
      title: '중간고사',
      date: '2026-10-22',
      time: '10:00',
      place: '미래관 101호',
      scope_to: 8,
    });
    const added = mergeNotice(
      notice({ event_id: 0, title: '기말 발표', kind: 'other', time: '13:00' }),
      undefined,
      new Set(['date']),
    );
    expect(added).toMatchObject({
      id: 0,
      kind: 'other',
      title: '기말 발표',
      date: '2026-10-22',
      time: '13:00',
      place: '',
    });
  });

  it('marks only the events a notice changes', () => {
    expect([...noticeChanged([notice(), notice({ id: 10, event_id: 0 })])]).toEqual([1]);
  });
});
