import { describe, expect, it } from 'vitest';
import { ApiError } from './api.ts';
import type { InboxUpload } from './model.ts';
import { fileTime, refusal, retryable, UploadQueue } from './uploads.ts';

const limits = { upload_mb: 30, text_mb: 2, transcript_mb: 4, inbox_files: 3 };

function file(name: string, size = 10, type = ''): File {
  return new File([new Uint8Array(size)], name, { type, lastModified: new Date(2026, 2, 17, 10, 30).getTime() });
}

/** Settles when the queue has nothing waiting or being sent. */
function idle(queue: UploadQueue): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  const check = () => {
    if (queue.entries.every((e) => !['waiting', 'uploading', 'reading'].includes(e.state))) {
      unsubscribe();
      resolve();
    }
  };
  const unsubscribe = queue.subscribe(check);
  check();
  return promise;
}

describe('refusal', () => {
  it('turns away recordings, office files and files over the limits before sending', () => {
    expect(refusal(file('수업 녹음.m4a'), limits)).toBe('audio_not_supported');
    expect(refusal(file('recording', 10, 'audio/mpeg'), limits)).toBe('audio_not_supported');
    expect(refusal(file('slides.PPTX'), limits)).toBe('');
    expect(refusal(file('slides.ppt'), limits)).toBe('ppt_old');
    expect(refusal(file('report.docx'), limits)).toBe('office_file');
    expect(refusal(file('3주차 강의.hwp'), limits)).toBe('');
    expect(refusal(file('강의계획서.HWPX'), limits)).toBe('');
    expect(refusal(file('big.pdf', 31 * 1024 * 1024), limits)).toBe('too_large');
    // A transcript has its own limit, a Markdown file the smaller text one.
    expect(refusal(file('class.srt', 5 * 1024 * 1024), limits)).toBe('too_large');
    expect(refusal(file('class.txt', 3 * 1024 * 1024), limits)).toBe('');
    expect(refusal(file('notes.md', 3 * 1024 * 1024), limits)).toBe('too_large');
    expect(refusal(file('3주차.pdf', 29 * 1024 * 1024), limits)).toBe('');
  });
});

describe('fileTime', () => {
  it('is the local time the server matches against the timetable', () => {
    expect(fileTime(new Date(2026, 2, 3, 9, 5).getTime())).toBe('2026-03-03T09:05');
    expect(fileTime(0)).toBe('');
  });
});

describe('UploadQueue', () => {
  it('sends every file of a drop with its course and time, a few at a time, and reports each', async () => {
    const sent: { name: string; courseId: number; modified: string }[] = [];
    let running = 0;
    let most = 0;
    const queue = new UploadQueue(async (f, courseId, modified, onSent): Promise<InboxUpload> => {
      running++;
      most = Math.max(most, running);
      await Promise.resolve();
      onSent();
      await Promise.resolve();
      running--;
      sent.push({ name: f.name, courseId, modified });
      if (f.name === 'same.pdf') throw new ApiError(409, 'duplicate');
      if (f.name === 'flaky.pdf') throw new ApiError(0, 'network');
      return { id: sent.length, name: f.name, format: 'pdf', kind: 'material' };
    }, 2);
    queue.add([file('a.pdf'), file('same.pdf'), file('flaky.pdf')], 7, limits);
    await idle(queue);
    expect(most).toBe(2);
    expect(sent.map((s) => s.name).sort()).toEqual(['a.pdf', 'flaky.pdf', 'same.pdf']);
    expect(sent.every((s) => s.courseId === 7 && s.modified === '2026-03-17T10:30')).toBe(true);
    const [a, same, flaky] = queue.entries;
    expect(a?.state).toBe('done');
    expect(a?.result?.name).toBe('a.pdf');
    // The same file again is skipped, not an error to retry.
    expect(same?.state).toBe('skipped');
    expect(same && retryable(same)).toBe(false);
    expect(flaky?.state).toBe('failed');
    expect(flaky && retryable(flaky)).toBe(true);
    expect(queue.arrived).toBe(1);
  });

  it('refuses what is over the per-drop limit or turned away by name, and retries only what may change', async () => {
    let calls = 0;
    const queue = new UploadQueue(async (f): Promise<InboxUpload> => {
      calls++;
      if (calls === 1) throw new ApiError(0, 'network');
      return { id: calls, name: f.name, format: 'pdf', kind: 'material' };
    });
    queue.add([file('a.pdf'), file('lecture.mp3'), file('b.pdf'), file('c.pdf')], 0, limits);
    await idle(queue);
    const states = queue.entries.map((e) => [e.file.name, e.state, e.problem?.code ?? '']);
    expect(states).toEqual([
      ['a.pdf', 'failed', 'network'],
      ['lecture.mp3', 'failed', 'audio_not_supported'],
      ['b.pdf', 'done', ''],
      ['c.pdf', 'failed', 'too_many_files'],
    ]);
    for (const e of queue.entries) queue.retry(e.key);
    await idle(queue);
    expect(queue.entries.map((e) => e.state)).toEqual(['done', 'failed', 'done', 'failed']);
    expect(calls).toBe(3);
    queue.clearFinished();
    expect(queue.entries).toEqual([]);
  });
});
