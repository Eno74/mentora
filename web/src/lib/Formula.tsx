import 'katex/dist/katex.min.css';
import katex from 'katex';
import { useLayoutEffect, useRef, useState } from 'react';

/**
 * A formula typeset by KaTeX. KaTeX builds the elements itself (never an HTML string), writes no link and loads
 * nothing: `trust` stays off, and `maxSize`/`maxExpand` keep a formula from drawing a page-sized box or expanding
 * macros without end. A formula KaTeX cannot read is shown as written, between its `$` signs.
 *
 * `data-tex` keeps the TeX for a quote of the text (see readableText): the typeset glyphs read badly as text.
 */
export default function Formula({ tex, display }: { tex: string; display: boolean }) {
  const box = useRef<HTMLSpanElement>(null);
  const [error, setError] = useState<string | null>(null);
  useLayoutEffect(() => {
    const element = box.current;
    if (!element) return;
    try {
      katex.render(tex, element, {
        displayMode: display,
        throwOnError: true,
        strict: 'ignore',
        maxSize: 50,
        maxExpand: 500,
      });
      setError(null);
    } catch (e) {
      element.textContent = display ? `$$${tex}$$` : `$${tex}$`;
      setError(e instanceof Error ? e.message : String(e));
    }
  }, [tex, display]);
  return (
    <span
      ref={box}
      className={`${display ? 'math-display' : 'math-inline'}${error === null ? '' : ' math-raw'}`}
      data-tex={tex}
      data-display={display || undefined}
      title={error === null ? undefined : `수식을 읽지 못해 쓴 그대로 보여 줍니다: ${error}`}
    />
  );
}
