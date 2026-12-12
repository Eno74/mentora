import { describe, expect, it } from 'vitest';
import { lmsCounts, lmsHealth, scheduleText, whenText } from './lms.ts';
import type { LmsStatus } from './model.ts';

const status = (over: Partial<LmsStatus>): LmsStatus => ({
  available: true,
  connected: true,
  name: '서울과학기술대학교',
  kind: 'ilos',
  signed_in: true,
  auto_login: false,
  recipe: false,
  busy: '',
  done: 0,
  total: 0,
  sync_weekday: -1,
  sync_time: '06:00',
  time_zone: 'Asia/Seoul',
  synced_at: 0,
  next_sync_at: 0,
  courses: [],
  deadlines: [],
  notices: [],
  links: [],
  captions: [],
  ...over,
});

describe('lmsHealth', () => {
  it('says a run under way before anything else', () => {
    expect(lmsHealth(status({ busy: 'sync', signed_in: false, problem: 'lms_busy' })).label).toBe('동기화 중');
  });
  it('asks to sign in again before showing the failure that the sign-out caused', () => {
    expect(lmsHealth(status({ signed_in: false, problem: 'lms_signed_out' }))).toEqual({
      label: '다시 로그인 필요',
      tone: 'warn',
    });
  });
  it('is an error while the last read failed, and fine otherwise', () => {
    expect(lmsHealth(status({ problem: 'lms_unreachable' })).tone).toBe('error');
    expect(lmsHealth(status({})).tone).toBe('ok');
  });
  it('needs a recipe for an LMS of no known kind until one is learned', () => {
    expect(lmsHealth(status({ kind: 'recipe', recipe: false })).label).toBe('읽는 방법 필요');
    expect(lmsHealth(status({ kind: 'recipe', recipe: true })).label).toBe('정상');
  });
});

describe('scheduleText', () => {
  it('names every day or the weekday', () => {
    expect(scheduleText({ sync_weekday: -1, sync_time: '06:00' })).toBe('매일 06:00');
    expect(scheduleText({ sync_weekday: 0, sync_time: '21:30' })).toBe('매주 일요일 21:30');
    expect(scheduleText({ sync_weekday: 6, sync_time: '07:05' })).toBe('매주 토요일 07:05');
  });
});

describe('lmsCounts', () => {
  it('adds the files taken from every course, and counts only the chosen courses', () => {
    const course = { code: '', professor: '', files: 0, suggested: 0, course_id: 0 };
    const counts = lmsCounts(
      status({
        courses: [
          { ...course, id: 'a', name: 'A', selected: true, imported: 4 },
          { ...course, id: 'b', name: 'B', selected: false, imported: 2 },
        ],
      }),
    );
    expect(counts).toEqual({ courses: 1, files: 6, deadlines: 0, notices: 0 });
  });
});

describe('whenText', () => {
  const now = new Date(2026, 11, 12, 18, 41).getTime();
  it('names yesterday, today and tomorrow, and the date further off', () => {
    expect(whenText(new Date(2026, 11, 12, 6, 0).getTime(), now)).toBe('오늘 오전 6:00');
    expect(whenText(new Date(2026, 11, 13, 6, 0).getTime(), now)).toBe('내일 오전 6:00');
    expect(whenText(new Date(2026, 11, 11, 23, 5).getTime(), now)).toBe('어제 오후 11:05');
    expect(whenText(new Date(2027, 0, 2, 6, 0).getTime(), now)).toBe('1월 2일 오전 6:00');
  });
});
