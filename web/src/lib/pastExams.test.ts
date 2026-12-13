import { describe, expect, it } from 'vitest';
import { MAX_QUOTE } from './chat.ts';
import {
  loadChatDraft,
  loadChatSession,
  queueTutorQuote,
  saveChatDraft,
  tutorOpenAsked,
  tutorOpened,
} from './chatDraft.ts';
import type { PastFile } from './model.ts';
import {
  accuracy,
  accuracyText,
  answerText,
  choiceAnswer,
  choiceNumbers,
  guessPastMeta,
  linesOf,
  pageFile,
  tutorQuote,
} from './pastExams.ts';

function memory(): Storage {
  const kept = new Map<string, string>();
  return {
    getItem: (key) => kept.get(key) ?? null,
    setItem: (key, value) => void kept.set(key, value),
    removeItem: (key) => void kept.delete(key),
    clear: () => kept.clear(),
    key: () => null,
    get length() {
      return kept.size;
    },
  };
}

describe('guessPastMeta', () => {
  const now = new Date(2026, 11, 13);

  it('reads the year, the semester and the kind out of a file name', () => {
    expect(guessPastMeta('[2023 Fall] IP_Seoultech_final_r2.pdf', now)).toEqual({
      year: 2023,
      term: '2',
      kind: 'final',
    });
    expect(guessPastMeta('IP_Seoultech_midterm2019_r2.pdf', now)).toEqual({ year: 2019, term: '', kind: 'midterm' });
    expect(guessPastMeta('[2025 Fall 중간] IP_Seoultech.pdf', now)).toEqual({ year: 2025, term: '2', kind: 'midterm' });
    expect(guessPastMeta('자료구조 2024년 1학기 기말고사.hwp', now)).toEqual({ year: 2024, term: '1', kind: 'final' });
    expect(guessPastMeta('OS quiz 3 (2022 여름).png', now)).toEqual({ year: 2022, term: 'summer', kind: 'quiz' });
  });

  it('leaves out what the name does not say, and a number that is no year', () => {
    expect(guessPastMeta('기출 모음.md', now)).toEqual({ year: 0, term: '', kind: 'other' });
    // A student number, a year too far ahead, a year inside a longer number.
    expect(guessPastMeta('20231234 답안.pdf', now)).toEqual({ year: 0, term: '', kind: 'other' });
    expect(guessPastMeta('exam 2099.pdf', now)).toEqual({ year: 0, term: '', kind: 'other' });
    expect(guessPastMeta('scan 1989 2027 2021.pdf', now)).toEqual({ year: 2027, term: '', kind: 'other' });
  });
});

describe('accuracy', () => {
  it('is the share of right answers among those answered', () => {
    expect(accuracy(6, 8)).toBe(75);
    expect(accuracy(0, 3)).toBe(0);
    expect(accuracy(0, 0)).toBeNull();
    expect(accuracyText(6, 8)).toBe('정답률 75% (6/8)');
    expect(accuracyText(0, 0)).toBe('아직 안 풂');
  });
});

describe('choices', () => {
  it('names the choices picked by number, in rising order', () => {
    expect(choiceNumbers('2,4')).toEqual([2, 4]);
    expect(choiceNumbers('4, 2, 4')).toEqual([2, 4]);
    expect(choiceNumbers('')).toEqual([]);
    expect(choiceAnswer([4, 2])).toBe('2,4');
    expect(choiceAnswer([])).toBe('');
  });

  it('reads an answer back with the text of the choices', () => {
    const question = { kind: 'choice' as const, choices: ['FIFO', 'malloc', 'printf'] };
    expect(answerText(question, '1')).toBe('1. FIFO');
    expect(answerText(question, '1,3')).toBe('1. FIFO\n3. printf');
    // A number that names no choice, and an answer to another kind, stay as written.
    expect(answerText(question, '7')).toBe('7');
    expect(answerText({ kind: 'short', choices: [] }, 'fork')).toBe('fork');
  });
});

describe('where a question is in its source', () => {
  it('takes the lines of a text, from 1, inclusive', () => {
    const text = '# 기출\n\n1. 문제\n```c\nint x;\n```\n정답: 1';
    expect(linesOf(text, 3, 6)).toBe('1. 문제\n```c\nint x;\n```');
    expect(linesOf(text, 7, 40)).toBe('정답: 1');
    expect(linesOf(text, 0, 0)).toBe('');
  });

  it('finds the source a page is in: a PDF by its pages, pictures one a page', () => {
    const file = (id: number, kind: PastFile['kind'], pages: number): PastFile => ({
      id,
      name: `f${id}`,
      kind,
      pages,
      size: 1,
    });
    const pictures = [file(1, 'image', 1), file(2, 'image', 1), file(3, 'image', 1)];
    expect(pageFile(pictures, 2)).toEqual({ file: pictures[1], page: 1 });
    const pdf = [file(9, 'pdf', 4)];
    expect(pageFile(pdf, 4)).toEqual({ file: pdf[0], page: 4 });
    expect(pageFile(pdf, 5)).toBeNull();
    expect(pageFile([file(4, 'text', 0)], 1)).toBeNull();
  });
});

describe('asking the AI tutor about a question', () => {
  const question = { number: '4', kind: 'choice' as const, body: '다음 중 스케줄러는?', choices: ['FIFO', 'malloc'] };

  it('quotes the question with its choices and the answer given', () => {
    const quote = tutorQuote('2023 2학기 중간', question, '2');
    expect(quote).toMatchObject({ kind: 'text', source: 'exam', page: 0 });
    expect(quote.text).toBe('[기출 2023 2학기 중간 4번]\n다음 중 스케줄러는?\n1. FIFO\n2. malloc\n\n내 답: 2. malloc');
    expect(tutorQuote('퀴즈', { ...question, number: '', choices: [] }).text).toBe('[기출 퀴즈]\n다음 중 스케줄러는?');
  });

  it('cuts a long question to what one quote may hold', () => {
    const quote = tutorQuote('기말', { ...question, body: '가'.repeat(MAX_QUOTE * 2) });
    expect(quote.text?.length).toBe(MAX_QUOTE);
    expect(quote.text?.endsWith('…')).toBe(true);
  });

  it('puts the quote in the draft of the material and has its tutor open on a new conversation', () => {
    const session = memory();
    const local = memory();
    saveChatDraft(
      7,
      { text: '쓰던 글', attachments: [{ kind: 'text', source: 'pdf', page: 3, text: '고른 글' }] },
      session,
    );
    queueTutorQuote(7, tutorQuote('중간', question), session, local);
    // Asked about again: the quote before gives way to the new one.
    const second = tutorQuote('기말', { ...question, number: '9' });
    queueTutorQuote(7, second, session, local);
    const draft = loadChatDraft(7, session);
    expect(draft.text).toBe('쓰던 글');
    expect(draft.attachments.map((a) => a.source)).toEqual(['pdf', 'exam']);
    expect(draft.attachments[1]).toEqual(second);
    expect(loadChatSession(7, session)).toBe('new');
    expect(local.getItem('mentora.chat.closed')).toBe('0');
    expect(local.getItem('mentora.panel.tab')).toBe('tutor');
    // The tutor opens once for it, also where it is a sheet; another material is not opened.
    expect(tutorOpenAsked(7, session)).toBe(true);
    expect(tutorOpenAsked(8, session)).toBe(false);
    tutorOpened(7, session);
    expect(tutorOpenAsked(7, session)).toBe(false);
  });
});
