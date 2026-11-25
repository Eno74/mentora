import Markdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

/**
 * A link target is kept only when it is an absolute http(s) address. Everything else a model could
 * write (javascript:, data:, a path on this site) becomes an empty target.
 */
export function safeUrl(url: string): string {
  return /^https?:\/\//i.test(url.trim()) ? url.trim() : '';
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
        remarkPlugins={[remarkGfm]}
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
