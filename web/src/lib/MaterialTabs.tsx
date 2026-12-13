// The study screen's row of open tabs, like a browser's: the course's materials (their lecture) and its past exams
// (answered beside the original), mixed in one row. Each opens its page (the address says the one on screen), × or a
// middle click closes it, a drag puts it elsewhere in the row, and + picks another material by week or a past exam, or
// any by its name. Tabs keep one width; when they do not fit, the row scrolls sideways (a wheel turned over it, a
// touchpad or a finger's swipe, or a drag on the row), its ends fading where more is hidden, and the tab on screen
// scrolled into it.
import {
  type DragEvent,
  type PointerEvent,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type WheelEvent,
} from 'react';
import { api } from './api.ts';
import {
  type CourseNames,
  closeTab,
  keepTabs,
  loadTabs,
  moveTab,
  type OpenTab,
  type OpenTabs,
  saveTabs,
  showTab,
  type TabRef,
  tabHref,
  tabKey,
} from './materialTabs.ts';
import type { CourseHomeDetail, PastExam } from './model.ts';
import { materialsByWeek } from './Navigation.tsx';
import { PredictDialog } from './PastPredict.tsx';
import { Dialog } from './popup.tsx';
import { Glyph } from './shell.tsx';

/** How a past exam's tab is called: "2023 기말 프로그래밍입문". */
export function pastTabName(exam: Pick<PastExam, 'label'>, courseName: string): string {
  return courseName ? `${exam.label} ${courseName}` : exam.label;
}

/** The past exams of a course: the names of their tabs, and what + offers under 기출. */
const pastExamsOf = (courseId: number): Promise<PastExam[]> => api.pastExams(courseId).then((o) => o.exams);

/** Pixels a press must move across the row before it scrolls it, not clicks. */
const DRAG_SLOP = 5;

export function MaterialTabs({
  courseId,
  current,
  currentName,
  course,
}: {
  courseId: number;
  /** The tab on screen. */
  current: TabRef;
  /** Its name; '' while it is read. */
  currentName: string;
  /** The course with its materials, once read: the names of the tabs, and what + offers. */
  course: CourseHomeDetail | null;
}) {
  const [kept, setKept] = useState(() => loadTabs(courseId));
  const [picking, setPicking] = useState(false);
  const [predicting, setPredicting] = useState(false);
  const [exams, setExams] = useState<PastExam[] | null>(null);
  // Another tab was asked for: until the address changes and the page goes, the row is left as committed (the tab on
  // screen, just closed, is not opened again).
  const [leaving, setLeaving] = useState(false);
  const [fade, setFade] = useState({ left: false, right: false });
  const strip = useRef<HTMLUListElement>(null);
  const dragged = useRef('');
  const pan = useRef<{ x: number; left: number; moved: boolean } | null>(null);
  const currentKey = tabKey(current);

  useEffect(() => {
    let live = true;
    pastExamsOf(courseId).then(
      (list) => {
        if (live) setExams(list);
      },
      () => {},
    );
    return () => {
      live = false;
    };
  }, [courseId]);

  const courseName = course?.id === courseId ? course.name : '';
  const names = useMemo<CourseNames>(
    () => ({
      material: course?.id === courseId ? new Map(course.material_list.map((m) => [m.id, m.name])) : null,
      past: exams && courseName ? new Map(exams.map((e) => [e.id, pastTabName(e, courseName)])) : null,
    }),
    [course, courseId, exams, courseName],
  );
  // The tab on screen is open and active; once the course is read, tabs of what is no longer in it go.
  const shown = leaving ? kept : showTab(kept, { ...current, name: currentName });
  const open = keepTabs(shown, names, currentKey);
  useEffect(() => {
    if (open === kept) return;
    saveTabs(courseId, open);
    setKept(open);
  });

  const commit = (next: OpenTabs) => {
    if (next === open) return;
    saveTabs(courseId, next);
    setKept(next);
  };
  const close = (key: string) => {
    const next = closeTab(open, key);
    commit(next);
    if (key !== currentKey) return;
    setLeaving(true);
    const to = next.tabs.find((t) => tabKey(t) === next.active);
    window.location.hash = to ? tabHref(to) : `#/courses/${courseId}`;
  };
  const pick = (tab: OpenTab) => {
    setPicking(false);
    if (tabKey(tab) === currentKey) return;
    commit(showTab(open, tab));
    setLeaving(true);
    window.location.hash = tabHref(tab);
  };

  // Whether the row hides tabs at either end: those ends fade.
  const measure = useCallback(() => {
    const row = strip.current;
    if (!row) return;
    const left = row.scrollLeft > 1;
    const right = row.scrollLeft + row.clientWidth < row.scrollWidth - 1;
    setFade((f) => (f.left === left && f.right === right ? f : { left, right }));
  }, []);

  // The tab on screen is scrolled into the row, also as the row narrows (the page's own buttons come in beside it
  // once it is read, a window is made narrower).
  // biome-ignore lint/correctness/useExhaustiveDependencies: another tab on screen is when to scroll again
  useLayoutEffect(() => {
    const row = strip.current;
    if (!row) return;
    const reveal = () => {
      const tab = row.querySelector<HTMLElement>('[aria-current="page"]')?.closest<HTMLElement>('.doc-tab');
      if (tab) {
        // The + stays at the row's right end over the tabs, so the room for the tab ends before the + and its gap.
        const add = row.querySelector<HTMLElement>('.doc-tab-add-slot');
        const gap = Number.parseFloat(getComputedStyle(row).columnGap) || 0;
        const room = row.clientWidth - (add ? add.offsetWidth + gap : 0);
        const left = tab.getBoundingClientRect().left - row.getBoundingClientRect().left + row.scrollLeft;
        if (left < row.scrollLeft) row.scrollLeft = left;
        else if (left + tab.offsetWidth > row.scrollLeft + room) {
          row.scrollLeft = left + tab.offsetWidth - room;
        }
      }
      measure();
    };
    reveal();
    const observer = new ResizeObserver(reveal);
    observer.observe(row);
    return () => observer.disconnect();
  }, [currentKey, open.tabs.length]);

  // A mouse wheel turned over the row scrolls it sideways.
  const onWheel = (event: WheelEvent<HTMLUListElement>) => {
    const row = event.currentTarget;
    if (event.deltaX !== 0 || event.deltaY === 0 || row.scrollWidth <= row.clientWidth) return;
    row.scrollLeft += event.deltaY;
  };

  // A mouse pressed on the row between the tabs, or beside them, and moved scrolls it as a finger does. A press on a
  // tab drags the tab instead.
  const onPointerDown = (event: PointerEvent<HTMLUListElement>) => {
    if (event.pointerType !== 'mouse' || event.button !== 0 || event.target !== event.currentTarget) return;
    pan.current = { x: event.clientX, left: event.currentTarget.scrollLeft, moved: false };
    event.currentTarget.setPointerCapture(event.pointerId);
  };
  const onPointerMove = (event: PointerEvent<HTMLUListElement>) => {
    const p = pan.current;
    if (!p) return;
    const dx = event.clientX - p.x;
    if (!p.moved && Math.abs(dx) < DRAG_SLOP) return;
    p.moved = true;
    event.currentTarget.scrollLeft = p.left - dx;
  };
  const onPointerUp = () => {
    pan.current = null;
  };

  const onDragOver = (event: DragEvent, key: string) => {
    if (dragged.current === '') return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'move';
    if (key !== dragged.current) commit(moveTab(open, dragged.current, key));
  };

  const openKeys = new Set(open.tabs.map(tabKey));
  const navClass = ['doc-tabs', fade.left && 'doc-tabs-more-left', fade.right && 'doc-tabs-more-right']
    .filter(Boolean)
    .join(' ');
  return (
    <nav className={navClass} aria-label="열린 자료">
      <ul
        className="doc-tabs-strip"
        ref={strip}
        onWheel={onWheel}
        onScroll={measure}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
      >
        {open.tabs.map((tab) => {
          const key = tabKey(tab);
          const active = key === currentKey;
          const name = tab.name || '불러오는 중…';
          const href = tabHref(tab);
          return (
            <li
              key={key}
              className={active ? 'doc-tab doc-tab-active' : 'doc-tab'}
              title={tab.name}
              data-tab-kind={tab.kind}
              draggable
              onDragStart={(event) => {
                dragged.current = key;
                event.dataTransfer.effectAllowed = 'move';
                event.dataTransfer.setData('text/uri-list', new URL(href, window.location.href).href);
              }}
              onDragOver={(event) => onDragOver(event, key)}
              onDrop={(event) => event.preventDefault()}
              onDragEnd={() => {
                dragged.current = '';
              }}
              // A middle click closes the tab (and does not open the link in a new window, or scroll).
              onMouseDown={(event) => {
                if (event.button === 1) event.preventDefault();
              }}
              onAuxClick={(event) => {
                if (event.button !== 1) return;
                event.preventDefault();
                close(key);
              }}
            >
              <a className="doc-tab-link" href={href} aria-current={active ? 'page' : undefined}>
                <Glyph name={tab.kind === 'past' ? 'exam' : 'file'} size={16} />
                {active ? (
                  <h1 className="lecture-title doc-tab-name">{name}</h1>
                ) : (
                  <span className="doc-tab-name">{name}</span>
                )}
              </a>
              <button
                type="button"
                className="doc-tab-close"
                aria-label={`${tab.name || (tab.kind === 'past' ? '기출' : '자료')} 닫기`}
                title="닫기"
                onClick={() => close(key)}
              >
                <Glyph name="close" size={14} />
              </button>
            </li>
          );
        })}
        <li className="doc-tab-add-slot">
          <button
            type="button"
            className="icon-button"
            aria-label="자료 열기"
            aria-haspopup="dialog"
            title="이 과목의 다른 자료나 기출 열기"
            onClick={() => {
              setPicking(true);
              pastExamsOf(courseId).then(setExams, () => {});
            }}
          >
            <Glyph name="plus" />
          </button>
        </li>
      </ul>
      {picking && (
        <MaterialPicker
          course={names.material ? course : null}
          exams={exams}
          openKeys={openKeys}
          current={currentKey}
          onPick={pick}
          onPredict={() => {
            setPicking(false);
            setPredicting(true);
          }}
          onClose={() => setPicking(false)}
        />
      )}
      {predicting && course && (
        <PredictDialog
          course={course}
          pastQuestions={(exams ?? []).reduce((n, e) => n + (e.origin === 'generated' ? 0 : e.questions), 0)}
          onClose={() => setPredicting(false)}
          onStarted={(exam) => {
            setPredicting(false);
            setExams((list) => [exam, ...(list ?? [])]);
            pick({ kind: 'past', id: exam.id, name: pastTabName(exam, courseName) });
          }}
        />
      )}
    </nav>
  );
}

/**
 * The materials of the course by week and its past exams, to open as a tab; typing narrows them to those whose name
 * has the words.
 */
function MaterialPicker({
  course,
  exams,
  openKeys,
  current,
  onPick,
  onPredict,
  onClose,
}: {
  course: CourseHomeDetail | null;
  exams: PastExam[] | null;
  openKeys: ReadonlySet<string>;
  current: string;
  onPick: (tab: OpenTab) => void;
  /** "예상 문제 만들기": the dialog of a set of expected questions. */
  onPredict: () => void;
  onClose: () => void;
}) {
  const [query, setQuery] = useState('');
  const list = useRef<HTMLDivElement>(null);
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const has = (name: string) => words.every((w) => name.toLowerCase().includes(w));
  const groups = course
    ? materialsByWeek(course)
        .map((g) => ({
          label: g.label,
          items: g.materials
            .filter((m) => has(m.name))
            .map((m): OpenTab & { note?: string } => ({ kind: 'material', id: m.id, name: m.name })),
        }))
        .filter((g) => g.items.length > 0)
    : null;
  const past = course
    ? (exams ?? [])
        .map((e): OpenTab & { note?: string } => ({
          kind: 'past',
          id: e.id,
          name: pastTabName(e, course.name),
          note: e.questions > 0 ? `${e.questions}문항` : e.origin === 'generated' ? '만드는 중' : '문항 없음',
        }))
        .filter((t) => has(t.name))
    : null;
  if (groups && past && past.length > 0) groups.push({ label: '기출', items: past });
  const first = groups?.[0]?.items[0];

  // The list opens at the tab on screen.
  const ready = groups !== null;
  useEffect(() => {
    if (ready) list.current?.querySelector('[aria-current="page"]')?.scrollIntoView?.({ block: 'nearest' });
  }, [ready]);

  return (
    <Dialog title="자료 열기" className="material-menu material-picker" onClose={onClose}>
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (first) onPick(first);
        }}
      >
        <input
          type="search"
          aria-label="자료 찾기"
          placeholder="이름으로 찾기"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </form>
      {groups === null ? (
        <p className="muted">불러오는 중…</p>
      ) : groups.length === 0 ? (
        <p className="muted">
          {words.length > 0 ? '이름에 그 말이 든 자료가 없습니다.' : '이 과목에 자료가 없습니다.'}
        </p>
      ) : (
        <div className="material-picker-list" ref={list}>
          {groups.map((g) => (
            <section key={g.label} aria-label={g.label}>
              <h3 className="material-picker-week">{g.label}</h3>
              <ul className="material-menu-items">
                {g.items.map((t) => {
                  const key = tabKey(t);
                  return (
                    <li key={key}>
                      <button
                        type="button"
                        className="menu-item material-picker-item"
                        aria-current={key === current ? 'page' : undefined}
                        onClick={() => onPick({ kind: t.kind, id: t.id, name: t.name })}
                      >
                        <Glyph name={t.kind === 'past' ? 'exam' : 'file'} size={16} />
                        <span className="material-picker-name">{t.name}</span>
                        {t.note && <span className="muted">{t.note}</span>}
                        {openKeys.has(key) && <span className="badge">{key === current ? '보는 중' : '열림'}</span>}
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ))}
        </div>
      )}
      {course && (
        <div className="material-picker-foot">
          <button type="button" className="button" onClick={onPredict}>
            <Glyph name="exam" size={16} /> 예상 문제 만들기
          </button>
        </div>
      )}
    </Dialog>
  );
}
