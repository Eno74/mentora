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
  draftPastExams,
  draftProblem,
  guessPastMeta,
  linesOf,
  MAX_EXAM_PICTURES,
  mergeDrafts,
  type PastDraft,
  pageFile,
  pastFileTaken,
  pictureStem,
  splitDraft,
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

describe('drafting past exams out of many files', () => {
  const now = new Date(2026, 11, 13);
  const file = (name: string, type = '') => new File(['x'], name, { type, lastModified: 1 });
  const names = (drafts: PastDraft[]) => drafts.map((d) => d.files.map((f) => f.name).join('+'));

  it('knows the page number at the end of a picture’s name', () => {
    expect(pictureStem('2023 중간 p2.jpg')).toBe('2023 중간');
    expect(pictureStem('2023 중간 (3).jpg')).toBe('2023 중간');
    expect(pictureStem('2023 중간_04.png')).toBe('2023 중간');
    expect(pictureStem('final-page-3.webp')).toBe('final');
    expect(pictureStem('기말 2쪽.jpeg')).toBe('기말');
    expect(pictureStem('IMG_1234.JPG')).toBe('IMG');
    expect(pictureStem('scan.png')).toBe('scan');
  });

  it('takes documents, texts and pictures, mixed, and nothing else', () => {
    for (const name of [
      'a.pdf',
      'b.HWP',
      'c.hwpx',
      'd.pptx',
      'e.txt',
      'f.md',
      'g.markdown',
      'h.jpg',
      'i.PNG',
      'j.webp',
    ]) {
      expect(pastFileTaken(file(name)), name).toBe(true);
    }
    expect(pastFileTaken(file('photo', 'image/jpeg'))).toBe(true);
    for (const name of ['a.docx', 'b.zip', 'c.heic', 'd.ppt', 'e']) expect(pastFileTaken(file(name)), name).toBe(false);
  });

  it('makes each document an exam, and the pictures of one exam’s pages one, filled in from the names', () => {
    const files = [
      file('2023 중간 2.jpg', 'image/jpeg'),
      file('[2022 Fall] OS_final.pdf'),
      file('2023 중간 1.jpg', 'image/jpeg'),
      file('2023 중간 10.jpg', 'image/jpeg'),
      file('2024-1 퀴즈.md'),
      file('2023 기말 1.png', 'image/png'),
      file('2021_midterm.hwp'),
    ];
    const drafts = draftPastExams(files, 'name', [], now);
    expect(names(drafts)).toEqual([
      '[2022 Fall] OS_final.pdf',
      '2021_midterm.hwp',
      '2023 기말 1.png',
      '2023 중간 1.jpg+2023 중간 2.jpg+2023 중간 10.jpg',
      '2024-1 퀴즈.md',
    ]);
    expect(drafts.map((d) => d.meta)).toEqual([
      { name: '[2022 Fall] OS_final', year: 2022, term: '2', kind: 'final', credit: '' },
      { name: '2021_midterm', year: 2021, term: '', kind: 'midterm', credit: '' },
      { name: '2023 기말 1', year: 2023, term: '', kind: 'final', credit: '' },
      { name: '2023 중간', year: 2023, term: '', kind: 'midterm', credit: '' },
      { name: '2024-1 퀴즈', year: 2024, term: '', kind: 'quiz', credit: '' },
    ]);
    // All pictures as one exam, or one exam each; the documents stay as they are.
    expect(names(draftPastExams(files, 'one', [], now))).toContain(
      '2023 기말 1.png+2023 중간 1.jpg+2023 중간 2.jpg+2023 중간 10.jpg',
    );
    expect(draftPastExams(files, 'each', [], now)).toHaveLength(7);
  });

  it('keeps what the student wrote when the pictures are grouped again', () => {
    const files = [file('a 1.jpg', 'image/jpeg'), file('a 2.jpg', 'image/jpeg'), file('notes.pdf')];
    const [pictures, pdf] = draftPastExams(files, 'name', [], now);
    if (!pictures || !pdf) throw new Error('two drafts');
    const edited = { ...pictures, meta: { ...pictures.meta, name: '2023 중간', year: 2023 }, edited: true };
    const again = draftPastExams(files, 'each', [edited, pdf], now);
    expect(names(again)).toEqual(['a 1.jpg', 'a 2.jpg', 'notes.pdf']);
    expect(again[0]?.meta.name).toBe('2023 중간');
    expect(again[1]?.meta.name).toBe('a 2');
  });

  it('puts pictures together and apart by hand, and refuses an exam of too many', () => {
    const drafts = draftPastExams(
      [file('x.jpg', 'image/jpeg'), file('y.jpg', 'image/jpeg'), file('z.pdf')],
      'each',
      [],
      now,
    );
    expect(names(mergeDrafts(drafts, [2, 0], now))).toEqual(names(drafts)); // a document is not a page
    const merged = mergeDrafts(drafts, [1, 0], now);
    expect(names(merged)).toEqual(['x.jpg+y.jpg', 'z.pdf']);
    expect(names(splitDraft(merged, 0, now))).toEqual(['x.jpg', 'y.jpg', 'z.pdf']);
    const many = draftPastExams(
      Array.from({ length: MAX_EXAM_PICTURES + 1 }, (_, i) => file(`p ${i + 1}.jpg`, 'image/jpeg')),
      'name',
      [],
      now,
    );
    expect(many).toHaveLength(1);
    expect(many[0] && draftProblem(many[0])).toBe('too_many_pictures');
    expect(merged[0] && draftProblem(merged[0])).toBe('');
  });
});
