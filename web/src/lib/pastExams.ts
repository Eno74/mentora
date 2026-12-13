// Past exams ("기출문제"): the words of their kinds, and the small rules the screens share.
import { MAX_QUOTE } from './chat.ts';
import type {
  DraftAttachment,
  PastFile,
  PastKind,
  PastMeta,
  PastQuestion,
  PastQuestionKind,
  PastResult,
} from './model.ts';

export const PAST_KINDS: [PastKind, string][] = [
  ['midterm', '중간'],
  ['final', '기말'],
  ['quiz', '퀴즈'],
  ['other', '기타'],
];

export const PAST_TERMS: [string, string][] = [
  ['', '학기 모름'],
  ['1', '1학기'],
  ['summer', '여름학기'],
  ['2', '2학기'],
  ['winter', '겨울학기'],
];

export const QUESTION_KINDS: [PastQuestionKind, string][] = [
  ['choice', '객관식'],
  ['ox', '참·거짓'],
  ['short', '단답'],
  ['blank', '빈칸'],
  ['essay', '서술'],
  ['code_output', '코드 출력'],
  ['code', '코드 작성'],
];

export function pastKindText(kind: PastKind): string {
  return PAST_KINDS.find(([k]) => k === kind)?.[1] ?? '기타';
}

export function questionKindText(kind: PastQuestionKind): string {
  return QUESTION_KINDS.find(([k]) => k === kind)?.[1] ?? kind;
}

const results: Record<PastResult, string> = { correct: '정답', partial: '부분 정답', wrong: '오답' };

export function resultText(result: PastResult): string {
  return results[result];
}

/**
 * What a file's name says of the exam in it, to fill the form in before the student corrects it:
 * "[2023 Fall] IP_Seoultech_final_r2.pdf" is the final of the second semester of 2023. A year is four digits between
 * 1990 and next year; what the name does not say stays 0, '' and 'other'.
 */
export function guessPastMeta(name: string, now: Date = new Date()): Pick<PastMeta, 'year' | 'term' | 'kind'> {
  let year = 0;
  for (const match of name.matchAll(/(?<!\d)(19|20)\d{2}(?!\d)/g)) {
    const found = Number(match[0]);
    if (found >= 1990 && found <= now.getFullYear() + 1) {
      year = found;
      break;
    }
  }
  let term = '';
  if (/fall|autumn|가을|2\s*학기|2nd/i.test(name)) term = '2';
  else if (/spring|봄|1\s*학기|1st/i.test(name)) term = '1';
  else if (/summer|여름|하계/i.test(name)) term = 'summer';
  else if (/winter|겨울|동계/i.test(name)) term = 'winter';
  let kind: PastKind = 'other';
  if (/mid|중간/i.test(name)) kind = 'midterm';
  else if (/final|기말/i.test(name)) kind = 'final';
  else if (/quiz|퀴즈|쪽지/i.test(name)) kind = 'quiz';
  return { year, term, kind };
}

/** Pictures of pages one past exam may have (store.MaxPastExamFiles). */
export const MAX_EXAM_PICTURES = 20;
/** Files one pick of past exams may hold: as many as the server takes in ten minutes (study.MaxPastUploads). */
export const MAX_PAST_FILES = 60;

const PAST_EXTENSIONS = ['pdf', 'hwp', 'hwpx', 'pptx', 'txt', 'md', 'markdown'];
const PICTURE_EXTENSIONS = ['png', 'jpg', 'jpeg', 'webp'];

function extension(name: string): string {
  const dot = name.lastIndexOf('.');
  return dot < 0 ? '' : name.slice(dot + 1).toLowerCase();
}

/** Whether a file is a picture of a page, by its type or, without one, its name. */
export function isPicture(file: Pick<File, 'name' | 'type'>): boolean {
  return /^image\/(png|jpeg|webp)$/.test(file.type) || PICTURE_EXTENSIONS.includes(extension(file.name));
}

/** Whether a past exam can be made of a file, by its name: a document, a text or a picture of a page. */
export function pastFileTaken(file: Pick<File, 'name' | 'type'>): boolean {
  return isPicture(file) || PAST_EXTENSIONS.includes(extension(file.name));
}

/** A file's name without its extension. */
export function baseName(name: string): string {
  return name.replace(/\.[A-Za-z0-9]{1,5}$/, '');
}

/**
 * What the names of the pictures of one exam's pages have in common: the name without the page number at its end.
 * "2023 중간 p2.jpg", "2023 중간 (3).jpg" and "2023 중간_04.png" are all "2023 중간", and "IMG_1234.jpg" is "IMG".
 */
export function pictureStem(name: string): string {
  return baseName(name)
    .replace(/[\s_\-.]*[([]?\s*(?:(?:p|pg|page|쪽|페이지)[\s_\-.]*)?\d+\s*(?:쪽|페이지|장)?\s*[)\]]?$/i, '')
    .replace(/[\s_\-.]+$/, '');
}

/**
 * How the pictures of a pick are made into exams: by name ("name": pictures whose names differ only in the page number
 * at their end, and say the same year, semester and kind, are the pages of one exam), all as one exam ("one"), or each
 * as an exam of its own ("each").
 */
export type PictureGrouping = 'name' | 'one' | 'each';

/** A past exam about to be uploaded: its files and what the student says of it. */
export interface PastDraft {
  /** One document or text, or pictures of its pages in order. */
  files: File[];
  meta: PastMeta;
  /** The student changed `meta`: it is kept when the files are grouped again. */
  edited: boolean;
}

function byName(a: File, b: File): number {
  return a.name.localeCompare(b.name, 'ko', { numeric: true });
}

/** A draft of files, filled in from the name of its first: a set of several pictures is named without the page number. */
function draftOf(files: File[], now: Date): PastDraft {
  const name = files[0]?.name ?? '';
  const guess = guessPastMeta(name, now);
  return {
    files,
    meta: { name: (files.length > 1 && pictureStem(name)) || baseName(name), ...guess, credit: '' },
    edited: false,
  };
}

/**
 * The past exams a pick of files makes, in the order of their names: each document or text on its own, the pictures as
 * `grouping` says, each filled in from its name (guessPastMeta). A draft whose first file was the first of one the
 * student changed in `previous` keeps what they wrote.
 */
export function draftPastExams(
  files: readonly File[],
  grouping: PictureGrouping,
  previous: readonly PastDraft[] = [],
  now: Date = new Date(),
): PastDraft[] {
  const groups: File[][] = [];
  const pictures = new Map<string, File[]>();
  for (const file of [...files].sort(byName)) {
    if (!isPicture(file) || grouping === 'each') {
      groups.push([file]);
      continue;
    }
    let key = '';
    if (grouping === 'name') {
      const { year, term, kind } = guessPastMeta(file.name, now);
      key = `${pictureStem(file.name).toLowerCase()}|${year}|${term}|${kind}`;
    }
    const group = pictures.get(key);
    if (group) {
      group.push(file);
    } else {
      const started = [file];
      pictures.set(key, started);
      groups.push(started);
    }
  }
  return groups.map((group) => {
    const kept = previous.find((d) => d.edited && d.files[0] === group[0]);
    return kept ? { ...kept, files: group } : draftOf(group, now);
  });
}

/** The drafts at `indexes`, all of pictures, made one exam: their pictures in the order of their names. */
export function mergeDrafts(
  drafts: readonly PastDraft[],
  indexes: readonly number[],
  now: Date = new Date(),
): PastDraft[] {
  const chosen = drafts.filter((_, i) => indexes.includes(i));
  const [first] = chosen;
  if (!first || chosen.length < 2 || !chosen.every((d) => d.files.every(isPicture))) return [...drafts];
  const merged = draftOf(chosen.flatMap((d) => d.files).sort(byName), now);
  return drafts.flatMap((d) =>
    d === first ? [first.edited ? { ...first, files: merged.files } : merged] : chosen.includes(d) ? [] : [d],
  );
}

/** A draft of several pictures cut into one draft a picture. */
export function splitDraft(drafts: readonly PastDraft[], index: number, now: Date = new Date()): PastDraft[] {
  return drafts.flatMap((d, i) => (i === index && d.files.length > 1 ? d.files.map((f) => draftOf([f], now)) : [d]));
}

/** Why a draft cannot be uploaded as it is, as a reason code (messages.ts), or '' when it can. */
export function draftProblem(draft: PastDraft): string {
  if (draft.files.length > MAX_EXAM_PICTURES) return 'too_many_pictures';
  return '';
}

/** The share of right answers among the questions answered, in percent; null when none was answered. */
export function accuracy(correct: number, answered: number): number | null {
  return answered > 0 ? Math.round((correct / answered) * 100) : null;
}

/** "정답률 75% (6/8)", or "아직 안 풂". */
export function accuracyText(correct: number, answered: number): string {
  const share = accuracy(correct, answered);
  return share === null ? '아직 안 풂' : `정답률 ${share}% (${correct}/${answered})`;
}

/** Which choices an answer names, as numbers from 1 in rising order: "2,4" is [2, 4]. */
export function choiceNumbers(answer: string): number[] {
  const out = new Set<number>();
  for (const part of answer.split(/[^0-9]+/)) {
    const n = Number(part);
    if (part !== '' && Number.isInteger(n) && n > 0) out.add(n);
  }
  return [...out].sort((a, b) => a - b);
}

/** The answer that names the choices: [2, 4] is "2,4". */
export function choiceAnswer(numbers: number[]): string {
  return [...new Set(numbers)].sort((a, b) => a - b).join(',');
}

/** An answer as the student reads it back: the choices by number and text, anything else as written. */
export function answerText(question: Pick<PastQuestion, 'kind' | 'choices'>, answer: string): string {
  if (question.kind !== 'choice' || question.choices.length === 0) return answer;
  const numbers = choiceNumbers(answer);
  if (numbers.length === 0 || numbers.some((n) => n > question.choices.length)) return answer;
  return numbers.map((n) => `${n}. ${question.choices[n - 1]}`).join('\n');
}

/** Lines `from` to `to` of a text, from 1, inclusive. */
export function linesOf(text: string, from: number, to: number): string {
  if (from < 1 || to < from) return '';
  return text
    .split('\n')
    .slice(from - 1, to)
    .join('\n');
}

/**
 * The source a page of a past exam is in, and which of its own pages it is: a PDF's pages come one after the other,
 * and each picture is a page. Null when the exam has no such page.
 */
export function pageFile(files: PastFile[], page: number): { file: PastFile; page: number } | null {
  let before = 0;
  for (const file of files) {
    if (page > before && page <= before + file.pages) return { file, page: page - before };
    before += file.pages;
  }
  return null;
}

/** How many pages the sources of a past exam have together. */
export function pageCount(files: PastFile[]): number {
  return files.reduce((sum, f) => sum + f.pages, 0);
}

/**
 * A past exam question quoted in a question to the AI tutor ("AI 튜터에 묻기"): what it is, its text and choices,
 * and the answer the student gave, cut to what the server takes for a quote.
 */
export function tutorQuote(
  label: string,
  question: Pick<PastQuestion, 'number' | 'kind' | 'body' | 'choices'>,
  answer = '',
): DraftAttachment {
  const head = question.number ? `[기출 ${label} ${question.number}번]` : `[기출 ${label}]`;
  const choices = question.choices.map((c, i) => `${i + 1}. ${c}`).join('\n');
  const given = answer.trim() === '' ? '' : `\n\n내 답: ${answerText(question, answer.trim())}`;
  const text = [head, question.body.trim(), choices].filter((part) => part !== '').join('\n') + given;
  return {
    kind: 'text',
    source: 'exam',
    page: 0,
    text: text.length > MAX_QUOTE ? `${text.slice(0, MAX_QUOTE - 1)}…` : text,
  };
}
