// The lecture screen's row of open materials, like a browser's tabs: each opens its material (the address says the one
// on screen), × or a middle click closes it, a drag puts it elsewhere in the row, and + picks another material of the
// course, by week or by its name. The row scrolls sideways when the tabs do not fit; long names end in "…".
import { type DragEvent, useEffect, useLayoutEffect, useMemo, useRef, useState, type WheelEvent } from 'react';
import { closeTab, keepTabs, loadTabs, moveTab, type OpenTabs, saveTabs, showTab } from './materialTabs.ts';
import type { CourseHomeDetail, Material } from './model.ts';
import { materialsByWeek } from './Navigation.tsx';
import { Dialog } from './popup.tsx';
import { Glyph } from './shell.tsx';

export function MaterialTabs({
  courseId,
  current,
  currentName,
  course,
}: {
  courseId: number;
  /** The material on screen. */
  current: number;
  /** Its name; '' while it is read. */
  currentName: string;
  /** The course with its materials, once read: the names of the tabs, and what + offers. */
  course: CourseHomeDetail | null;
}) {
  const [kept, setKept] = useState(() => loadTabs(courseId));
  const [picking, setPicking] = useState(false);
  // Another material was asked for: until the address changes and the lecture goes, the row is left as committed
  // (the material on screen, just closed, is not opened again).
  const [leaving, setLeaving] = useState(false);
  const strip = useRef<HTMLUListElement>(null);
  const dragged = useRef(0);

  const names = useMemo(
    () => (course?.id === courseId ? new Map(course.material_list.map((m) => [m.id, m.name])) : null),
    [course, courseId],
  );
  // The material on screen is open and active; once the course is read, tabs of materials no longer in it go.
  const shown = leaving ? kept : showTab(kept, current, currentName);
  const open = names ? keepTabs(shown, names, current) : shown;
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
  const close = (id: number) => {
    const next = closeTab(open, id);
    commit(next);
    if (id !== current) return;
    setLeaving(true);
    window.location.hash = next.active ? `#/materials/${next.active}` : `#/courses/${courseId}`;
  };
  const pick = (m: Pick<Material, 'id' | 'name'>) => {
    setPicking(false);
    if (m.id === current) return;
    commit(showTab(open, m.id, m.name));
    setLeaving(true);
    window.location.hash = `#/materials/${m.id}`;
  };

  // The tab on screen is scrolled into the row, also as the row narrows (the lecture's own buttons come in beside it
  // once it is read, a window is made narrower).
  // biome-ignore lint/correctness/useExhaustiveDependencies: another material on screen is when to scroll again
  useLayoutEffect(() => {
    const row = strip.current;
    if (!row) return;
    const reveal = () => {
      const tab = row.querySelector<HTMLElement>('[aria-current="page"]')?.closest<HTMLElement>('.doc-tab');
      if (!tab) return;
      // The + stays at the row's right end over the tabs, so the room for the tab ends before the + and its gap.
      const add = row.querySelector<HTMLElement>('.doc-tab-add-slot');
      const gap = Number.parseFloat(getComputedStyle(row).columnGap) || 0;
      const room = row.clientWidth - (add ? add.offsetWidth + gap : 0);
      const left = tab.getBoundingClientRect().left - row.getBoundingClientRect().left + row.scrollLeft;
      if (left < row.scrollLeft) row.scrollLeft = left;
      else if (left + tab.offsetWidth > row.scrollLeft + room) {
        row.scrollLeft = left + tab.offsetWidth - room;
      }
    };
    reveal();
    const observer = new ResizeObserver(reveal);
    observer.observe(row);
    return () => observer.disconnect();
  }, [current]);

  // A mouse wheel turned over the row scrolls it sideways.
  const onWheel = (event: WheelEvent<HTMLUListElement>) => {
    const row = event.currentTarget;
    if (event.deltaX !== 0 || event.deltaY === 0 || row.scrollWidth <= row.clientWidth) return;
    row.scrollLeft += event.deltaY;
  };

  const onDragOver = (event: DragEvent, id: number) => {
    if (dragged.current === 0) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'move';
    if (id !== dragged.current) commit(moveTab(open, dragged.current, id));
  };

  const openIds = new Set(open.tabs.map((t) => t.id));
  return (
    <nav className="doc-tabs" aria-label="열린 자료">
      <ul className="doc-tabs-strip" ref={strip} onWheel={onWheel}>
        {open.tabs.map((tab) => {
          const active = tab.id === current;
          const name = tab.name || '불러오는 중…';
          return (
            <li
              key={tab.id}
              className={active ? 'doc-tab doc-tab-active' : 'doc-tab'}
              title={tab.name}
              draggable
              onDragStart={(event) => {
                dragged.current = tab.id;
                event.dataTransfer.effectAllowed = 'move';
                event.dataTransfer.setData(
                  'text/uri-list',
                  new URL(`#/materials/${tab.id}`, window.location.href).href,
                );
              }}
              onDragOver={(event) => onDragOver(event, tab.id)}
              onDrop={(event) => event.preventDefault()}
              onDragEnd={() => {
                dragged.current = 0;
              }}
              // A middle click closes the tab (and does not open the link in a new window, or scroll).
              onMouseDown={(event) => {
                if (event.button === 1) event.preventDefault();
              }}
              onAuxClick={(event) => {
                if (event.button !== 1) return;
                event.preventDefault();
                close(tab.id);
              }}
            >
              <a className="doc-tab-link" href={`#/materials/${tab.id}`} aria-current={active ? 'page' : undefined}>
                <Glyph name="file" size={16} />
                {active ? (
                  <h1 className="lecture-title doc-tab-name">{name}</h1>
                ) : (
                  <span className="doc-tab-name">{name}</span>
                )}
              </a>
              <button
                type="button"
                className="doc-tab-close"
                aria-label={`${tab.name || '자료'} 닫기`}
                title="닫기"
                onClick={() => close(tab.id)}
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
            title="이 과목의 다른 자료 열기"
            onClick={() => setPicking(true)}
          >
            <Glyph name="plus" />
          </button>
        </li>
      </ul>
      {picking && (
        <MaterialPicker
          course={names ? course : null}
          openIds={openIds}
          current={current}
          onPick={pick}
          onClose={() => setPicking(false)}
        />
      )}
    </nav>
  );
}

/** The materials of the course by week, to open as a tab; typing narrows them to those whose name has the words. */
function MaterialPicker({
  course,
  openIds,
  current,
  onPick,
  onClose,
}: {
  course: CourseHomeDetail | null;
  openIds: ReadonlySet<number>;
  current: number;
  onPick: (m: Material) => void;
  onClose: () => void;
}) {
  const [query, setQuery] = useState('');
  const list = useRef<HTMLDivElement>(null);
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const groups = course
    ? materialsByWeek(course)
        .map((g) => ({
          ...g,
          materials: g.materials.filter((m) => words.every((w) => m.name.toLowerCase().includes(w))),
        }))
        .filter((g) => g.materials.length > 0)
    : null;
  const first = groups?.[0]?.materials[0];

  // The list opens at the material on screen.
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
                {g.materials.map((m) => (
                  <li key={m.id}>
                    <button
                      type="button"
                      className="menu-item material-picker-item"
                      aria-current={m.id === current ? 'page' : undefined}
                      onClick={() => onPick(m)}
                    >
                      <Glyph name="file" size={16} />
                      <span className="material-picker-name">{m.name}</span>
                      {openIds.has(m.id) && <span className="badge">{m.id === current ? '보는 중' : '열림'}</span>}
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      )}
    </Dialog>
  );
}
