// The semesters a course list is grouped by: the first, the summer session, the second and the winter session of an
// academic year (internal/semester). The winter of 2025 runs into January and February of 2026.
import type { Course, TermSeason } from './model.ts';

export interface Term {
  year: number;
  season: TermSeason;
}

const SEASONS: TermSeason[] = ['1', 'summer', '2', 'winter'];

const SEASON_TEXT: Record<TermSeason, string> = { '1': '1학기', summer: '여름학기', '2': '2학기', winter: '겨울학기' };

/** What set a course's semester, as the settings say it. */
export const TERM_BY_TEXT: Record<Course['term_by'], string> = {
  user: '직접 정함',
  everytime: '에타 시간표에서',
  lms: '학교 LMS에서',
  syllabus: '강의계획서 날짜로',
  estimate: '과목 만든 날짜로 추정',
};

/** The semester of a day 'YYYY-MM-DD': March to June the first, July and August the summer, September to December the second, January and February the winter of the year before. */
export function termOf(day: string): Term {
  const year = Number(day.slice(0, 4));
  const month = Number(day.slice(5, 7));
  if (month >= 3 && month <= 6) return { year, season: '1' };
  if (month === 7 || month === 8) return { year, season: 'summer' };
  if (month >= 9) return { year, season: '2' };
  return { year: year - 1, season: 'winter' };
}

/** The course's semester; null when it has none. */
export function courseTerm(course: Course): Term | null {
  return course.term_year > 0 && course.term_season ? { year: course.term_year, season: course.term_season } : null;
}

/** "2026 2학기", "2025 겨울학기"; '학기 없음' for none. */
export function termLabel(term: Term | null): string {
  return term ? `${term.year} ${SEASON_TEXT[term.season]}` : '학기 없음';
}

/** Orders semesters, later ones larger; 0 for none. Also the key a semester is kept by. */
export function termKey(term: Term | null): number {
  return term ? term.year * 10 + SEASONS.indexOf(term.season) + 1 : 0;
}

/** The value of a semester in a <select>: "2026-2", "2026-summer"; '' for none. */
export function termValue(term: Term | null): string {
  return term ? `${term.year}-${term.season}` : '';
}

export function parseTermValue(value: string): Term | null {
  const [year, season] = value.split('-');
  return year && SEASONS.includes(season as TermSeason) ? { year: Number(year), season: season as TermSeason } : null;
}

/** The semesters to choose from, latest first: the year after `now`'s to four years before, and `also` when it is out of that range. */
export function termChoices(now: Term, also: Term | null = null): Term[] {
  const out: Term[] = [];
  for (let year = now.year + 1; year >= now.year - 4; year--)
    for (const season of [...SEASONS].reverse()) out.push({ year, season });
  if (also && !out.some((t) => termKey(t) === termKey(also))) out.push(also);
  return out.sort((a, b) => termKey(b) - termKey(a));
}

export interface TermGroup {
  /** termKey of the semester; 0 for the courses without one. */
  key: number;
  term: Term | null;
  courses: Course[];
}

/** The courses by semester, the latest first and those without one last; each group keeps the order of `courses`. */
export function groupByTerm(courses: Course[]): TermGroup[] {
  const groups = new Map<number, TermGroup>();
  for (const course of courses) {
    const term = courseTerm(course);
    const key = termKey(term);
    const group = groups.get(key) ?? { key, term, courses: [] };
    group.courses.push(course);
    groups.set(key, group);
  }
  return [...groups.values()].sort((a, b) =>
    (a.key === 0) !== (b.key === 0) ? (a.key === 0 ? 1 : -1) : b.key - a.key,
  );
}

/**
 * The groups open: each as the student last left it, else open unless it is a semester before `now`. Between
 * semesters, when only past ones have courses, the latest of them is open too.
 */
export function openGroups(groups: TermGroup[], now: Term, saved: Record<string, boolean>): Set<number> {
  const nowKey = termKey(now);
  const open = new Set<number>();
  for (const g of groups) if (saved[g.key] ?? (g.key === 0 || g.key >= nowKey)) open.add(g.key);
  const latest = groups[0];
  if (latest && latest.key !== 0 && latest.key < nowKey && saved[latest.key] === undefined) open.add(latest.key);
  return open;
}

const OPEN_KEY = 'courses.openTerms';

/** The groups the student opened or shut on the course list, by termKey. */
export function loadOpenTerms(store: Pick<Storage, 'getItem'> = localStorage): Record<string, boolean> {
  try {
    const saved: unknown = JSON.parse(store.getItem(OPEN_KEY) ?? '{}');
    return saved && typeof saved === 'object' ? (saved as Record<string, boolean>) : {};
  } catch {
    return {};
  }
}

export function saveOpenTerms(saved: Record<string, boolean>, store: Pick<Storage, 'setItem'> = localStorage): void {
  store.setItem(OPEN_KEY, JSON.stringify(saved));
}
