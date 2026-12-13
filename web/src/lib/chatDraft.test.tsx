// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from './api.ts';
import { ChatPanel } from './ChatPanel.tsx';
import { useChatDraft } from './chatDraft.ts';
import type { ChatMessage, ChatSession, DraftAttachment, MaterialDetail, StoredKey } from './model.ts';
import { PanelBody, type PanelTab, SidePanel } from './SidePanel.tsx';

const key: StoredKey = { provider: 'openai', model: 'gpt', last4: '0000', updated_at: 0, checked_at: 0, images: true };
const quote: DraftAttachment = { kind: 'text', source: 'note', page: 3, text: '미분의 정의' };

const message = (id: number, role: ChatMessage['role'], text: string): ChatMessage => ({
  id,
  session_id: 2,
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

const session = (id: number, title: string): ChatSession => ({
  id,
  course_id: 1,
  material_id: 7,
  start_page: 1,
  title,
  named: true,
  parent_id: 0,
  branch_message_id: 0,
  collapsed: false,
  messages: 2,
  created_at: id,
  updated_at: id,
});

/** The lecture's panel as the lecture page holds it: gone while folded, the draft kept beside it. */
function Lecture({ materialId }: { materialId: number }) {
  const [draft, setDraft] = useChatDraft(materialId);
  const [open, setOpen] = useState(true);
  const [tab, setTab] = useState<PanelTab>('tutor');
  return (
    <>
      <button type="button" onClick={() => setDraft((d) => ({ ...d, attachments: [...d.attachments, quote] }))}>
        질문하기
      </button>
      {!open && (
        <button type="button" onClick={() => setOpen(true)}>
          패널 펴기
        </button>
      )}
      {open && (
        <SidePanel
          tabs={[
            { id: 'summary', label: '요약', glyph: 'list' },
            { id: 'tutor', label: 'AI 튜터', glyph: 'chat' },
          ]}
          tab={tab}
          onTab={setTab}
          sheet={false}
          onClose={() => setOpen(false)}
        >
          <PanelBody id="summary" open={tab === 'summary'}>
            요약
          </PanelBody>
          <ChatPanel
            material={{ id: materialId, course_id: 1 } as MaterialDetail}
            page={1}
            keys={[key]}
            providerLabel={(name) => name}
            isLocal={() => false}
            text={draft.text}
            onText={(text) => setDraft((d) => ({ ...d, text }))}
            drafts={draft.attachments}
            onDrafts={(attachments) => setDraft((d) => ({ ...d, attachments }))}
            focus={0}
            onOpenPage={() => {}}
            open={tab === 'tutor'}
            attach={[]}
          />
        </SidePanel>
      )}
    </>
  );
}

const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: '질문' });
const type = (text: string) => fireEvent.change(box(), { target: { value: text } });
const chip = () => screen.queryByRole('button', { name: /첨부 빼기/ });

beforeEach(() => {
  sessionStorage.clear();
  localStorage.clear();
  vi.spyOn(api, 'chats').mockResolvedValue([]);
  // jsdom lays nothing out: the session tree's map waits for a size that never comes.
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      disconnect() {}
    },
  );
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the tutor draft', () => {
  it('stays in the box when the panel is folded and unfolded', async () => {
    render(<Lecture materialId={7} />);
    type('극한이 뭐야');
    fireEvent.click(screen.getByRole('button', { name: '질문하기' }));
    fireEvent.click(screen.getByRole('button', { name: '패널 접기' }));
    expect(screen.queryByRole('textbox', { name: '질문' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '패널 펴기' }));
    expect(box().value).toBe('극한이 뭐야');
    expect(chip()).not.toBeNull();
    await act(async () => {});
  });

  it('stays across the panel tabs', async () => {
    render(<Lecture materialId={7} />);
    type('극한이 뭐야');
    fireEvent.click(screen.getByRole('tab', { name: '요약' }));
    fireEvent.click(screen.getByRole('tab', { name: 'AI 튜터' }));
    expect(box().value).toBe('극한이 뭐야');
    await act(async () => {});
  });

  it('is back after a reload, for its own material only', async () => {
    const first = render(<Lecture materialId={7} />);
    type('극한이 뭐야');
    fireEvent.click(screen.getByRole('button', { name: '질문하기' }));
    first.unmount();

    const other = render(<Lecture materialId={8} />);
    expect(box().value).toBe('');
    expect(chip()).toBeNull();
    other.unmount();

    render(<Lecture materialId={7} />);
    expect(box().value).toBe('극한이 뭐야');
    expect(chip()).not.toBeNull();
    await act(async () => {});
  });

  it('is cleared once sent, also from sessionStorage', async () => {
    vi.spyOn(api, 'createChat').mockResolvedValue(session(5, '새 대화'));
    const ask = vi.spyOn(api, 'ask').mockResolvedValue(undefined);
    render(<Lecture materialId={7} />);
    type('극한이 뭐야');
    fireEvent.click(screen.getByRole('button', { name: '질문하기' }));
    await act(async () => {
      fireEvent.keyDown(box(), { key: 'Enter' });
    });

    expect(ask).toHaveBeenCalledWith(
      5,
      { text: '극한이 뭐야', provider: 'openai', page: 1, attachments: [quote], course: true },
      expect.any(Function),
    );
    expect(box().value).toBe('');
    expect(chip()).toBeNull();
    expect(sessionStorage.getItem('mentora.chat.draft.7')).toBeNull();
  });

  it('opens again on the conversation it was written in, not the one talked in last', async () => {
    vi.mocked(api.chats).mockResolvedValue([session(2, '최근 대화'), session(1, '예전 대화')]);
    vi.spyOn(api, 'chat').mockImplementation(async (id) => ({
      session: session(id, id === 1 ? '예전 대화' : '최근 대화'),
      inherited: [],
      messages: [],
      memory: [],
    }));
    const first = render(<Lecture materialId={7} />);
    expect(await screen.findByRole('heading', { name: '최근 대화' })).not.toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '세션 트리' }));
    fireEvent.click(screen.getByRole('button', { name: '예전 대화' }));
    expect(await screen.findByRole('heading', { name: '예전 대화' })).not.toBeNull();
    type('이어서 질문');
    first.unmount();

    render(<Lecture materialId={7} />);
    expect(await screen.findByRole('heading', { name: '예전 대화' })).not.toBeNull();
    expect(box().value).toBe('이어서 질문');
  });

  it('stays in the box when a node of the session tree opens another session, and the tree closes', async () => {
    vi.mocked(api.chats).mockResolvedValue([session(2, '최근 대화'), session(1, '예전 대화')]);
    vi.spyOn(api, 'chat').mockImplementation(async (id) => ({
      session: session(id, id === 1 ? '예전 대화' : '최근 대화'),
      inherited: [],
      messages: [],
      memory: [],
    }));
    render(<Lecture materialId={7} />);
    expect(await screen.findByRole('heading', { name: '최근 대화' })).not.toBeNull();
    type('쓰다 만 질문');
    fireEvent.click(screen.getByRole('button', { name: '질문하기' }));
    fireEvent.click(screen.getByRole('button', { name: '세션 트리' }));
    expect(screen.getByRole('button', { name: '최근 대화' }).getAttribute('aria-current')).toBe('true');
    expect(screen.getByRole('button', { name: '예전 대화' }).getAttribute('aria-current')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '예전 대화' }));
    expect(await screen.findByRole('heading', { name: '예전 대화' })).not.toBeNull();
    expect(screen.queryByRole('heading', { name: '세션 트리' })).toBeNull();
    expect(box().value).toBe('쓰다 만 질문');
    expect(chip()).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '세션 트리' }));
    expect(screen.getByRole('button', { name: '예전 대화' }).getAttribute('aria-current')).toBe('true');
  });

  it('keeps a reply quote above the box, folded or reloaded, until its × takes it away', async () => {
    const reply: DraftAttachment = { kind: 'text', source: 'chat', page: 0, text: '극한은 다가가는 값이다.\n둘째 줄' };
    sessionStorage.setItem('mentora.chat.draft.7', JSON.stringify({ text: '왜?', attachments: [reply] }));
    render(<Lecture materialId={7} />);
    const quote = () => document.querySelector('.chat-reply-text')?.textContent;
    expect(quote()).toBe('극한은 다가가는 값이다.\n둘째 줄');
    fireEvent.click(screen.getByRole('button', { name: '패널 접기' }));
    fireEvent.click(screen.getByRole('button', { name: '패널 펴기' }));
    expect(quote()).toBe('극한은 다가가는 값이다.\n둘째 줄');
    fireEvent.click(screen.getByRole('button', { name: /^답글 빼기/ }));
    expect(quote()).toBeUndefined();
    expect(box().value).toBe('왜?');
    await act(async () => {});
  });

  it('shows the conversation quoted in a question, and lets its messages be quoted and branched', async () => {
    vi.mocked(api.chats).mockResolvedValue([session(2, '최근 대화')]);
    vi.spyOn(api, 'chat').mockResolvedValue({
      session: session(2, '최근 대화'),
      inherited: [],
      memory: [],
      messages: [
        message(10, 'assistant', '극한은 다가가는 값이다.'),
        {
          ...message(11, 'user', '왜 그런가요?'),
          attachments: [{ id: 1, kind: 'text', source: 'chat', page: 0, text: '다가가는 값' }],
        },
      ],
    });
    render(<Lecture materialId={7} />);
    const question = (await screen.findByText('왜 그런가요?')).closest('.chat-question');
    expect(question?.textContent).toContain('대화 인용');
    expect(question?.textContent).toContain('다가가는 값');
    expect(question?.getAttribute('data-ask-source')).toBe('chat');
    const answer = screen.getByText('극한은 다가가는 값이다.').closest('.chat-answer');
    expect(answer?.getAttribute('data-ask-source')).toBe('chat');
    const fork = screen.getByRole('button', { name: '갈래' });
    expect(fork.getAttribute('title')).toBe('갈래');
    expect(fork.querySelector('svg')).not.toBeNull();
  });

  it('stays in the box when a new session is started, which comes back after a reload', async () => {
    vi.mocked(api.chats).mockResolvedValue([session(2, '최근 대화')]);
    vi.spyOn(api, 'chat').mockResolvedValue({ session: session(2, '최근 대화'), inherited: [], messages: [], memory: [] });
    const first = render(<Lecture materialId={7} />);
    expect(await screen.findByRole('heading', { name: '최근 대화' })).not.toBeNull();
    type('새로 묻기');
    fireEvent.click(screen.getByRole('button', { name: '새 세션' }));
    expect(screen.getByRole('heading', { name: '새 대화' })).not.toBeNull();
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '새 세션' }).disabled).toBe(true);
    expect(box().value).toBe('새로 묻기');
    first.unmount();

    render(<Lecture materialId={7} />);
    await act(async () => {});
    expect(screen.getByRole('heading', { name: '새 대화' })).not.toBeNull();
    expect(box().value).toBe('새로 묻기');
  });
});

describe('과목 전체 참고', () => {
  const scope = () => screen.getByRole('button', { name: '과목 전체 참고' });

  it('shares the row under the box with the model menu only, no disclaimer between them', async () => {
    render(<Lecture materialId={7} />);
    const row = scope().parentElement as HTMLElement;
    expect([...row.children].map((el) => el.className)).toEqual(['chat-scope', 'menu chat-model']);
    expect(screen.queryByText('AI는 실수할 수 있어요')).toBeNull();
    await act(async () => {});
  });

  it('is on at first, and turned off it stays off for every material and goes with the question', async () => {
    vi.spyOn(api, 'createChat').mockResolvedValue(session(5, '새 대화'));
    const ask = vi.spyOn(api, 'ask').mockResolvedValue(undefined);
    const first = render(<Lecture materialId={7} />);
    expect(scope().getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(scope());
    expect(scope().getAttribute('aria-pressed')).toBe('false');
    first.unmount();

    render(<Lecture materialId={8} />);
    expect(scope().getAttribute('aria-pressed')).toBe('false');
    type('스택이 뭐야');
    await act(async () => {
      fireEvent.keyDown(box(), { key: 'Enter' });
    });
    expect(ask).toHaveBeenCalledWith(5, expect.objectContaining({ course: false }), expect.any(Function));
  });

  it('shows the excerpts an answer cites as chips that open the material on that page in this browser tab', async () => {
    const ref = { material_id: 12, name: '3주차 스택.pdf', page: 5, source: 'note' as const };
    const answer: ChatMessage = {
      ...message(21, 'assistant', `LIFO다 [p.1]. 지난주에도 나왔다 [#12 p.5]. [#99 p.2]`),
      cites: [1],
      refs: [ref, { ...ref, page: 6 }],
      ref_cites: [ref],
    };
    vi.mocked(api.chats).mockResolvedValue([session(2, '스택')]);
    vi.spyOn(api, 'chat').mockResolvedValue({
      session: session(2, '스택'),
      inherited: [],
      messages: [message(20, 'user', '스택이 뭐야'), answer],
      memory: [],
    });
    render(<Lecture materialId={7} />);
    await act(async () => {});

    const chip = screen.getByRole('link', { name: '3주차 스택 p.5' });
    expect(chip.getAttribute('href')).toBe('#/materials/12/5');
    expect(chip.getAttribute('target')).toBeNull();
    expect(chip.getAttribute('title')).toContain('정리 노트 5쪽');
    expect(screen.queryByRole('link', { name: '3주차 스택 p.6' })).toBeNull();
    expect(screen.getByText(/지난주에도 나왔다 \(3주차 스택 p\.5\)\. \(다른 자료 p\.2\)/)).not.toBeNull();
    expect(screen.getByRole('button', { name: '근거 · 원문 1쪽' })).not.toBeNull();
  });
});

describe('the session title', () => {
  it('turns to the title made after the first answer, and the next question need not wait for it', async () => {
    vi.spyOn(api, 'createChat').mockResolvedValue({ ...session(5, '새 대화'), named: false, messages: 0 });
    const title = Promise.withResolvers<void>();
    const ask = vi
      .spyOn(api, 'ask')
      .mockImplementationOnce(async (_id, _body, onEvent) => {
        onEvent({ type: 'question', message: message(20, 'user', '극한이 뭐야') });
        onEvent({ type: 'answer', message: message(21, 'assistant', '다가가는 값이다.') });
        // The stream stays open while the title is made.
        await title.promise;
        onEvent({ type: 'title', session: { ...session(5, '극한의 정의'), named: false } });
      })
      .mockImplementationOnce(async (_id, _body, onEvent) => {
        onEvent({ type: 'text', text: '두 번째 답을 쓰는 중' });
        await Promise.withResolvers<void>().promise;
      });
    render(<Lecture materialId={7} />);
    type('극한이 뭐야');
    await act(async () => {
      fireEvent.keyDown(box(), { key: 'Enter' });
    });
    expect(screen.getByText('다가가는 값이다.')).not.toBeNull();
    expect(screen.getByRole('heading', { name: '새 대화' })).not.toBeNull();

    type('예를 들면?');
    await act(async () => {
      fireEvent.keyDown(box(), { key: 'Enter' });
    });
    expect(ask).toHaveBeenCalledTimes(2);
    await act(async () => {
      title.resolve();
    });
    expect(screen.getByRole('heading', { name: '극한의 정의' })).not.toBeNull();
    // The first request ending does not end the answer still being written.
    expect(screen.getByText('두 번째 답을 쓰는 중')).not.toBeNull();
  });
});
