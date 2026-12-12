// What the lecture screen and the course's collection show of class transcripts: the professor's words page by page.
import type { RemarkKind, Transcript, TranscriptGuess, TranscriptParagraph, Week } from './model.ts';

/** The PDFs of a week of the course, in the order of the week's row; materials not among `pdfs` are left out. */
export function weekPdfs(weeks: readonly Week[], pdfs: readonly { id: number }[], week: number): number[] {
  const row = weeks.find((w) => w.week === week)?.material_ids ?? [];
  return row.filter((id) => pdfs.some((m) => m.id === id));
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

/** A paragraph of one transcript of the material, with which one. */
export interface PageRemark extends TranscriptParagraph {
  transcriptId: number;
  transcript: string;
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
      .map((p) => ({ ...p, transcriptId: t.id, transcript: t.name })),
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
