import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PendingDeletes, UNDO_MS } from './pendingDeletes.ts';

describe('PendingDeletes', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('deletes only after the undo time, and not at all when undone', async () => {
    const removed: number[] = [];
    const deletes = new PendingDeletes(async (id) => {
      removed.push(id);
    });
    deletes.schedule(1, 'a.pdf');
    deletes.schedule(2, 'b.pdf');
    expect(deletes.entries.map((e) => e.id)).toEqual([1, 2]);
    await vi.advanceTimersByTimeAsync(UNDO_MS - 1);
    expect(removed).toEqual([]);
    expect(deletes.undo(2)).toBe(true);
    await vi.advanceTimersByTimeAsync(1);
    expect(removed).toEqual([1]);
    expect(deletes.entries).toEqual([]);
    // Too late to undo once it is deleted.
    expect(deletes.undo(1)).toBe(false);
  });

  it('sends what waits when the page is left, and shows a failed delete again', async () => {
    const failed: number[] = [];
    const deletes = new PendingDeletes(
      async (id) => {
        if (id === 2) throw new Error('offline');
      },
      (id, failure) => failure && failed.push(id),
    );
    deletes.schedule(1, 'a.pdf');
    deletes.schedule(2, 'b.pdf');
    deletes.flush();
    await vi.advanceTimersByTimeAsync(0);
    expect(failed).toEqual([2]);
    expect(deletes.entries).toEqual([]);
  });
});
