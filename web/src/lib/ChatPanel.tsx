import { type FormEvent, type ReactNode, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { ApiError, api } from './api.ts';
import {
  chipLabel,
  citeMarkdown,
  isQuote,
  loadCourseScope,
  MAX_DRAFTS,
  refHref,
  refLabel,
  refTitle,
  replyDraft,
  saveCourseScope,
  sourceLabel,
} from './chat.ts';
import { loadChatSession, saveChatSession } from './chatDraft.ts';
import { copyText } from './clipboard.ts';
import { MemoryMark } from './Memory.tsx';
import { changesByMessage } from './memoryLabels.ts';
import { Menu, type MenuItem } from './Menu.tsx';
import { failureText, modelText, problemText } from './messages.ts';
import type {
  ChatDetail,
  ChatEvent,
  ChatMessage,
  ChatSession,
  DraftAttachment,
  MaterialDetail,
  StoredKey,
} from './model.ts';
import { Notes } from './Notes.tsx';
import { Dialog } from './popup.tsx';
import { SessionTree } from './SessionTree.tsx';
import { PanelBody } from './SidePanel.tsx';
import { Glyph, type GlyphName } from './shell.tsx';
import { readableText } from './textPick.ts';

const PROVIDER_KEY = 'mentora.chat.provider';

/**
 * When to look again for what the AI changed of the memory after the last answer, in ms: it reads a conversation once
 * none of the student's had a message for 3 minutes, every 30 seconds, and its call takes a while.
 */
const MEMORY_CHECKS = [4 * 60_000, 7 * 60_000];

/**
 * The AI tutor, a tab of the lecture's panel. It shows one conversation (a session) and, from the tree button, the
 * session tree of the material: every session of the material, whatever page it was started on.
 *
 * Opening the material opens the conversation open in it before in this tab (so a draft goes on with the conversation
 * it was written for), else the one talked in last, or a new one. Turning pages changes neither the tree nor the
 * conversation; a new conversation starts on the page on screen, which its node shows.
 */
export function ChatPanel({
  material,
  page,
  keys,
  providerLabel,
  isLocal,
  text,
  onText,
  drafts,
  onDrafts,
  focus,
  onOpenPage,
  open: shown,
  attach,
  starters,
  startNote,
  strip,
}: {
  material: MaterialDetail;
  /** The page on screen. */
  page: number;
  keys: StoredKey[];
  providerLabel: (name: string) => string;
  /** The provider is an AI CLI on this computer: it answers in one piece, not streamed. */
  isLocal: (name: string) => boolean;
  /** The question being written; kept by the lecture, so it outlives the panel being folded (see chatDraft.ts). */
  text: string;
  onText: (text: string) => void;
  /** Attachments of the next question, added by "질문하기" on the lecture. */
  drafts: DraftAttachment[];
  onDrafts: (drafts: DraftAttachment[]) => void;
  /** Grows when the question box should take the focus. */
  focus: number;
  onOpenPage: (page: number) => void;
  /** The tab is open (it stays mounted while another tab is, keeping the conversation). */
  open: boolean;
  /** What the + under the box can attach to the question (a region of the original, the page). */
  attach: MenuItem[];
  /** Questions a new conversation offers to start from; by default about the page on screen. */
  starters?: string[];
  /** What a new conversation says under them; by default how the page's text is quoted. */
  startNote?: ReactNode;
  /** A line under the conversation's head (a past exam's related materials). */
  strip?: ReactNode;
}) {
  const [mode, setMode] = useState<'chat' | 'tree'>('chat');
  // The tree also opens over the whole window, roomier than the panel.
  const [big, setBig] = useState(false);
  const [sessionId, setSessionId] = useState<number | null>(null);
  const [detail, setDetail] = useState<ChatDetail | null>(null);
  const [sessions, setSessions] = useState<ChatSession[] | null>(null);
  const [provider, setProvider] = useState(() => localStorage.getItem(PROVIDER_KEY) ?? '');
  // "과목 전체 참고": one setting for every material, on unless turned off.
  const [course, setCourse] = useState(() => loadCourseScope());
  // run tells the requests apart: a request stays open past its answer while the session's title is made, and
  // the next question may be asked meanwhile.
  const [streaming, setStreaming] = useState<{ sessionId: number; text: string; run: number } | null>(null);
  const runs = useRef(0);
  const [error, setError] = useState('');
  const [reload, setReload] = useState(0);
  // Looks for the memory's changes a while after the last answer (see MEMORY_CHECKS).
  const memoryChecks = useRef<number[]>([]);
  // The last question being rewritten in its place ("수정").
  const [editing, setEditing] = useState<{ id: number; text: string } | null>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const log = useRef<HTMLDivElement>(null);
  const stick = useRef(true);

  const key = keys.find((k) => k.provider === provider) ?? keys[0];
  const detailRef = useRef(detail);
  detailRef.current = detail;
  // The first list of the material opens the session talked in last; later lists only refresh.
  const opened = useRef(false);

  // biome-ignore lint/correctness/useExhaustiveDependencies: `reload` asks for the list again
  useEffect(() => {
    let cancelled = false;
    api.chats(material.id).then(
      (list) => {
        if (cancelled) return;
        setSessions(list);
        // The first question names a session: show the name it has now.
        setDetail((d) => {
          const fresh = list.find((s) => s.id === d?.session.id);
          return d && fresh ? { ...d, session: fresh } : d;
        });
        if (!opened.current) {
          opened.current = true;
          const kept = loadChatSession(material.id);
          setSessionId(
            kept === 'new' ? null : kept !== null && list.some((s) => s.id === kept) ? kept : (list[0]?.id ?? null),
          );
        }
      },
      (failure) => {
        if (!cancelled) setError(problemText(failure));
      },
    );
    return () => {
      cancelled = true;
    };
  }, [material.id, reload]);

  useEffect(() => {
    // Not before the first list opened one: the null meanwhile is no choice.
    if (opened.current) saveChatSession(material.id, sessionId);
    if (sessionId === null) {
      setDetail(null);
      return;
    }
    if (detailRef.current?.session.id === sessionId) return;
    let cancelled = false;
    api.chat(sessionId).then(
      (d) => {
        if (!cancelled) setDetail(d);
      },
      (failure) => {
        if (!cancelled) setError(problemText(failure));
      },
    );
    return () => {
      cancelled = true;
    };
  }, [material.id, sessionId]);

  useEffect(() => {
    if (focus === 0) return;
    setMode('chat');
    // The box exists once the chat view is back.
    window.setTimeout(() => input.current?.focus(), 0);
  }, [focus]);

  // The box grows with what is typed, up to its max-height; past that it scrolls inside itself. A hidden tab has no
  // height to measure: the box is measured once the tab shows.
  // biome-ignore lint/correctness/useExhaustiveDependencies: measured again whenever the text changes
  useLayoutEffect(() => {
    const box = input.current;
    if (!box || !shown) return;
    box.style.height = 'auto';
    box.style.height = `${box.scrollHeight}px`;
  }, [text, mode, shown]);

  // Keep the newest message in view, unless the student scrolled up to read.
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs when the conversation grows
  useLayoutEffect(() => {
    const box = log.current;
    if (box && stick.current) box.scrollTop = box.scrollHeight;
  }, [detail, streaming?.text]);

  const stopMemoryChecks = () => {
    for (const t of memoryChecks.current) window.clearTimeout(t);
  };
  // biome-ignore lint/correctness/useExhaustiveDependencies: on unmount only
  useEffect(() => stopMemoryChecks, []);

  /** Once the conversation has ended, what the AI changed of the memory shows under the message it came from. */
  const checkMemoryLater = (id: number) => {
    stopMemoryChecks();
    memoryChecks.current = MEMORY_CHECKS.map((ms) =>
      window.setTimeout(() => {
        api.chatMemory(id).then(
          (memory) => setDetail((d) => (d && d.session.id === id ? { ...d, memory } : d)),
          () => {},
        );
      }, ms),
    );
  };

  const show = (d: ChatDetail) => {
    detailRef.current = d;
    setDetail(d);
    setSessionId(d.session.id);
  };

  const open = (id: number | null) => {
    opened.current = true;
    setSessionId(id);
    setMode('chat');
    setBig(false);
    setError('');
    setEditing(null);
  };

  // Applies one line of an answer's stream to the conversation it belongs to.
  const apply = (id: number) => (event: ChatEvent) => {
    const update = (change: (d: ChatDetail) => ChatDetail) =>
      setDetail((d) => (d && d.session.id === id ? change(d) : d));
    switch (event.type) {
      case 'question':
        update((d) => ({ ...d, messages: [...d.messages, event.message] }));
        break;
      case 'memory':
        update((d) => ({ ...d, memory: [...d.memory, ...event.memory] }));
        break;
      case 'text':
        setStreaming((s) => (s && s.sessionId === id ? { ...s, text: s.text + event.text } : s));
        break;
      case 'answer':
        update((d) => {
          // Answered again: the failed answer gives way to the new one.
          const kept = d.messages.at(-1)?.status === 'failed' ? d.messages.slice(0, -1) : d.messages;
          return { ...d, messages: [...kept, event.message] };
        });
        setStreaming(null);
        break;
      case 'title': {
        const titled = event.session;
        setDetail((d) => (d && d.session.id === titled.id ? { ...d, session: titled } : d));
        setSessions((list) => list?.map((s) => (s.id === titled.id ? titled : s)) ?? list);
        break;
      }
      case 'error':
        setError(problemText(new ApiError(0, event.code)));
        break;
    }
  };

  const send = async (event?: FormEvent) => {
    event?.preventDefault();
    const question = text.trim();
    if (!key || streaming || (question === '' && drafts.length === 0)) return;
    const attachments = drafts;
    setError('');
    let id = sessionId;
    if (id === null) {
      try {
        const session = await api.createChat(material.id, page);
        // The list may still be on its way: it must not open another session over this one.
        opened.current = true;
        show({ session, inherited: [], messages: [], memory: [] });
        id = session.id;
      } catch (failure) {
        setError(problemText(failure));
        return;
      }
    }
    onText('');
    onDrafts([]);
    stick.current = true;
    const run = ++runs.current;
    setStreaming({ sessionId: id, text: '', run });
    try {
      await api.ask(id, { text: question, provider: key.provider, page, attachments, course }, apply(id));
      checkMemoryLater(id);
    } catch (failure) {
      // Refused before anything was saved: the question is still the student's to send.
      onText(question);
      onDrafts(attachments);
      setError(problemText(failure));
    } finally {
      setStreaming((s) => (s?.run === run ? null : s));
      setReload((n) => n + 1);
    }
  };

  const retry = async () => {
    if (!key || !detail || streaming) return;
    const id = detail.session.id;
    setError('');
    const run = ++runs.current;
    setStreaming({ sessionId: id, text: '', run });
    try {
      await api.retryChat(id, key.provider, page, course, apply(id));
      checkMemoryLater(id);
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setStreaming((s) => (s?.run === run ? null : s));
    }
  };

  /**
   * Asks the last question again, rewritten (`text`) or as it was, for a new answer. The old question and answer stay
   * where they are: the question goes to a new session beside them (see api.reaskChat), which opens and is answered.
   */
  const reask = async (question: ChatMessage, text?: string) => {
    if (!key || !detail || streaming) return;
    const from = detail.session.id;
    setError('');
    setEditing(null);
    const run = ++runs.current;
    // No session is being answered until the new one is there (the stop button waits for it).
    setStreaming({ sessionId: 0, text: '', run });
    let made = false;
    try {
      const session = await api.reaskChat(from, question.id, text);
      made = true;
      show(await api.chat(session.id));
      stick.current = true;
      setStreaming((s) => (s?.run === run ? { ...s, sessionId: session.id } : s));
      await api.retryChat(session.id, key.provider, page, course, apply(session.id));
      checkMemoryLater(session.id);
    } catch (failure) {
      // Refused before the new session was made: the rewritten question is still the student's.
      if (!made && text !== undefined) setEditing({ id: question.id, text });
      setError(problemText(failure));
    } finally {
      setStreaming((s) => (s?.run === run ? null : s));
      setReload((n) => n + 1);
    }
  };

  /** Quotes a whole message, `text` as it reads, in the next question ("답장"), like a reply to text selected in it. */
  const reply = (text: string) => {
    const quote = replyDraft(text);
    if (!quote) return;
    if (!drafts.some((d) => d.source === 'chat' && d.text === quote.text)) {
      onDrafts([...drafts, quote].slice(-MAX_DRAFTS));
    }
    input.current?.focus();
  };

  const stop = () => {
    if (streaming?.sessionId) api.stopChat(streaming.sessionId).catch((failure) => setError(problemText(failure)));
  };

  const branch = async (message: ChatMessage) => {
    if (!detail) return;
    try {
      const session = await api.branchChat(detail.session.id, message.id);
      show(await api.chat(session.id));
      setReload((n) => n + 1);
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  const current = detail && detail.session.id === sessionId ? detail : null;
  const own = current?.messages ?? [];
  const memoryMarks = changesByMessage(current?.memory ?? []);
  const last = own.at(-1);
  const lastQuestion = own.findLast((m) => m.role === 'user');
  const answering = streaming !== null && streaming.sessionId === current?.session.id;
  // A new answer is not asked for while one is being written.
  const canAsk = key !== undefined && streaming === null;
  const unanswered = !answering && last !== undefined && (last.role === 'user' || last.status === 'failed');
  const visionBlocked = key !== undefined && !key.images && drafts.some((d) => d.kind === 'image');
  const choose = (name: string) => {
    setProvider(name);
    localStorage.setItem(PROVIDER_KEY, name);
  };

  const treeButton = (
    <button
      type="button"
      className="button"
      onClick={() => {
        if (mode === 'chat') setReload((n) => n + 1);
        setMode(mode === 'chat' ? 'tree' : 'chat');
      }}
    >
      {mode === 'chat' ? '세션 트리' : '대화 보기'}
    </button>
  );
  const tree = {
    sessions,
    currentId: current?.session.id ?? null,
    onOpen: open,
    onOpenPage,
    onChanged: (deleted?: ChatSession) => {
      // The deleted conversation was on screen: its parent takes its place, or a new conversation.
      if (deleted && deleted.id === sessionId) setSessionId(deleted.parent_id || null);
      setReload((n) => n + 1);
    },
  };
  const suggest = (question: string) => {
    onText(question);
    input.current?.focus();
  };

  return (
    <PanelBody id="tutor" open={shown}>
      {mode === 'tree' ? (
        <>
          <div className="chat-session-row">
            <h3>세션 트리</h3>
            <button type="button" className="button" title="세션 트리를 화면 가득 보기" onClick={() => setBig(true)}>
              크게 보기
            </button>
            {treeButton}
          </div>
          <SessionTree {...tree} />
          {big && (
            <Dialog title="세션 트리" className="session-map-dialog" onClose={() => setBig(false)}>
              <SessionTree
                {...tree}
                onOpenPage={(p) => {
                  setBig(false);
                  onOpenPage(p);
                }}
              />
            </Dialog>
          )}
        </>
      ) : (
        <>
          <div className="chat-session-row">
            <h3>{current?.session.title ?? '새 대화'}</h3>
            {/* The conversation on screen stays in the tree; the question being written stays in the box. */}
            <button
              type="button"
              className="button"
              title={`p.${page}에서 새 대화 시작`}
              disabled={sessionId === null}
              onClick={() => open(null)}
            >
              새 세션
            </button>
            {treeButton}
          </div>
          {strip}

          <div
            className="chat-log"
            ref={log}
            onScroll={() => {
              const box = log.current;
              if (box) stick.current = box.scrollHeight - box.scrollTop - box.clientHeight < 80;
            }}
          >
            {current && current.inherited.length > 0 && (
              <>
                <div className="chat-inherited">
                  {current.inherited.map((m, i) => (
                    <Message
                      key={m.id}
                      message={m}
                      last={own.length === 0 && i === current.inherited.length - 1}
                      onCite={onOpenPage}
                      onReply={reply}
                    />
                  ))}
                </div>
                <p className="chat-branch-mark">↳ 이 답변까지 이어받은 새 세션</p>
              </>
            )}
            {own.map((m) => {
              const isLastQuestion = m === lastQuestion;
              const isLastAnswer = m === last && m.role === 'assistant';
              const marks = memoryMarks.get(m.id);
              const message = (
                <Message
                  key={m.id}
                  message={m}
                  last={m === last}
                  onCite={onOpenPage}
                  onReply={reply}
                  onBranch={m.role === 'assistant' && m.status !== 'failed' && m.text ? () => branch(m) : undefined}
                  onEdit={isLastQuestion ? () => setEditing({ id: m.id, text: m.text }) : undefined}
                  onRetry={
                    isLastAnswer && lastQuestion
                      ? () => (m.status === 'failed' ? retry() : reask(lastQuestion))
                      : undefined
                  }
                  canAsk={canAsk}
                  edit={
                    isLastQuestion && editing?.id === m.id
                      ? {
                          text: editing.text,
                          onText: (text) => setEditing({ id: m.id, text }),
                          onCancel: () => setEditing(null),
                          onSave: () => void reask(m, editing.text),
                        }
                      : undefined
                  }
                />
              );
              if (!marks) return message;
              return (
                <div key={m.id} className="chat-turn-with-memory">
                  {message}
                  <MemoryMark changes={marks} courseId={material.course_id} />
                </div>
              );
            })}
            {answering && (
              <div className="chat-answer">
                <p className="chat-who">Mentora</p>
                {streaming.text ? (
                  <Notes markdown={citeMarkdown(streaming.text)} />
                ) : (
                  <p className="muted">
                    {key && isLocal(key.provider)
                      ? '이 PC의 CLI가 답을 쓰는 중… 다 쓰면 한 번에 보입니다.'
                      : '답을 쓰는 중…'}
                  </p>
                )}
              </div>
            )}
            {unanswered && (
              <p className="notice">
                {last.role === 'user' ? '이 질문의 답을 받지 못했습니다. ' : ''}
                <button type="button" className="button" disabled={!key} onClick={retry}>
                  다시 답하기
                </button>
              </p>
            )}
            {!current && own.length === 0 && !answering && (
              <div className="chat-empty">
                <h3>무엇이든 물어보세요</h3>
                <ul className="chat-suggestions" aria-label="질문 예">
                  {(
                    starters ?? [
                      `${page}쪽 핵심 개념을 표로 정리해 줘`,
                      `${page}쪽에서 시험에 나올 만한 부분을 알려 줘`,
                      `${page}쪽을 예시와 함께 쉽게 설명해 줘`,
                    ]
                  ).map((q) => (
                    <li key={q}>
                      <button type="button" className="chat-suggestion" onClick={() => suggest(q)}>
                        {q}
                      </button>
                    </li>
                  ))}
                </ul>
                <p className="muted">
                  {startNote ?? (
                    <>
                      새 대화는 지금 보는 {page}쪽에서 시작한 세션으로 세션 트리에 남습니다. 원문이나 노트에서 글을
                      드래그하거나 원문에서 영역을 잘라 "질문하기"를 누르면 그 부분이 질문에 붙습니다.
                    </>
                  )}
                </p>
              </div>
            )}
          </div>

          {error && <p className="error">{error}</p>}

          {visionBlocked && (
            <p className="error">
              {modelText(key.model)} 모델은 그림을 읽지 못해 잘라낸 영역을 보낼 수 없습니다. 그림 첨부를 빼거나 그림을
              읽는 모델을 고르세요.
            </p>
          )}

          <form className="chat-composer" onSubmit={send}>
            {/* A reply: text quoted from the conversation ("답글" on a selection in it), a line or two of it. */}
            {drafts.some(isQuote) && (
              <div className="chat-replies">
                {drafts.map(
                  (d, i) =>
                    isQuote(d) && (
                      // A draft has no identity but its place; the list only grows at the end or loses an item.
                      // biome-ignore lint/suspicious/noArrayIndexKey: see above
                      <div key={i} className="chat-reply">
                        <p className="chat-reply-text">{d.text}</p>
                        <button
                          type="button"
                          className="button-quiet"
                          aria-label={`답글 빼기: ${chipLabel(d)}`}
                          onClick={() => onDrafts(drafts.filter((_, j) => j !== i))}
                        >
                          ×
                        </button>
                      </div>
                    ),
                )}
              </div>
            )}
            {drafts.some((d) => !isQuote(d)) && (
              <div className="chat-chips">
                {drafts.map(
                  (d, i) =>
                    !isQuote(d) && (
                      // biome-ignore lint/suspicious/noArrayIndexKey: as above
                      <span key={i} className="chat-chip">
                        {d.kind === 'image' && d.data && <img src={`data:${d.media_type};base64,${d.data}`} alt="" />}
                        {chipLabel(d)}
                        <button
                          type="button"
                          className="button-quiet"
                          aria-label={`첨부 빼기: ${chipLabel(d)}`}
                          onClick={() => onDrafts(drafts.filter((_, j) => j !== i))}
                        >
                          ×
                        </button>
                      </span>
                    ),
                )}
              </div>
            )}
            <div className="chat-input">
              <textarea
                ref={input}
                rows={1}
                placeholder="질문하기"
                aria-label="질문"
                value={text}
                onChange={(e) => onText(e.target.value)}
                onKeyDown={(e) => {
                  // Enter sends, Shift+Enter breaks the line; Enter that ends a Korean syllable is the input method's.
                  if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) void send(e);
                }}
              />
              {streaming ? (
                <button type="button" className="button chat-send" aria-label="중지" title="중지" onClick={stop}>
                  <Glyph name="stop" />
                </button>
              ) : (
                <button
                  type="submit"
                  className="button button-primary chat-send"
                  aria-label="보내기"
                  title="보내기 (Enter)"
                  disabled={!key || visionBlocked || (text.trim() === '' && drafts.length === 0)}
                >
                  <Glyph name="send" />
                </button>
              )}
            </div>
            <div className="chat-tools">
              {attach.length > 0 && (
                <Menu label="첨부" trigger={<Glyph name="plus" />} className="chat-attach" items={attach} />
              )}
              <button
                type="button"
                className="chat-scope"
                aria-pressed={course}
                title={
                  course
                    ? '켜짐: 같은 과목의 다른 자료(원문·정리 노트·녹취)에서 질문과 맞는 쪽 몇 개를 함께 보냅니다'
                    : '꺼짐: 지금 보는 자료만 보냅니다'
                }
                onClick={() => {
                  setCourse(!course);
                  saveCourseScope(!course);
                }}
              >
                <Glyph name={course ? 'check' : 'file'} size={14} />
                과목 전체 참고
              </button>
              {key ? (
                <Menu
                  label={`모델: ${providerLabel(key.provider)} · ${modelText(key.model)}`}
                  trigger={
                    <>
                      <span className="chat-model-name">{modelText(key.model)}</span>
                      <Glyph name="chevron" size={14} />
                    </>
                  }
                  className="chat-model"
                  items={keys.map((k) => ({
                    label: `${providerLabel(k.provider)} · ${modelText(k.model)}${k.images ? '' : ' (글만)'}`,
                    checked: k.provider === key.provider,
                    onSelect: () => choose(k.provider),
                  }))}
                />
              ) : (
                <a className="chat-model" href="#/settings">
                  API 키 저장하기
                </a>
              )}
            </div>
          </form>
        </>
      )}
    </PanelBody>
  );
}

/** The last question rewritten in its place. */
interface QuestionEdit {
  text: string;
  onText: (text: string) => void;
  onCancel: () => void;
  onSave: () => void;
}

function Message({
  message,
  last,
  onCite,
  onReply,
  onBranch,
  onEdit,
  onRetry,
  canAsk = false,
  edit,
}: {
  message: ChatMessage;
  /** The last message of the conversation: its buttons show without the pointer on it. */
  last: boolean;
  onCite: (page: number) => void;
  /** Quotes the message, given as it reads on the page. */
  onReply: (text: string) => void;
  /** Absent for a message a branch inherits, and for a question. */
  onBranch?: () => void;
  /** Only on the last question. */
  onEdit?: () => void;
  /** Only on the last answer. */
  onRetry?: () => void;
  /** No answer is being written: a question may be rewritten or answered again. */
  canAsk?: boolean;
  /** The question is being rewritten. */
  edit?: QuestionEdit;
}) {
  const turn = last ? 'chat-turn chat-turn-last' : 'chat-turn';
  const root = useRef<HTMLDivElement>(null);
  // An answer is quoted as it reads, like text selected in it: without Markdown's marks, citations as "(5쪽)",
  // formulas as their TeX.
  const quote = () => {
    const notes = root.current?.querySelector<HTMLElement>('.notes');
    if (!notes) {
      onReply(message.text);
      return;
    }
    const range = document.createRange();
    range.selectNodeContents(notes);
    // biome-ignore lint/performance/useDomNodeTextContent: the rendered text keeps the breaks between paragraphs and items, which textContent runs together
    onReply(readableText(range) ?? notes.innerText ?? notes.textContent ?? '');
  };
  const actions = (
    <MessageActions copy={message.text} onReply={quote}>
      {onEdit && (
        <ActionButton
          glyph="pencil"
          label="수정"
          title={canAsk ? '질문 수정 · 원래 질문과 답은 세션 트리에 남습니다' : '답을 쓰는 동안에는 고칠 수 없습니다'}
          disabled={!canAsk}
          onClick={onEdit}
        />
      )}
      {onRetry && (
        <ActionButton
          glyph="retry"
          label="재시도"
          title={canAsk ? '같은 질문으로 다시 답 받기 · 이전 답은 세션 트리에 남습니다' : '답을 쓰는 중입니다'}
          disabled={!canAsk}
          onClick={onRetry}
        />
      )}
      {onBranch && <ActionButton glyph="fork" label="갈래" title="갈래" onClick={onBranch} />}
    </MessageActions>
  );
  // Text selected in a message can be quoted in the next question ("답글", see LecturePage).
  if (message.role === 'user') {
    return (
      <div ref={root} className={`${turn} chat-turn-question`}>
        {edit ? (
          <QuestionEditor message={message} edit={edit} canAsk={canAsk} />
        ) : (
          <div className="chat-question" data-ask-source="chat" data-ask-page={0}>
            <Attachments message={message} />
            {message.text && <p className="chat-text">{message.text}</p>}
          </div>
        )}
        {!edit && actions}
      </div>
    );
  }
  return (
    <div ref={root} className={`${turn} chat-answer`} data-ask-source="chat" data-ask-page={0}>
      <p className="chat-who">Mentora</p>
      {message.text && <Notes markdown={citeMarkdown(message.text, message.refs)} />}
      {message.status === 'stopped' && <p className="muted">중지한 답입니다.</p>}
      {message.status === 'failed' && (
        <p className="error">{failureText({ error: { code: message.error ?? '', message: '' } })}</p>
      )}
      {(message.cites.length > 0 || message.ref_cites.length > 0) && (
        <div className="actions">
          {message.cites.map((p) => (
            <button key={p} type="button" className="button" onClick={() => onCite(p)}>
              근거 · 원문 {p}쪽
            </button>
          ))}
          {/* Another material of the course, opened on that page as a tab of the lecture screen (its own tab if open,
              of its course's lecture if it moved course), or a past exam question, opened at it in the exam's tab.
              The lecture left keeps its draft and place, kept as any tab switch keeps them. A plain link: Ctrl/⌘-click
              and a middle click still open a browser tab. */}
          {message.ref_cites.map((r) => (
            <a
              key={r.question_id ? `q${r.question_id}` : `${r.material_id}/${r.page}`}
              className="button chat-ref"
              href={refHref(r)}
              title={`${refTitle(r)} · ${r.source === 'exam' ? '기출 탭에서 그 문제로 열기' : '자료 탭으로 열기'}`}
            >
              <Glyph name={r.source === 'exam' ? 'exam' : 'file'} size={14} />
              <span>{refLabel(r)}</span>
            </a>
          ))}
        </div>
      )}
      {actions}
    </div>
  );
}

function Attachments({ message }: { message: ChatMessage }) {
  return message.attachments.map((a) => (
    <div key={a.id} className="chat-quote">
      <p className="muted">{sourceLabel(a)}</p>
      {a.kind === 'text' ? (
        <p className="chat-quote-text">{a.text}</p>
      ) : (
        <img src={api.attachmentUrl(a.id)} alt={`${sourceLabel(a)}에서 잘라낸 영역`} />
      )}
    </div>
  ));
}

/** The last question in a box of its own: saving asks it again, as written, in a new session (see ChatPanel.reask). */
function QuestionEditor({ message, edit, canAsk }: { message: ChatMessage; edit: QuestionEdit; canAsk: boolean }) {
  const box = useRef<HTMLTextAreaElement>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: measured again whenever the text changes
  useLayoutEffect(() => {
    const b = box.current;
    if (!b) return;
    b.style.height = 'auto';
    // The box has a border, which scrollHeight leaves out.
    b.style.height = `${b.scrollHeight + b.offsetHeight - b.clientHeight}px`;
  }, [edit.text]);
  useEffect(() => {
    const b = box.current;
    b?.focus();
    b?.setSelectionRange(b.value.length, b.value.length);
  }, []);
  const canSave = canAsk && (edit.text.trim() !== '' || message.attachments.length > 0);
  return (
    <form
      className="chat-question chat-edit"
      onSubmit={(e) => {
        e.preventDefault();
        if (canSave) edit.onSave();
      }}
    >
      <Attachments message={message} />
      <textarea
        ref={box}
        rows={1}
        aria-label="질문 수정"
        value={edit.text}
        onChange={(e) => edit.onText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.preventDefault();
            edit.onCancel();
          } else if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            if (canSave) edit.onSave();
          }
        }}
      />
      <p className="muted chat-edit-note">
        저장하면 이 질문부터 새 갈래에서 다시 답합니다. 원래 대화는 세션 트리에 남습니다.
      </p>
      <div className="chat-edit-actions">
        <button type="button" className="button" onClick={edit.onCancel}>
          취소
        </button>
        <button type="submit" className="button button-primary" disabled={!canSave}>
          저장
        </button>
      </div>
    </form>
  );
}

/**
 * The small buttons under a message: copy its text, quote it in the next question, then what `children` add (rewrite,
 * answer again, branch). They show under the pointer or the focus, on the last message always, and on a touch screen
 * always (style.css).
 */
function MessageActions({
  copy,
  onReply,
  children,
}: {
  /** The message's text as written (an answer's Markdown, code blocks and all); nothing to copy when empty. */
  copy: string;
  onReply: () => void;
  children?: ReactNode;
}) {
  const [copied, setCopied] = useState<'done' | 'failed' | null>(null);
  const timer = useRef(0);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const flash = (state: 'done' | 'failed') => {
    setCopied(state);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setCopied(null), 1500);
  };
  const hasText = copy.trim() !== '';
  return (
    <div className="chat-actions">
      {hasText && (
        <ActionButton
          glyph={copied === 'done' ? 'check' : copied === 'failed' ? 'close' : 'copy'}
          label={copied === 'done' ? '복사됨' : copied === 'failed' ? '복사하지 못했습니다' : '복사'}
          title={copied === 'done' ? '복사됨' : copied === 'failed' ? '복사하지 못했습니다' : '복사'}
          onClick={() =>
            copyText(copy).then(
              () => flash('done'),
              () => flash('failed'),
            )
          }
        />
      )}
      {hasText && <ActionButton glyph="reply" label="답장" title="답장 · 이 메시지를 인용해 묻기" onClick={onReply} />}
      {children}
    </div>
  );
}

function ActionButton({
  glyph,
  label,
  title,
  disabled,
  onClick,
}: {
  glyph: GlyphName;
  label: string;
  title: string;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      className="icon-button chat-action"
      aria-label={label}
      title={title}
      disabled={disabled}
      onClick={onClick}
    >
      <Glyph name={glyph} size={20} />
    </button>
  );
}
