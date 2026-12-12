import { describe, expect, it } from 'vitest';
import type { Transcript, TranscriptParagraph } from './model.ts';
import { clock, kindCounts, privacyText, remarksOfPages } from './transcript.ts';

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

const transcript = (id: number, name: string, items: TranscriptParagraph[]): Transcript => ({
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
      paragraph(2, 2, 'exam'),
      paragraph(3, 3, 'extra'),
      // The class went on to the second PDF: its page 2 is not page 2 of the first.
      paragraph(4, 2, 'exam', 2),
    ]);
    const second = transcript(2, '2교시.srt', [paragraph(1, 2, 'extra'), paragraph(2, 4, 'explain')]);
    const onTwo = remarksOfPages([first, second], 1, 2, 3);
    expect(onTwo.map((r) => `${r.transcript}:${r.seq}`)).toEqual(['1교시.srt:2', '1교시.srt:3', '2교시.srt:1']);
    expect(remarksOfPages([first, second], 2, 1, 9).map((r) => `${r.transcript}:${r.seq}`)).toEqual(['1교시.srt:4']);
    expect(kindCounts(onTwo)).toBe('시험 언급 1 · 자료에 없는 말 2');
    expect(kindCounts([])).toBe('');
    // A transcript whose paragraphs are not loaded yet adds nothing.
    expect(remarksOfPages([{ ...second, items: undefined }], 1, 1, 9)).toEqual([]);
  });

  it('says what was taken out, never which names', () => {
    expect(privacyText({ roll_calls: 1, names: 5, masked: 2 })).toBe(
      '출석 부르기로 보이는 1곳(이름 5개)을 빼고 다른 곳의 이름 2개를 ○○○로 가리고 저장했습니다.',
    );
    expect(privacyText({ roll_calls: 0, names: 0, masked: 0 })).toBe('');
  });
});
