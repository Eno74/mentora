// The course's assignments, exams, quizzes and projects as the top of its home lists them: each with its kind, when it
// is, how far off, its submission as the school LMS shows it, where it comes from and the files that go with it.
import { daysBetween } from './dates.ts';
import type { CourseEvent, CourseHomeDetail, Material } from './model.ts';

export type TaskKind = '과제' | '시험' | '퀴즈' | '프로젝트' | '발표' | '기타';

/** 'submitted' and 'missing' as the LMS shows them; 'over' past without either; 'done' checked off. */
export type TaskState = '' | 'submitted' | 'missing' | 'over' | 'done';

export interface Task {
  event: CourseEvent;
  kind: TaskKind;
  state: TaskState;
  /** Where the LMS opens it ('' when it did not come from an LMS deadline). */
  lmsUrl: string;
  /** The materials that go with it. */
  files: Material[];
  /** Over, or checked off: folded away below the rest. */
  past: boolean;
}

export const TASK_STATES: Record<Exclude<TaskState, ''>, string> = {
  submitted: '제출',
  missing: '미제출',
  over: '지남',
  done: '끝남',
};

/** What an event is, in the words of a student's list: an 'other' event by its name. */
export function taskKind(e: Pick<CourseEvent, 'kind' | 'title'>): TaskKind {
  switch (e.kind) {
    case 'assignment':
      return '과제';
    case 'exam':
      return '시험';
    case 'quiz':
      return '퀴즈';
  }
  if (e.title.includes('발표') || /presentation/i.test(e.title)) return '발표';
  if (e.title.includes('프로젝트') || /project/i.test(e.title)) return '프로젝트';
  return '기타';
}

/** Whether a material goes with one of the course's events (one deleted since is no event). */
export function withEvent(m: Material, events: readonly CourseEvent[]): boolean {
  return m.event_id > 0 && events.some((e) => e.id === m.event_id);
}

/**
 * The course's events as tasks: the ones ahead first, soonest first, then those without a date; the ones over or
 * checked off last, the latest first.
 */
export function courseTasks(course: CourseHomeDetail, day: string): Task[] {
  const done = new Set(course.marks.events);
  const lms = new Map(course.task_lms.map((t) => [t.event_id, t]));
  const tasks = course.events.map((event): Task => {
    const from = lms.get(event.id);
    const over = event.date !== '' && daysBetween(day, event.date) < 0;
    let state: TaskState = from?.state ?? '';
    if (done.has(event.id)) state = state === 'submitted' ? 'submitted' : 'done';
    else if (over && state !== 'submitted') state = state === 'missing' ? 'missing' : 'over';
    return {
      event,
      kind: taskKind(event),
      state,
      lmsUrl: from?.url ?? '',
      files: course.material_list.filter((m) => m.event_id === event.id),
      past: over || done.has(event.id),
    };
  });
  const when = (t: Task) => `${t.event.date || '9999-99-99'} ${t.event.time || '99:99'}`;
  return tasks.sort((a, b) => {
    if (a.past !== b.past) return a.past ? 1 : -1;
    return a.past ? when(b).localeCompare(when(a)) : when(a).localeCompare(when(b));
  });
}
