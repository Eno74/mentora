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
