import { describe, expect, it } from 'vitest';
import type { Transcript, TranscriptGuess, TranscriptParagraph, Week } from './model.ts';
import {
  classPages,
  classPagesText,
  clock,
  guessText,
  kindCounts,
  privacyText,
  remarksOfPages,
  weekPdfs,
} from './transcript.ts';

describe('the week of a transcript about to be uploaded', () => {
  const week = (n: number, ids: number[]): Week => ({ week: n, date: '', topic: '', question: '', material_ids: ids });
  const guess = (patch: Partial<TranscriptGuess>): TranscriptGuess => ({
    week: 3,
    confidence: 0.8,
    estimated: false,
    by: 'rule',
    notes_by: '',
    reason: '파일 이름 날짜 9/15(화) 수업 → 3주차',
    material_ids: [],
    taken_at: '',
    ...patch,
  });

  it("picks the week's PDFs in the order of its row, leaving out what is no PDF of the course", () => {
    const weeks = [week(1, [1]), week(3, [5, 4, 9])];
    expect(weekPdfs(weeks, [{ id: 4 }, { id: 5 }], 3)).toEqual([5, 4]);
    expect(weekPdfs(weeks, [{ id: 4 }], 2)).toEqual([]);
  });

  it('goes on with the last note of the weeks before a week without one', () => {
    const weeks = [week(3, [5, 4]), week(4, []), week(8, [])];
    expect(weekPdfs(weeks, [{ id: 4 }, { id: 5 }], 4)).toEqual([4]);
    // More than three weeks back is too far.
    expect(weekPdfs(weeks, [{ id: 4 }, { id: 5 }], 8)).toEqual([]);
  });

  it('says the week and why, and when it is only an estimate', () => {
    expect(guessText(guess({}))).toBe('3주차 · 근거: 파일 이름 날짜 9/15(화) 수업 → 3주차');
    expect(guessText(guess({ estimated: true, reason: "파일 이름의 '3주차' · 추정" }))).toBe(
      "추정 3주차 · 근거: 파일 이름의 '3주차'",
    );
    expect(guessText(guess({ week: 0, estimated: true, reason: '주차 단서 없음' }))).toBe(
      '주차를 정하지 못했습니다 · 주차 단서 없음',
    );
  });
});

const paragraph = (
  seq: number,
  page: number,
  kind: TranscriptParagraph['kind'],
  material = 1,
): TranscriptParagraph => ({
  seq,
  start: seq * 1000,
  end: seq * 1000 + 500,
  text: `문단 ${seq}`,
  material_id: material,
  page,
  kind,
  decided: 'text',
});

const transcript = (id: number, name: string, items: TranscriptParagraph[], week = 0): Transcript => ({
  id,
  materials: [
    { id: 1, name: 'week1.pdf' },
    { id: 2, name: 'week2.pdf' },
  ],
  name,
  format: 'srt',
  roll_calls: 0,
  names: 0,
  masked: 0,
  paragraphs: items.length,
  pending: 0,
  failed: 0,
  job_id: 0,
  status: 'done',
  week,
  provider: '',
  model: '',
  input_tokens: 0,
  output_tokens: 0,
  created_at: 0,
  finished_at: 1,
  items,
});

describe('transcript remarks', () => {
  it('writes recording times', () => {
    expect(clock(-1)).toBe('');
    expect(clock(0)).toBe('0:00');
    expect(clock(65_400)).toBe('1:05');
    expect(clock(3_723_000)).toBe('1:02:03');
  });

  it('takes the paragraphs of a page range of the material from every transcript, in order', () => {
    const first = transcript(1, '1교시.srt', [
      paragraph(1, 1, 'explain'),
      paragraph(2, 2, 'explain'),
      paragraph(3, 3, 'extra'),
      // The class went on to the second PDF: its page 2 is not page 2 of the first.
      paragraph(4, 2, 'explain', 2),
    ]);
    const second = transcript(2, '2교시.srt', [paragraph(1, 2, 'extra'), paragraph(2, 4, 'explain')]);
    const onTwo = remarksOfPages([first, second], 1, 2, 3);
    expect(onTwo.map((r) => `${r.transcript}:${r.seq}`)).toEqual(['1교시.srt:2', '1교시.srt:3', '2교시.srt:1']);
    expect(remarksOfPages([first, second], 2, 1, 9).map((r) => `${r.transcript}:${r.seq}`)).toEqual(['1교시.srt:4']);
    expect(kindCounts(onTwo)).toBe('자료에 없는 말 2 · 자료 설명 1');
    expect(kindCounts([])).toBe('');
    // A transcript whose paragraphs are not loaded yet adds nothing.
    expect(remarksOfPages([{ ...second, items: undefined }], 1, 1, 9)).toEqual([]);
  });

  it('says which pages of a note each class went through, by week, leaving out guesses', () => {
    const third = transcript(1, '0317.srt', [paragraph(1, 1, 'explain'), paragraph(2, 20, 'explain')], 3);
    const fourth = transcript(
      2,
      '0324.srt',
      [paragraph(1, 21, 'explain'), { ...paragraph(2, 60, 'extra'), decided: 'pending' }, paragraph(3, 45, 'explain')],
      4,
    );
    const other = transcript(3, 'other.srt', [paragraph(1, 3, 'explain', 2)], 5);
    expect(classPagesText(classPages([fourth, third, other], 1))).toBe('3주차 수업 p.1–20 · 4주차 수업 p.21–45');
  });

  it('says what was taken out, never which names', () => {
    expect(privacyText({ roll_calls: 1, names: 5, masked: 2 })).toBe(
      '출석 부르기로 보이는 1곳(이름 5개)을 빼고 다른 곳의 이름 2개를 ○○○로 가리고 저장했습니다.',
    );
    expect(privacyText({ roll_calls: 0, names: 0, masked: 0 })).toBe('');
  });
});
