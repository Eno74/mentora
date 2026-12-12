// A course's importance, picked on five dots, is saved a moment after the last click, so clicking along the dots
// saves (and makes the plan again) once. Changes of several courses within that moment go together. The plan made
// again is announced with how each course's minutes moved, and can be undone once from the notice.
import type { CourseImportance, Importance, ImportanceResult, ImportanceShift } from './model.ts';

/** How long after the last click the importance is saved. */
export const SETTLE_MS = 800;
/** How long the notice of a plan made again stays. */
export const NOTICE_MS = 10000;

export type ImportanceNotice =
  /** The plan was made again; it can be undone. */
  | { kind: 'replanned'; courses: ImportanceShift[] }
  | { kind: 'undone' }
  /** Saving (`undo` false) or undoing failed. */
  | { kind: 'failed'; undo: boolean; message: string };

export interface ImportanceState {
  /** Importance picked and not yet saved, by course. */
  pending: ReadonlyMap<number, Importance>;
  notice: ImportanceNotice | null;
  busy: boolean;
}

type Send = (courses: CourseImportance[], keepalive: boolean) => Promise<ImportanceResult>;
/** Reloads what a page shows; a promise is awaited before the picked values give way to the saved ones. */
type Refresh = () => unknown;

export class ImportanceChanges {
  state: ImportanceState = { pending: new Map(), notice: null, busy: false };
  private settle: ReturnType<typeof setTimeout> | undefined;
  private hide: ReturnType<typeof setTimeout> | undefined;
  private queue: Promise<void> = Promise.resolve();
  private readonly listeners = new Set<() => void>();
  private readonly refreshes = new Set<Refresh>();

  constructor(
    private readonly send: Send,
    private readonly undoLast: () => Promise<void>,
    private readonly explain: (failure: unknown) => string,
  ) {}

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  snapshot = (): ImportanceState => this.state;

  /** Has refresh run (and awaited) after the importance or the plan changed on the server. */
  onChange(refresh: Refresh): () => void {
    this.refreshes.add(refresh);
    return () => this.refreshes.delete(refresh);
  }

  /** Picks an importance for a course; it is saved SETTLE_MS after the last pick. */
  set(courseId: number, importance: Importance): void {
    const pending = new Map(this.state.pending);
    pending.set(courseId, importance);
    this.update({ pending });
    clearTimeout(this.settle);
    this.settle = setTimeout(() => void this.flush(), SETTLE_MS);
  }

  /** Saves what is picked now, as when the page is left (`keepalive`). One save runs at a time. */
  flush(keepalive = false): Promise<void> {
    clearTimeout(this.settle);
    this.settle = undefined;
    this.queue = this.queue.then(() => this.save(keepalive));
    return this.queue;
  }

  /** Puts back the importance and the plan from before the last change, once. */
  undo(): Promise<void> {
    if (this.state.notice?.kind !== 'replanned') return this.queue;
    this.show(null);
    this.queue = this.queue.then(async () => {
      this.update({ busy: true });
      try {
        await this.undoLast();
        await this.refreshAll();
        this.show({ kind: 'undone' });
      } catch (failure) {
        this.show({ kind: 'failed', undo: true, message: this.explain(failure) });
      } finally {
        this.update({ busy: false });
      }
    });
    return this.queue;
  }

  dismiss(): void {
    this.show(null);
  }

  private async save(keepalive: boolean): Promise<void> {
    const sent = new Map(this.state.pending);
    if (sent.size === 0) return;
    this.update({ busy: true });
    let notice: ImportanceNotice | null = null;
    try {
      const result = await this.send(
        [...sent].map(([course_id, importance]) => ({ course_id, importance })),
        keepalive,
      );
      if (result.replanned) notice = { kind: 'replanned', courses: result.courses };
      await this.refreshAll();
    } catch (failure) {
      notice = { kind: 'failed', undo: false, message: this.explain(failure) };
    }
    // What was picked again while this was saved waits for its own save.
    const pending = new Map(this.state.pending);
    for (const [course, importance] of sent) if (pending.get(course) === importance) pending.delete(course);
    this.update({ pending, busy: false });
    if (notice) this.show(notice);
  }

  private async refreshAll(): Promise<void> {
    // A page that fails to reload shows its own error; the change itself went through.
    await Promise.allSettled([...this.refreshes].map(async (refresh) => refresh()));
  }

  private show(notice: ImportanceNotice | null): void {
    clearTimeout(this.hide);
    this.update({ notice });
    if (notice) this.hide = setTimeout(() => this.update({ notice: null }), NOTICE_MS);
  }

  private update(change: Partial<ImportanceState>): void {
    this.state = { ...this.state, ...change };
    for (const listener of this.listeners) listener();
  }
}
