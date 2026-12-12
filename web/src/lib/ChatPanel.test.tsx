import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { SessionTree } from './ChatPanel.tsx';
import type { ChatSession } from './model.ts';

const session = (id: number, parent: number, startPage: number): ChatSession => ({
  id,
  course_id: 1,
  material_id: 1,
  start_page: startPage,
  title: `s${id}`,
  named: false,
  parent_id: parent,
  branch_message_id: parent ? 100 + id : 0,
  collapsed: false,
  messages: 2,
  created_at: id,
  updated_at: id,
});

describe('SessionTree', () => {
  it('shows every session of the material in one tree, each with the page it was started on', () => {
    const html = renderToStaticMarkup(
      <SessionTree
        sessions={[session(1, 0, 3), session(2, 1, 3), session(3, 0, 7)]}
        currentId={3}
        onOpen={() => {}}
        onOpenPage={() => {}}
        onChanged={() => {}}
      />,
    );
    expect(html).toContain('이 강의자료의 세션 3개');
    const nodes = html.split('class="chat-node"').slice(1);
    expect(nodes.map((n) => n.match(/title="(s\d)"/)?.[1])).toEqual(['s1', 's2', 's3']);
    expect(nodes.map((n) => n.match(/>p\.(\d+)</)?.[1])).toEqual(['3', '3', '7']);
    expect(nodes.map((n) => n.includes('현재 세션'))).toEqual([false, false, true]);
  });
});
