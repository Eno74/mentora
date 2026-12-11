import Markdown from 'react-markdown';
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
  data?: { hName?: string };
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

/**
 * Renders notes written by a model as Markdown.
 *
 * The text is untrusted. It is turned into React elements, never into an HTML string: tags written in
 * the notes show up as the characters they are. Images are not loaded at all, because an image address
 * is a way to send what the notes say to another server, and links open in a new tab without a referrer.
 */
export function Notes({ markdown }: { markdown: string }) {
  return (
    <div className="notes">
      <Markdown
        remarkPlugins={[remarkGfm, remarkHighlight]}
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
