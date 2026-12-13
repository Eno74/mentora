// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, type Mock, vi } from 'vitest';
import { api } from './api.ts';
import { ChatPanel } from './ChatPanel.tsx';
import { MAX_QUOTE } from './chat.ts';
import type { ChatDetail, ChatMessage, ChatSession, DraftAttachment, MaterialDetail, StoredKey } from './model.ts';

const key: StoredKey = { provider: 'openai', model: 'gpt', last4: '0000', updated_at: 0, checked_at: 0, images: true };

const message = (id: number, role: ChatMessage['role'], text: string, sessionId = 2): ChatMessage => ({
  id,
  session_id: sessionId,
  role,
  text,
  page: 1,
  status: 'done',
  read_pages: [],
  cites: [],
  refs: [],
  ref_cites: [],
  attachments: [],
  created_at: id,
});

const session = (id: number, title: string, parent = 0, branch = 0): ChatSession => ({
  id,
  course_id: 1,
  material_id: 7,
  start_page: 1,
  title,
  named: false,
  parent_id: parent,
  branch_message_id: branch,
  collapsed: false,
  messages: 0,
  created_at: id,
  updated_at: id,
});

const answer = '극한은 다가가는 값이다.\n\n```python\nprint(limit)\n```';
const conversation: ChatDetail = {
  session: session(2, '극한'),
  inherited: [],
  messages: [
    message(10, 'user', '극한이 뭐야?'),
    message(11, 'assistant', '다가가는 값이다.'),
    message(12, 'user', '예를 들면?'),
    message(13, 'assistant', answer),
  ],
  memory: [],
};

function Panel() {
  const [text, setText] = useState('쓰던 질문');
  const [drafts, setDrafts] = useState<DraftAttachment[]>([]);
  return (
    <ChatPanel
      material={{ id: 7, course_id: 1 } as MaterialDetail}
      page={1}
      keys={[key]}
      providerLabel={(name) => name}
      isLocal={() => false}
      text={text}
      onText={setText}
      drafts={drafts}
      onDrafts={setDrafts}
      focus={0}
      onOpenPage={() => {}}
      open
      attach={[]}
    />
  );
}

const turnOf = (text: string) => {
  const log = document.querySelector<HTMLElement>('.chat-log');
  if (!log) throw new Error('no conversation');
  const turn = within(log).getByText(text).closest('.chat-turn');
  if (!(turn instanceof HTMLElement)) throw new Error(`no message ${text}`);
  return within(turn);
};
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: '질문' });

async function openConversation() {
  render(<Panel />);
  expect(await screen.findByText('예를 들면?')).not.toBeNull();
}

let writeText: Mock<(text: string) => Promise<void>>;

beforeEach(() => {
  sessionStorage.clear();
  writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
  vi.spyOn(api, 'chats').mockResolvedValue([conversation.session]);
  vi.spyOn(api, 'chat').mockResolvedValue(conversation);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('the buttons under a message', () => {
  it('copy an answer as its Markdown, code block and all, and a question as written, ticking for a moment', async () => {
    await openConversation();
    const copy = turnOf('예를 들면?').getByRole('button', { name: '복사' });
    expect(copy.getAttribute('title')).toBe('복사');
    await act(async () => {
      fireEvent.click(copy);
    });
    expect(writeText).toHaveBeenLastCalledWith('예를 들면?');

    const answerCopy = screen.getAllByRole('button', { name: '복사' }).at(-1);
    if (!answerCopy) throw new Error('no copy button');
    vi.useFakeTimers();
    await act(async () => {
      fireEvent.click(answerCopy);
    });
    expect(writeText).toHaveBeenLastCalledWith(answer);
    expect(answerCopy.getAttribute('aria-label')).toBe('복사됨');
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(answerCopy.getAttribute('aria-label')).toBe('복사');
  });

  it('quote a whole message above the box as it reads, cut short when long, keeping the question being written', async () => {
    const long = `**극한**은 [p.2] ${'가'.repeat(MAX_QUOTE)}끝`;
    vi.mocked(api.chat).mockResolvedValue({
      ...conversation,
      messages: [...conversation.messages.slice(0, 3), message(13, 'assistant', long)],
    });
    await openConversation();
    fireEvent.click(turnOf('다가가는 값이다.').getByRole('button', { name: '답장' }));
    const quotes = () => [...document.querySelectorAll('.chat-reply-text')].map((q) => q.textContent);
    expect(quotes()).toEqual(['다가가는 값이다.']);
    expect(document.activeElement).toBe(box());

    fireEvent.click(screen.getAllByRole('button', { name: '답장' }).at(-1) as HTMLElement);
    const cut = quotes()[1] ?? '';
    expect(cut.startsWith('극한은 (2쪽) 가가')).toBe(true);
    expect(cut.length).toBe(MAX_QUOTE);
    expect(cut.endsWith('가…')).toBe(true);
    // Twice the same message is one quote.
    fireEvent.click(turnOf('다가가는 값이다.').getByRole('button', { name: '답장' }));
    expect(quotes()).toHaveLength(2);
    expect(box().value).toBe('쓰던 질문');
  });

  it('rewrite only the last question, which is answered again in a new session beside the old answer', async () => {
    const reask = vi.spyOn(api, 'reaskChat').mockResolvedValue(session(5, '예를 들어 줘', 2, 11));
    vi.mocked(api.chat).mockImplementation(async (id) =>
      id === 5
        ? {
            session: session(5, '예를 들어 줘', 2, 11),
            inherited: conversation.messages.slice(0, 2),
            messages: [message(20, 'user', '예를 들어 줘', 5)],
            memory: [],
          }
        : conversation,
    );
    const retry = vi.spyOn(api, 'retryChat').mockImplementation(async (_id, _provider, _page, _course, onEvent) => {
      onEvent({ type: 'text', text: '새 답' });
      onEvent({ type: 'answer', message: message(21, 'assistant', '새 답: 수열의 극한', 5) });
      onEvent({ type: 'title', session: session(5, '극한의 예', 2, 11) });
    });
    await openConversation();
    expect(turnOf('극한이 뭐야?').queryByRole('button', { name: '수정' })).toBeNull();
    fireEvent.click(turnOf('예를 들면?').getByRole('button', { name: '수정' }));
    const editor = screen.getByRole<HTMLTextAreaElement>('textbox', { name: '질문 수정' });
    expect(editor.value).toBe('예를 들면?');
    fireEvent.change(editor, { target: { value: '예를 들어 줘' } });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: '저장' }));
    });

    expect(reask).toHaveBeenCalledWith(2, 12, '예를 들어 줘');
    expect(retry).toHaveBeenCalledWith(5, 'openai', 1, true, expect.any(Function));
    expect(screen.getByText('새 답: 수열의 극한')).not.toBeNull();
    expect(screen.getByRole('heading', { name: '극한의 예' })).not.toBeNull();
    expect(screen.getByText('↳ 이 답변까지 이어받은 새 세션')).not.toBeNull();
    // The draft in the box is untouched.
    expect(box().value).toBe('쓰던 질문');
  });

  it('keep the rewritten question in its box when it cannot be asked again, and Esc gives it up', async () => {
    vi.spyOn(api, 'reaskChat').mockRejectedValue(new Error('offline'));
    await openConversation();
    fireEvent.click(turnOf('예를 들면?').getByRole('button', { name: '수정' }));
    fireEvent.change(screen.getByRole('textbox', { name: '질문 수정' }), { target: { value: '다시 써 본 질문' } });
    await act(async () => {
      fireEvent.keyDown(screen.getByRole('textbox', { name: '질문 수정' }), { key: 'Enter' });
    });
    const editor = screen.getByRole<HTMLTextAreaElement>('textbox', { name: '질문 수정' });
    expect(editor.value).toBe('다시 써 본 질문');
    fireEvent.keyDown(editor, { key: 'Escape' });
    expect(screen.queryByRole('textbox', { name: '질문 수정' })).toBeNull();
    expect(screen.getByText('예를 들면?')).not.toBeNull();
  });

  it('answer the last question again, as it was, from the last answer only', async () => {
    const reask = vi.spyOn(api, 'reaskChat').mockResolvedValue(session(6, '예를 들면?', 2, 11));
    vi.mocked(api.chat).mockImplementation(async (id) =>
      id === 6
        ? {
            session: session(6, '예를 들면?', 2, 11),
            inherited: [],
            messages: [message(30, 'user', '예를 들면?', 6)],
            memory: [],
          }
        : conversation,
    );
    const retry = vi.spyOn(api, 'retryChat').mockImplementation(async (_id, _provider, _page, _course, onEvent) => {
      onEvent({ type: 'answer', message: message(31, 'assistant', '다른 예', 6) });
    });
    await openConversation();
    expect(turnOf('다가가는 값이다.').queryByRole('button', { name: '재시도' })).toBeNull();
    const again = screen.getByRole('button', { name: '재시도' });
    expect(again.closest('.chat-turn')?.classList.contains('chat-turn-last')).toBe(true);
    await act(async () => {
      fireEvent.click(again);
    });
    expect(reask).toHaveBeenCalledWith(2, 12, undefined);
    expect(retry).toHaveBeenCalledWith(6, 'openai', 1, true, expect.any(Function));
    expect(screen.getByText('다른 예')).not.toBeNull();
  });

  it('cannot rewrite or answer again while an answer is being written', async () => {
    const written = Promise.withResolvers<void>();
    vi.spyOn(api, 'ask').mockImplementation(async (_id, _body, onEvent) => {
      onEvent({ type: 'question', message: message(14, 'user', '쓰던 질문') });
      onEvent({ type: 'text', text: '쓰는 중' });
      await written.promise;
      onEvent({ type: 'answer', message: message(15, 'assistant', '다 쓴 답') });
    });
    const reask = vi.spyOn(api, 'reaskChat');
    await openConversation();
    await act(async () => {
      fireEvent.keyDown(box(), { key: 'Enter' });
    });
    const edit = turnOf('쓰던 질문').getByRole<HTMLButtonElement>('button', { name: '수정' });
    expect(edit.disabled).toBe(true);
    // The answer before the question being answered is no longer the last.
    expect(screen.queryByRole('button', { name: '재시도' })).toBeNull();
    fireEvent.click(edit);
    expect(screen.queryByRole('textbox', { name: '질문 수정' })).toBeNull();

    await act(async () => {
      written.resolve();
    });
    expect(turnOf('쓰던 질문').getByRole<HTMLButtonElement>('button', { name: '수정' }).disabled).toBe(false);
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '재시도' }).disabled).toBe(false);
    expect(reask).not.toHaveBeenCalled();
  });
});
