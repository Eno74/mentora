import { type FocusEvent, type PointerEvent, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { api } from './api.ts';
import {
  centreView,
  edgePath,
  fitView,
  layoutTree,
  type TreeLayout,
  type TreeNode,
  type TreeView,
  ZOOM,
  zoomAt,
} from './chat.ts';
import { problemText } from './messages.ts';
import type { ChatSession } from './model.ts';
import { useDismiss } from './popup.tsx';
import { Glyph } from './shell.tsx';

/** How far a press moves, in pixels, before it moves the tree instead of pressing what it started on. */
const DRAG = { mouse: 5, touch: 10 } as const;

/** The node to show first: the session open, or the nearest session above it its branch is folded into. */
function shownNode(
  layout: TreeLayout,
  sessions: readonly ChatSession[],
  currentId: number | null,
): TreeNode | undefined {
  const parents = new Map(sessions.map((s) => [s.id, s.parent_id]));
  const seen = new Set<number>();
  for (let id = currentId; id && !seen.has(id); id = parents.get(id) ?? null) {
    seen.add(id);
    const node = layout.nodes.find((n) => n.session.id === id);
    if (node) return node;
  }
  return undefined;
}

interface Gesture {
  /** The pointers down, where each was last seen (a pointer's first move under DRAG leaves it where it went down). */
  pointers: Map<number, { x: number; y: number }>;
  /** The press became a pan or a pinch: the click it ends in presses nothing. */
  moved: boolean;
  limit: number;
}

/**
 * The session tree of a material as a mind map: roots on the left, branches spreading right on curves. A node opens its
 * session; the ⋯ on it opens a menu (rename, the page it was started on, delete), and the button right of a node with
 * branches folds them, which the server keeps. The map moves under a drag (one that moved presses nothing), and
 * zooms with Ctrl+wheel, a pinch or the −/+ buttons; it opens with the session on screen in the middle.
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
  // The menu sits over the map, not in it, so it keeps its size at any zoom; placed from its ⋯ in the stage.
  const [menu, setMenu] = useState<{ id: number; right: number; top?: number; bottom?: number } | null>(null);
  const menuBox = useRef<HTMLDivElement>(null);
  useDismiss(menuBox, menu !== null, () => setMenu(null));
  const [renaming, setRenaming] = useState<{ id: number; title: string } | null>(null);
  const [error, setError] = useState('');
  // Folds asked for and not yet in `sessions`: the branch folds at once, and unfolds again if the server refuses.
  const [folds, setFolds] = useState<ReadonlyMap<number, boolean>>(() => new Map());
  const [view, setView] = useState<TreeView | null>(null);
  const [panning, setPanning] = useState(false);
  const stage = useRef<HTMLDivElement>(null);
  const port = useRef<HTMLDivElement>(null);
  const gesture = useRef<Gesture | null>(null);
  // The press that just ended moved the map: its click is swallowed.
  const swallow = useRef(false);
  // A node folded or unfolded stays where it was on screen while the tree around it is laid out again.
  const anchor = useRef<{ id: number; y: number } | null>(null);

  const layout = useMemo(
    () =>
      sessions &&
      layoutTree(
        sessions.map((s) => {
          const folded = folds.get(s.id);
          return folded === undefined || folded === s.collapsed ? s : { ...s, collapsed: folded };
        }),
      ),
    [sessions, folds],
  );
  const hasNodes = (layout?.nodes.length ?? 0) > 0;

  useEffect(() => {
    if (!sessions) return;
    setFolds((asked) => {
      const pending = new Map(
        [...asked].filter(([id, folded]) => sessions.some((s) => s.id === id && s.collapsed !== folded)),
      );
      return pending.size === asked.size ? asked : pending;
    });
  }, [sessions]);

  // First sight: the whole tree if it fits at 100%, else the session on screen in the middle. A window not laid out
  // yet (a dialog opens after its contents mount) is placed once it has a size.
  useLayoutEffect(() => {
    const box = port.current;
    if (view !== null || !layout || !sessions || !box) return;
    const place = () => {
      const { clientWidth: w, clientHeight: h } = box;
      if (w === 0 || h === 0) return false;
      const fit = fitView(layout, w, h);
      const node = shownNode(layout, sessions, currentId);
      setView(fit.k < 1 && node ? centreView(node, w, h, 1) : fit);
      return true;
    };
    if (place()) return;
    const watch = new ResizeObserver(() => {
      if (place()) watch.disconnect();
    });
    watch.observe(box);
    return () => watch.disconnect();
  }, [layout, sessions, currentId, view]);

  useLayoutEffect(() => {
    const kept = anchor.current;
    if (!kept || !layout) return;
    anchor.current = null;
    const node = layout.nodes.find((n) => n.session.id === kept.id);
    if (node) setView((v) => v && { ...v, y: v.y + (kept.y - node.y) * v.k });
  }, [layout]);

  // Pans and pinches follow the pointers anywhere on the page, so letting go outside the map ends them too.
  useEffect(() => {
    const begin = (g: Gesture) => {
      if (g.moved) return;
      g.moved = true;
      setMenu(null);
      setPanning(true);
    };
    const move = (event: globalThis.PointerEvent) => {
      const g = gesture.current;
      const last = g?.pointers.get(event.pointerId);
      if (!g || !last) return;
      const now = { x: event.clientX, y: event.clientY };
      if (g.pointers.size === 1) {
        if (!g.moved && Math.hypot(now.x - last.x, now.y - last.y) < g.limit) return;
        begin(g);
        g.pointers.set(event.pointerId, now);
        setView((v) => v && { ...v, x: v.x + now.x - last.x, y: v.y + now.y - last.y });
        return;
      }
      const other = [...g.pointers].find(([id]) => id !== event.pointerId)?.[1];
      const box = port.current?.getBoundingClientRect();
      if (!other || !box) return;
      begin(g);
      g.pointers.set(event.pointerId, now);
      const spread =
        Math.hypot(now.x - other.x, now.y - other.y) / Math.max(1, Math.hypot(last.x - other.x, last.y - other.y));
      const fromX = (last.x + other.x) / 2 - box.left;
      const fromY = (last.y + other.y) / 2 - box.top;
      const toX = (now.x + other.x) / 2 - box.left;
      const toY = (now.y + other.y) / 2 - box.top;
      setView((v) => {
        if (!v) return v;
        const zoomed = zoomAt(v, v.k * spread, fromX, fromY);
        return { ...zoomed, x: zoomed.x + toX - fromX, y: zoomed.y + toY - fromY };
      });
    };
    const up = (event: globalThis.PointerEvent) => {
      const g = gesture.current;
      if (!g?.pointers.delete(event.pointerId)) return;
      if (g.moved) swallow.current = true;
      if (g.pointers.size > 0) return;
      gesture.current = null;
      setPanning(false);
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
    window.addEventListener('pointercancel', up);
    return () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      window.removeEventListener('pointercancel', up);
    };
  }, []);

  // Ctrl+wheel (and a trackpad's pinch, which arrives as one) zooms at the pointer; a plain wheel moves the map.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the map's window appears with the first node
  useEffect(() => {
    const box = port.current;
    if (!box) return;
    const wheel = (event: WheelEvent) => {
      event.preventDefault();
      setMenu(null);
      const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? box.clientHeight : 1;
      if (event.ctrlKey || event.metaKey) {
        const r = box.getBoundingClientRect();
        const k = Math.exp(-event.deltaY * unit * 0.002);
        setView((v) => v && zoomAt(v, v.k * k, event.clientX - r.left, event.clientY - r.top));
      } else {
        setView((v) => v && { ...v, x: v.x - event.deltaX * unit, y: v.y - event.deltaY * unit });
      }
    };
    box.addEventListener('wheel', wheel, { passive: false });
    return () => box.removeEventListener('wheel', wheel);
  }, [hasNodes]);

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

  const fold = (n: TreeNode) => {
    const id = n.session.id;
    const collapsed = !n.session.collapsed;
    anchor.current = { id, y: n.y };
    setFolds((asked) => new Map(asked).set(id, collapsed));
    setError('');
    api.updateChat(id, { collapsed }).then(
      () => onChanged(),
      (failure) => {
        setFolds((asked) => new Map([...asked].filter(([other]) => other !== id)));
        setError(problemText(failure));
      },
    );
  };

  const zoomBy = (factor: number) => {
    const box = port.current;
    if (!box) return;
    setMenu(null);
    setView((v) => v && zoomAt(v, v.k * factor, box.clientWidth / 2, box.clientHeight / 2));
  };

  const openMenu = (id: number, button: HTMLElement) => {
    const s = stage.current?.getBoundingClientRect();
    if (menu?.id === id || !s) {
      setMenu(null);
      return;
    }
    const b = button.getBoundingClientRect();
    const right = Math.max(0, s.right - b.right);
    // Opens upwards when there is more room above than below.
    setMenu(
      s.bottom - b.bottom < 150 && b.top - s.top > s.bottom - b.bottom
        ? { id, right, bottom: s.bottom - b.top + 4 }
        : { id, right, top: b.bottom - s.top + 4 },
    );
  };

  // A node the focus went to with the keyboard comes into the window.
  const reveal = (event: FocusEvent) => {
    const box = port.current;
    if (!box || event.target === box) return;
    const r = event.target.getBoundingClientRect();
    const b = box.getBoundingClientRect();
    const pad = 12;
    const dx = r.left < b.left + pad ? b.left + pad - r.left : r.right > b.right - pad ? b.right - pad - r.right : 0;
    const dy = r.top < b.top + pad ? b.top + pad - r.top : r.bottom > b.bottom - pad ? b.bottom - pad - r.bottom : 0;
    if (dx !== 0 || dy !== 0) setView((v) => v && { ...v, x: v.x + dx, y: v.y + dy });
  };

  const press = (event: PointerEvent) => {
    if (event.button !== 0 || (event.target as Element).closest('input')) return;
    swallow.current = false;
    const g: Gesture = gesture.current ?? {
      pointers: new Map(),
      moved: false,
      limit: event.pointerType === 'touch' ? DRAG.touch : DRAG.mouse,
    };
    gesture.current = g;
    g.pointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
  };

  if (sessions === null || layout === null) return <p className="muted session-map">{error || '불러오는 중…'}</p>;
  const shown = view ?? { x: 0, y: 0, k: 1 };
  const menuNode = menu && layout.nodes.find((n) => n.session.id === menu.id);

  return (
    <div className="session-map">
      <p className="muted session-map-note">
        이 강의자료의 세션 {sessions.length}개 · 끌어서 옮기고 Ctrl+휠이나 두 손가락으로 확대
      </p>
      {error && <p className="error">{error}</p>}
      {!hasNodes ? (
        <p className="muted">아직 이 강의자료에서 나눈 대화가 없습니다.</p>
      ) : (
        <div className="session-map-stage" ref={stage}>
          {/* biome-ignore lint/a11y/useSemanticElements: the map's window, which pans and zooms, is no fieldset of a form */}
          <div
            className={panning ? 'session-map-view session-map-panning' : 'session-map-view'}
            ref={port}
            role="group"
            aria-label="세션 트리 지도"
            onPointerDown={press}
            onClickCapture={(event) => {
              // A click from the keyboard (detail 0) never ends a drag.
              if (swallow.current && event.detail > 0) {
                event.preventDefault();
                event.stopPropagation();
              }
              swallow.current = false;
            }}
            onFocus={reveal}
          >
            <div
              className="session-map-canvas"
              style={{
                width: layout.width,
                height: layout.height,
                // Unplaced until the window has a size; still there for the keyboard and screen readers.
                opacity: view ? undefined : 0,
                transform: `translate(${shown.x}px, ${shown.y}px) scale(${shown.k})`,
              }}
            >
              <svg width={layout.width} height={layout.height} aria-hidden="true">
                {layout.edges.map(({ from, to }) => (
                  <path key={to.session.id} d={edgePath(from, to)} />
                ))}
              </svg>
              {layout.nodes.map((n) => {
                const s = n.session;
                const isCurrent = s.id === currentId;
                return (
                  <div
                    key={s.id}
                    className={isCurrent ? 'session-node session-node-current' : 'session-node'}
                    style={{ left: n.x, top: n.y, width: n.width }}
                  >
                    {renaming?.id === s.id ? (
                      <form
                        className="session-node-rename"
                        onSubmit={(e) => {
                          e.preventDefault();
                          const title = renaming.title;
                          setRenaming(null);
                          void act(() => api.updateChat(s.id, { title }));
                        }}
                      >
                        <input
                          aria-label="세션 이름"
                          value={renaming.title}
                          maxLength={60}
                          // biome-ignore lint/a11y/noAutofocus: the field appears because the student asked to rename
                          autoFocus
                          onChange={(e) => setRenaming({ id: s.id, title: e.target.value })}
                          onKeyDown={(e) => {
                            if (e.key !== 'Escape') return;
                            // Esc gives up the new name only; the sheet or the dialog the tree is in stays open.
                            e.preventDefault();
                            setRenaming(null);
                          }}
                        />
                      </form>
                    ) : (
                      <button
                        type="button"
                        className="session-node-open"
                        aria-current={isCurrent ? 'true' : undefined}
                        title={`${s.title}\n${s.start_page}쪽에서 시작`}
                        onClick={() => onOpen(s.id)}
                      >
                        {s.title}
                      </button>
                    )}
                    <button
                      type="button"
                      className="session-node-more"
                      aria-label={`${s.title} 메뉴`}
                      title="이름 바꾸기·지우기"
                      aria-haspopup="menu"
                      aria-expanded={menu?.id === s.id}
                      onClick={(e) => openMenu(s.id, e.currentTarget)}
                    >
                      <Glyph name="more" size={16} />
                    </button>
                    {n.children > 0 && (
                      <button
                        type="button"
                        className="session-node-fold"
                        aria-expanded={!s.collapsed}
                        aria-label={s.collapsed ? `${s.title} 가지 펴기` : `${s.title} 가지 접기`}
                        title={s.collapsed ? `가지 펴기 · 세션 ${n.hidden}개` : '가지 접기'}
                        onClick={() => fold(n)}
                      >
                        {s.collapsed && <span>{n.hidden}</span>}
                        <Glyph name="chevron" size={14} />
                      </button>
                    )}
                  </div>
                );
              })}
            </div>
          </div>

          <div className="session-map-tools">
            <button
              type="button"
              className="icon-button"
              aria-label="축소"
              title="축소"
              disabled={shown.k <= ZOOM.min}
              onClick={() => zoomBy(1 / ZOOM.step)}
            >
              <Glyph name="minus" />
            </button>
            <span className="session-map-zoom" aria-live="polite">
              {Math.round(shown.k * 100)}%
            </span>
            <button
              type="button"
              className="icon-button"
              aria-label="확대"
              title="확대"
              disabled={shown.k >= ZOOM.max}
              onClick={() => zoomBy(ZOOM.step)}
            >
              <Glyph name="plus" />
            </button>
            <button
              type="button"
              className="button button-quiet"
              title="트리 전체가 보이게"
              onClick={() => {
                const box = port.current;
                setMenu(null);
                if (box) setView(fitView(layout, box.clientWidth, box.clientHeight));
              }}
            >
              맞춤
            </button>
          </div>

          {menu && menuNode && (
            <div
              className="chat-menu"
              role="menu"
              ref={menuBox}
              style={{ right: menu.right, top: menu.top, bottom: menu.bottom }}
            >
              <button
                type="button"
                role="menuitem"
                className="button button-quiet"
                onClick={() => {
                  setMenu(null);
                  setRenaming({ id: menuNode.session.id, title: menuNode.session.title });
                }}
              >
                이름 바꾸기
              </button>
              <button
                type="button"
                role="menuitem"
                className="button button-quiet"
                onClick={() => {
                  setMenu(null);
                  onOpenPage(menuNode.session.start_page);
                }}
              >
                {`시작한 ${menuNode.session.start_page}쪽 보기`}
              </button>
              <button
                type="button"
                role="menuitem"
                className="button button-quiet button-danger"
                onClick={() => {
                  const s = menuNode.session;
                  if (
                    window.confirm(
                      `"${s.title}" 세션을 지웁니다. 이 세션에서 뻗은 갈래는 남아서 한 단계 위에 붙고, 갈래가 이어받은 대화도 그대로 남습니다.`,
                    )
                  ) {
                    void act(() => api.deleteChat(s.id), sessions.find((x) => x.id === s.id) ?? s);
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
      )}
    </div>
  );
}
