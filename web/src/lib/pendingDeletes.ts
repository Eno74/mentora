// A material deleted from its ⋯ menu leaves the page at once but is deleted on the server only after a few seconds,
// so "되돌리기" can still bring it back. Leaving the page sends the deletes still waiting.

export interface PendingDelete {
  id: number;
  name: string;
}

/** How long a delete can be undone. */
export const UNDO_MS = 6000;

type Remove = (id: number) => Promise<void>;

export class PendingDeletes {
  entries: readonly PendingDelete[] = [];
  private readonly timers = new Map<number, ReturnType<typeof setTimeout>>();
  private readonly listeners = new Set<() => void>();

  constructor(
    private readonly remove: Remove,
    private readonly onDeleted: (id: number, failure?: unknown) => void = () => {},
  ) {}

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  snapshot = (): readonly PendingDelete[] => this.entries;

  private set(entries: readonly PendingDelete[]): void {
    this.entries = entries;
    for (const listener of this.listeners) listener();
  }

  /** Hides the material and deletes it after UNDO_MS unless undone. */
  schedule(id: number, name: string): void {
    if (this.timers.has(id)) return;
    this.set([...this.entries, { id, name }]);
    this.timers.set(
      id,
      setTimeout(() => void this.commit(id), UNDO_MS),
    );
  }

  /** Brings the material back; false when it is already deleted. */
  undo(id: number): boolean {
    const timer = this.timers.get(id);
    if (timer === undefined) return false;
    clearTimeout(timer);
    this.timers.delete(id);
    this.set(this.entries.filter((e) => e.id !== id));
    return true;
  }

  /** Deletes everything still waiting now, as when the page is left. */
  flush(): void {
    for (const id of [...this.timers.keys()]) void this.commit(id);
  }

  private async commit(id: number): Promise<void> {
    const timer = this.timers.get(id);
    if (timer === undefined) return;
    clearTimeout(timer);
    this.timers.delete(id);
    try {
      await this.remove(id);
      this.set(this.entries.filter((e) => e.id !== id));
      this.onDeleted(id);
    } catch (failure) {
      // It was not deleted: show it again.
      this.set(this.entries.filter((e) => e.id !== id));
      this.onDeleted(id, failure);
    }
  }
}
