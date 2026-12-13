// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from './api.ts';
import type { ChatSession } from './model.ts';
import { SessionTree } from './SessionTree.tsx';

const session = (id: number, parent: number, startPage = 3): ChatSession => ({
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

// 1 ── 2 ── 3, and 4 a root of its own.
const sessions = [session(1, 0), session(2, 1, 5), session(3, 2), session(4, 0, 7)];

function tree(props: Partial<Parameters<typeof SessionTree>[0]> = {}) {
  const handlers = { onOpen: vi.fn(), onOpenPage: vi.fn(), onChanged: vi.fn() };
  render(<SessionTree sessions={sessions} currentId={2} {...handlers} {...props} />);
  return handlers;
}

const canvas = () => document.querySelector<HTMLElement>('.session-map-canvas');
const zoom = () => document.querySelector('.session-map-zoom')?.textContent;

/** The map's window as laid out: jsdom lays nothing out. */
function windowSize(width: number, height: number) {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(width);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(height);
}

describe('SessionTree', () => {
  beforeEach(() => windowSize(400, 300));

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('places the map once its window has a size, as in a dialog that opens after it mounts', () => {
    windowSize(0, 0);
    let resized = () => {};
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: () => void) {
          resized = callback;
        }
        observe() {}
        disconnect() {}
      },
    );
    tree();
    expect(canvas()?.style.opacity).toBe('0');
    windowSize(1000, 600);
    act(() => resized());
    expect(canvas()?.style.opacity).toBe('');
    // The whole tree fits at 100%: it sits in the middle.
    expect(canvas()?.style.transform).toMatch(/^translate\((?!0px)/);
    expect(zoom()).toBe('100%');
  });

  it('opens a session from its node, marks the one on screen, and keeps rename, its page and delete behind the ⋯', () => {
    const { onOpen, onOpenPage } = tree();
    expect(screen.getByText('이 강의자료의 세션 4개', { exact: false })).not.toBeNull();
    expect(screen.getByRole('button', { name: 's2' }).getAttribute('aria-current')).toBe('true');
    expect(screen.getByRole('button', { name: 's1' }).getAttribute('aria-current')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 's3' }));
    expect(onOpen.mock.calls).toEqual([[3]]);
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 's2 메뉴' }));
    expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
      '이름 바꾸기',
      '시작한 5쪽 보기',
      '지우기',
    ]);
    fireEvent.click(screen.getByRole('menuitem', { name: '시작한 5쪽 보기' }));
    expect(onOpenPage.mock.calls).toEqual([[5]]);
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it('folds a branch at once from the button beside its node, and the server keeps it', async () => {
    const update = vi.spyOn(api, 'updateChat').mockResolvedValue(sessions[0] as ChatSession);
    const { onChanged } = tree();
    expect(screen.queryByRole('button', { name: 's3 가지 접기' })).toBeNull();

    await act(async () => fireEvent.click(screen.getByRole('button', { name: 's1 가지 접기' })));
    expect(screen.queryByRole('button', { name: 's2' })).toBeNull();
    expect(screen.queryByRole('button', { name: 's3' })).toBeNull();
    const unfold = screen.getByRole('button', { name: 's1 가지 펴기' });
    expect(unfold.textContent).toBe('2');
    expect(unfold.getAttribute('aria-expanded')).toBe('false');
    expect(update.mock.calls).toEqual([[1, { collapsed: true }]]);
    expect(onChanged).toHaveBeenCalledTimes(1);
  });

  it('unfolds again when the server refuses the fold', async () => {
    vi.spyOn(api, 'updateChat').mockRejectedValue(new Error('offline'));
    tree();
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 's2 가지 접기' })));
    expect(screen.getByRole('button', { name: 's3' })).not.toBeNull();
    expect(screen.getByRole('button', { name: 's2 가지 접기' })).not.toBeNull();
    expect(document.querySelector('.error')).not.toBeNull();
  });

  it('moves the map under a drag without opening the session it started on; a press that hardly moves opens it', () => {
    const { onOpen } = tree();
    const node = screen.getByRole('button', { name: 's3' });
    const before = canvas()?.style.transform;

    fireEvent.pointerDown(node, { pointerId: 1, button: 0, clientX: 10, clientY: 10 });
    fireEvent.pointerMove(window, { pointerId: 1, clientX: 40, clientY: 25 });
    fireEvent.pointerUp(window, { pointerId: 1, clientX: 40, clientY: 25 });
    fireEvent.click(node, { detail: 1 });
    expect(onOpen).not.toHaveBeenCalled();
    expect(canvas()?.style.transform).not.toBe(before);
    expect(canvas()?.style.transform).toMatch(/^translate\(/);

    const moved = canvas()?.style.transform;
    fireEvent.pointerDown(node, { pointerId: 2, button: 0, clientX: 10, clientY: 10 });
    fireEvent.pointerMove(window, { pointerId: 2, clientX: 12, clientY: 11 });
    fireEvent.pointerUp(window, { pointerId: 2, clientX: 12, clientY: 11 });
    fireEvent.click(node, { detail: 1 });
    expect(onOpen.mock.calls).toEqual([[3]]);
    expect(canvas()?.style.transform).toBe(moved);
  });

  it('pans by exactly how far the pointer went once past the threshold', () => {
    tree();
    const parse = () => {
      const m = canvas()?.style.transform.match(/translate\((-?[\d.]+)px, (-?[\d.]+)px\)/);
      return m ? [Number(m[1]), Number(m[2])] : [];
    };
    const [x0 = 0, y0 = 0] = parse();
    const view = document.querySelector('.session-map-view') as HTMLElement;
    fireEvent.pointerDown(view, { pointerId: 1, button: 0, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(window, { pointerId: 1, clientX: 130, clientY: 90 });
    fireEvent.pointerMove(window, { pointerId: 1, clientX: 150, clientY: 80 });
    fireEvent.pointerUp(window, { pointerId: 1 });
    expect(parse()).toEqual([x0 + 50, y0 - 20]);
  });

  it('zooms with the buttons and Ctrl+wheel, within bounds', () => {
    tree();
    expect(zoom()).toBe('100%');
    fireEvent.click(screen.getByRole('button', { name: '확대' }));
    expect(zoom()).toBe('125%');
    fireEvent.click(screen.getByRole('button', { name: '축소' }));
    fireEvent.click(screen.getByRole('button', { name: '축소' }));
    expect(zoom()).toBe('80%');

    const view = document.querySelector('.session-map-view') as HTMLElement;
    fireEvent.wheel(view, { deltaY: 100 });
    expect(zoom()).toBe('80%');
    fireEvent.wheel(view, { deltaY: -100, ctrlKey: true });
    expect(zoom()).toBe('98%');
    for (let i = 0; i < 20; i++) fireEvent.click(screen.getByRole('button', { name: '확대' }));
    expect(zoom()).toBe('250%');
    expect(screen.getByRole('button', { name: '확대' }).hasAttribute('disabled')).toBe(true);
  });
});
