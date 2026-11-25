import { describe, expect, it } from 'vitest';
import { parseRoute } from './route.ts';

describe('parseRoute', () => {
  it('reads the known addresses', () => {
    expect(parseRoute('')).toEqual({ page: 'courses' });
    expect(parseRoute('#/')).toEqual({ page: 'courses' });
    expect(parseRoute('#/courses/3')).toEqual({ page: 'course', id: 3 });
    expect(parseRoute('#/jobs/12')).toEqual({ page: 'job', id: 12 });
    expect(parseRoute('#/settings')).toEqual({ page: 'settings' });
  });

  it('treats anything else as missing instead of guessing', () => {
    for (const hash of [
      '#/courses',
      '#/courses/abc',
      '#/courses/0',
      '#/courses/-1',
      '#/courses/1.5',
      '#/courses/3/extra',
      '#/jobs/1e3',
      '#/admin',
      '#/settings/x',
      '#/courses/99999999999999999999',
    ]) {
      expect(parseRoute(hash), hash).toEqual({ page: 'missing' });
    }
  });
});
