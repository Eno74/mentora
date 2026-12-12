import { describe, expect, it } from 'vitest';
import type { Course } from './model.ts';
import { groupByTerm, openGroups, termChoices, termLabel, termOf } from './semester.ts';

const course = (id: number, term_year: number, term_season: Course['term_season']): Course => ({
  id,
  name: `c${id}`,
  created_at: 0,
  materials: 0,
  term_year,
  term_season,
  term_by: 'estimate',
});

describe('semesters', () => {
  it('takes the semester of a day, January and February the winter of the year before', () => {
    expect(['2026-03-02', '2026-07-15', '2026-12-12', '2027-02-10'].map((d) => termLabel(termOf(d)))).toEqual([
      '2026 1학기',
      '2026 여름학기',
      '2026 2학기',
      '2026 겨울학기',
    ]);
  });

  it('groups courses latest semester first, a winter after the second, those without one last', () => {
    const groups = groupByTerm([
      course(1, 0, ''),
      course(2, 2026, '1'),
      course(3, 2025, 'winter'),
      course(4, 2026, '2'),
      course(5, 2026, 'summer'),
      course(6, 2026, '2'),
    ]);
    expect(groups.map((g) => [termLabel(g.term), g.courses.map((c) => c.id)])).toEqual([
      ['2026 2학기', [4, 6]],
      ['2026 여름학기', [5]],
      ['2026 1학기', [2]],
      ['2025 겨울학기', [3]],
      ['학기 없음', [1]],
    ]);
  });

  it('opens only the semester of today and those without one, unless the student left a group otherwise', () => {
    const groups = groupByTerm([course(1, 2026, '2'), course(2, 2026, '1'), course(3, 0, '')]);
    const now = { year: 2026, season: '2' } as const;
    const label = (open: Set<number>) => groups.filter((g) => open.has(g.key)).map((g) => termLabel(g.term));
    expect(label(openGroups(groups, now, {}))).toEqual(['2026 2학기', '학기 없음']);
    expect(label(openGroups(groups, now, { 20263: false, 20261: true }))).toEqual(['2026 1학기', '학기 없음']);
  });

  it('opens the latest past semester when today is between semesters', () => {
    const groups = groupByTerm([course(1, 2026, '2'), course(2, 2026, '1')]);
    const winter = { year: 2026, season: 'winter' } as const;
    expect([...openGroups(groups, winter, {})]).toEqual([groups[0]?.key]);
    expect([...openGroups(groups, winter, { [groups[0]?.key ?? 0]: false })]).toEqual([]);
  });

  it('offers the year after down to four years before, and a course semester outside them', () => {
    const choices = termChoices({ year: 2026, season: '2' }, { year: 2019, season: '1' });
    expect(termLabel(choices[0] ?? null)).toBe('2027 겨울학기');
    expect(termLabel(choices.at(-2) ?? null)).toBe('2022 1학기');
    expect(termLabel(choices.at(-1) ?? null)).toBe('2019 1학기');
  });
});
