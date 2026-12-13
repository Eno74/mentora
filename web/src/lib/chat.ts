// The AI chat's logic that needs no screen: the session tree's layout, citations, the answer stream's lines and the
// words for attachments.
import type { ChatAttachment, ChatRef, ChatSession, ChatSource, DraftAttachment } from './model.ts';

/** A session placed in the tree. `x` is in columns (a leaf takes one), `depth` in rows from the top. */
export interface TreeNode {
  session: ChatSession;
  x: number;
  depth: number;
  /** Sessions below it, folded away. */
  hidden: number;
  children: number;
}

export interface TreeLayout {
  nodes: TreeNode[];
  /** Lines from a session to each of its branches shown. */
  edges: { from: TreeNode; to: TreeNode }[];
  columns: number;
  rows: number;
}

/**
 * Lays sessions out top to bottom: a root at the top, its branches in the row below, oldest on the left, each session
 * centred over its branches. The branches of a folded session are left out and counted on it. A session whose parent is
 * not among `sessions` is a root.
 */
export function layoutTree(sessions: readonly ChatSession[]): TreeLayout {
  const ids = new Set(sessions.map((s) => s.id));
  const children = new Map<number, ChatSession[]>();
  const roots: ChatSession[] = [];
  const byAge = [...sessions].sort((a, b) => a.created_at - b.created_at || a.id - b.id);
  for (const s of byAge) {
    if (s.parent_id && ids.has(s.parent_id)) {
      const list = children.get(s.parent_id) ?? [];
      list.push(s);
      children.set(s.parent_id, list);
    } else {
      roots.push(s);
    }
  }
  const count = (s: ChatSession): number =>
    (children.get(s.id) ?? []).reduce((sum, child) => sum + 1 + count(child), 0);

  const nodes: TreeNode[] = [];
  const edges: TreeLayout['edges'] = [];
  let next = 0; // the next free column for a leaf
  let rows = 0;
  const place = (s: ChatSession, depth: number): TreeNode => {
    rows = Math.max(rows, depth + 1);
    const below = children.get(s.id) ?? [];
    const node: TreeNode = { session: s, x: 0, depth, hidden: 0, children: below.length };
    nodes.push(node);
    if (s.collapsed || below.length === 0) {
      node.x = next++;
      node.hidden = s.collapsed ? count(s) : 0;
      return node;
    }
    const placed = below.map((child) => place(child, depth + 1));
    node.x = ((placed[0]?.x ?? 0) + (placed[placed.length - 1]?.x ?? 0)) / 2;
    for (const child of placed) edges.push({ from: node, to: child });
    return node;
  };
  for (const root of roots) place(root, 0);
  return { nodes, edges, columns: next, rows };
}

const citation = /\[p\.\s?(\d{1,4})\]/g;
const refCitation = /\[#(\d{1,15})(?:,?\s*p\.\s?(\d{1,4}))?\]/g;

/**
 * An answer's citation marks as the page reads them: a page of the material "(5쪽)", an excerpt of another material
 * of the course "(3주차 스택 p.5)". An excerpt not among `refs` (not given, or the answer still being written) is
 * "(다른 자료 p.5)".
 */
export function citeMarkdown(text: string, refs: readonly ChatRef[] = []): string {
  return text
    .replace(refCitation, (_, id: string, page?: string) => {
      const ref = refs.find((r) => r.material_id === Number(id) && r.page === Number(page ?? 0));
      if (ref) return `(${refLabel(ref)})`;
      return page ? `(다른 자료 p.${page})` : '(다른 자료)';
    })
    .replace(citation, '($1쪽)');
}

const refSources: Record<ChatRef['source'], string> = { material: '원문', note: '정리 노트', transcript: '녹취' };

/** An excerpt as its chip says it: "3주차 스택 p.5", the material's name without its file type. */
export function refLabel(r: ChatRef): string {
  const name = r.name.replace(/\.(pdf|hwpx?|pptx|txt|md)$/i, '');
  return r.page > 0 ? `${name} p.${r.page}` : name;
}

/** What an excerpt was taken from, for its chip's tooltip: "3주차 스택.pdf · 정리 노트 5쪽". */
export function refTitle(r: ChatRef): string {
  return r.page > 0 ? `${r.name} · ${refSources[r.source]} ${r.page}쪽` : `${r.name} · ${refSources[r.source]}`;
}

/** Where an excerpt's chip goes: the material on that page. */
export function refHref(r: ChatRef): string {
  return r.page > 0 ? `#/materials/${r.material_id}/${r.page}` : `#/materials/${r.material_id}`;
}

const COURSE_KEY = 'mentora.chat.course';

/** "과목 전체 참고", for every material: on unless turned off. */
export function loadCourseScope(store: Pick<Storage, 'getItem'> = localStorage): boolean {
  return store.getItem(COURSE_KEY) !== '0';
}

export function saveCourseScope(on: boolean, store: Pick<Storage, 'setItem'> = localStorage): void {
  store.setItem(COURSE_KEY, on ? '1' : '0');
}

/** Splits what has arrived of a JSON-lines stream into whole lines and the unfinished rest. */
export function splitLines(buffer: string): [string[], string] {
  const parts = buffer.split('\n');
  const rest = parts.pop() ?? '';
  return [parts.filter((line) => line.trim() !== ''), rest];
}

const sources: Record<ChatSource, string> = {
  pdf: '원문 PDF',
  note: '정리 노트',
  transcript: '녹취',
  chat: '대화 인용',
};

/** Where an attachment comes from: "원문 PDF · 5쪽". */
export function sourceLabel(a: Pick<ChatAttachment, 'source' | 'page'>): string {
  return a.page > 0 ? `${sources[a.source]} · ${a.page}쪽` : sources[a.source];
}

/** The short label of an attachment in the composer: "5쪽 · 표준오차 = …" or "5쪽 영역". */
export function chipLabel(a: DraftAttachment): string {
  const where = a.page > 0 ? `${a.page}쪽` : sources[a.source];
  if (a.kind === 'image') return `${where} 영역`;
  const text = (a.text ?? '').replace(/\s+/g, ' ').trim();
  return `${where} · ${text.length > 14 ? `${text.slice(0, 14)}…` : text}`;
}

/** Selected text is cut to what the server takes for one attachment. */
export const MAX_QUOTE = 4000;
