import { describe, expect, it } from 'vitest';
import { ApiError, type UploadProgress } from './api.ts';
import type { PastExam, PastMeta } from './model.ts';
import type { PastDraft } from './pastExams.ts';
import { type PastSender, PastUploadQueue, pending, retryable } from './pastUploads.ts';

function file(name: string, size = 10): File {
  return new File([new Uint8Array(size)], name, { lastModified: 1 });
}

function draft(name: string, ...files: File[]): PastDraft {
  return { files, meta: { name, year: 2023, term: '2', kind: 'midterm', credit: '에타' }, edited: false };
}

function exam(id: number, over: Partial<PastExam> = {}): PastExam {
  return {
    id,
    course_id: 2,
    name: `exam ${id}`,
    label: `exam ${id}`,
    year: 0,
    term: '',
    kind: 'other',
    origin: 'upload',
    credit: '',
    created_at: 0,
    files: [],
    pictures: false,
    waiting: 0,
    wait_question: 0,
    questions: 0,
    answered: 0,
    correct: 0,
    wrong: 0,
    job: null,
    ...over,
  };
}

/** Settles when the queue has nothing waiting or being sent. */
function idle(queue: PastUploadQueue): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  const check = () => {
    if (!queue.entries.some(pending)) {
      unsubscribe();
      resolve();
    }
  };
  const unsubscribe = queue.subscribe(check);
  check();
  return promise;
}

/** A server that keeps what it was sent; `refuse` answers a request with a refusal instead. */
class FakeServer implements PastSender {
  log: string[] = [];
  running = 0;
  most = 0;
  next = 1;
  deleted: number[] = [];
  refuse: (what: string) => ApiError | null = () => null;

  private async answer<T>(what: string, progress: UploadProgress | undefined, size: number, made: () => T): Promise<T> {
    this.running++;
    this.most = Math.max(this.most, this.running);
    try {
      await Promise.resolve();
      progress?.onProgress?.(size / 2, size);
      progress?.onSent?.();
      await Promise.resolve();
      const refused = this.refuse(what);
      if (refused) throw refused;
      this.log.push(what);
      return made();
    } finally {
      this.running--;
    }
  }

  uploadPastExam(courseId: number, meta: PastMeta, f: File, progress?: UploadProgress): Promise<PastExam> {
    return this.answer(`upload ${courseId} ${meta.name} ${meta.credit} ${f.name}`, progress, f.size, () =>
      exam(this.next++, { name: meta.name }),
    );
  }

  addPastPicture(examId: number, f: File, progress?: UploadProgress): Promise<PastExam> {
    return this.answer(`picture ${examId} ${f.name}`, progress, f.size, () => exam(examId));
  }

  async deletePastExam(id: number): Promise<void> {
    this.deleted.push(id);
  }

  async extractPastExam(id: number, provider: string): Promise<PastExam> {
    const refused = this.refuse(`extract ${id}`);
    if (refused) throw refused;
    this.log.push(`extract ${id} ${provider}`);
    return exam(id, { waiting: id });
  }
}

describe('PastUploadQueue', () => {
  it('sends each exam on its own, its pictures after its first, two at a time, and has the questions read', async () => {
    const server = new FakeServer();
    const queue = new PastUploadQueue(server);
    queue.add(
      2,
      [
        draft('2022 기말', file('2022_final.pdf', 400)),
        draft('2023 중간', file('p1.jpg', 100), file('p2.jpg', 100), file('p3.jpg', 100)),
        draft('퀴즈', file('quiz.md')),
      ],
      'deepseek',
    );
    expect(queue.entries.map((e) => e.state)).toEqual(['uploading', 'uploading', 'waiting']);
    expect(queue.entries[1]?.size).toBe(300);
    await idle(queue);
    expect(server.most).toBe(2);
    expect(queue.entries.map((e) => e.state)).toEqual(['done', 'done', 'done']);
    const pictures = queue.entries[1]?.exam?.id;
    const ofPictures = [`picture ${pictures} `, `extract ${pictures} `, 'upload 2 2023 중간'];
    expect(server.log.filter((l) => ofPictures.some((start) => l.startsWith(start)))).toEqual([
      'upload 2 2023 중간 에타 p1.jpg',
      `picture ${pictures} p2.jpg`,
      `picture ${pictures} p3.jpg`,
      `extract ${pictures} deepseek`,
    ]);
    expect(server.log.filter((l) => l.startsWith('extract'))).toHaveLength(3);
    // What the server said of each once it was in: its place in the line.
    expect(queue.entries.every((e) => e.exam?.waiting === e.exam?.id && e.sent === e.size)).toBe(true);

    queue.clearDone(2);
    expect(queue.entries).toEqual([]);
  });

  it('only uploads when no provider is given', async () => {
    const server = new FakeServer();
    const queue = new PastUploadQueue(server);
    queue.add(2, [draft('a', file('a.pdf'))], '');
    await idle(queue);
    expect(server.log).toEqual(['upload 2 a 에타 a.pdf']);
    expect(queue.entries[0]?.state).toBe('done');
  });

  it('takes back an exam whose pictures did not all arrive, and sends it whole again', async () => {
    const server = new FakeServer();
    let broken = true;
    server.refuse = (what) => (broken && what.endsWith('p2.jpg') ? new ApiError(0, 'network') : null);
    const queue = new PastUploadQueue(server);
    queue.add(2, [draft('2023 중간', file('p1.jpg'), file('p2.jpg'))], 'deepseek');
    await idle(queue);
    const [entry] = queue.entries;
    expect(entry?.state).toBe('failed');
    expect(entry?.problem?.code).toBe('network');
    expect(server.deleted).toEqual([1]);
    expect(entry && retryable(entry)).toBe(true);

    broken = false;
    queue.retry(entry?.key ?? 0);
    await idle(queue);
    expect(queue.entries[0]?.state).toBe('done');
    expect(server.log).toEqual([
      'upload 2 2023 중간 에타 p1.jpg',
      'upload 2 2023 중간 에타 p1.jpg',
      'picture 2 p2.jpg',
      'extract 2 deepseek',
    ]);
  });

  it('does not send again what the server cannot take, and lets it be taken off the list', async () => {
    const server = new FakeServer();
    server.refuse = () => new ApiError(415, 'unsupported_type');
    const queue = new PastUploadQueue(server);
    queue.add(2, [draft('x', file('x.pdf'))], '');
    await idle(queue);
    const [entry] = queue.entries;
    expect(entry && retryable(entry)).toBe(false);
    queue.retry(entry?.key ?? 0);
    expect(queue.entries[0]?.state).toBe('failed');
    queue.remove(entry?.key ?? 0);
    expect(queue.entries).toEqual([]);
  });

  it('waits as long as the server asks when it refuses for too many uploads, then sends the same file', async () => {
    const server = new FakeServer();
    let refusals = 1;
    server.refuse = (what) =>
      what.startsWith('upload') && refusals-- > 0 ? new ApiError(429, 'rate_limited', 42) : null;
    const waits: number[] = [];
    const paused: number[] = [];
    const queue = new PastUploadQueue(server, 2, async (ms) => {
      waits.push(ms);
      paused.push(queue.entries[0]?.pausedUntil ?? 0);
    });
    queue.add(2, [draft('a', file('a.pdf'))], '');
    await idle(queue);
    expect(waits).toEqual([42_000]);
    expect(paused[0]).toBeGreaterThan(0);
    expect(queue.entries[0]?.state).toBe('done');
    expect(queue.entries[0]?.pausedUntil).toBe(0);
    expect(server.log).toEqual(['upload 2 a 에타 a.pdf']);
  });

  it('keeps an exam that got in when the reading of its questions could not start, and asks again', async () => {
    const server = new FakeServer();
    let vision = false;
    server.refuse = (what) => (what.startsWith('extract') && !vision ? new ApiError(422, 'no_vision') : null);
    const queue = new PastUploadQueue(server);
    queue.add(2, [draft('a', file('a.jpg'))], 'deepseek');
    await idle(queue);
    const [entry] = queue.entries;
    expect(entry?.state).toBe('done');
    expect(entry?.exam?.id).toBe(1);
    expect(entry?.extractProblem?.code).toBe('no_vision');

    vision = true;
    await queue.retryExtract(entry?.key ?? 0, 'anthropic');
    expect(queue.entries[0]?.extractProblem).toBeUndefined();
    expect(queue.entries[0]?.provider).toBe('anthropic');
    expect(server.log.at(-1)).toBe('extract 1 anthropic');
  });
});
