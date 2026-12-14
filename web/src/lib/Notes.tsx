import { createContext, lazy, type ReactNode, Suspense, useContext, useState } from 'react';
import Markdown, { type Components } from 'react-markdown';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import { prepareMath } from './markdownMath.ts';
import { blankBoxes, codeWithBlanks } from './PastBlanks.tsx';
import { markPieces } from './pastMarks.ts';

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

/** A piece of a node's children while its highlights are found: a node kept whole, text, or a `==` sign. */
type HighlightPiece =
  | { node: MdNode }
  | { text: string }
  | { sign: true; line: number; open: boolean; close: boolean; pair?: boolean };

// Signs that make `==` part of an operator (`!==`, `<=`, `==>`, `===`) rather than a highlight.
const OPERATOR = /[=!<>]/;
const SPACE = /\s/;
// A letter or digit of code just outside a sign: `pid==0` is a comparison, not the start of a highlight.
const WORD = /[A-Za-z0-9_]/;

/** The character next to a child on one side: its own text's, or a stand-in for any other node ('' at the edge). */
function edgeChar(child: MdNode | undefined, last: boolean): string {
  if (child === undefined) return '';
  if (child.type === 'break') return '\n';
  if (child.type !== 'text') return '\u0001';
  return (last ? child.value?.at(-1) : child.value?.[0]) ?? '';
}

/** Whether a node's text runs over more than one line (bold written over a line break). */
function spansLines(node: MdNode): boolean {
  return node.value?.includes('\n') === true || (node.children ?? []).some(spansLines);
}

/**
 * The highlights among the children of one node, or null when there is none. A sign opens when the next character is
 * not a space and closes when the one before is not; neither side may be `=`, `!`, `<` or `>`; the text before an
 * opening sign and after a closing one is not a letter or digit of code; a highlight ends on the line it starts.
 */
function withHighlights(children: MdNode[]): MdNode[] | null {
  const pieces: HighlightPiece[] = [];
  let line = 0;
  children.forEach((child, i) => {
    if (child.type === 'break') line++;
    const value = child.type === 'text' ? child.value : undefined;
    if (value === undefined || !value.includes('==')) {
      pieces.push(value === undefined ? { node: child } : { text: value });
      if (value?.includes('\n')) line += value.split('\n').length - 1;
      else if (value === undefined && spansLines(child)) line++;
      return;
    }
    let last = 0;
    for (const run of value.matchAll(/=+|\n/g)) {
      if (run[0] === '\n') {
        line++;
        continue;
      }
      if (run[0].length !== 2) continue;
      const at = run.index;
      const before = value[at - 1] ?? edgeChar(children[i - 1], true);
      const after = value[at + 2] ?? edgeChar(children[i + 1], false);
      if (OPERATOR.test(before) || OPERATOR.test(after)) continue;
      const open = after !== '' && !SPACE.test(after) && !WORD.test(before);
      const close = before !== '' && !SPACE.test(before) && !WORD.test(after);
      if (!open && !close) continue;
      if (at > last) pieces.push({ text: value.slice(last, at) });
      pieces.push({ sign: true, line, open, close });
      last = at + 2;
    }
    if (last < value.length) pieces.push({ text: value.slice(last) });
  });

  let opening: (HighlightPiece & { sign: true }) | null = null;
  let found = false;
  for (const piece of pieces) {
    if (!('sign' in piece)) continue;
    if (opening !== null && opening.line === piece.line && piece.close) {
      opening.pair = true;
      piece.pair = true;
      opening = null;
      found = true;
    } else if (piece.open) {
      opening = piece;
    }
  }
  if (!found) return null;

  const out: MdNode[] = [];
  let into = out;
  for (const piece of pieces) {
    if ('node' in piece) {
      into.push(piece.node);
    } else if ('sign' in piece && piece.pair) {
      if (into === out) {
        const mark: MdNode = { type: 'highlight', data: { hName: 'mark' }, children: [] };
        out.push(mark);
        into = mark.children as MdNode[];
      } else {
        into = out;
      }
    } else {
      const text = 'text' in piece ? piece.text : '==';
      const prev = into.at(-1);
      if (prev?.type === 'text') prev.value += text;
      else into.push({ type: 'text', value: text });
    }
  }
  return out;
}

/**
 * Turns `==text==` into a highlight (<mark>), as Obsidian reads it, so that a comparison (`pid == 0`, `a <= b`,
 * `x !== y`) stays text. In a lecture note it marks a real blank of the handout that was filled in by guessing, which
 * a reader must be able to tell from the handout's own text. Code and formulas keep the characters.
 */
export function remarkHighlight() {
  const visit = (node: MdNode) => {
    if (!node.children) return;
    for (const child of node.children) visit(child);
    node.children = withHighlights(node.children) ?? node.children;
  };
  return (tree: MdNode) => visit(tree);
}

/**
 * Turns a line break written as `<br>` (as models do inside a table cell, where Markdown has no other) into a line
 * break. Any other HTML stays text.
 */
export function remarkBreakTags() {
  const visit = (node: MdNode) => {
    for (const child of node.children ?? []) {
      if (child.type === 'html' && /^<br\s*\/?>$/i.test(child.value ?? '')) {
        child.type = 'break';
        delete child.value;
      } else {
        visit(child);
      }
    }
  };
  return (tree: MdNode) => visit(tree);
}

/**
 * Shows every line of a paragraph on a line of its own. Markdown joins the lines of a paragraph with a space, but a
 * model answer, a marking's feedback and a past exam question are written line by line: a program's output, the
 * answers of several blanks, the steps of a working. Code and formulas keep their own lines anyway.
 */
export function remarkLineBreaks() {
  const visit = (node: MdNode) => {
    if (!node.children) return;
    node.children = node.children.flatMap((child) => {
      if (child.type !== 'text' || !child.value?.includes('\n')) {
        visit(child);
        return [child];
      }
      return child.value
        .split(/[ \t]*\r?\n[ \t]*/)
        .flatMap((line, i): MdNode[] => [
          ...(i > 0 ? [{ type: 'break' }] : []),
          ...(line ? [{ type: 'text', value: line }] : []),
        ]);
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

/**
 * The marks of a past exam question (pastMarks.ts): ⟦그림 N⟧ becomes where its figure is shown, ⟦label⟧ a blank box.
 * Code keeps its characters here; the code block shows its blanks itself.
 */
export function remarkPastMarks() {
  const visit = (node: MdNode) => {
    if (!node.children) return;
    node.children = node.children.flatMap((child): MdNode[] => {
      if (child.type !== 'text' || !child.value?.includes('⟦')) {
        visit(child);
        return [child];
      }
      return markPieces(child.value).map((piece): MdNode => {
        if ('text' in piece) return { type: 'text', value: piece.text };
        if ('figure' in piece) {
          return {
            type: 'pastFigure',
            data: { hName: 'span', hProperties: { className: ['past-figure-mark'], dataFigure: piece.figure } },
          };
        }
        return {
          type: 'pastBlank',
          data: { hName: 'span', hProperties: { className: ['past-blank'] } },
          children: [{ type: 'text', value: piece.blank || '\u00a0' }],
        };
      });
    });
  };
  return (tree: MdNode) => visit(tree);
}

/** What shows the figures of a past exam question; null outside one, where ⟦…⟧ is text like any. */
const PastFigures = createContext<((n: number) => ReactNode) | null>(null);

/** Where a question's figure stands: the figure, or nothing when the question has no such figure. */
function FigureSlot({ n }: { n: number }) {
  const show = useContext(PastFigures);
  return show ? show(n) : null;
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

/** KaTeX and highlight.js are large: each is loaded with the first formula or code block to show. */
const Formula = lazy(() => import('./Formula.tsx'));
const Highlight = lazy(() => import('./Highlight.tsx'));

/** A formula: as written, between its `$` signs, until the typesetter has loaded. */
function TeX({ tex, display }: { tex: string; display: boolean }) {
  const written = (
    <span className={display ? 'math-display math-raw' : 'math-inline math-raw'}>
      {display ? `$$${tex}$$` : `$${tex}$`}
    </span>
  );
  return (
    <Suspense fallback={written}>
      <Formula tex={tex} display={display} />
    </Suspense>
  );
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
  // remark-math writes a formula in a line as code of class math-inline, and one standing apart (or a ```math
  // block) as code of class language-math in a <pre>. A code block of a language (```cpp) is code of class
  // language-cpp, highlighted once highlight.js has loaded.
  code: ({ className, children }) => <Code className={className}>{children}</Code>,
  pre: ({ node, children }) => {
    const code = node?.children[0];
    const classes = code?.type === 'element' ? code.properties.className : undefined;
    if (code?.type !== 'element' || !Array.isArray(classes) || !classes.includes('language-math')) {
      return <pre>{children}</pre>;
    }
    return <TeX tex={code.children.map((c) => (c.type === 'text' ? c.value : '')).join('')} display />;
  },
};

/** Code in a line or a block: a formula, highlighted code of a language, or plain. In a past exam question, its blanks. */
function Code({ className, children }: { className?: string; children: ReactNode }) {
  const past = useContext(PastFigures) !== null;
  if (className?.split(' ').includes('math-inline')) return <TeX tex={String(children)} display={false} />;
  const language = /(?:^|\s)language-(\S+)/.exec(className ?? '')?.[1];
  if (typeof children !== 'string') return <code className={className}>{children}</code>;
  const { code, blanks } = past ? codeWithBlanks(children) : { code: children, blanks: [] };
  const plain = <code className={className}>{blanks.length > 0 ? blankBoxes(code, blanks) : code}</code>;
  if (!language) return plain;
  return (
    <Suspense fallback={plain}>
      <Highlight code={code} language={language} blanks={blanks} />
    </Suspense>
  );
}

/** A past exam question's marks: its figures where they stand and its blanks as boxes. */
const past: Components = {
  ...base,
  span: ({ node, children }) => {
    const classes = node?.properties?.className;
    if (Array.isArray(classes) && classes.includes('past-figure-mark')) {
      return <FigureSlot n={Number(node?.properties?.dataFigure)} />;
    }
    return (
      <span className={Array.isArray(classes) && classes.includes('past-blank') ? 'past-blank' : undefined}>
        {children}
      </span>
    );
  },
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

/** The looks of a quote by its first words: the professor's words, a page the class did not explain, a supplement. */
function quoteClass(text: string): string | undefined {
  if (text.startsWith('「교수님')) return 'note-remark';
  if (text.startsWith('수업에서 설명 안 함')) return 'note-untaught';
  if (text.startsWith('보충 (')) return 'note-extra';
  return undefined;
}

/**
 * What a lecture note shows besides Markdown: its page chips as buttons that open the page, its folded answers, the
 * professor's words (a quote that starts with 「교수님」), a page the class did not explain, a supplement the handout and
 * the class do not have, and its cue tables (단서 | 정리) in looks of their own. Only these plugins make buttons and
 * spans: HTML written in a note stays text.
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
  blockquote: ({ node, children }) => <blockquote className={quoteClass(firstText(node))}>{children}</blockquote>,
  table: ({ node, children }) => (
    <table className={firstText(node) === '단서' ? 'note-cues' : undefined}>{children}</table>
  ),
};

/** GFM, with strikethrough only between double tildes: notes write ranges as 00~23. */
const gfm: [typeof remarkGfm, { singleTilde: boolean }] = [remarkGfm, { singleTilde: false }];
const plainPlugins = [gfm, remarkMath, remarkHighlight, remarkBreakTags];
const linePlugins = [...plainPlugins, remarkLineBreaks];
const lecturePlugins = [gfm, remarkMath, remarkHighlight, remarkBreakTags, remarkNoteMarks];
const pastPlugins = [gfm, remarkMath, remarkHighlight, remarkBreakTags, remarkPastMarks, remarkLineBreaks];

/**
 * Renders notes written by a model as Markdown (GitHub's: tables, task lists, strikethrough), with formulas between
 * `$` signs (or `\(…\)`, `\[…\]`) typeset by KaTeX; see prepareMath for how they are told from the rest. With
 * `onPage` they are a lecture note: its page chips open the page of the original (onPage) and its answers are folded.
 *
 * With `figure` they are a past exam question: ⟦그림 N⟧ shows `figure(N)` there and ⟦(A)⟧ a blank box, in code too.
 * A past exam question, and with `lines` any text, shows each line of a paragraph on a line of its own; a chat answer
 * and a lecture note keep Markdown's way of joining them.
 *
 * The text is untrusted. It is turned into React elements, never into an HTML string: tags written in
 * the notes show up as the characters they are. Images are not loaded at all, because an image address
 * is a way to send what the notes say to another server, and links open in a new tab without a referrer.
 */
export function Notes({
  markdown,
  onPage,
  figure,
  lines = false,
}: {
  markdown: string;
  onPage?: (page: number) => void;
  figure?: (n: number) => ReactNode;
  lines?: boolean;
}) {
  const notes = (
    <Markdown
      remarkPlugins={onPage ? lecturePlugins : figure ? pastPlugins : lines ? linePlugins : plainPlugins}
      urlTransform={safeUrl}
      components={onPage ? lecture : figure ? past : base}
    >
      {prepareMath(markdown)}
    </Markdown>
  );
  if (onPage) {
    return (
      <div className="notes">
        <PageOpener.Provider value={onPage}>{notes}</PageOpener.Provider>
      </div>
    );
  }
  return (
    <div className="notes">{figure ? <PastFigures.Provider value={figure}>{notes}</PastFigures.Provider> : notes}</div>
  );
}
