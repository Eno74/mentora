import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ImportanceChanges, NOTICE_MS, SETTLE_MS } from './importanceChanges.ts';
import type { CourseImportance, ImportanceResult } from './model.ts';

const replanned: ImportanceResult = { replanned: true, courses: [{ course_id: 1, name: 'OS', before: 160, after: 320 }] };

function setup(answer: (courses: CourseImportance[]) => Promise<ImportanceResult> = async () => replanned) {
  const sent: CourseImportance[][] = [];
  const undone: number[] = [];
  const changes = new ImportanceChanges(
    (courses) => {
      sent.push(courses);
      return answer(courses);
    },
    async () => {
      undone.push(1);
    },
    (failure) => String(failure),
  );
  return { changes, sent, undone };
}

describe('ImportanceChanges', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('saves clicks along the dots, and of several courses, once after the last click', async () => {
    const { changes, sent } = setup();
    changes.set(1, 2);
    await vi.advanceTimersByTimeAsync(SETTLE_MS - 1);
    changes.set(1, 4);
    changes.set(2, 1);
    await vi.advanceTimersByTimeAsync(SETTLE_MS - 1);
    changes.set(1, 5);
    expect(sent).toEqual([]);
    expect(changes.state.pending.get(1)).toBe(5);
    await vi.advanceTimersByTimeAsync(SETTLE_MS);
    expect(sent).toEqual([
      [
        { course_id: 1, importance: 5 },
        { course_id: 2, importance: 1 },
      ],
    ]);
    expect(changes.state.pending.size).toBe(0);
    expect(changes.state.notice).toEqual({ kind: 'replanned', courses: replanned.courses });
  });

  it('shows the picked value until the pages have the saved one', async () => {
    const { changes } = setup();
    const seen: (number | undefined)[] = [];
    changes.onChange(async () => {
      seen.push(changes.state.pending.get(1));
    });
    changes.set(1, 4);
    await vi.advanceTimersByTimeAsync(SETTLE_MS);
    expect(seen).toEqual([4]);
    expect(changes.state.pending.has(1)).toBe(false);
  });

  it('keeps a pick made while the last one is saved, and saves it after', async () => {
    let release = () => {};
    const { changes, sent } = setup((courses) => {
      const { promise, resolve } = Promise.withResolvers<ImportanceResult>();
      release = () => resolve(courses[0]?.importance === 2 ? replanned : { replanned: false, courses: [] });
      return promise;
    });
    changes.set(1, 2);
    await vi.advanceTimersByTimeAsync(SETTLE_MS);
    changes.set(1, 3);
    await vi.advanceTimersByTimeAsync(SETTLE_MS);
    expect(sent).toHaveLength(1);
    release();
    await vi.advanceTimersByTimeAsync(0);
    expect(changes.state.pending.get(1)).toBe(3);
    expect(sent).toHaveLength(2);
    release();
    await vi.advanceTimersByTimeAsync(0);
    expect(sent.map((s) => s[0]?.importance)).toEqual([2, 3]);
    expect(changes.state.pending.size).toBe(0);
  });

  it('undoes the replan once, and the notice goes after a while', async () => {
    const { changes, undone } = setup();
    let refreshed = 0;
    changes.onChange(() => {
      refreshed++;
    });
    changes.set(1, 5);
    await vi.advanceTimersByTimeAsync(SETTLE_MS);
    await changes.undo();
    expect(undone).toEqual([1]);
    expect(refreshed).toBe(2);
    expect(changes.state.notice).toEqual({ kind: 'undone' });
    await changes.undo();
    expect(undone).toEqual([1]);
    await vi.advanceTimersByTimeAsync(NOTICE_MS);
    expect(changes.state.notice).toBeNull();
  });

  it('says nothing when there was no plan to make again, and tells a failure', async () => {
    const quiet = setup(async () => ({ replanned: false, courses: [] }));
    quiet.changes.set(1, 2);
    await vi.advanceTimersByTimeAsync(SETTLE_MS);
    expect(quiet.changes.state.notice).toBeNull();

    const failing = setup(async () => {
      throw new Error('offline');
    });
    failing.changes.set(1, 2);
    await vi.advanceTimersByTimeAsync(SETTLE_MS);
    expect(failing.changes.state.notice).toEqual({ kind: 'failed', undo: false, message: 'Error: offline' });
    expect(failing.changes.state.pending.size).toBe(0);
  });
});
