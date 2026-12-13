// The AI chat's logic that needs no screen: the session tree's layout, citations, the answer stream's lines and the
// words for attachments.
import type { ChatAttachment, ChatRef, ChatSession, ChatSource, DraftAttachment } from './model.ts';

/** A session placed in the tree, in pixels of the tree at 100%: its box's top left, width and depth (0 for a root). */
export interface TreeNode {
  session: ChatSession;
  x: number;
  y: number;
  width: number;
  depth: number;
  /** Sessions below it, folded away. */
  hidden: number;
  children: number;
}

export interface TreeLayout {
  nodes: TreeNode[];
  /** Lines from a session to each of its branches shown. */
  edges: { from: TreeNode; to: TreeNode }[];
  width: number;
  height: number;
}

/** The tree's measures at 100%, in CSS pixels; style.css draws a node to them. */
export const TREE = {
  nodeHeight: 36,
  rowGap: 12,
  /** Right of a node with branches: its fold button. */
  fold: 30,
  /** From the fold button to the branches. */
  branchGap: 36,
  minWidth: 80,
  maxWidth: 240,
} as const;

/**
 * A node's width for its title: the title at the tree's 13px type, a little wide (a Hangul or CJK letter 13px, a space
 * 4.5px, any other 8.5px), and 50px for the room before it, the ⋯ after it and the border. A longer title is cut with an
 * ellipsis.
 */
export function nodeWidth(title: string): number {
  let text = 0;
  for (const letter of title) {
    const code = letter.codePointAt(0) ?? 0;
    text += code >= 0x1100 ? 13 : letter === ' ' ? 4.5 : 8.5;
  }
  return Math.round(Math.min(TREE.maxWidth, Math.max(TREE.minWidth, text + 50)));
}

/**
 * Lays sessions out as a mind map, roots on the left and branches spreading right, oldest at the top, each session
 * level with the middle of its branches. The branches of a folded session are left out and counted on it. A session
 * whose parent is not among `sessions` is a root; roots stack top to bottom.
 */
export function layoutTree(
  sessions: readonly ChatSession[],
  widthOf: (title: string) => number = nodeWidth,
): TreeLayout {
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

  const pitch = TREE.nodeHeight + TREE.rowGap;
  const nodes: TreeNode[] = [];
  const edges: TreeLayout['edges'] = [];
  let next = 0; // the next free row for a leaf
  let width = 0;
  const place = (s: ChatSession, depth: number, x: number): TreeNode => {
    const below = children.get(s.id) ?? [];
    const node: TreeNode = { session: s, x, y: 0, width: widthOf(s.title), depth, hidden: 0, children: below.length };
    nodes.push(node);
    const right = x + node.width + (below.length > 0 ? TREE.fold : 0);
    width = Math.max(width, right);
    if (s.collapsed || below.length === 0) {
      node.y = next++ * pitch;
      node.hidden = s.collapsed ? count(s) : 0;
      return node;
    }
    const placed = below.map((child) => place(child, depth + 1, right + TREE.branchGap));
    node.y = ((placed[0]?.y ?? 0) + (placed[placed.length - 1]?.y ?? 0)) / 2;
    for (const child of placed) edges.push({ from: node, to: child });
    return node;
  };
  for (const root of roots) place(root, 0, 0);
  return { nodes, edges, width, height: Math.max(0, next * pitch - TREE.rowGap) };
}

/** The curve from a session's fold button to one of its branches. */
export function edgePath(from: TreeNode, to: TreeNode): string {
  const sx = from.x + from.width + TREE.fold - 4;
  const sy = from.y + TREE.nodeHeight / 2;
  const ex = to.x;
  const ey = to.y + TREE.nodeHeight / 2;
  const mx = (sx + ex) / 2;
  return `M${sx} ${sy}C${mx} ${sy} ${mx} ${ey} ${ex} ${ey}`;
}

/** How the tree sits in its window: drawn at scale `k`, its top left `x`, `y` pixels from the window's. */
export interface TreeView {
  x: number;
  y: number;
  k: number;
}

export const ZOOM = { min: 0.25, max: 2.5, step: 1.25 } as const;

const clampZoom = (k: number) => Math.min(ZOOM.max, Math.max(ZOOM.min, k));

/** The view zoomed to `k`, the point (px, py) of the window staying over the same spot of the tree. */
export function zoomAt(view: TreeView, k: number, px: number, py: number): TreeView {
  const next = clampZoom(k);
  const ratio = next / view.k;
  return { k: next, x: px - (px - view.x) * ratio, y: py - (py - view.y) * ratio };
}

/** The whole tree in the middle of a `w`×`h` window, at 100% or smaller to fit. */
export function fitView(layout: Pick<TreeLayout, 'width' | 'height'>, w: number, h: number): TreeView {
  const margin = 24;
  const k = clampZoom(Math.min(1, (w - 2 * margin) / layout.width, (h - 2 * margin) / layout.height));
  return { k, x: (w - layout.width * k) / 2, y: (h - layout.height * k) / 2 };
}

/** The view at scale `k` with `node` in the middle of a `w`×`h` window. */
export function centreView(node: TreeNode, w: number, h: number, k: number): TreeView {
  return { k, x: w / 2 - (node.x + node.width / 2) * k, y: h / 2 - (node.y + TREE.nodeHeight / 2) * k };
}

const citation = /\[p\.\s?(\d{1,4})\]/g;
const refCitation = /\[#(Q?)(\d{1,15})(?:,?\s*p\.\s?(\d{1,4}))?\]/g;

/**
 * An answer's citation marks as the page reads them: a page of the material "(5쪽)", an excerpt of another material
 * of the course "(3주차 스택 p.5)". An excerpt not among `refs` (not given, or the answer still being written) is
 * "(다른 자료 p.5)".
 */
export function citeMarkdown(text: string, refs: readonly ChatRef[] = []): string {
  return text
    .replace(refCitation, (_, exam: string, id: string, page?: string) => {
      const ref = exam
        ? refs.find((r) => r.question_id === Number(id))
        : refs.find((r) => !r.question_id && r.material_id === Number(id) && r.page === Number(page ?? 0));
      if (ref) return `(${refLabel(ref)})`;
      if (exam) return '(기출)';
      return page ? `(다른 자료 p.${page})` : '(다른 자료)';
    })
    .replace(citation, '($1쪽)');
}

const refSources: Record<ChatRef['source'], string> = {
  material: '원문',
  note: '정리 노트',
  transcript: '녹취',
  exam: '기출',
};

/** An excerpt as its chip says it: "3주차 스택 p.5", the material's name without its file type; a past exam question as "2024 2학기 기말 3번". */
export function refLabel(r: ChatRef): string {
  if (r.source === 'exam') return r.name;
  const name = r.name.replace(/\.(pdf|hwpx?|pptx|txt|md)$/i, '');
  return r.page > 0 ? `${name} p.${r.page}` : name;
}

/** What an excerpt was taken from, for its chip's tooltip: "3주차 스택.pdf · 정리 노트 5쪽". */
export function refTitle(r: ChatRef): string {
  if (r.source === 'exam') return `기출 · ${r.name}`;
  return r.page > 0 ? `${r.name} · ${refSources[r.source]} ${r.page}쪽` : `${r.name} · ${refSources[r.source]}`;
}

/** Where an excerpt's chip goes: the material on that page, or a past exam's tab at the question. */
export function refHref(r: ChatRef): string {
  if (r.source === 'exam') return `#/past/${r.exam_id}/q/${r.question_id}`;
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
  exam: '기출문제',
};

/** A quote of text of no page: of the conversation, or of a past exam question. It shows over the input as a quote. */
export function isQuote(a: Pick<DraftAttachment, 'source'>): boolean {
  return a.source === 'chat' || a.source === 'exam';
}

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

/** A question carries at most this many attachments (the server's limit). */
export const MAX_DRAFTS = 4;

/**
 * A whole message quoted in the next question ("답장"): its text, cut to what the server takes for a quote, with an
 * ellipsis where it was cut. Null for a message with no text.
 */
export function replyDraft(text: string): DraftAttachment | null {
  const quote = text.trim();
  if (quote === '') return null;
  return {
    kind: 'text',
    source: 'chat',
    page: 0,
    text: quote.length > MAX_QUOTE ? `${quote.slice(0, MAX_QUOTE - 1)}…` : quote,
  };
}
