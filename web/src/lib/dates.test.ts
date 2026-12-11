import { describe, expect, it } from 'vitest';
import { addDays, clock, dDay, daysBetween, minutesOf, monthStart, weekday, weekStart } from './dates.ts';

describe('dates', () => {
  it('moves across months, years and leap days', () => {
    expect(addDays('2026-01-31', 1)).toBe('2026-02-01');
    expect(addDays('2028-02-28', 1)).toBe('2028-02-29');
    expect(addDays('2026-12-31', 1)).toBe('2027-01-01');
    expect(addDays('2026-03-01', -1)).toBe('2026-02-28');
    expect(daysBetween('2026-12-25', '2027-01-08')).toBe(14);
  });

  it('starts weeks on Monday', () => {
    expect(weekday('2026-12-13')).toBe(0); // a Sunday
    expect(weekStart('2026-12-13')).toBe('2026-12-07');
    expect(weekStart('2026-12-07')).toBe('2026-12-07');
    expect(monthStart('2026-12-13')).toBe('2026-12-01');
  });

  it('reads and writes times of day', () => {
    expect(clock(9 * 60 + 5)).toBe('09:05');
    expect(minutesOf('23:59')).toBe(23 * 60 + 59);
    expect(minutesOf('24:00')).toBe(24 * 60);
    expect(minutesOf('24:01')).toBeNull();
    expect(minutesOf('9:00')).toBeNull();
    expect(dDay('2026-04-13', '2026-04-27')).toBe('D-14');
    expect(dDay('2026-04-13', '2026-04-13')).toBe('D-day');
  });
});
