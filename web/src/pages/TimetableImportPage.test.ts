import { describe, expect, it } from 'vitest';
import type { Timetable } from '../lib/model.ts';
import { chosenCourses, initialChoices, NEW, SKIP, sharedTargets, termText } from './TimetableImportPage.tsx';

const timetable: Timetable = {
  year: 2026,
  semester: '2',
  subjects: [
    {
      name: '자료구조',
      code: 'SMP2010-01',
      professor: '김표본',
      meetings: [{ weekday: 1, start: '09:00', end: '10:30', place: '표본관 101' }],
      match: { id: 7, name: '자료구조 (지난번)', meetings: [] },
    },
    { name: '원격 강좌', code: 'SMP3001-01', professor: '', meetings: [], match: null },
  ],
};

describe('termText', () => {
  it('words the term Everytime gives', () => {
    expect(termText(2026, '2')).toBe('2026년 2학기');
    expect(termText(2026, 'S')).toBe('2026년 여름학기');
    expect(termText(2026, '겨울')).toBe('2026년 겨울학기');
    expect(termText(0, '')).toBe('');
  });
});

describe('the confirm screen', () => {
  it('starts a subject with a known course number as an update of that course and any other as a new course', () => {
    const choices = initialChoices(timetable);
    expect(choices.map((c) => c.target)).toEqual([7, NEW]);
    expect(chosenCourses(choices)).toEqual([
      {
        course_id: 7,
        name: '자료구조',
        code: 'SMP2010-01',
        professor: '김표본',
        meetings: [{ weekday: 1, start: '09:00', end: '10:30', place: '표본관 101' }],
      },
      { course_id: 0, name: '원격 강좌', code: 'SMP3001-01', professor: '', meetings: [] },
    ]);
  });

  it('sends nothing of a subject left out, and finds two subjects aimed at one course', () => {
    const [first, second] = initialChoices(timetable);
    if (!first || !second) throw new Error('two subjects expected');
    expect(chosenCourses([first, { ...second, target: SKIP }]).map((c) => c.course_id)).toEqual([7]);
    expect([...sharedTargets([first, { ...second, target: 7 }])]).toEqual([7]);
    expect(sharedTargets([first, second]).size).toBe(0);
  });
});
