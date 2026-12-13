import { type Dispatch, type SetStateAction, useEffect, useState } from 'react';
import type { DraftAttachment } from './model.ts';

/**
 * The question being written to the AI tutor of a material: its text and what is attached to it. It lives outside the
 * panel, which is gone while folded, and in the tab's sessionStorage, so folding the panel, the panel turning into a
 * sheet, or reloading the page keeps it until it is sent.
 */
export interface ChatDraft {
  text: string;
  attachments: DraftAttachment[];
}

type Store = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

const EMPTY: ChatDraft = { text: '', attachments: [] };
const draftKey = (materialId: number) => `mentora.chat.draft.${materialId}`;
const sessionKey = (materialId: number) => `mentora.chat.session.${materialId}`;

export function loadChatDraft(materialId: number, store: Store = sessionStorage): ChatDraft {
  const kept = store.getItem(draftKey(materialId));
  if (kept === null) return EMPTY;
  try {
    const draft = JSON.parse(kept) as Partial<ChatDraft>;
    return {
      text: typeof draft.text === 'string' ? draft.text : '',
      attachments: Array.isArray(draft.attachments) ? draft.attachments : [],
    };
  } catch {
    return EMPTY;
  }
}

/** Keeps the draft of a material; an empty one (sent, or cleared) is forgotten. */
export function saveChatDraft(materialId: number, draft: ChatDraft, store: Store = sessionStorage): void {
  const key = draftKey(materialId);
  if (draft.text === '' && draft.attachments.length === 0) {
    store.removeItem(key);
    return;
  }
  try {
    store.setItem(key, JSON.stringify(draft));
  } catch {
    // Cut-out pictures can be past the storage's room: the text and the quoted text are kept without them.
    const attachments = draft.attachments.filter((a) => a.kind !== 'image');
    store.setItem(key, JSON.stringify({ text: draft.text, attachments }));
  }
}

/** The draft of the material, kept in sessionStorage as it changes. */
export function useChatDraft(materialId: number): [ChatDraft, Dispatch<SetStateAction<ChatDraft>>] {
  const [kept, setKept] = useState(() => ({ materialId, draft: loadChatDraft(materialId) }));
  // Another material: its own draft, read before this render is used (the page usually mounts again for it).
  if (kept.materialId !== materialId) setKept({ materialId, draft: loadChatDraft(materialId) });
  useEffect(() => saveChatDraft(kept.materialId, kept.draft), [kept]);
  const setDraft: Dispatch<SetStateAction<ChatDraft>> = (change) =>
    setKept((k) => ({ materialId: k.materialId, draft: typeof change === 'function' ? change(k.draft) : change }));
  return [kept.draft, setDraft];
}

/**
 * The conversation open in the tutor of a material, so the panel opens again on the one a draft was written for:
 * a session id, 'new' for a conversation not started yet, or null when none was opened in this tab.
 */
export function loadChatSession(materialId: number, store: Store = sessionStorage): number | 'new' | null {
  const kept = store.getItem(sessionKey(materialId));
  if (kept === 'new') return 'new';
  const id = Number(kept);
  return kept !== null && Number.isInteger(id) && id > 0 ? id : null;
}

export function saveChatSession(materialId: number, id: number | null, store: Store = sessionStorage): void {
  store.setItem(sessionKey(materialId), id === null ? 'new' : String(id));
}

/** Whether the panel beside a lecture is closed ('1'), and which of its tabs is open, kept in localStorage. */
export const CHAT_CLOSED_KEY = 'mentora.chat.closed';
export const PANEL_TAB_KEY = 'mentora.panel.tab';
const openKey = (materialId: number) => `mentora.chat.open.${materialId}`;

/** A question may carry this many attachments (the server's limit; chat.ts MAX_DRAFTS). */
const MOST = 4;

/**
 * Has the lecture of a material open on its AI tutor with `quote` attached to a new conversation's question, the way
 * "질문하기" attaches a selection: a past exam question asked about from where it is answered ("AI 튜터에 묻기"). What was
 * being written there stays; a quote of a past exam put there before gives way to this one.
 */
export function queueTutorQuote(
  materialId: number,
  quote: DraftAttachment,
  session: Store = sessionStorage,
  local: Pick<Storage, 'setItem'> = localStorage,
): void {
  const draft = loadChatDraft(materialId, session);
  const attachments = [...draft.attachments.filter((a) => a.source !== 'exam'), quote].slice(-MOST);
  saveChatDraft(materialId, { text: draft.text, attachments }, session);
  saveChatSession(materialId, null, session);
  session.setItem(openKey(materialId), '1');
  local.setItem(CHAT_CLOSED_KEY, '0');
  local.setItem(PANEL_TAB_KEY, 'tutor');
}

/** Whether the tutor of a material was asked to open (queueTutorQuote) and has not been opened for it yet. */
export function tutorOpenAsked(materialId: number, session: Store = sessionStorage): boolean {
  return session.getItem(openKey(materialId)) === '1';
}

/** The tutor of a material was opened as asked: the next visit opens it as the reader left it. */
export function tutorOpened(materialId: number, session: Store = sessionStorage): void {
  session.removeItem(openKey(materialId));
}
