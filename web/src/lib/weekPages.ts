// The pages each week went through of a lecture PDF that runs over several weeks: how a week shows them, and the
// arithmetic of dragging their edges on the checking screen. Pure, so the pages only draw it.
import type { NoteBlock, WeekPages } from './model.ts';

/** "p.12–30", or "p.12" for one page. */
export function pagesText(r: Pick<WeekPages, 'from' | 'to'>): string {
  return r.from === r.to ? `p.${r.from}` : `p.${r.from}–${r.to}`;
}

/** Whether the pages are only an estimate: the topic's words, or shared out evenly. */
export function isEstimate(r: Pick<WeekPages, 'basis'>): boolean {
  return r.basis === 'topic' || r.basis === 'even';
}

/** What the pages went by, in the student's words: "3주차 녹취 기준", "손으로 정함", "추정: …". */
export function basisText(r: Pick<WeekPages, 'basis' | 'reason'>): string {
  if (r.basis === 'user') return '손으로 정함';
  return r.reason || (isEstimate(r) ? '추정' : '');
}

/** "p.12–30 (3주차 녹취 기준)": the line a week shows of its pages. */
export function rangeLine(r: Pick<WeekPages, 'from' | 'to' | 'basis' | 'reason'>): string {
  const basis = basisText(r);
  return basis ? `${pagesText(r)} (${basis})` : pagesText(r);
}

/** The pages week `week` went through of the material, if it runs over weeks. */
export function weekRange(all: readonly WeekPages[], materialId: number, week: number): WeekPages | undefined {
  return all.find((r) => r.material_id === materialId && r.week === week);
}

/**
 * The blocks of a note written from pages `from` to `to` (a block that runs over the edge too), and how many blocks
 * of the note come before them. They are the blocks of the note in order, so a place in them is a place in the note
 * once offset is added. The whole note comes back as it is.
 */
export function blocksInPages<T extends Pick<NoteBlock, 'from' | 'to'>>(
  blocks: readonly T[],
  from: number,
  to: number,
): { blocks: readonly T[]; offset: number } {
  if (from <= 1 && to === Number.POSITIVE_INFINITY) return { blocks, offset: 0 };
  const offset = blocks.findIndex((b) => b.to >= from && b.from <= to);
  if (offset < 0) return { blocks: [], offset: 0 };
  return { blocks: blocks.filter((b) => b.to >= from && b.from <= to), offset };
}

/** The page under a point `x` pixels into a bar `width` wide that shows pages 1 to `pages`. */
export function pageAt(x: number, width: number, pages: number): number {
  if (width <= 0) return 1;
  return Math.min(pages, Math.max(1, Math.floor((x / width) * pages) + 1));
}

/**
 * The pages after one edge was dragged to `page`: the start moves up to the end at most and the end down to the start
 * at most, so a week always keeps a page.
 */
export function moveEdge(
  r: { from: number; to: number },
  edge: 'from' | 'to',
  page: number,
): { from: number; to: number } {
  return edge === 'from' ? { from: Math.min(page, r.to), to: r.to } : { from: r.from, to: Math.max(page, r.from) };
}

/** The left offset and width of pages `from` to `to` on a bar of `pages` pages, in percent. */
export function barBox(from: number, to: number, pages: number): { left: number; width: number } {
  const n = Math.max(pages, 1);
  return { left: ((from - 1) / n) * 100, width: ((to - from + 1) / n) * 100 };
}
