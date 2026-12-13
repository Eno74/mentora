// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useRef } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SELECTION_SETTLE_MS, type TextPick, useTextPick } from './textPick.ts';

function Page({ onPick }: { onPick: (pick: TextPick | null) => void }) {
  const root = useRef<HTMLDivElement>(null);
  useTextPick(root, onPick);
  return (
    <>
      <div ref={root}>
        <div data-ask-source="chat" data-ask-page={0}>
          <p>극한은 x가 a에 다가갈 때 f(x)가 다가가는 값이다.</p>
        </div>
        <p data-ask-source="pdf" data-ask-page={3}>
          표준오차는 표본이 커지면 줄어든다.
        </p>
        <form className="chat-composer">
          <textarea aria-label="질문" defaultValue="쓰는 중" />
        </form>
      </div>
      <p>바깥 글</p>
    </>
  );
}

/** Selects the text of the element with `text`, as a drag or a long press would. */
function select(text: string) {
  const range = document.createRange();
  range.selectNodeContents(screen.getByText(text));
  const selection = window.getSelection();
  selection?.removeAllRanges();
  selection?.addRange(range);
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.getSelection()?.removeAllRanges();
});

describe('useTextPick', () => {
  it('picks text dragged in a message of the conversation as a quote of it, of no page', () => {
    const onPick = vi.fn();
    render(<Page onPick={onPick} />);
    const answer = screen.getByText(/극한은/);
    fireEvent.pointerDown(answer);
    select('극한은 x가 a에 다가갈 때 f(x)가 다가가는 값이다.');
    fireEvent.pointerUp(answer);
    act(() => vi.runAllTimers());
    expect(onPick).toHaveBeenLastCalledWith({
      attachment: { kind: 'text', source: 'chat', page: 0, text: '극한은 x가 a에 다가갈 때 f(x)가 다가가는 값이다.' },
      range: expect.anything(),
    });
  });

  it('picks a selection made on a touch screen once it stops changing, not while a pointer is down', () => {
    const onPick = vi.fn();
    render(<Page onPick={onPick} />);
    const page = screen.getByText(/표준오차/);
    // A drag: the selection changes while the pointer is down, and is read when it is released.
    fireEvent.pointerDown(page);
    select('표준오차는 표본이 커지면 줄어든다.');
    fireEvent(document, new Event('selectionchange'));
    act(() => vi.advanceTimersByTime(SELECTION_SETTLE_MS * 2));
    expect(onPick).not.toHaveBeenCalled();
    // A long press: the browser takes the touch (pointercancel), then the handles move the selection.
    fireEvent.pointerCancel(page);
    act(() => vi.advanceTimersByTime(0));
    onPick.mockClear();
    fireEvent(document, new Event('selectionchange'));
    act(() => vi.advanceTimersByTime(SELECTION_SETTLE_MS - 1));
    expect(onPick).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1));
    expect(onPick).toHaveBeenLastCalledWith(
      expect.objectContaining({ attachment: expect.objectContaining({ source: 'pdf', page: 3 }) }),
    );
  });

  it('lets go for a selection outside, and ignores typing in the tutor box', () => {
    const onPick = vi.fn();
    render(<Page onPick={onPick} />);
    select('바깥 글');
    fireEvent.pointerUp(screen.getByText('바깥 글'));
    act(() => vi.runAllTimers());
    expect(onPick).toHaveBeenLastCalledWith(null);

    onPick.mockClear();
    fireEvent.keyUp(screen.getByRole('textbox', { name: '질문' }), { key: 'a' });
    act(() => vi.runAllTimers());
    expect(onPick).not.toHaveBeenCalled();
  });
});
