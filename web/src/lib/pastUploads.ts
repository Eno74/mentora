// Past exams uploaded several at once ("기출 여러 개 한 번에 올리기"). Each draft (one document or text, or pictures
// of one exam's pages) is sent on its own, a few at a time; once in, its questions are asked to be read, which puts it
// in the student's line on the server: the server reads the line a few at a time, with or without the page open.
import { ApiError, type UploadProgress } from './api.ts';
import type { PastExam, PastMeta } from './model.ts';
import type { PastDraft } from './pastExams.ts';

/** The requests an upload makes (api.ts). */
export interface PastSender {
  uploadPastExam(courseId: number, meta: PastMeta, file: File, progress?: UploadProgress): Promise<PastExam>;
  addPastPicture(examId: number, file: File, progress?: UploadProgress): Promise<PastExam>;
  deletePastExam(id: number): Promise<void>;
  extractPastExam(id: number, provider: string): Promise<PastExam>;
}

/** waiting: its turn has not come; uploading: its files are being sent; reading: the server reads the last of them. */
export type PastUploadState = 'waiting' | 'uploading' | 'reading' | 'done' | 'failed';

export interface PastUpload {
  key: number;
  courseId: number;
  draft: PastDraft;
  /** The provider whose key reads its questions once it is in; '' to upload it only. */
  provider: string;
  state: PastUploadState;
  /** Bytes of its files that have left the browser, and of all of them. */
  sent: number;
  size: number;
  /** Until when (ms since the epoch) it waits because the server asked it to; 0 when it does not. */
  pausedUntil: number;
  /** The exam it made, once in. */
  exam?: PastExam;
  /** Why it did not get in. */
  problem?: ApiError;
  /** Why the reading of its questions was not started, though it got in. */
  extractProblem?: ApiError;
  /** It got in, and the reading of its questions is being asked for. */
  asking?: boolean;
}

/** Reasons that sending the same files again cannot change. */
const FINAL = [
  'unsupported_type',
  'too_large',
  'too_many_pages',
  'too_much_text',
  'past_exam_too_long',
  'past_exam_mixed',
  'too_many_pictures',
  'no_text',
  'unreadable',
  'hwp_password',
  'hwp_distribution',
  'hwp_old',
  'office_password',
  'invalid_past_exam',
  'not_found',
];

/** Whether a failed upload may be sent again. */
export function retryable(upload: PastUpload): boolean {
  return upload.state === 'failed' && !FINAL.includes(upload.problem?.code ?? '');
}

/** Whether an upload is still to arrive, or to have the reading of its questions asked for. */
export function pending(upload: PastUpload): boolean {
  return upload.state === 'waiting' || upload.state === 'uploading' || upload.state === 'reading' || !!upload.asking;
}

/** A server that refuses for too many requests at once without saying for how long is asked again after this. */
const DEFAULT_PAUSE_MS = 30_000;

function pause(ms: number): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  setTimeout(resolve, ms);
  return promise;
}

/**
 * The past exams being uploaded, a few at a time, in the order they were added. A page reads it with
 * useSyncExternalStore: every change replaces `entries`. A refusal for too many requests waits as long as the server
 * asks and sends the same file again.
 */
export class PastUploadQueue {
  entries: readonly PastUpload[] = [];
  private next = 1;
  private running = 0;
  private readonly listeners = new Set<() => void>();

  constructor(
    private readonly api: PastSender,
    private readonly parallel = 2,
    private readonly sleep = pause,
  ) {}

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  snapshot = (): readonly PastUpload[] => this.entries;

  private changed(): void {
    for (const listener of this.listeners) listener();
  }

  private update(key: number, patch: Partial<PastUpload>): void {
    this.entries = this.entries.map((e) => (e.key === key ? { ...e, ...patch } : e));
    this.changed();
  }

  private entry(key: number): PastUpload | undefined {
    return this.entries.find((e) => e.key === key);
  }

  /** Queues the drafts of one pick for a course; `provider` ('' for none) reads their questions once they are in. */
  add(courseId: number, drafts: readonly PastDraft[], provider: string): void {
    if (drafts.length === 0) return;
    const added = drafts.map(
      (draft): PastUpload => ({
        key: this.next++,
        courseId,
        draft,
        provider,
        state: 'waiting',
        sent: 0,
        size: draft.files.reduce((sum, f) => sum + f.size, 0),
        pausedUntil: 0,
      }),
    );
    this.entries = [...this.entries, ...added];
    this.changed();
    this.pump();
  }

  /** Sends a failed upload again, unless the reason it failed would not change. */
  retry(key: number): void {
    const entry = this.entry(key);
    if (!entry || !retryable(entry)) return;
    this.update(key, { state: 'waiting', problem: undefined, sent: 0 });
    this.pump();
  }

  /** Asks again for the questions of an upload that got in to be read. */
  async retryExtract(key: number, provider: string): Promise<void> {
    const entry = this.entry(key);
    if (!entry?.exam || !entry.extractProblem) return;
    this.update(key, { extractProblem: undefined, provider });
    try {
      this.update(key, { exam: await this.api.extractPastExam(entry.exam.id, provider) });
    } catch (failure) {
      this.update(key, { extractProblem: asProblem(failure) });
    }
  }

  /** Takes an upload that is not being sent off the list. */
  remove(key: number): void {
    const entry = this.entry(key);
    if (!entry || entry.state === 'uploading' || entry.state === 'reading') return;
    this.entries = this.entries.filter((e) => e.key !== key);
    this.changed();
  }

  /** Takes the uploads that got in off the list. */
  clearDone(courseId: number): void {
    this.entries = this.entries.filter((e) => e.courseId !== courseId || e.state !== 'done');
    this.changed();
  }

  private pump(): void {
    while (this.running < this.parallel) {
      const entry = this.entries.find((e) => e.state === 'waiting');
      if (!entry) return;
      this.running++;
      this.update(entry.key, { state: 'uploading' });
      void this.run(entry);
    }
  }

  /** Sends one request, again after the pause the server asks for while it refuses for too many requests. */
  private async patiently<T>(key: number, request: () => Promise<T>): Promise<T> {
    for (;;) {
      try {
        return await request();
      } catch (failure) {
        if (!(failure instanceof ApiError) || failure.status !== 429) throw failure;
        const wait = failure.retryAfter > 0 ? failure.retryAfter * 1000 : DEFAULT_PAUSE_MS;
        this.update(key, { pausedUntil: Date.now() + wait });
        await this.sleep(wait);
        this.update(key, { pausedUntil: 0 });
      }
    }
  }

  /** Sends the files of an upload: the first makes the exam, the pictures after it are added to it in order. */
  private async send(entry: PastUpload): Promise<PastExam> {
    const { key, courseId, draft } = entry;
    const [first, ...rest] = draft.files;
    if (!first) throw new ApiError(0, 'unknown');
    let before = 0;
    const progress = (file: File, last: boolean): UploadProgress => ({
      onProgress: (sent, total) => this.update(key, { sent: before + Math.min(file.size, (sent / total) * file.size) }),
      onSent: () => this.update(key, { sent: before + file.size, state: last ? 'reading' : 'uploading' }),
    });
    let exam = await this.patiently(key, () =>
      this.api.uploadPastExam(courseId, draft.meta, first, progress(first, rest.length === 0)),
    );
    before += first.size;
    try {
      for (const [i, picture] of rest.entries()) {
        const id: number = exam.id;
        exam = await this.patiently(key, () =>
          this.api.addPastPicture(id, picture, progress(picture, i === rest.length - 1)),
        );
        before += picture.size;
      }
    } catch (failure) {
      // An exam with only some of its pages would be read as if it were whole.
      await this.api.deletePastExam(exam.id).catch(() => {});
      throw failure;
    }
    return exam;
  }

  private async run(entry: PastUpload): Promise<void> {
    const { key } = entry;
    let exam: PastExam;
    try {
      exam = await this.send(entry);
    } catch (failure) {
      this.update(key, { state: 'failed', problem: asProblem(failure), pausedUntil: 0 });
      return;
    } finally {
      this.running--;
      this.pump();
    }
    const provider = this.entry(key)?.provider ?? entry.provider;
    this.update(key, { state: 'done', exam, sent: entry.size, asking: provider !== '' });
    if (!provider) return;
    try {
      this.update(key, { exam: await this.api.extractPastExam(exam.id, provider), asking: false });
    } catch (failure) {
      this.update(key, { extractProblem: asProblem(failure), asking: false });
    }
  }
}

function asProblem(failure: unknown): ApiError {
  return failure instanceof ApiError ? failure : new ApiError(0, 'unknown');
}
