// What the lecture screen and the course's collection show of class transcripts: the professor's words page by page.
import type { RemarkKind, Transcript, TranscriptGuess, TranscriptParagraph, Week } from './model.ts';

/**
 * The PDFs of a week of the course, in the order of the week's row; materials not among `pdfs` are left out. A week
 * whose row has none goes on with the last PDF of the nearest week before it (up to three weeks back): a note handed
 * out earlier and still being taught. The server then chooses the notes the transcript's words cover.
 */
export function weekPdfs(weeks: readonly Week[], pdfs: readonly { id: number }[], week: number): number[] {
  const of = (n: number) =>
    (weeks.find((w) => w.week === n)?.material_ids ?? []).filter((id) => pdfs.some((m) => m.id === id));
  const row = of(week);
  if (row.length > 0) return row;
  for (let n = week - 1; n >= week - 3 && n > 0; n--) {
    const before = of(n);
    if (before.length > 0) return before.slice(-1);
  }
  return [];
}

/** What the upload form says of a guess: "3주차 · 근거: …", "추정 3주차 · 근거: …", or why there is none. */
export function guessText(guess: TranscriptGuess): string {
  if (guess.week === 0) return `주차를 정하지 못했습니다 · ${guess.reason}`;
  const reason = guess.reason.replace(/ · 추정$/, '');
  return `${guess.estimated ? '추정 ' : ''}${guess.week}주차 · 근거: ${reason}`;
}

const kinds: Record<RemarkKind, string> = {
  explain: '자료 설명',
  extra: '자료에 없는 말',
  exam: '시험 언급',
};

export function kindText(kind: RemarkKind): string {
  return kinds[kind];
}

/** A time in a recording as the player shows it: "12:05", "1:02:03". '' for a transcript without times. */
export function clock(ms: number): string {
  if (ms < 0) return '';
  const total = Math.floor(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor(total / 60) % 60;
  const s = String(total % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${s}` : `${m}:${s}`;
}

/** A paragraph of one transcript of the material, with which one and the week of its class (0: not known). */
export interface PageRemark extends TranscriptParagraph {
  transcriptId: number;
  transcript: string;
  week: number;
}

/** The pages of a note one class went through: "3주차 수업 p.1–20". */
export interface ClassPages {
  transcriptId: number;
  week: number;
  from: number;
  to: number;
}

/**
 * The pages of the material each class transcript of it went through, by the pages its placed paragraphs are on
 * (guesses left for the model are left out), in the order of the weeks. Only information: the note stays whole.
 */
export function classPages(transcripts: readonly Transcript[], materialId: number): ClassPages[] {
  const out: ClassPages[] = [];
  for (const t of transcripts) {
    const pages = (t.items ?? [])
      .filter((p) => p.material_id === materialId && p.decided !== 'pending')
      .map((p) => p.page);
    if (pages.length > 0) {
      out.push({ transcriptId: t.id, week: t.week, from: Math.min(...pages), to: Math.max(...pages) });
    }
  }
  return out.sort((a, b) => (a.week || 99) - (b.week || 99) || a.from - b.from);
}

/** "3주차 수업 p.1–20 · 4주차 수업 p.21–45"; a class of no known week is "수업". */
export function classPagesText(list: readonly ClassPages[]): string {
  return list
    .map((c) => `${c.week ? `${c.week}주차 ` : ''}수업 ${c.from === c.to ? `p.${c.from}` : `p.${c.from}–${c.to}`}`)
    .join(' · ');
}

/**
 * The paragraphs said at pages `from` to `to` of the material, transcript after transcript, each in the order it was
 * said. A transcript may go on to other PDFs; their paragraphs are left out.
 */
export function remarksOfPages(
  transcripts: readonly Transcript[],
  materialId: number,
  from: number,
  to: number,
): PageRemark[] {
  return transcripts.flatMap((t) =>
    (t.items ?? [])
      .filter((p) => p.material_id === materialId && from <= p.page && p.page <= to)
      .map((p) => ({ ...p, transcriptId: t.id, transcript: t.name, week: t.week })),
  );
}

/** "시험 언급 1 · 자료에 없는 말 2" for a summary line; '' when there is nothing. Explanations are counted last. */
export function kindCounts(remarks: readonly TranscriptParagraph[]): string {
  const order: RemarkKind[] = ['exam', 'extra', 'explain'];
  return order
    .map((kind) => [kind, remarks.filter((r) => r.kind === kind).length] as const)
    .filter(([, n]) => n > 0)
    .map(([kind, n]) => `${kinds[kind]} ${n}`)
    .join(' · ');
}

/** What was taken out of a transcript before it was stored, in one sentence; '' when nothing was. */
export function privacyText(t: Pick<Transcript, 'roll_calls' | 'names' | 'masked'>): string {
  const parts: string[] = [];
  if (t.roll_calls > 0) parts.push(`출석 부르기로 보이는 ${t.roll_calls}곳(이름 ${t.names}개)을 빼고`);
  if (t.masked > 0) parts.push(`다른 곳의 이름 ${t.masked}개를 ○○○로 가리고`);
  return parts.length === 0 ? '' : `${parts.join(' ')} 저장했습니다.`;
}

export function isPlacing(t: Pick<Transcript, 'status'>): boolean {
  return t.status === 'queued' || t.status === 'running';
}
