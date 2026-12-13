import { describe, expect, it } from 'vitest';
import {
  centreView,
  chipLabel,
  citeMarkdown,
  edgePath,
  fitView,
  layoutTree,
  loadCourseScope,
  nodeWidth,
  refHref,
  refLabel,
  splitLines,
  TREE,
  ZOOM,
  zoomAt,
} from './chat.ts';
import type { ChatSession } from './model.ts';

const session = (id: number, parent: number, extra: Partial<ChatSession> = {}): ChatSession => ({
  id,
  course_id: 1,
  material_id: 1,
  start_page: 5,
  title: `s${id}`,
  named: false,
  parent_id: parent,
  branch_message_id: parent ? 100 + id : 0,
  collapsed: false,
  messages: 2,
  created_at: id,
  updated_at: id,
  ...extra,
});

describe('session tree layout', () => {
  // 1 ─┬─ 2 ── 4
  //    └─ 3
  const sessions = [session(3, 1), session(1, 0), session(4, 2), session(2, 1)];
  const wide = () => 100;
  const branch = 100 + TREE.fold + TREE.branchGap;
  const pitch = TREE.nodeHeight + TREE.rowGap;

  it('spreads branches to the right, oldest on top, each session level with the middle of its branches', () => {
    const { nodes, edges, width, height } = layoutTree(sessions, wide);
    const at = (id: number) => nodes.find((n) => n.session.id === id);
    expect([1, 2, 3, 4].map((id) => [at(id)?.depth, at(id)?.x, at(id)?.y])).toEqual([
      [0, 0, pitch / 2],
      [1, branch, 0],
      [1, branch, pitch],
      [2, 2 * branch, 0],
    ]);
    expect(width).toBe(2 * branch + 100);
    expect(height).toBe(2 * pitch - TREE.rowGap);
    expect(edges.map((e) => `${e.from.session.id}-${e.to.session.id}`).sort()).toEqual(['1-2', '1-3', '2-4']);
  });

  it('leaves the branches of a folded session out and counts them on it', () => {
    const folded = sessions.map((s) => (s.id === 2 ? { ...s, collapsed: true } : s));
    const { nodes, edges } = layoutTree(folded, wide);
    expect(nodes.map((n) => [n.session.id, n.hidden, n.children])).toEqual([
      [1, 0, 2],
      [2, 1, 1],
      [3, 0, 0],
    ]);
    expect(edges.map((e) => `${e.from.session.id}-${e.to.session.id}`)).toEqual(['1-2', '1-3']);
  });

  it('makes a session whose parent is not listed a root, below the roots before it', () => {
    const { nodes } = layoutTree([session(5, 0), session(7, 99), session(8, 7)], wide);
    expect(nodes.map((n) => [n.session.id, n.depth, n.y])).toEqual([
      [5, 0, 0],
      [7, 0, pitch],
      [8, 1, pitch],
    ]);
  });

  it('sizes a node to its title, within bounds', () => {
    expect(nodeWidth('미분의 정의')).toBeGreaterThan(nodeWidth('abc de'));
    expect(nodeWidth('')).toBe(TREE.minWidth);
    expect(nodeWidth('아주 긴 제목'.repeat(10))).toBe(TREE.maxWidth);
  });

  it('runs a curve from the fold button of a session to its branch', () => {
    const { edges } = layoutTree(sessions, wide);
    const edge = edges.find((e) => e.to.session.id === 4);
    if (!edge) throw new Error('no edge');
    const half = TREE.nodeHeight / 2;
    expect(edgePath(edge.from, edge.to)).toMatch(
      new RegExp(`^M${branch + 100 + TREE.fold - 4} ${half}C.* ${2 * branch} ${half}$`),
    );
  });
});

describe('session tree view', () => {
  it('zooms around a point that stays put, within bounds', () => {
    const view = zoomAt({ x: 10, y: 20, k: 1 }, 2, 110, 70);
    expect(view).toEqual({ k: 2, x: -90, y: -30 });
    // The tree point under (110, 70) is (100, 50) before and after.
    expect([(110 - view.x) / view.k, (70 - view.y) / view.k]).toEqual([100, 50]);
    expect(zoomAt(view, 100, 0, 0).k).toBe(ZOOM.max);
    expect(zoomAt(view, 0.01, 0, 0).k).toBe(ZOOM.min);
  });

  it('fits the whole tree, never above 100%', () => {
    expect(fitView({ width: 200, height: 100 }, 1000, 600)).toEqual({ k: 1, x: 400, y: 250 });
    const small = fitView({ width: 1048, height: 100 }, 572, 600);
    expect(small.k).toBe(0.5);
    expect(small.x).toBe(24);
  });

  it('centres a node', () => {
    const { nodes } = layoutTree([session(1, 0)], () => 100);
    const node = nodes[0];
    if (!node) throw new Error('no node');
    expect(centreView(node, 400, 300, 2)).toEqual({ k: 2, x: 100, y: 150 - TREE.nodeHeight });
  });
});

describe('answers and attachments', () => {
  it('shows citation marks as pages', () => {
    expect(citeMarkdown('줄어든다 [p.5][p.12], [p. 3]')).toBe('줄어든다 (5쪽)(12쪽), (3쪽)');
  });

  it('shows citations of other materials by name, only those that were given', () => {
    const refs = [
      { material_id: 12, name: '3주차 스택.pdf', page: 5, source: 'material' as const },
      { material_id: 4, name: '요약.md', page: 0, source: 'material' as const },
    ];
    expect(citeMarkdown('[p.2] 또 [#12 p.5], [#12, p. 5] [#4] [#12 p.6] [#9]', refs)).toBe(
      '(2쪽) 또 (3주차 스택 p.5), (3주차 스택 p.5) (요약) (다른 자료 p.6) (다른 자료)',
    );
    expect(refs.map(refLabel)).toEqual(['3주차 스택 p.5', '요약']);
    expect(refs.map(refHref)).toEqual(['#/materials/12/5', '#/materials/4']);
  });

  it('names a past exam question by its exam and number, and opens it in the exam tab at that question', () => {
    const exam = {
      material_id: 0,
      name: '2024 2학기 기말 3번',
      page: 0,
      source: 'exam' as const,
      exam_id: 7,
      question_id: 31,
    };
    const material = { material_id: 31, name: '스택.pdf', page: 0, source: 'material' as const };
    expect(citeMarkdown('기출에 나왔다 [#Q31]. 자료는 [#31]. 없는 것 [#Q9]', [exam, material])).toBe(
      '기출에 나왔다 (2024 2학기 기말 3번). 자료는 (스택). 없는 것 (기출)',
    );
    expect(refLabel(exam)).toBe('2024 2학기 기말 3번');
    expect(refHref(exam)).toBe('#/past/7/q/31');
  });

  it('looks in the whole course unless turned off', () => {
    const store = (value: string | null) => ({ getItem: () => value });
    expect(loadCourseScope(store(null))).toBe(true);
    expect(loadCourseScope(store('1'))).toBe(true);
    expect(loadCourseScope(store('0'))).toBe(false);
  });

  it('labels a draft attachment briefly', () => {
    expect(chipLabel({ kind: 'text', source: 'pdf', page: 5, text: '표준오차 = 표준편차 /\n√표본 크기' })).toBe(
      '5쪽 · 표준오차 = 표준편차 / …',
    );
    expect(chipLabel({ kind: 'image', source: 'pdf', page: 5 })).toBe('5쪽 영역');
    expect(chipLabel({ kind: 'text', source: 'transcript', page: 0, text: '짧은 말' })).toBe('녹취 · 짧은 말');
  });
});

describe('answer stream', () => {
  it('keeps an unfinished line for the next piece', () => {
    expect(splitLines('{"a":1}\n{"b"')).toEqual([['{"a":1}'], '{"b"']);
    expect(splitLines('{"a":1}\n\n')).toEqual([['{"a":1}'], '']);
  });
});
