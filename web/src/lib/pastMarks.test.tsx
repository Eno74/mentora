// @vitest-environment jsdom
import { render, screen } from '@testing-library/react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { Notes } from './Notes.tsx';
import { addFigure, markPieces, removeFigure, trimBox } from './pastMarks.ts';

const figure = (page: number) => ({ page, x: 0.1, y: 0.2, w: 0.3, h: 0.1 });

describe('past exam question marks', () => {
  it('cuts text at figures and blanks', () => {
    expect(markPieces('Result ⟦그림 2⟧ and ⟦(A)⟧ or ⟦ ⟧.')).toEqual([
      { text: 'Result ' },
      { figure: 2 },
      { text: ' and ' },
      { blank: '(A)' },
      { text: ' or ' },
      { blank: '' },
      { text: '.' },
    ]);
  });

  it('adds a figure at the end and renumbers the ones after a figure taken out', () => {
    const one = addFigure('문제', [], figure(1));
    expect(one.body).toBe('문제\n\n⟦그림 1⟧');
    const two = addFigure('⟦그림 1⟧ 사이 ⟦그림 2⟧\n\n끝', [figure(1), figure(2)], figure(3));
    expect(two.body.endsWith('⟦그림 3⟧')).toBe(true);
    const out = removeFigure(two.body, two.figures, 0);
    expect(out.body).toBe('사이 ⟦그림 1⟧\n\n끝\n\n⟦그림 2⟧');
    expect(out.figures.map((f) => f.page)).toEqual([2, 3]);
    expect(
      addFigure(
        'x',
        Array.from({ length: 8 }, () => figure(1)),
        figure(2),
      ).figures,
    ).toHaveLength(8);
  });

  it('trims a figure to what it shows on white, and leaves one on a dark ground whole', () => {
    const picture = (width: number, height: number, ground: number) => {
      const data = new Uint8ClampedArray(width * height * 4).fill(ground);
      for (let y = 30; y < 40; y++) {
        for (let x = 20; x < 60; x++) data.fill(0, (y * width + x) * 4, (y * width + x) * 4 + 3);
      }
      return data;
    };
    expect(trimBox(picture(100, 80, 255), 100, 80, 5)).toEqual({ x: 15, y: 25, w: 50, h: 20 });
    expect(trimBox(picture(100, 80, 30), 100, 80, 5)).toBeNull();
    expect(trimBox(new Uint8ClampedArray(10 * 10 * 4).fill(255), 10, 10, 5)).toBeNull();
  });

  it('shows a blank as a box where it stands, in code too, and a figure where its body names it', () => {
    const body = [
      'Result 와 같은 결과가 나오도록 ⟦(A)⟧에 알맞은 코드를 적으시오.',
      '',
      '```cpp',
      'for (int i = 0; i < v.size(); i++) {',
      '    ⟦(A)⟧',
      '}',
      '```',
      '',
      'Result',
      '',
      '⟦그림 1⟧ ⟦그림 4⟧',
    ].join('\n');
    render(<Notes markdown={body} figure={(n) => (n === 1 ? <span>그림 하나</span> : null)} />);
    const blanks = document.querySelectorAll('.past-blank');
    expect(blanks).toHaveLength(2);
    expect(blanks[1]?.textContent).toBe('(A)');
    expect(blanks[1]?.closest('code')?.textContent).toBe('for (int i = 0; i < v.size(); i++) {\n    (A)\n}\n');
    expect(screen.getByText('그림 하나')).toBeTruthy();
    expect(document.body.textContent).not.toContain('⟦');
  });

  it('leaves the marks as text outside a past exam question', () => {
    const html = renderToStaticMarkup(<Notes markdown={'⟦그림 1⟧ ⟦(A)⟧\n\n```\n⟦(A)⟧\n```'} />);
    expect(html).not.toContain('past-blank');
    expect(html).toContain('⟦그림 1⟧ ⟦(A)⟧');
  });
});

describe('blanks in highlighted code', () => {
  it('come back as boxes whatever the highlighter makes of the code around them', async () => {
    const { default: Highlight } = await import('./Highlight.tsx');
    const { codeWithBlanks } = await import('./PastBlanks.tsx');
    const { code, blanks } = codeWithBlanks('for (int i = 0; i < 10; i++) {\n    ⟦(A)⟧ ⟦(B)⟧\n}\n');
    const html = renderToStaticMarkup(<Highlight code={code} language="cpp" blanks={blanks} />);
    expect(html).toContain('<span class="past-blank">(A)</span> <span class="past-blank">(B)</span>');
    expect(html).toContain('hljs-keyword');
    expect(html).not.toMatch(/[\ue000-\ue0ff]/);
  });
});
