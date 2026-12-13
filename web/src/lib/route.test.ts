import { describe, expect, it } from 'vitest';
import { parseRoute } from './route.ts';

describe('parseRoute', () => {
  it('reads the known addresses', () => {
    expect(parseRoute('')).toEqual({ page: 'courses' });
    expect(parseRoute('#/')).toEqual({ page: 'courses' });
    expect(parseRoute('#/courses/3')).toEqual({ page: 'course', id: 3 });
    expect(parseRoute('#/jobs/12')).toEqual({ page: 'job', id: 12 });
    expect(parseRoute('#/materials/7')).toEqual({ page: 'material', id: 7 });
    expect(parseRoute('#/materials/7/12')).toEqual({ page: 'material', id: 7, at: 12 });
    expect(parseRoute('#/courses/3/progress')).toEqual({ page: 'course-progress', id: 3 });
    expect(parseRoute('#/courses/3/remarks')).toEqual({ page: 'remarks', id: 3 });
    expect(parseRoute('#/courses/3/exam')).toEqual({ page: 'course-exam', id: 3 });
    expect(parseRoute('#/courses/3/past/8')).toEqual({ page: 'past-exam', id: 3, exam: 8 });
    expect(parseRoute('#/courses/3/solve/21')).toEqual({ page: 'past-run', id: 3, run: 21 });
    expect(parseRoute('#/past/5')).toEqual({ page: 'past-tab', id: 5 });
    expect(parseRoute('#/past/5/21')).toEqual({ page: 'past-tab', id: 5, run: 21 });
    expect(parseRoute('#/past/5/q/12')).toEqual({ page: 'past-tab', id: 5, question: 12 });
    expect(parseRoute('#/courses/3/past-wrong')).toEqual({ page: 'past-wrong', id: 3 });
    expect(parseRoute('#/courses/3/memory')).toEqual({ page: 'course-memory', id: 3 });
    expect(parseRoute('#/courses/3/settings')).toEqual({ page: 'course-settings', id: 3 });
    expect(parseRoute('#/settings')).toEqual({ page: 'settings' });
    expect(parseRoute('#/courses/3/edit')).toEqual({ page: 'course-edit', id: 3 });
    expect(parseRoute('#/courses/3/import/12')).toEqual({ page: 'course-import', id: 3, job: 12 });
    expect(parseRoute('#/planner')).toEqual({ page: 'planner' });
    expect(parseRoute('#/planner/replan')).toEqual({ page: 'replan' });
    expect(parseRoute('#/planner/time')).toEqual({ page: 'time' });
    expect(parseRoute('#/calendar')).toEqual({ page: 'calendar' });
    expect(parseRoute('#/timetable')).toEqual({ page: 'timetable' });
    expect(parseRoute('#/inbox')).toEqual({ page: 'inbox' });
    expect(parseRoute('#/organize')).toEqual({ page: 'organize' });
    expect(parseRoute('#/organize/3')).toEqual({ page: 'organize', id: 3 });
  });

  it('treats anything else as missing instead of guessing', () => {
    for (const hash of [
      '#/courses',
      '#/courses/abc',
      '#/courses/0',
      '#/courses/-1',
      '#/courses/1.5',
      '#/courses/3/extra',
      '#/jobs/1e3',
      '#/admin',
      '#/settings/x',
      '#/courses/3/import',
      '#/courses/3/import/0',
      '#/courses/3/edit/1',
      '#/courses/3/remarks/1',
      '#/materials/7/0',
      '#/materials/7/x',
      '#/materials/7/12/3',
      '#/past',
      '#/past/0',
      '#/past/5/x',
      '#/past/5/21/3',
      '#/past/5/q/x',
      '#/planner/other',
      '#/calendar/1',
      '#/timetable/abc',
      '#/inbox/3',
      '#/organize/0',
      '#/organize/3/x',
      '#/courses/99999999999999999999',
    ]) {
      expect(parseRoute(hash), hash).toEqual({ page: 'missing' });
    }
  });
});
