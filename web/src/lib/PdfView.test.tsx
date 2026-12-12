import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { PdfView } from './PdfView.tsx';

const box = { x: 0.25, y: 0.1, width: 0.5, height: 0.2 };

/** The markup of page `n`: from its element to the next page's. */
function page(html: string, n: number): string {
  const start = html.indexOf(`data-page="${n}"`);
  const end = html.indexOf(`data-page="${n + 1}"`, start);
  return html.slice(start, end < 0 ? undefined : end);
}

describe('PdfView', () => {
  it('keeps a picked region marked on its page after region mode ends', () => {
    for (const regionMode of [false, true]) {
      const html = renderToStaticMarkup(
        <PdfView
          materialId={1}
          pages={3}
          page={1}
          scroll={0}
          onPage={() => {}}
          regionMode={regionMode}
          mark={{ page: 2, box }}
        />,
      );
      expect(page(html, 1)).not.toContain('pdf-region-marked');
      expect(page(html, 2)).toContain(
        'class="pdf-region pdf-region-marked" style="left:25%;top:10%;width:50%;height:20%"',
      );
      expect(page(html, 3)).not.toContain('pdf-region-marked');
    }
  });
});
