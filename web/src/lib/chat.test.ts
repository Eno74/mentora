import { describe, expect, it } from 'vitest';
import { chipLabel, citeMarkdown, layoutTree, splitLines } from './chat.ts';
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

  it('puts branches a row below, oldest first, and each session over its branches', () => {
    const { nodes, edges, columns, rows } = layoutTree(sessions);
    const at = (id: number) => nodes.find((n) => n.session.id === id);
    expect([at(1)?.depth, at(2)?.depth, at(4)?.depth, at(3)?.depth]).toEqual([0, 1, 2, 1]);
    expect([at(4)?.x, at(3)?.x]).toEqual([0, 1]);
    expect(at(2)?.x).toBe(0);
    expect(at(1)?.x).toBe(0.5);
    expect(columns).toBe(2);
    expect(rows).toBe(3);
    expect(edges.map((e) => `${e.from.session.id}-${e.to.session.id}`).sort()).toEqual(['1-2', '1-3', '2-4']);
  });

  it('leaves the branches of a folded session out and counts them on it', () => {
    const folded = sessions.map((s) => (s.id === 1 ? { ...s, collapsed: true } : s));
    const { nodes, edges } = layoutTree(folded);
    expect(nodes.map((n) => n.session.id)).toEqual([1]);
    expect(nodes[0]?.hidden).toBe(3);
    expect(edges).toEqual([]);
  });

  it('makes a session whose parent is not listed a root', () => {
    const { nodes } = layoutTree([session(7, 99), session(8, 7)]);
    expect(nodes.map((n) => [n.session.id, n.depth])).toEqual([
      [7, 0],
      [8, 1],
    ]);
  });
});

describe('answers and attachments', () => {
  it('shows citation marks as pages', () => {
    expect(citeMarkdown('줄어든다 [p.5][p.12], [p. 3]')).toBe('줄어든다 (5쪽)(12쪽), (3쪽)');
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
