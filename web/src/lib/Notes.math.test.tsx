// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Notes } from './Notes.tsx';
import { readableText } from './textPick.ts';

const CAPTURE_TEX = 'p_1 + p_2 \\;\\Rightarrow\\; p_1.\\text{operator+}(p_2)';

afterEach(cleanup);

/** The notes once every formula in them is typeset (or shown as written, when KaTeX could not read it). */
async function typeset(markdown: string) {
  const view = render(<Notes markdown={markdown} />);
  await waitFor(() => {
    for (const formula of view.container.querySelectorAll('[data-tex], .math-raw')) {
      if (!formula.querySelector('.katex') && !formula.classList.contains('math-raw')) throw new Error('not yet');
      if (!formula.hasAttribute('data-tex')) throw new Error('still loading');
    }
  });
  return view;
}

/** The TeX KaTeX was given, which it keeps beside what it draws. */
const texOf = (element: Element) => element.querySelector('annotation[encoding="application/x-tex"]')?.textContent;

describe('Notes with formulas', () => {
  it('typesets the formula of the bug report with every backslash it was written with', async () => {
    const { container } = await typeset(`연산자 오버로딩:\n\n$$${CAPTURE_TEX}$$`);
    const formula = container.querySelector('.math-display .katex-display');
    expect(formula).not.toBeNull();
    expect(texOf(container.querySelector('.math-display') as Element)).toBe(CAPTURE_TEX);
    // Nothing of it is left as text to read: no stray $ signs or TeX.
    expect(container.querySelector('p')?.textContent).toBe('연산자 오버로딩:');
  });

  it('typesets $…$, \\(…\\) and \\[…\\] and leaves $ in code as written', async () => {
    const { container } = await typeset(
      [
        '넓이는 $\\pi r^2$, 둘레는 \\(2\\pi r\\).',
        '',
        '\\[',
        '\\sum_{k=1}^{n} k = \\frac{n(n+1)}{2}',
        '\\]',
        '',
        '```bash',
        'echo "$HOME costs $5" \\; $x$',
        '```',
        '',
        '셸에서는 `$PATH`와 `$x$`를 씁니다. 가격은 $5와 $10.',
      ].join('\n'),
    );
    const formulas = [...container.querySelectorAll('[data-tex]')];
    expect(formulas.map((f) => [f.getAttribute('data-tex'), f.hasAttribute('data-display')])).toEqual([
      ['\\pi r^2', false],
      ['2\\pi r', false],
      ['\\sum_{k=1}^{n} k = \\frac{n(n+1)}{2}', true],
    ]);
    expect(formulas.every((f) => f.querySelector('.katex'))).toBe(true);
    expect(container.querySelector('pre code')?.textContent).toBe('echo "$HOME costs $5" \\; $x$\n');
    expect([...container.querySelectorAll('p code')].map((c) => c.textContent)).toEqual(['$PATH', '$x$']);
    expect(container.textContent).toContain('가격은 $5와 $10.');
  });

  it('shows a formula still streaming in as written, then typesets it once it is closed', async () => {
    const half = `답: $$${CAPTURE_TEX.slice(0, 20)}`;
    const { container, rerender } = render(<Notes markdown={half} />);
    expect(container.querySelector('[data-tex], .math-raw')).toBeNull();
    expect(container.textContent).toBe(half);
    rerender(<Notes markdown={`답: $$${CAPTURE_TEX}$$`} />);
    await waitFor(() => expect(container.querySelector('.katex')).not.toBeNull());
    expect(texOf(container)).toBe(CAPTURE_TEX);
  });

  it('shows a formula KaTeX cannot read as written, between its $ signs', async () => {
    const { container } = await typeset('틀린 식 $\\frac{1}{$ 그리고 맞는 식 $x$');
    const raw = container.querySelector('.math-raw');
    expect(raw?.textContent).toBe('$\\frac{1}{$');
    expect(raw?.getAttribute('title')).toContain('수식을 읽지 못해');
    expect(container.querySelectorAll('.katex')).toHaveLength(1);
  });

  it('keeps tables, lists and line breaks in table cells with formulas in them', async () => {
    const { container } = await typeset(
      ['| 식 | 뜻 |', '|---|---|', '| $|x|$ | 절댓값<br>거리 |', '', '1. **첫째** $a_1$', '2. 둘째'].join('\n'),
    );
    const cells = [...container.querySelectorAll('td')];
    expect(cells).toHaveLength(2);
    expect(cells[0]?.querySelector('[data-tex]')?.getAttribute('data-tex')).toBe('\\vert x\\vert ');
    expect(cells[1]?.querySelector('br')).not.toBeNull();
    expect(cells[1]?.textContent?.replace(/\s/g, '')).toBe('절댓값거리');
    expect([...container.querySelectorAll('ol > li')].map((li) => li.textContent?.trim().slice(0, 2))).toEqual([
      '첫째',
      '둘째',
    ]);
  });

  it('typesets formulas in a lecture note beside its page chips and in its folded answers', async () => {
    const { container } = render(
      <Notes markdown={'넓이 $\\pi r^2$ [p.3]\n\n- 둘레는? ‖$2\\pi r$‖'} onPage={() => {}} />,
    );
    expect(container.querySelector('button.note-chip')?.textContent).toBe('p.3');
    fireEvent.click(screen.getByRole('button', { name: '답 보기' }));
    await waitFor(() => expect(container.querySelectorAll('.katex')).toHaveLength(2));
    expect([...container.querySelectorAll('[data-tex]')].map((f) => f.getAttribute('data-tex'))).toEqual([
      '\\pi r^2',
      '2\\pi r',
    ]);
  });

  it('quotes formulas as their TeX, a formula a selection starts or ends in whole', async () => {
    const { container } = await typeset(`따라서 $x_1$ 이고\n\n$$${CAPTURE_TEX}$$\n\n끝.`);
    const all = document.createRange();
    all.selectNodeContents(container);
    const text = readableText(all) ?? '';
    expect(text).toContain('따라서 $x_1$ 이고');
    expect(text).toContain(`$$${CAPTURE_TEX}$$`);
    expect(text).not.toContain('p1');
    // From the middle of the first formula's glyphs to the middle of the last word.
    const glyphs = container.querySelector('[data-tex] .katex-html');
    const last = [...container.querySelectorAll('p')].at(-1)?.firstChild;
    if (!glyphs || !last) throw new Error('no formula or last paragraph');
    const part = document.createRange();
    part.setStart(glyphs, 0);
    part.setEnd(last, 1);
    expect(readableText(part)).toMatch(/^\$x_1\$ 이고[\s\S]*\$\$p_1 [\s\S]*\$\$[\s\S]*끝$/);
    // Text with no formula is left to its caller.
    const plain = document.createRange();
    plain.selectNodeContents(last);
    expect(readableText(plain)).toBeNull();
  });
});
