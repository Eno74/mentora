// What the course's home lays out: its weeks with their materials, notes and dates, the filter over them, the alerts
// above them and the semester the course is in. Pure, so the page only draws it.
import { addDays, daysBetween } from './dates.ts';
import { isActive } from './messages.ts';
import type { CourseEvent, CourseHomeDetail, Job, LmsVideo, Material, Transcript, WeekPages } from './model.ts';

/** What the filter chips pick: an item's types. A material with a lecture note is also a note, with a transcript also a transcript. */
export type ItemType = 'material' | 'note' | 'transcript' | 'assignment' | 'exam' | 'video';
/** 'active': a job of the item is running. 'open': checkable and not checked yet. */
export type ItemStatus = 'active' | 'open';

export const ITEM_TYPES: Record<ItemType, string> = {
  material: '자료',
  note: '노트',
  transcript: '녹취',
  assignment: '과제',
  exam: '시험',
  video: '영상',
};
export const ITEM_STATUSES: Record<ItemStatus, string> = { active: '진행 중', open: '안 끝남' };

export type BoardItem =
  | {
      kind: 'material';
      key: string;
      material: Material;
      /** The newest lecture note job of the material. */
      note: Job | undefined;
      transcripts: Transcript[];
      studied: boolean;
      types: ItemType[];
      active: boolean;
      /** The pages of the material the week went through, when it runs over several weeks. */
      pages?: WeekPages;
    }
  | { kind: 'summary'; key: string; job: Job; types: ItemType[]; active: boolean }
  | { kind: 'event'; key: string; event: CourseEvent; done: boolean; types: ItemType[]; active: boolean }
  /** An online lecture of the school LMS: its title and week only. */
  | { kind: 'video'; key: string; video: LmsVideo; types: ItemType[]; active: boolean };

export interface BoardSection {
  /** 0 for what belongs to no week. */
  week: number;
  /** First and last day of the week, '' when the week has no date. */
  from: string;
  to: string;
  topic: string;
  question: string;
  items: BoardItem[];
}

function eventType(e: CourseEvent): ItemType[] {
  if (e.kind === 'exam' || e.kind === 'quiz') return ['exam'];
  if (e.kind === 'assignment') return ['assignment'];
  return [];
}

/**
 * The course's weeks in order, each with its materials, the summary notes made from them, the events dated in it and
 * the school LMS's online lectures of that week, and a last section (week 0) with what no week holds. Weeks with
 * nothing in them are kept: the syllabus names them. A week the table lacks but an online lecture names is added. A
 * lecture PDF that runs over several weeks is in each week it has pages in, with those pages, and only there.
 */
export function boardSections(course: CourseHomeDetail): BoardSection[] {
  const studied = new Set(course.marks.materials);
  const done = new Set(course.marks.events);
  const byId = new Map(course.material_list.map((m) => [m.id, m]));

  const split = new Set(course.week_pages.map((p) => p.material_id));
  const materialItem = (m: Material, week: number, pages?: WeekPages): BoardItem => {
    const note = course.jobs.find((j) => j.kind === 'lecture_note' && j.material_ids[0] === m.id);
    const ts = course.transcripts.filter((t) => t.materials.some((tm) => tm.id === m.id));
    const types: ItemType[] = ['material'];
    if (note?.status === 'done') types.push('note');
    if (ts.length > 0) types.push('transcript');
    const active =
      (note !== undefined && isActive(note)) ||
      course.jobs.some((j) => j.kind === 'transcript_map' && isActive(j) && ts.some((t) => t.job_id === j.id));
    return {
      kind: 'material',
      key: `${week}:m${m.id}`,
      material: m,
      note,
      transcripts: ts,
      studied: studied.has(m.id),
      types,
      active,
      ...(pages ? { pages } : {}),
    };
  };
  const summaryItem = (j: Job, week: number): BoardItem => ({
    kind: 'summary',
    key: `${week}:j${j.id}`,
    job: j,
    types: ['note'],
    active: isActive(j),
  });
  const eventItem = (e: CourseEvent): BoardItem => ({
    kind: 'event',
    key: `e${e.id}`,
    event: e,
    done: done.has(e.id),
    types: eventType(e),
    active: false,
  });

  const videosByWeek = new Map<number, BoardItem[]>();
  course.lms_videos.forEach((v, i) => {
    const list = videosByWeek.get(v.week) ?? [];
    list.push({ kind: 'video', key: `${v.week}:v${i}`, video: v, types: ['video'], active: false });
    videosByWeek.set(v.week, list);
  });
  const tableWeeks = new Set(course.weeks.map((w) => w.week));
  const videoWeeks = [...videosByWeek.keys()].filter((w) => w > 0 && !tableWeeks.has(w));
  const weeks = [
    ...course.weeks,
    ...videoWeeks.map((week) => ({ week, date: '', topic: '', question: '', material_ids: [] })),
  ].sort((a, b) => a.week - b.week);
  const placedMaterials = new Set<number>();
  const placedEvents = new Set<number>();
  const placedJobs = new Set<number>();
  const summaries = course.jobs.filter((j) => j.kind === 'summary' && j.status === 'done');

  const sections: BoardSection[] = weeks.map((w) => {
    const to = w.date ? addDays(w.date, 6) : '';
    const items: BoardItem[] = [];
    const ranges = course.week_pages.filter((p) => p.week === w.week);
    const ids = [...w.material_ids, ...ranges.map((p) => p.material_id).filter((id) => !w.material_ids.includes(id))];
    for (const id of ids) {
      const m = byId.get(id);
      const pages = ranges.find((p) => p.material_id === id);
      if (!m || (split.has(id) && !pages)) continue;
      placedMaterials.add(id);
      items.push(materialItem(m, w.week, pages));
    }
    for (const j of summaries) {
      if (j.material_ids.some((id) => w.material_ids.includes(id))) {
        placedJobs.add(j.id);
        items.push(summaryItem(j, w.week));
      }
    }
    if (w.date) {
      for (const e of course.events) {
        if (!placedEvents.has(e.id) && e.date && w.date <= e.date && e.date <= to) {
          placedEvents.add(e.id);
          items.push(eventItem(e));
        }
      }
    }
    items.push(...(videosByWeek.get(w.week) ?? []));
    return { week: w.week, from: w.date, to, topic: w.topic, question: w.question, items };
  });

  const rest: BoardItem[] = [
    ...course.material_list.filter((m) => !placedMaterials.has(m.id)).map((m) => materialItem(m, 0)),
    ...summaries.filter((j) => !placedJobs.has(j.id)).map((j) => summaryItem(j, 0)),
    ...course.events.filter((e) => !placedEvents.has(e.id)).map(eventItem),
    ...(videosByWeek.get(0) ?? []),
  ];
  if (rest.length > 0) sections.push({ week: 0, from: '', to: '', topic: '', question: '', items: rest });
  return sections;
}

/** Whether an item passes the chips: any of the chosen types (none chosen: every type) and every chosen status. */
export function itemMatches(item: BoardItem, types: ReadonlySet<ItemType>, statuses: ReadonlySet<ItemStatus>): boolean {
  if (types.size > 0 && !item.types.some((t) => types.has(t))) return false;
  if (statuses.has('active') && !item.active) return false;
  if (statuses.has('open')) {
    if (item.kind === 'material' && item.studied) return false;
    if (item.kind === 'event' && item.done) return false;
    if (item.kind === 'summary' || item.kind === 'video') return false;
  }
  return true;
}

/** The section holding `day`, the week to open the page at. */
export function currentWeek(sections: readonly BoardSection[], day: string): number {
  return sections.find((s) => s.from && s.from <= day && day <= s.to)?.week ?? 0;
}

/** Exams, quizzes and assignments not checked off, due from today to `days` days on, soonest first. */
export function upcomingEvents(course: CourseHomeDetail, day: string, days = 14): CourseEvent[] {
  const done = new Set(course.marks.events);
  return course.events
    .filter((e) => e.kind !== 'other' && e.date && !done.has(e.id))
    .filter((e) => {
      const n = daysBetween(day, e.date);
      return n >= 0 && n <= days;
    })
    .sort((a, b) => (a.date + a.time).localeCompare(b.date + b.time));
}

/** The nearest exam or quiz from today on that is not checked off. */
export function nextExam(course: CourseHomeDetail, day: string): CourseEvent | undefined {
  const done = new Set(course.marks.events);
  return course.events
    .filter((e) => (e.kind === 'exam' || e.kind === 'quiz') && e.date >= day && !done.has(e.id))
    .sort((a, b) => (a.date + a.time).localeCompare(b.date + b.time))[0];
}

/**
 * "2026년 2학기": the semester the course's first week (else `day`) falls in. March to July is the first semester,
 * August to January the second; January belongs to the year before.
 */
export function semesterText(course: CourseHomeDetail, day: string): string {
  const first =
    course.weeks
      .map((w) => w.date)
      .filter(Boolean)
      .sort()[0] ?? day;
  const year = Number(first.slice(0, 4));
  const month = Number(first.slice(5, 7));
  if (month === 1) return `${year - 1}년 2학기`;
  return month >= 2 && month <= 7 ? `${year}년 1학기` : `${year}년 2학기`;
}
