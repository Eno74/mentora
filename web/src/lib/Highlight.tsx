import type { RootContent } from 'hast';
import { common, createLowlight } from 'lowlight';
import { type ReactNode, useMemo } from 'react';

/** highlight.js's common languages (C, C++, Java, Python, JavaScript, SQL, shell and some thirty more). */
const lowlight = createLowlight(common);

/** Its spans as React elements: the code stays text, never HTML. */
function elements(nodes: RootContent[]): ReactNode[] {
  return nodes.map((node, i) => {
    if (node.type === 'text') return node.value;
    if (node.type !== 'element') return null;
    const className = node.properties.className;
    return (
      // biome-ignore lint/suspicious/noArrayIndexKey: the spans of one highlighting, which never reorders
      <span key={i} className={Array.isArray(className) ? className.join(' ') : undefined}>
        {elements(node.children)}
      </span>
    );
  });
}

/**
 * A code block of a language highlight.js knows, coloured as the theme says (.hljs-* in style.css). One in another
 * language, or none, stays plain: a guess at the language would colour it wrongly as often as not.
 */
export default function Highlight({ code, language }: { code: string; language: string }) {
  const highlighted = useMemo(
    () => (lowlight.registered(language) ? elements(lowlight.highlight(language, code).children) : code),
    [code, language],
  );
  return <code className={`language-${language} hljs`}>{highlighted}</code>;
}
