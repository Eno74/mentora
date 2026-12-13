import 'katex/dist/katex.min.css';
import Markdown from 'react-markdown';
import rehypeKatex from 'rehype-katex';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import { remarkHighlight, safeUrl } from './Notes.tsx';

/**
 * Markdown with formulas: `$x^2$` in a line and `$$…$$` on a line of its own are typeset (KaTeX), besides what
 * Notes renders. A past exam question keeps the code blocks, tables and formulas of its source this way.
 *
 * The text is as untrusted as a note's. It becomes React elements, never an HTML string; KaTeX writes no links and
 * loads nothing (its `trust` stays off), and a formula it cannot read is shown as it was written, in red.
 */
export default function MathNotes({ markdown }: { markdown: string }) {
  return (
    <div className="notes">
      <Markdown
        remarkPlugins={[remarkGfm, remarkMath, remarkHighlight]}
        rehypePlugins={[[rehypeKatex, { throwOnError: false, strict: false }]]}
        urlTransform={safeUrl}
        components={{
          a: ({ href, children }) =>
            href ? (
              <a href={href} target="_blank" rel="noopener noreferrer nofollow">
                {children}
              </a>
            ) : (
              <span>{children}</span>
            ),
          img: ({ alt }) => <span className="notes-image">[그림: {alt || '설명 없음'}]</span>,
        }}
      >
        {markdown}
      </Markdown>
    </div>
  );
}
