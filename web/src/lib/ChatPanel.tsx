import { type FormEvent, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { ApiError, api } from './api.ts';
import {
  chipLabel,
  citeMarkdown,
  layoutTree,
  loadCourseScope,
  refHref,
  refLabel,
  refTitle,
  saveCourseScope,
  sourceLabel,
} from './chat.ts';
import { loadChatSession, saveChatSession } from './chatDraft.ts';
import { SuggestionCard } from './Memory.tsx';
import { failureText, modelText, problemText } from './messages.ts';
import type {
  ChatDetail,
  ChatEvent,
  ChatMessage,
  ChatSession,
  DraftAttachment,
  MaterialDetail,
  MemorySuggestion,
  StoredKey,
} from './model.ts';
import { Menu, type MenuItem } from './Menu.tsx';
import { Notes } from './Notes.tsx';
import { useDismiss } from './popup.tsx';
import { PanelBody } from './SidePanel.tsx';
import { Glyph } from './shell.tsx';

const PROVIDER_KEY = 'mentora.chat.provider';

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
}) {
  const [mode, setMode] = useState<'chat' | 'tree'>('chat');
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
  // Memories proposed from the student's questions, until saved or declined.
  const [suggestions, setSuggestions] = useState<MemorySuggestion[]>([]);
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

  const show = (d: ChatDetail) => {
    detailRef.current = d;
    setDetail(d);
    setSessionId(d.session.id);
  };

  const open = (id: number | null) => {
    opened.current = true;
    setSessionId(id);
    setMode('chat');
    setError('');
  };

  // Applies one line of an answer's stream to the conversation it belongs to.
  const apply = (id: number) => (event: ChatEvent) => {
    const update = (change: (d: ChatDetail) => ChatDetail) =>
      setDetail((d) => (d && d.session.id === id ? change(d) : d));
    switch (event.type) {
      case 'question':
        update((d) => ({ ...d, messages: [...d.messages, event.message] }));
        break;
      case 'suggestion':
        setSuggestions((list) => [...list, event.suggestion]);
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
        show({ session, inherited: [], messages: [] });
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
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setStreaming((s) => (s?.run === run ? null : s));
    }
  };

  const stop = () => {
    if (streaming) api.stopChat(streaming.sessionId).catch((failure) => setError(problemText(failure)));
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
  const last = own.at(-1);
  const answering = streaming !== null && streaming.sessionId === current?.session.id;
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
            {treeButton}
          </div>
          <SessionTree
            sessions={sessions}
            currentId={current?.session.id ?? null}
            onOpen={open}
            onOpenPage={onOpenPage}
            onChanged={(deleted) => {
              // The deleted conversation was on screen: its parent takes its place, or a new conversation.
              if (deleted && deleted.id === sessionId) setSessionId(deleted.parent_id || null);
              setReload((n) => n + 1);
            }}
          />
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
                  {current.inherited.map((m) => (
                    <Message key={m.id} message={m} onCite={onOpenPage} />
                  ))}
                </div>
                <p className="chat-branch-mark">↳ 이 답변까지 이어받은 새 세션</p>
              </>
            )}
            {own.map((m) => (
              <Message
                key={m.id}
                message={m}
                onCite={onOpenPage}
                onBranch={m.role === 'assistant' && m.status !== 'failed' && m.text ? () => branch(m) : undefined}
              />
            ))}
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
            {suggestions.map((s) => (
              <SuggestionCard
                key={s.id}
                suggestion={s}
                courseId={material.course_id}
                onDone={() => setSuggestions((list) => list.filter((x) => x.id !== s.id))}
              />
            ))}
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
                  {[
                    `${page}쪽 핵심 개념을 표로 정리해 줘`,
                    `${page}쪽에서 시험에 나올 만한 부분을 알려 줘`,
                    `${page}쪽을 예시와 함께 쉽게 설명해 줘`,
                  ].map((q) => (
                    <li key={q}>
                      <button type="button" className="chat-suggestion" onClick={() => suggest(q)}>
                        {q}
                      </button>
                    </li>
                  ))}
                </ul>
                <p className="muted">
                  새 대화는 지금 보는 {page}쪽에서 시작한 세션으로 세션 트리에 남습니다. 원문이나 노트에서 글을
                  드래그하거나 원문에서 영역을 잘라 "질문하기"를 누르면 그 부분이 질문에 붙습니다.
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
            {drafts.some((d) => d.source === 'chat') && (
              <div className="chat-replies">
                {drafts.map(
                  (d, i) =>
                    d.source === 'chat' && (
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
            {drafts.some((d) => d.source !== 'chat') && (
              <div className="chat-chips">
                {drafts.map(
                  (d, i) =>
                    d.source !== 'chat' && (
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
              <span className="chat-hint">AI는 실수할 수 있어요</span>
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

function Message({
  message,
  onCite,
  onBranch,
}: {
  message: ChatMessage;
  onCite: (page: number) => void;
  /** Absent for a message a branch inherits, and for a question. */
  onBranch?: () => void;
}) {
  // Text selected in a message can be quoted in the next question ("답글", see LecturePage).
  if (message.role === 'user') {
    return (
      <div className="chat-question" data-ask-source="chat" data-ask-page={0}>
        {message.attachments.map((a) => (
          <div key={a.id} className="chat-quote">
            <p className="muted">{sourceLabel(a)}</p>
            {a.kind === 'text' ? (
              <p className="chat-quote-text">{a.text}</p>
            ) : (
              <img src={api.attachmentUrl(a.id)} alt={`${sourceLabel(a)}에서 잘라낸 영역`} />
            )}
          </div>
        ))}
        {message.text && <p className="chat-text">{message.text}</p>}
      </div>
    );
  }
  return (
    <div className="chat-answer" data-ask-source="chat" data-ask-page={0}>
      <p className="chat-who">Mentora</p>
      {message.text && <Notes markdown={citeMarkdown(message.text, message.refs)} />}
      {message.status === 'stopped' && <p className="muted">중지한 답입니다.</p>}
      {message.status === 'failed' && (
        <p className="error">{failureText({ error: { code: message.error ?? '', message: '' } })}</p>
      )}
      {(message.cites.length > 0 || message.ref_cites.length > 0 || onBranch) && (
        <div className="actions">
          {message.cites.map((p) => (
            <button key={p} type="button" className="button" onClick={() => onCite(p)}>
              근거 · 원문 {p}쪽
            </button>
          ))}
          {/* Another material of the course: opened on that page in a new tab, so this lecture stays as it is. */}
          {message.ref_cites.map((r) => (
            <a
              key={`${r.material_id}/${r.page}`}
              className="button chat-ref"
              href={refHref(r)}
              target="_blank"
              rel="noopener"
              title={`${refTitle(r)} · 새 탭에서 열기`}
            >
              <Glyph name="file" size={14} />
              <span>{refLabel(r)}</span>
            </a>
          ))}
          {onBranch && (
            <button type="button" className="icon-button" aria-label="갈래" title="갈래" onClick={onBranch}>
              <Glyph name="fork" />
            </button>
          )}
        </div>
      )}
    </div>
  );
}

const COLUMN = 140;
const ROW = 132;

/**
 * The session tree of a material, top to bottom. A node (its dot and its title, one button) opens its session; the ⋯
 * beside it opens a menu (rename, fold, delete), and the page its session was started on opens that page.
 */
export function SessionTree({
  sessions,
  currentId,
  onOpen,
  onOpenPage,
  onChanged,
}: {
  /** Every session of the material; null while they load. */
  sessions: ChatSession[] | null;
  currentId: number | null;
  onOpen: (id: number) => void;
  onOpenPage: (page: number) => void;
  /** Something changed, so the sessions are to be listed again; `deleted` is the session deleted, if one was. */
  onChanged: (deleted?: ChatSession) => void;
}) {
  const [menu, setMenu] = useState<number | null>(null);
  const menuBox = useRef<HTMLDivElement>(null);
  useDismiss(menuBox, menu !== null, () => setMenu(null));
  const [renaming, setRenaming] = useState<{ id: number; title: string } | null>(null);
  const [error, setError] = useState('');

  const act = async (work: () => Promise<unknown>, deleted?: ChatSession) => {
    setMenu(null);
    setError('');
    try {
      await work();
      onChanged(deleted);
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  if (sessions === null) return <p className="muted chat-tree-box">{error || '불러오는 중…'}</p>;
  const layout = layoutTree(sessions);
  const width = Math.max(1, layout.columns) * COLUMN;
  const height = layout.rows * ROW;
  const centre = (x: number) => x * COLUMN + COLUMN / 2;
  const dot = (depth: number) => depth * ROW + 12;

  return (
    <div className="chat-tree-box">
      <p className="muted">이 강의자료의 세션 {sessions.length}개 · 노드의 쪽 표시는 세션을 시작한 쪽입니다.</p>
      {error && <p className="error">{error}</p>}
      {sessions.length === 0 ? (
        <p className="muted">아직 이 강의자료에서 나눈 대화가 없습니다.</p>
      ) : (
        <div className="chat-tree" style={{ width, height }}>
          <svg width={width} height={height} aria-hidden="true">
            {/* The bend runs just above the child's dot, below the titles and pages of the row above. */}
            {layout.edges.map(({ from, to }) => (
              <path
                key={to.session.id}
                d={`M${centre(from.x)} ${dot(from.depth)} V${dot(to.depth) - 18} H${centre(to.x)} V${dot(to.depth)}`}
              />
            ))}
          </svg>
          {layout.nodes.map((n) => {
            const s = n.session;
            const isCurrent = s.id === currentId;
            return (
              <div
                key={s.id}
                className={isCurrent ? 'chat-node chat-node-current' : 'chat-node'}
                style={{ left: n.x * COLUMN, top: n.depth * ROW, width: COLUMN }}
              >
                {renaming?.id === s.id ? (
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      const title = renaming.title;
                      setRenaming(null);
                      void act(() => api.updateChat(s.id, { title }));
                    }}
                  >
                    <span className="chat-node-dot" aria-hidden="true" />
                    <input
                      aria-label="세션 이름"
                      value={renaming.title}
                      maxLength={60}
                      // biome-ignore lint/a11y/noAutofocus: the field appears because the student asked to rename
                      autoFocus
                      onChange={(e) => setRenaming({ id: s.id, title: e.target.value })}
                      onKeyDown={(e) => {
                        if (e.key !== 'Escape') return;
                        // Esc gives up the new name only; the sheet the tree is in stays open.
                        e.preventDefault();
                        setRenaming(null);
                      }}
                    />
                  </form>
                ) : (
                  // The dot sits on the lines of the tree (its centre at dot()), so the dot and the title are one target.
                  <button
                    type="button"
                    className="chat-node-open"
                    aria-current={isCurrent ? 'true' : undefined}
                    title={s.title}
                    onClick={() => onOpen(s.id)}
                  >
                    <span className="chat-node-dot" aria-hidden="true" />
                    <span className="chat-node-label">
                      {s.title}
                      {n.hidden > 0 && ` +${n.hidden}`}
                    </span>
                  </button>
                )}
                <span className="chat-node-meta">
                  <button
                    type="button"
                    className="chat-node-page"
                    title={`세션을 시작한 ${s.start_page}쪽으로 가기`}
                    onClick={() => onOpenPage(s.start_page)}
                  >
                    {`p.${s.start_page}`}
                  </button>
                  <button
                    type="button"
                    className="chat-node-more"
                    aria-label={`${s.title} 메뉴`}
                    title="이름 바꾸기·접기·지우기"
                    aria-haspopup="menu"
                    aria-expanded={menu === s.id}
                    onClick={() => setMenu(menu === s.id ? null : s.id)}
                  >
                    <Glyph name="more" size={16} />
                  </button>
                  {isCurrent && (
                    <span className="chat-node-note" title="지금 대화창에 열린 세션">
                      현재
                    </span>
                  )}
                </span>
                {menu === s.id && (
                  <div className="chat-menu" role="menu" ref={menuBox}>
                    <button
                      type="button"
                      role="menuitem"
                      className="button button-quiet"
                      onClick={() => {
                        setMenu(null);
                        setRenaming({ id: s.id, title: s.title });
                      }}
                    >
                      이름 바꾸기
                    </button>
                    {(n.children > 0 || s.collapsed) && (
                      <button
                        type="button"
                        role="menuitem"
                        className="button button-quiet"
                        onClick={() => act(() => api.updateChat(s.id, { collapsed: !s.collapsed }))}
                      >
                        {s.collapsed ? '가지 펴기' : '가지 접기'}
                      </button>
                    )}
                    <button
                      type="button"
                      role="menuitem"
                      className="button button-quiet button-danger"
                      onClick={() => {
                        if (
                          window.confirm(
                            `"${s.title}" 세션을 지웁니다. 이 세션에서 뻗은 갈래는 남아서 한 단계 위에 붙고, 갈래가 이어받은 대화도 그대로 남습니다.`,
                          )
                        ) {
                          void act(() => api.deleteChat(s.id), s);
                        } else {
                          setMenu(null);
                        }
                      }}
                    >
                      지우기
                    </button>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
