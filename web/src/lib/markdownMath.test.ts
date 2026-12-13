import { describe, expect, it } from 'vitest';
import { prepareMath } from './markdownMath.ts';

/** The formula of the bug report: its `\;` were read as Markdown escapes and lost. */
const CAPTURE = '$$p_1 + p_2 \\;\\Rightarrow\\; p_1.\\text{operator+}(p_2)$$';

describe('prepareMath', () => {
  it('sets a $$ formula on a line of its own apart as a block, its TeX untouched', () => {
    expect(prepareMath(`연산자 오버로딩:\n${CAPTURE}\n이렇게 바뀐다.`)).toBe(
      '연산자 오버로딩:\n$$\np_1 + p_2 \\;\\Rightarrow\\; p_1.\\text{operator+}(p_2)\n$$\n이렇게 바뀐다.',
    );
  });

  it('keeps a formula between words in its line', () => {
    expect(prepareMath('즉 $x^2$ 이고 $$y_1$$ 이다')).toBe('즉 $x^2$ 이고 $$y_1$$ 이다');
  });

  it('reads \\(…\\) and \\[…\\] as formulas', () => {
    expect(prepareMath('값은 \\(a_{n}\\) 이다')).toBe('값은 $a_{n}$ 이다');
    expect(prepareMath('\\[\n\\frac{a}{b}\n\\]')).toBe('$$\n\\frac{a}{b}\n$$');
    // Brackets escaped in words stay brackets.
    expect(prepareMath('\\[참고\\] 이 부분')).toBe('\\[참고\\] 이 부분');
  });

  it('closes a block formula over several lines with its signs on lines of their own, in its list item', () => {
    expect(prepareMath('- 합:\n- $$a +\n  b$$ 이다')).toBe('- 합:\n- $$\n  a +\n  b\n  $$\n   이다');
    expect(prepareMath('> $$\n> x\n> $$')).toBe('> $$\n> x\n> $$');
  });

  it('leaves code alone: fenced blocks and inline code keep their $ and backslashes', () => {
    const code = '```bash\necho "$HOME" \\; $PATH\n```\n\n`$x$` and ``a ` $b$``';
    expect(prepareMath(code)).toBe(code);
    expect(prepareMath('- 예:\n  ~~~\n  $$a$$\n  ~~~')).toBe('- 예:\n  ~~~\n  $$a$$\n  ~~~');
  });

  it('keeps money money', () => {
    expect(prepareMath('$5 and $10')).toBe('\\$5 and \\$10');
    expect(prepareMath('$5,$10 or $10-$20')).toBe('\\$5,\\$10 or \\$10-\\$20');
    expect(prepareMath('가격 $ 5')).toBe('가격 \\$ 5');
    expect(prepareMath('비용은 \\$3, $2x$ 는 식')).toBe('비용은 \\$3, $2x$ 는 식');
    expect(prepareMath('가격은 $5와 $10, 셸에서는 `$HOME`.')).toBe('가격은 \\$5와 \\$10, 셸에서는 `$HOME`.');
  });

  it('shows a formula still being written as its characters until it is closed', () => {
    // Its backslashes stay (\\; is a backslash and ;), its $ signs are plain signs.
    expect(prepareMath('결과: $$p_1 + p_2 \\;\\Rightarrow')).toBe('결과: \\$\\$p_1 + p_2 \\\\;\\Rightarrow');
    expect(prepareMath('결과: $p_1 \\, q')).toBe('결과: \\$p_1 \\\\, q');
    expect(prepareMath('결과: \\(p_1 \\, q')).toBe('결과: \\\\(p_1 \\\\, q');
    expect(prepareMath('$$\np_1 +')).toBe('\\$\\$\np_1 +');
    // Half of the closing sign is not a close yet.
    expect(prepareMath('$$p_1$')).toBe('\\$\\$p_1\\$');
    // What comes after a closed formula is read as usual.
    expect(prepareMath('$a$ 와 $b')).toBe('$a$ 와 \\$b');
  });

  it('keeps a formula in a table row from ending its cell', () => {
    expect(prepareMath('| 식 | 뜻 |\n|---|---|\n| $|x|$ | 절댓값 |\n| $\\|v\\|$ | 노름 |')).toBe(
      '| 식 | 뜻 |\n|---|---|\n| $\\vert x\\vert $ | 절댓값 |\n| $\\Vert v\\Vert $ | 노름 |',
    );
  });

  it('writes a dollar sign in a formula as \\char36, which ends no formula', () => {
    expect(prepareMath('$\\$5 + x$')).toBe('$\\char36 5 + x$');
  });
});
