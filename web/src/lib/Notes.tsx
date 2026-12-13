import { createContext, type ReactNode, useContext, useState } from 'react';
import Markdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';

/**
 * A link target is kept only when it is an absolute http(s) address. Everything else a model could
 * write (javascript:, data:, a path on this site) becomes an empty target.
 */
export function safeUrl(url: string): string {
  return /^https?:\/\//i.test(url.trim()) ? url.trim() : '';
}

interface MdNode {
  type: string;
  value?: string;
  children?: MdNode[];
  data?: { hName?: string; hProperties?: Record<string, unknown> };
}

const highlight = /==([^=\n]+)==/g;

/**
 * Turns `==text==` into a highlight (<mark>). In a lecture note it marks a real blank of the handout that was filled
 * in by guessing, which a reader must be able to tell from the handout's own text. Code keeps the characters.
 */
export function remarkHighlight() {
  const visit = (node: MdNode) => {
    if (!node.children) return;
    node.children = node.children.flatMap((child): MdNode[] => {
      if (child.type !== 'text' || !child.value?.includes('==')) {
        visit(child);
        return [child];
      }
      const out: MdNode[] = [];
      let last = 0;
      for (const match of child.value.matchAll(highlight)) {
        if (match.index > last) out.push({ type: 'text', value: child.value.slice(last, match.index) });
        out.push({ type: 'highlight', data: { hName: 'mark' }, children: [{ type: 'text', value: match[1] }] });
        last = match.index + match[0].length;
      }
      if (last < child.value.length) out.push({ type: 'text', value: child.value.slice(last) });
      return out;
    });
  };
  return (tree: MdNode) => visit(tree);
}

/** A page chip of a lecture note written by sections: [p.N], [p.N–M], or several in one, [p.N, p.M–K]. */
const pageChip = /\[p\.\s?\d+(?:\s?[–-]\s?\d+)?(?:\s?,\s?p\.\s?\d+(?:\s?[–-]\s?\d+)?)*\]/g;
const chipRef = /(\d+)(?:\s?[–-]\s?(\d+))?/g;

/** The pages each reference of a chip's text names, first and last: "[p.8, p.10–11]" is [[8, 8], [10, 11]]. */
export function chipRefs(chip: string): [number, number][] {
  return [...chip.matchAll(chipRef)].map((m) => {
    const first = Number(m[1]);
    return [first, m[2] === undefined ? first : Math.max(first, Number(m[2]))];
  });
}

/** The fold sign: the answer of a question to test oneself is written between two of them. */
const FOLD = '‖';

/** A text's page chips as chip nodes, one per reference, with the text around them. */
function withChips(value: string): MdNode[] {
  const out: MdNode[] = [];
  let last = 0;
  for (const match of value.matchAll(pageChip)) {
    if (match.index > last) out.push({ type: 'text', value: value.slice(last, match.index) });
    for (const [first, end] of chipRefs(match[0])) {
      out.push({
        type: 'pageChip',
        data: { hName: 'button', hProperties: { className: ['note-chip'], dataChipPage: first, dataChipLast: end } },
        children: [{ type: 'text', value: first === end ? `p.${first}` : `p.${first}–${end}` }],
      });
    }
    last = match.index + match[0].length;
  }
  if (last < value.length) out.push({ type: 'text', value: value.slice(last) });
  return out;
}

/**
 * What is between two fold signs among the children of one node becomes a folded answer: it may hold code, bold or a
 * chip. A sign with no partner in the same node stays a sign.
 */
function withFolds(children: MdNode[]): MdNode[] {
  if (!children.some((c) => c.type === 'text' && c.value?.includes(FOLD))) return children;
  const out: MdNode[] = [];
  let fold: MdNode[] | null = null;
  for (const child of children) {
    if (child.type !== 'text' || !child.value?.includes(FOLD)) {
      (fold ?? out).push(child);
      continue;
    }
    child.value.split(FOLD).forEach((part, i) => {
      if (i > 0) {
        if (fold === null) {
          fold = [];
        } else {
          if (fold.length > 0) {
            out.push({
              type: 'fold',
              data: { hName: 'span', hProperties: { className: ['note-fold'] } },
              children: fold,
            });
          }
          fold = null;
        }
      }
      if (part) (fold ?? out).push({ type: 'text', value: part });
    });
  }
  if (fold !== null) out.push({ type: 'text', value: FOLD }, ...(fold as MdNode[]));
  return out;
}

/**
 * The marks of a lecture note written by sections: page chips `[p.N]`, which open that page of the original, and
 * answers folded between `‖` signs. Code keeps the characters.
 */
export function remarkNoteMarks() {
  const visit = (node: MdNode) => {
    if (!node.children) return;
    const children = node.children.flatMap((child): MdNode[] =>
      child.type === 'text' && child.value?.includes('[p.') ? withChips(child.value) : [child],
    );
    for (const child of children) visit(child);
    node.children = withFolds(children);
  };
  return (tree: MdNode) => visit(tree);
}

/** A folded answer: a button until it is opened, then the answer with a button to fold it again. */
function Fold({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  if (!open) {
    return (
      <button type="button" className="note-fold" aria-expanded={false} onClick={() => setOpen(true)}>
        답 보기
      </button>
    );
  }
  return (
    <span className="note-fold-answer">
      {children}
      <button type="button" className="note-fold" aria-expanded={true} onClick={() => setOpen(false)}>
        접기
      </button>
    </span>
  );
}

interface HastNode {
  type: string;
  value?: string;
  tagName?: string;
  properties?: Record<string, unknown>;
  children?: HastNode[];
}

/** The first text in an element, for telling what it is from its words. */
function firstText(node: HastNode | undefined): string {
  if (!node) return '';
  if (node.type === 'text') return node.value?.trim() ?? '';
  for (const child of node.children ?? []) {
    const text = firstText(child);
    if (text) return text;
  }
  return '';
}

const base: Components = {
  a: ({ href, children }) =>
    href ? (
      <a href={href} target="_blank" rel="noopener noreferrer nofollow">
        {children}
      </a>
    ) : (
      <span>{children}</span>
    ),
  img: ({ alt }) => <span className="notes-image">[그림: {alt || '설명 없음'}]</span>,
};

/**
 * What a page chip opens. It reaches the chips through context, so that the components below stay the same from one
 * render to the next: new ones would mount the note anew, closing opened answers and losing a press on a chip.
 */
const PageOpener = createContext<(page: number) => void>(() => {});

/** A page chip: opens the first page it names. */
function Chip({ page, last, children }: { page: number; last: number; children: ReactNode }) {
  const onPage = useContext(PageOpener);
  return (
    <button
      type="button"
      className="note-chip"
      data-chip-page={page}
      data-chip-last={last}
      title={page === last ? `원문 ${page}쪽 열기` : `원문 ${page}–${last}쪽 열기`}
      onClick={() => onPage(page)}
    >
      {children}
    </button>
  );
}

/**
 * What a lecture note shows besides Markdown: its page chips as buttons that open the page, its folded answers, the
 * professor's words (a quote that starts with 「교수님」) and its cue tables (단서 | 정리) in looks of their own. Only these
 * plugins make buttons and spans: HTML written in a note stays text.
 */
const lecture: Components = {
  ...base,
  button: ({ node, children }) => (
    <Chip page={Number(node?.properties?.dataChipPage)} last={Number(node?.properties?.dataChipLast)}>
      {children}
    </Chip>
  ),
  span: ({ node, children }) =>
    Array.isArray(node?.properties?.className) && node.properties.className.includes('note-fold') ? (
      <Fold>{children}</Fold>
    ) : (
      <span>{children}</span>
    ),
  blockquote: ({ node, children }) => (
    <blockquote className={firstText(node).startsWith('「교수님') ? 'note-remark' : undefined}>{children}</blockquote>
  ),
  table: ({ node, children }) => (
    <table className={firstText(node) === '단서' ? 'note-cues' : undefined}>{children}</table>
  ),
};

/** GFM, with strikethrough only between double tildes: notes write ranges as 00~23. */
const gfm: [typeof remarkGfm, { singleTilde: boolean }] = [remarkGfm, { singleTilde: false }];
const plainPlugins = [gfm, remarkHighlight];
const lecturePlugins = [gfm, remarkHighlight, remarkNoteMarks];

/**
 * Renders notes written by a model as Markdown. With `onPage` they are a lecture note: its page chips open the page
 * of the original (onPage) and its answers are folded.
 *
 * The text is untrusted. It is turned into React elements, never into an HTML string: tags written in
 * the notes show up as the characters they are. Images are not loaded at all, because an image address
 * is a way to send what the notes say to another server, and links open in a new tab without a referrer.
 */
export function Notes({ markdown, onPage }: { markdown: string; onPage?: (page: number) => void }) {
  const notes = (
    <Markdown
      remarkPlugins={onPage ? lecturePlugins : plainPlugins}
      urlTransform={safeUrl}
      components={onPage ? lecture : base}
    >
      {markdown}
    </Markdown>
  );
  return (
    <div className="notes">{onPage ? <PageOpener.Provider value={onPage}>{notes}</PageOpener.Provider> : notes}</div>
  );
}
