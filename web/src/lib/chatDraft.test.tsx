// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from './api.ts';
import { ChatPanel } from './ChatPanel.tsx';
import { useChatDraft } from './chatDraft.ts';
import type { ChatSession, DraftAttachment, MaterialDetail, StoredKey } from './model.ts';
import { PanelBody, type PanelTab, SidePanel } from './SidePanel.tsx';

const key: StoredKey = { provider: 'openai', model: 'gpt', last4: '0000', updated_at: 0, checked_at: 0, images: true };
const quote: DraftAttachment = { kind: 'text', source: 'note', page: 3, text: '미분의 정의' };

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
  vi.spyOn(api, 'chats').mockResolvedValue([]);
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
      { text: '극한이 뭐야', provider: 'openai', page: 1, attachments: [quote] },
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
    }));
    const first = render(<Lecture materialId={7} />);
    expect(await screen.findByRole('heading', { name: '최근 대화' })).not.toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '세션 트리' }));
    fireEvent.click(screen.getByRole('button', { name: '예전 대화' }));
    fireEvent.click(screen.getByRole('menuitem', { name: '세션 열기' }));
    expect(await screen.findByRole('heading', { name: '예전 대화' })).not.toBeNull();
    type('이어서 질문');
    first.unmount();

    render(<Lecture materialId={7} />);
    expect(await screen.findByRole('heading', { name: '예전 대화' })).not.toBeNull();
    expect(box().value).toBe('이어서 질문');
  });

  it('stays in the box when a new session is started, which comes back after a reload', async () => {
    vi.mocked(api.chats).mockResolvedValue([session(2, '최근 대화')]);
    vi.spyOn(api, 'chat').mockResolvedValue({ session: session(2, '최근 대화'), inherited: [], messages: [] });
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
