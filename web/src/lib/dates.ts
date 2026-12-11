// Calendar arithmetic on 'YYYY-MM-DD' strings in the student's own time zone. The planner itself runs on
// the server; the page only names days and moves between them.

const pad = (n: number) => String(n).padStart(2, '0');

/** The day of a Date in local time. */
export function dayOf(date: Date): string {
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

export function today(): string {
  return dayOf(new Date());
}

/** Minutes of today already gone. */
export function nowMinutes(): number {
  const now = new Date();
  return now.getHours() * 60 + now.getMinutes();
}

function parse(day: string): Date {
  const [y = 1970, m = 1, d = 1] = day.split('-').map(Number);
  return new Date(y, m - 1, d);
}

export function addDays(day: string, n: number): string {
  const date = parse(day);
  date.setDate(date.getDate() + n);
  return dayOf(date);
}

/** Whole days from one day to another (negative when `to` is earlier). */
export function daysBetween(from: string, to: string): number {
  return Math.round((parse(to).getTime() - parse(from).getTime()) / 86_400_000);
}

/** 0 is Sunday. */
export function weekday(day: string): number {
  return parse(day).getDay();
}

/** The Monday of the week holding `day`. */
export function weekStart(day: string): string {
  return addDays(day, -((weekday(day) + 6) % 7));
}

export function monthStart(day: string): string {
  return `${day.slice(0, 7)}-01`;
}

export const WEEKDAYS = ['일', '월', '화', '수', '목', '금', '토'];

/** "4월 13일 월요일" */
export function dayLabel(day: string): string {
  const d = parse(day);
  return `${d.getMonth() + 1}월 ${d.getDate()}일 ${WEEKDAYS[d.getDay()]}요일`;
}

/** "4월 13일" */
export function shortDay(day: string): string {
  const d = parse(day);
  return `${d.getMonth() + 1}월 ${d.getDate()}일`;
}

/** Minutes after midnight as "HH:MM". */
export function clock(minutes: number): string {
  return `${pad(Math.floor(minutes / 60))}:${pad(minutes % 60)}`;
}

/** "HH:MM" as minutes after midnight, or null. */
export function minutesOf(text: string): number | null {
  const m = /^(\d{2}):(\d{2})$/.exec(text);
  if (!m) return null;
  const minutes = Number(m[1]) * 60 + Number(m[2]);
  return Number(m[2]) < 60 && minutes <= 24 * 60 ? minutes : null;
}

/** "D-3", "D-day", "D+2" */
export function dDay(from: string, to: string): string {
  const n = daysBetween(from, to);
  if (n === 0) return 'D-day';
  return n > 0 ? `D-${n}` : `D+${-n}`;
}
