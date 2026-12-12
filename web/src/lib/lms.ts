// The words of the school LMS settings: what state a connection is in, when it reads, and what it has brought in.
import { dayOf, daysBetween } from './dates.ts';
import type { KeyTone } from './llmApi.ts';
import type { LmsStatus } from './model.ts';

export const weekdays = ['일', '월', '화', '수', '목', '금', '토'];

export interface LmsHealth {
  label: string;
  tone: KeyTone;
}

/** The state of a connected LMS in a word: what the badge of its card says. */
export function lmsHealth(status: LmsStatus): LmsHealth {
  if (status.busy !== '') return { label: status.busy === 'learn' ? '배우는 중' : '동기화 중', tone: 'muted' };
  if (!status.signed_in) return { label: '다시 로그인 필요', tone: 'warn' };
  if (status.kind === 'recipe' && !status.recipe) return { label: '읽는 방법 필요', tone: 'warn' };
  if (status.problem) return { label: '오류', tone: 'error' };
  return { label: '정상', tone: 'ok' };
}

/** When the server reads by itself: "매일 06:00", "매주 월요일 21:30". */
export function scheduleText(status: Pick<LmsStatus, 'sync_weekday' | 'sync_time'>): string {
  const day = status.sync_weekday < 0 ? '매일' : `매주 ${weekdays[status.sync_weekday] ?? ''}요일`;
  return `${day} ${status.sync_time}`;
}

export interface LmsCounts {
  /** Courses chosen to sync. */
  courses: number;
  /** Files taken into Mentora courses, all told. */
  files: number;
  /** Deadlines waiting for the student to put them in the planner or not. */
  deadlines: number;
  notices: number;
}

export function lmsCounts(status: LmsStatus): LmsCounts {
  let files = 0;
  let courses = 0;
  for (const c of status.courses) {
    files += c.imported;
    if (c.selected) courses++;
  }
  return { courses, files, deadlines: status.deadlines.length, notices: status.notices.length };
}

const nearDays: Record<string, string> = { '-1': '어제', '0': '오늘', '1': '내일' };

/** A moment near now, short enough for a card: "오늘 오후 6:41", "내일 오전 6:00", "12월 9일 오전 6:00". */
export function whenText(ms: number, now = Date.now()): string {
  const at = new Date(ms);
  const day = dayOf(at);
  const name = nearDays[String(daysBetween(dayOf(new Date(now)), day))] ?? `${at.getMonth() + 1}월 ${at.getDate()}일`;
  return `${name} ${at.toLocaleTimeString('ko-KR', { timeStyle: 'short' })}`;
}

/** The host of an LMS address, for a line under the school's name. */
export function lmsHost(url: string | undefined): string {
  if (!url) return '';
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

/** Schools whose LMS Mentora has been checked against: picked, they fill in the address and the kind. */
export const knownSchools: { name: string; url: string; kind: string }[] = [
  { name: '서울과학기술대학교', url: 'https://eclass.seoultech.ac.kr/ilos/main/main_form.acl', kind: 'ilos' },
];
