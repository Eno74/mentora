// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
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
  afterEach(cleanup);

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
    const nodes = html
      .split(/class="chat-node( chat-node-current)?"/)
      .filter((part) => part?.includes('chat-node-open'));
    expect(nodes.map((n) => n.match(/title="(s\d)"/)?.[1])).toEqual(['s1', 's2', 's3']);
    expect(nodes.map((n) => n.match(/>p\.(\d+)</)?.[1])).toEqual(['3', '3', '7']);
    expect(nodes.map((n) => n.includes('>현재<'))).toEqual([false, false, true]);
  });

  it('opens a session from its dot or its title, and keeps rename, fold and delete behind the ⋯', () => {
    const onOpen = vi.fn();
    render(
      <SessionTree
        sessions={[session(1, 0, 3), session(2, 1, 3)]}
        currentId={1}
        onOpen={onOpen}
        onOpenPage={() => {}}
        onChanged={() => {}}
      />,
    );
    const node = screen.getByRole('button', { name: 's2' });
    expect(node.getAttribute('title')).toBe('s2');
    expect(node.getAttribute('aria-current')).toBeNull();
    expect(screen.getByRole('button', { name: 's1' }).getAttribute('aria-current')).toBe('true');

    const dot = node.querySelector('.chat-node-dot');
    if (!dot) throw new Error('no dot');
    fireEvent.click(dot);
    fireEvent.click(screen.getByText('s1'));
    expect(onOpen.mock.calls).toEqual([[2], [1]]);
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 's1 메뉴' }));
    expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
      '이름 바꾸기',
      '가지 접기',
      '지우기',
    ]);
    expect(onOpen).toHaveBeenCalledTimes(2);
  });
});
