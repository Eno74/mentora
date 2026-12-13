/**
 * Formulas in Markdown written by a model, readied for the Markdown parser (remark-math): `$…$`, `$$…$$`, `\(…\)` and
 * `\[…\]`. A formula is kept out of Markdown's hands, so `\;`, `\{`, `_` and `*` in it reach the typesetter as written
 * instead of being read as Markdown's escapes and emphasis.
 *
 * What is done to the text:
 * - `\(…\)` becomes `$…$` and `\[…\]` becomes `$$…$$`, the only signs remark-math reads.
 * - A `$` that opens no formula becomes `\$`, a plain dollar sign. A single `$` opens a formula only when a closing `$`
 *   follows on the same line, the first right after it is no space, the last right before it is no space and no digit
 *   comes right after it (Pandoc's rule), and no inline code starts between them: "$5 and $10" stays money.
 * - A formula still being written (a `$`, `$$`, `\(` or `\[` with no end yet, as while an answer streams in) is shown as
 *   the characters it is, backslashes and all, to the end of its line (`$`, `\(`) or paragraph (`$$`, `\[`). Once its
 *   end arrives it is typeset.
 * - A `$$…$$` on lines of its own, or over several lines, is set apart as a block: its `$$` signs go on lines of their
 *   own, which is the form remark-math reads as one. Between other words on a line it stays in the line.
 * - Code (fenced blocks and inline code) is left as it is.
 */
export function prepareMath(markdown: string): string {
  const out: string[] = [];
  let paragraph: string[] = [];
  let fence: { char: string; size: number } | null = null;
  const flush = () => {
    if (paragraph.length > 0) out.push(paragraphMath(paragraph));
    paragraph = [];
  };
  for (const line of markdown.replace(/\r\n?/g, '\n').split('\n')) {
    if (fence) {
      out.push(line);
      const close = FENCE_CLOSE.exec(line);
      if (close?.[1]?.[0] === fence.char && close[1].length >= fence.size) fence = null;
      continue;
    }
    const open = FENCE_OPEN.exec(line);
    if (open?.[1] && !(open[1][0] === '`' && open[2]?.includes('`'))) {
      flush();
      out.push(line);
      fence = { char: open[1][0] ?? '`', size: open[1].length };
      continue;
    }
    if (CONTAINER_ONLY.test(line)) {
      flush();
      out.push(line);
      continue;
    }
    paragraph.push(line);
  }
  flush();
  return out.join('\n');
}

/** The marks of the blocks a line is in, before its own text: quotes (`>`), list items (`-`, `1.`) and indentation. */
const CONTAINER = /^(?:[ \t]*>)*[ \t]*(?:(?:[-+*]|\d{1,9}[.)])[ \t]+)*/;
/** A line of nothing but those marks: what is before a formula that starts a line, or a blank line in a quote. */
const CONTAINER_ONLY = new RegExp(`${CONTAINER.source}$`);
const QUOTE = /^(?:[ \t]*>)*[ \t]*/;
const FENCE_OPEN = new RegExp(`${CONTAINER.source}(\`{3,}|~{3,})(.*)$`);
const FENCE_CLOSE = /^(?:[ \t]*>)*[ \t]*(`{3,}|~{3,})[ \t]*$/;
/** The line under a table's head: `|---|:---:|`. */
const TABLE_DELIMITER = /^\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$/;
/** A character Markdown lets a backslash escape. */
const PUNCTUATION = /[!-/:-@[-`{-~]/;
const SPACE = /\s/;
const DIGIT = /[0-9]/;
/** What tells `\[…\]` written for a formula from brackets escaped in words ("\[참고\]"). */
const TEX = /[\\^_=+*/<>{}|\n]/;

/** The text of a paragraph (lines with no blank line between them), its formulas readied. */
function paragraphMath(lines: string[]): string {
  const text = lines.join('\n');
  // A formula in a table row may not hold a `|`: it would end the cell. Rows start at the head, above the delimiter.
  const delimiter = lines.findIndex((l) => l.includes('|') && TABLE_DELIMITER.test(l.replace(QUOTE, '')));
  const head = delimiter - 1;
  const tableFrom = head < 0 ? Number.POSITIVE_INFINITY : head === 0 ? 0 : lines.slice(0, head).join('\n').length + 1;
  const out: string[] = [];
  // Up to here the text is shown as its characters: a formula with no end yet.
  let raw = -1;
  let i = 0;
  while (i < text.length) {
    const c = text[i];
    if (c === '`') {
      const size = run(text, i, '`');
      const close = codeEnd(text, i + size, size);
      out.push(text.slice(i, close));
      i = close;
      continue;
    }
    if (i < raw) {
      if (c === '\\' && PUNCTUATION.test(text[i + 1] ?? '')) out.push('\\\\');
      else out.push(c === '$' ? '\\$' : (c ?? ''));
      i++;
      continue;
    }
    if (c === '\\') {
      const next = text[i + 1] ?? '';
      if (next === '(' || next === '[') {
        const inline = next === '(';
        const limit = inline ? lineEnd(text, i) : text.length;
        const close = parenEnd(text, i + 2, limit, inline ? ')' : ']');
        if (close === -1) {
          out.push(`\\\\${next}`);
          raw = limit;
          i += 2;
          continue;
        }
        const body = text.slice(i + 2, close);
        // Brackets of words in a formula's place ("\[참고\]") stay brackets, unless they are all their line holds.
        const alone =
          CONTAINER_ONLY.test(text.slice(text.lastIndexOf('\n', i - 1) + 1, i)) &&
          text.slice(close + 2, lineEnd(text, close + 2)).trim() === '';
        if (body.trim() === '' || (!inline && !TEX.test(body) && !alone)) {
          out.push(`\\${next}`);
          i += 2;
          continue;
        }
        const formula = inline
          ? `$${tex(body.trim(), i >= tableFrom)}$`
          : display(text, i, i + 2, close, close + 2, tableFrom);
        if (formula === null) {
          out.push(`\\${next}`);
          i += 2;
          continue;
        }
        out.push(formula);
        i = close + 2;
        continue;
      }
      out.push(PUNCTUATION.test(next) ? `\\${next}` : '\\');
      i += PUNCTUATION.test(next) ? 2 : 1;
      continue;
    }
    if (c !== '$') {
      out.push(c ?? '');
      i++;
      continue;
    }
    const size = run(text, i, '$');
    if (size === 1) {
      const after = text[i + 1];
      const end = lineEnd(text, i);
      const close = after === undefined || SPACE.test(after) ? null : dollarEnd(text, i + 1, end);
      if (close === null) {
        // No formula, or one still being written when something follows the sign.
        out.push('\\$');
        if (after !== undefined && !SPACE.test(after)) raw = end;
        i++;
        continue;
      }
      // A backtick between the signs is inline code starting: "$10, `$HOME`" is money and code, not a formula.
      const closes =
        close.size === 1 &&
        !SPACE.test(text[close.at - 1] ?? ' ') &&
        !DIGIT.test(text[close.at + 1] ?? '') &&
        !text.slice(i + 1, close.at).includes('`');
      if (!closes) {
        out.push('\\$');
        i++;
        continue;
      }
      out.push(`$${tex(text.slice(i + 1, close.at), i >= tableFrom)}$`);
      i = close.at + 1;
      continue;
    }
    if (size === 2) {
      const close = dollarEnd(text, i + 2, text.length);
      if (close === null) {
        out.push('\\$\\$');
        raw = text.length;
        i += 2;
        continue;
      }
      const formula =
        close.size === 2 && text.slice(i + 2, close.at).trim() !== ''
          ? display(text, i, i + 2, close.at, close.at + 2, tableFrom)
          : null;
      if (formula === null) {
        out.push('\\$\\$');
        i += 2;
        continue;
      }
      out.push(formula);
      i = close.at + 2;
      continue;
    }
    out.push('\\$'.repeat(size));
    i += size;
  }
  return out.join('');
}

/**
 * A formula meant to stand apart (`$$…$$`, `\[…\]`), from its opening sign at `open` to the end of its closing one.
 * On lines of its own or over several lines it becomes a block: `$$`, the formula, `$$`, each sign on a line of its
 * own, with the marks of the list or quote it is in. Between words on one line it stays in the line. Null for one
 * over several rows of a table, which no table can hold.
 */
function display(text: string, open: number, from: number, to: number, end: number, tableFrom: number): string | null {
  const body = tex(text.slice(from, to), open >= tableFrom);
  const several = body.includes('\n');
  if (open >= tableFrom) return several ? null : `$$${body}$$`;
  const start = text.lastIndexOf('\n', open - 1) + 1;
  const atStart = CONTAINER_ONLY.test(text.slice(start, open));
  const after = text.slice(end, lineEnd(text, end));
  if (!several && !(atStart && after.trim() === '')) return `$$${body}$$`;
  // A list item's marker becomes spaces: the lines added stay in the item.
  const marks = (CONTAINER.exec(text.slice(start, open))?.[0] ?? '').replace(/[-+*]|\d{1,9}[.)]/g, (m) =>
    ' '.repeat(m.length),
  );
  const lines = body.split('\n');
  let out = atStart ? '$$' : `\n${marks}$$`;
  const first = lines[0]?.trim() ?? '';
  if (first !== '') out += `\n${marks}${first}`;
  const last = lines.length - 1;
  for (let k = 1; k < lines.length; k++) out += `\n${lines[k]}`;
  // The closing sign goes on a line of its own, after the marks its last line has (or the opening line's).
  out += last > 0 && CONTAINER_ONLY.test(lines[last] ?? '') ? '$$' : `\n${marks}$$`;
  if (after.trim() !== '') out += `\n${marks}`;
  return out;
}

/**
 * A formula's TeX as remark-math must get it: with no `$` in it, which would end it (`\$` is written `\char36`), and,
 * in a table row, with no `|` either (`\vert`, `\|` is `\Vert`).
 */
function tex(body: string, inTable: boolean): string {
  return body.replace(/\\[\s\S]|[|$]/g, (m) => {
    if (m === '$' || m === '\\$') return '\\char36 ';
    if (inTable && m === '|') return '\\vert ';
    if (inTable && m === '\\|') return '\\Vert ';
    return m;
  });
}

function run(text: string, at: number, char: string): number {
  let end = at;
  while (text[end] === char) end++;
  return end - at;
}

function lineEnd(text: string, at: number): number {
  const end = text.indexOf('\n', at);
  return end === -1 ? text.length : end;
}

/** Where inline code opened by `size` backticks ends (after its closing ones); without them, right after the opening. */
function codeEnd(text: string, from: number, size: number): number {
  for (let at = text.indexOf('`', from); at !== -1; ) {
    const length = run(text, at, '`');
    if (length === size) return at + size;
    at = text.indexOf('`', at + length);
  }
  return from;
}

/** The next run of `$` signs before `limit`, skipping what a backslash escapes. */
function dollarEnd(text: string, from: number, limit: number): { at: number; size: number } | null {
  for (let at = from; at < limit; at++) {
    if (text[at] === '\\') at++;
    else if (text[at] === '$') return { at, size: run(text, at, '$') };
  }
  return null;
}

/** Where `\)` or `\]` (`\` and `close`) is before `limit`, or -1. */
function parenEnd(text: string, from: number, limit: number, close: string): number {
  for (let at = from; at < limit - 1; at++) {
    if (text[at] !== '\\') continue;
    if (text[at + 1] === close) return at;
    at++;
  }
  return -1;
}
