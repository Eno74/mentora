// The ⋯ menu of a material row: rename it, move it to another course or week, say what it is, or delete it (with
// what goes with it counted first, and a few seconds to undo).
import { type FormEvent, useEffect, useState, useSyncExternalStore } from 'react';
import { api } from './api.ts';
import { problemText } from './messages.ts';
import type {
  Course,
  CourseEvent,
  Material,
  MaterialCategory,
  MaterialDependents,
  MaterialEdit,
  Week,
} from './model.ts';
import { PendingDeletes, type PendingDelete } from './pendingDeletes.ts';
import { Dialog } from './popup.tsx';

export const CATEGORY_TEXT: Record<MaterialCategory, string> = {
  lecture: '강의자료',
  transcript: '녹취',
  syllabus: '강의계획서',
  other: '기타',
};

/** Refreshes of the pages showing materials, run when a delayed delete lands or fails. */
const afterDelete = new Set<() => void>();
let deleteFailure = '';

/** The deletes of the page waiting out their undo time. */
export const pendingDeletes = new PendingDeletes(
  (id) => api.deleteMaterial(id),
  (_id, failure) => {
    deleteFailure = failure ? problemText(failure) : '';
    for (const refresh of afterDelete) refresh();
  },
);

if (typeof window !== 'undefined') window.addEventListener('pagehide', () => pendingDeletes.flush());

export function usePendingDeletes(): readonly PendingDelete[] {
  return useSyncExternalStore(pendingDeletes.subscribe, pendingDeletes.snapshot);
}

/** Has refresh run once a delayed delete reaches the server. */
export function useAfterDelete(refresh: () => void): void {
  useEffect(() => {
    afterDelete.add(refresh);
    return () => void afterDelete.delete(refresh);
  }, [refresh]);
}

/** "삭제함 · 되돌리기" for each delete still waiting, at the bottom of the window. */
export function UndoDeletes() {
  const pending = usePendingDeletes();
  if (pending.length === 0) return null;
  return (
    <div className="undo-toasts" role="status">
      {pending.map((p) => (
        <div key={p.id} className="undo-toast">
          <span>"{p.name}" 삭제함</span>
          <button type="button" className="button button-quiet" onClick={() => pendingDeletes.undo(p.id)}>
            되돌리기
          </button>
        </div>
      ))}
      {deleteFailure && <p className="error">{deleteFailure}</p>}
    </div>
  );
}

/** "손으로 정함" beside a material the student placed by hand. */
export function HandPlaced({ material }: { material: Material }) {
  if (material.course_by !== 'user' && material.week_by !== 'user') return null;
  const what =
    material.course_by === 'user' && material.week_by === 'user'
      ? '과목·주차'
      : material.course_by === 'user'
        ? '과목'
        : '주차';
  return (
    <span className="badge hand-placed" title={`${what}을 손으로 정함: 자동 정리가 바꾸지 않습니다`}>
      손으로 정함
    </span>
  );
}

type Panel = 'menu' | 'name' | 'course' | 'week' | 'category' | 'delete';

/**
 * The ⋯ button and what it opens: a short menu, then the one form picked. A dialog: Escape closes it and focus comes
 * back to the button; on a narrow screen it is a sheet at the bottom.
 */
export function MaterialMenu({
  material,
  courseId,
  weeks,
  week,
  events,
  onChanged,
}: {
  material: Material;
  courseId: number;
  /** The weeks of the material's course. */
  weeks: Week[];
  /** The week the material is in now; 0: none. */
  week: number;
  /** The assignments, exams and projects of the material's course, which it may go with ('과제·시험'). */
  events: CourseEvent[];
  onChanged: () => Promise<void>;
}) {
  const [panel, setPanel] = useState<Panel | null>(null);
  const [name, setName] = useState(material.name);
  const [courses, setCourses] = useState<Course[]>([]);
  const [target, setTarget] = useState(courseId);
  const [chosenWeek, setChosenWeek] = useState(week);
  const [category, setCategory] = useState(material.category);
  // The event it goes with when its kind is '과제·시험'; 0: another kind.
  const attached = events.some((e) => e.id === material.event_id) ? material.event_id : 0;
  const [taskEvent, setTaskEvent] = useState(attached);
  const [dependents, setDependents] = useState<MaterialDependents | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (panel === null) return;
    if (panel === 'course' && courses.length === 0) api.courses().then(setCourses, (f) => setError(problemText(f)));
    if (panel === 'delete' && dependents === null)
      api.materialDependents(material.id).then(setDependents, (f) => setError(problemText(f)));
  }, [panel, courses.length, dependents, material.id]);

  const open = () => {
    setName(material.name);
    setTarget(courseId);
    setChosenWeek(week);
    setCategory(material.category);
    setTaskEvent(attached);
    setDependents(null);
    setError('');
    setPanel('menu');
  };
  const close = () => setPanel(null);
  // A form changed and not saved yet.
  const dirty =
    (panel === 'name' && name !== material.name) ||
    (panel === 'course' && target !== courseId) ||
    (panel === 'week' && chosenWeek !== week) ||
    (panel === 'category' && (category !== material.category || taskEvent !== attached));

  const save = async (event: FormEvent) => {
    event.preventDefault();
    const edit: MaterialEdit =
      panel === 'name'
        ? { name }
        : panel === 'course'
          ? { course_id: target }
          : panel === 'week'
            ? { week: chosenWeek }
            : taskEvent > 0
              ? { event_id: taskEvent }
              : // Another kind: it no longer goes with the event it went with.
                { category, ...(attached > 0 ? { event_id: 0 } : {}) };
    setBusy(true);
    setError('');
    try {
      await api.editMaterial(material.id, edit);
      close();
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  const remove = () => {
    pendingDeletes.schedule(material.id, material.name);
    close();
  };

  const items: [Panel, string][] = [
    ['name', '이름 바꾸기'],
    ['course', '과목 옮기기'],
    ['week', '주차 바꾸기'],
    ['category', '종류 바꾸기'],
    ['delete', '삭제'],
  ];
  const gone = dependents
    ? [
        dependents.notes && `강의 노트 ${dependents.notes}개`,
        dependents.transcripts && `녹취 짝 ${dependents.transcripts}개`,
        dependents.chats && `AI 대화 ${dependents.chats}개`,
      ].filter(Boolean)
    : [];

  return (
    <>
      <button
        type="button"
        className="button button-quiet item-menu"
        aria-label={`${material.name} 메뉴`}
        aria-haspopup="dialog"
        onClick={open}
      >
        ⋯
      </button>
      {panel !== null && (
        <Dialog title={material.name} className="material-menu" dirty={dirty} onClose={close}>
          {panel === 'menu' && (
            <ul className="material-menu-items">
              {items.map(([p, label]) => (
                <li key={p}>
                  <button
                    type="button"
                    className={p === 'delete' ? 'menu-item menu-item-danger' : 'menu-item'}
                    // The first item takes the focus when the menu opens, so it works from the keyboard.

                    onClick={() => setPanel(p)}
                  >
                    {label}
                  </button>
                </li>
              ))}
            </ul>
          )}
          {panel !== 'menu' && panel !== 'delete' && (
            <form className="material-menu-form" onSubmit={save}>
              {panel === 'name' && (
                <label className="field">
                  <span>이름</span>
                  <input required maxLength={200} value={name} onChange={(e) => setName(e.target.value)} />
                </label>
              )}
              {panel === 'course' && (
                <label className="field">
                  <span>과목</span>
                  <select value={target} onChange={(e) => setTarget(Number(e.target.value))}>
                    {courses.length === 0 && <option value={courseId}>불러오는 중…</option>}
                    {courses.map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.name}
                      </option>
                    ))}
                  </select>
                  <span className="muted">다른 과목으로 옮기면 주차는 비워집니다.</span>
                </label>
              )}
              {panel === 'week' && (
                <label className="field">
                  <span>주차</span>
                  <select value={chosenWeek} onChange={(e) => setChosenWeek(Number(e.target.value))}>
                    <option value={0}>없음</option>
                    {weeks.map((w) => (
                      <option key={w.week} value={w.week}>
                        {w.week}주차{w.topic ? ` · ${w.topic}` : ''}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {panel === 'category' && (
                <label className="field">
                  <span>종류</span>
                  <select
                    value={taskEvent > 0 ? 'task' : category}
                    onChange={(e) => {
                      if (e.target.value === 'task') {
                        setTaskEvent(attached || (events[0]?.id ?? 0));
                        return;
                      }
                      setTaskEvent(0);
                      setCategory(e.target.value as MaterialCategory);
                    }}
                  >
                    {(Object.keys(CATEGORY_TEXT) as MaterialCategory[]).map((c) => (
                      <option key={c} value={c}>
                        {CATEGORY_TEXT[c]}
                      </option>
                    ))}
                    <option value="task" disabled={events.length === 0}>
                      과제·시험{events.length === 0 ? ' (과목에 일정이 없음)' : ''}
                    </option>
                  </select>
                </label>
              )}
              {panel === 'category' && taskEvent > 0 && (
                <label className="field">
                  <span>어느 과제·시험</span>
                  <select value={taskEvent} onChange={(e) => setTaskEvent(Number(e.target.value))}>
                    {events.map((ev) => (
                      <option key={ev.id} value={ev.id}>
                        {ev.title}
                        {ev.date ? ` · ${ev.date}` : ''}
                      </option>
                    ))}
                  </select>
                  <span className="muted">과목 홈 맨 위 과제·시험·프로젝트 칸에 붙고, 주차 목록에서는 빠집니다.</span>
                </label>
              )}
              {(panel === 'course' || panel === 'week') && (
                <p className="muted">손으로 정한 것은 자동 정리가 바꾸지 않습니다.</p>
              )}
              <div className="actions">
                <button type="submit" className="button button-primary" disabled={busy}>
                  저장
                </button>
                <button type="button" className="button button-quiet" onClick={() => setPanel('menu')}>
                  뒤로
                </button>
              </div>
            </form>
          )}
          {panel === 'delete' && (
            <div className="material-menu-form">
              {dependents === null ? (
                <p className="muted">같이 지워지는 것을 세는 중…</p>
              ) : (
                <p>
                  이 자료를 지웁니다.{' '}
                  {gone.length > 0 ? `같이 지워지는 것: ${gone.join(', ')}.` : '같이 지워지는 것은 없습니다.'} 지운 뒤
                  몇 초 동안 되돌릴 수 있습니다.
                </p>
              )}
              <div className="actions">
                <button type="button" className="button button-danger" disabled={dependents === null} onClick={remove}>
                  삭제
                </button>
                <button type="button" className="button button-quiet" onClick={() => setPanel('menu')}>
                  뒤로
                </button>
              </div>
            </div>
          )}
          {error && <p className="error">{error}</p>}
        </Dialog>
      )}
    </>
  );
}
