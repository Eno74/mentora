import type { RootContent } from 'hast';
import { common, createLowlight } from 'lowlight';
import { type ReactNode, useMemo } from 'react';
import { blankBoxes } from './PastBlanks.tsx';

/** highlight.js's common languages (C, C++, Java, Python, JavaScript, SQL, shell and some thirty more). */
const lowlight = createLowlight(common);

/** Its spans as React elements: the code stays text, never HTML. Blanks kept out of the code come back as boxes. */
function elements(nodes: RootContent[], blanks: string[]): ReactNode[] {
  return nodes.map((node, i) => {
    if (node.type === 'text') return blanks.length > 0 ? blankBoxes(node.value, blanks) : node.value;
    if (node.type !== 'element') return null;
    const className = node.properties.className;
    return (
      // biome-ignore lint/suspicious/noArrayIndexKey: the spans of one highlighting, which never reorders
      <span key={i} className={Array.isArray(className) ? className.join(' ') : undefined}>
        {elements(node.children, blanks)}
      </span>
    );
  });
}

/**
 * A code block of a language highlight.js knows, coloured as the theme says (.hljs-* in style.css). One in another
 * language, or none, stays plain: a guess at the language would colour it wrongly as often as not. `blanks` are the
 * blank boxes of a past exam question kept out of the code (codeWithBlanks).
 */
export default function Highlight({
  code,
  language,
  blanks = [],
}: {
  code: string;
  language: string;
  blanks?: string[];
}) {
  const highlighted = useMemo(
    () =>
      lowlight.registered(language)
        ? elements(lowlight.highlight(language, code).children, blanks)
        : blanks.length > 0
          ? blankBoxes(code, blanks)
          : code,
    [code, language, blanks],
  );
  return <code className={`language-${language} hljs`}>{highlighted}</code>;
}
