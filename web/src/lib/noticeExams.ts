// What an LMS notice announces against the course's event it changes: the values that differ, which of them to take
// by default, and the event to save once the student chose. The server applies exactly the event it is sent.
import type { CourseEvent, NoticeExam } from './model.ts';

export type NoticeField = 'date' | 'place' | 'scope' | 'format' | 'weight';

export const NOTICE_FIELDS: Record<NoticeField, string> = {
  date: '날짜·시각',
  place: '장소',
  scope: '범위',
  format: '방식',
  weight: '비중',
};

/** The part of an event or a notice's exam a field compares. */
type Values = Pick<
  CourseEvent,
  'date' | 'time' | 'place' | 'scope_from' | 'scope_to' | 'scope_text' | 'format' | 'weight'
>;

/** One value as the screen writes it; '' when there is none. */
export function fieldText(v: Values, field: NoticeField): string {
  switch (field) {
    case 'date':
      return [v.date, v.time].filter(Boolean).join(' ');
    case 'place':
      return v.place;
    case 'scope':
      return [v.scope_from > 0 ? `${v.scope_from}–${v.scope_to}주차` : '', v.scope_text].filter(Boolean).join(' · ');
    case 'format':
      return v.format;
    case 'weight':
      return v.weight > 0 ? `${v.weight}%` : '';
  }
}

/** Whether the notice says something of the field that the event does not have as it is. */
function differs(n: Values, e: Values | undefined, field: NoticeField): boolean {
  switch (field) {
    case 'date':
      return n.date !== '' && (e === undefined || n.date !== e.date || (n.time !== '' && n.time !== e.time));
    case 'scope':
      return (
        (n.scope_from > 0 && (e === undefined || n.scope_from !== e.scope_from || n.scope_to !== e.scope_to)) ||
        (n.scope_text !== '' && (e === undefined || n.scope_text !== e.scope_text))
      );
    case 'weight':
      return n.weight > 0 && (e === undefined || n.weight !== e.weight);
    default:
      return n[field] !== '' && (e === undefined || n[field] !== e[field]);
  }
}

/** The fields the notice changes of the event (of a new one, every field it gives), in the screen's order. */
export function changedFields(n: Values, e: Values | undefined): NoticeField[] {
  return (Object.keys(NOTICE_FIELDS) as NoticeField[]).filter((f) => differs(n, e, f));
}

/**
 * The fields taken from the notice unless the student says otherwise: all of them when the notice is the one to
 * follow (newer than the event, which nobody edited by hand, or a new event); otherwise only the values the event
 * lacks, as filling a blank overwrites nothing.
 */
export function defaultTaken(n: NoticeExam, e: CourseEvent | undefined): Set<NoticeField> {
  const fields = changedFields(n, e);
  if (!e || n.recommend) return new Set(fields);
  return new Set(fields.filter((f) => fieldText(e, f) === ''));
}

/** A new event as the notice announces it. */
function fromNotice(n: NoticeExam): CourseEvent {
  return {
    id: 0,
    course_id: n.course_id,
    kind: n.kind,
    title: n.title,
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
  };
}

/**
 * The event to save: the course's event (or a new one named as the notice names it) with the taken fields set from
 * `n`, which holds what the student corrected. A date taken without a time keeps the event's time.
 */
export function mergeNotice(n: NoticeExam, e: CourseEvent | undefined, taken: ReadonlySet<NoticeField>): CourseEvent {
  const out = { ...(e ?? fromNotice(n)) };
  if (taken.has('date') && n.date) {
    out.date = n.date;
    if (n.time) out.time = n.time;
  }
  if (taken.has('place')) out.place = n.place;
  if (taken.has('scope')) {
    if (n.scope_from > 0) {
      out.scope_from = n.scope_from;
      out.scope_to = n.scope_to;
    }
    if (n.scope_text) out.scope_text = n.scope_text;
  }
  if (taken.has('format')) out.format = n.format;
  if (taken.has('weight')) out.weight = n.weight;
  return out;
}

export const NOTICE_WHY: Record<NoticeExam['why'], string> = {
  new: '과목에 없는 새 일정입니다.',
  newer: '공지가 강의계획서 일정보다 나중에 올라와 공지 값을 추천합니다.',
  older: '지금 일정이 이 공지보다 나중에 정해져 지금 값을 추천합니다. 고를 수는 있습니다.',
  edited: '손으로 고친 일정이라 덮어쓰지 않고 제안만 합니다. 빈 칸만 채우도록 골라 두었습니다.',
};

/** "중간고사 공지 · 10월 1일 게시": where the values came from, for the link to the notice. */
export function noticeSourceText(title: string, posted: string): string {
  const day = posted.slice(0, 10);
  if (!day) return title;
  const [, m = '', d = ''] = day.split('-');
  return `${title} · ${Number(m)}월 ${Number(d)}일 게시`;
}

/** The events of which a notice's exam waits for the student: their "공지로 바뀜" badge. */
export function noticeChanged(list: readonly NoticeExam[]): Set<number> {
  return new Set(list.filter((n) => n.event_id > 0).map((n) => n.event_id));
}
