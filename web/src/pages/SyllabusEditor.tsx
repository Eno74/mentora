import { type FormEvent, useState } from 'react';
import { AutoTextarea } from '../lib/AutoTextarea.tsx';
import { WEEKDAYS } from '../lib/dates.ts';
import type { CourseEvent, EventKind, Grade, Material, Meeting, Syllabus, Week } from '../lib/model.ts';
import { ImportancePicker } from './Importance.tsx';

export const EVENT_KINDS: Record<EventKind, string> = { exam: '시험', quiz: '퀴즈', assignment: '과제', other: '기타' };

/** How the confirm screen sees one extracted event against the course's saved ones. */
export type EventNote = 'new' | 'same' | 'moved' | 'filled';

/** The same matching the server applies (store.matchKey): kind plus title without spaces, punctuation or case. */
export function matchKey(kind: string, title: string): string {
  return `${kind}\u0000${title.replace(/[\s\p{P}]/gu, '').toLowerCase()}`;
}

/** What saving `events` would do to each of them, given the course's `saved` events. */
export function eventNotes(events: CourseEvent[], saved: CourseEvent[]): EventNote[] {
  const used = new Set<number>();
  return events.map((e) => {
    const old = saved.find((s) => !used.has(s.id) && matchKey(s.kind, s.title) === matchKey(e.kind, e.title));
    if (!old) return 'new';
    used.add(old.id);
    if (old.date === '') return 'filled';
    if (e.date === '' || (e.date === old.date && (e.time === '' || e.time === old.time))) return 'same';
    return 'moved';
  });
}

const noteText: Record<EventNote, string> = {
  new: '새 일정',
  same: '저장된 일정과 같음',
  filled: '저장된 일정에 날짜를 채움',
  moved: '저장된 날짜와 다름: 저장하면 변경 제안으로 남고, 승인해야 바뀝니다',
};

// Rows carry a key of the page's own while they are edited, so React tells them apart when one is removed.
type Lists = 'grading' | 'meetings' | 'weeks' | 'events';
type EditorState = Omit<Syllabus, Lists> & { [K in Lists]: (Syllabus[K][number] & { _k: number })[] };

let lastKey = 0;
export function withKey<T>(row: T): T & { _k: number } {
  lastKey += 1;
  return { ...row, _k: lastKey };
}

function keyed(s: Syllabus): EditorState {
  return {
    ...s,
    grading: s.grading.map(withKey),
    meetings: s.meetings.map(withKey),
    weeks: s.weeks.map(withKey),
    events: s.events.map(withKey),
  };
}

function unkeyed(s: EditorState): Syllabus {
  const strip = <T,>({ _k, ...row }: T & { _k: number }) => row;
  return {
    ...s,
    grading: s.grading.map(strip),
    meetings: s.meetings.map(strip),
    weeks: s.weeks.map(strip),
    events: s.events.map(strip),
  };
}

function emptyEvent(): CourseEvent {
  return {
    id: 0,
    course_id: 0,
    kind: 'exam',
    title: '',
    date: '',
    time: '',
    scope_from: 0,
    scope_to: 0,
    scope_text: '',
    minutes: 0,
    place: '',
    format: '',
    weight: 0,
    source_url: '',
    source_title: '',
    source_at: '',
    edited: false,
    created_at: 0,
  };
}

export type KeyedMeeting = Meeting & { _k: number };

/** The rows of a course's weekly class times, with buttons to add and remove one. */
export function MeetingsFields({
  meetings,
  onChange,
}: {
  meetings: KeyedMeeting[];
  onChange: (meetings: KeyedMeeting[]) => void;
}) {
  const setMeeting = (i: number, patch: Partial<Meeting>) =>
    onChange(meetings.map((m, j) => (j === i ? { ...m, ...patch } : m)));
  return (
    <>
      {meetings.map((m, i) => (
        <div className="inline-form edit-row" key={m._k}>
          <label className="field">
            <span>요일</span>
            <select value={m.weekday} onChange={(e) => setMeeting(i, { weekday: Number(e.target.value) })}>
              {WEEKDAYS.map((name, d) => (
                <option key={name} value={d}>
                  {name}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span>시작</span>
            <input type="time" required value={m.start} onChange={(e) => setMeeting(i, { start: e.target.value })} />
          </label>
          <label className="field">
            <span>끝</span>
            <input type="time" required value={m.end} onChange={(e) => setMeeting(i, { end: e.target.value })} />
          </label>
          <label className="field">
            <span>강의실</span>
            <input value={m.place} onChange={(e) => setMeeting(i, { place: e.target.value })} />
          </label>
          <button
            type="button"
            className="button button-quiet"
            onClick={() => onChange(meetings.filter((_, j) => j !== i))}
          >
            빼기
          </button>
        </div>
      ))}
      <button
        type="button"
        className="button"
        onClick={() => onChange([...meetings, withKey({ weekday: 1, start: '09:00', end: '10:15', place: '' })])}
      >
        수업 시간 추가
      </button>
    </>
  );
}

/**
 * The form for a course's information. The confirm screen fills it with what was read from a syllabus, the
 * editor with what is saved; nothing is stored until the student presses the save button.
 */
export function SyllabusEditor({
  initial,
  materials,
  saved,
  saveLabel,
  busy,
  onSave,
}: {
  initial: Syllabus;
  /** The course's materials, to link to weeks; omitted on the confirm screen. */
  materials?: Material[];
  /** The saved events, to tell the student which extracted dates differ. */
  saved?: CourseEvent[];
  saveLabel: string;
  busy: boolean;
  onSave: (syllabus: Syllabus) => void;
}) {
  const [s, setS] = useState<EditorState>(() => keyed(initial));
  const set = (patch: Partial<EditorState>) => setS((current) => ({ ...current, ...patch }));
  const notes = saved ? eventNotes(s.events, saved) : [];

  const setGrade = (i: number, patch: Partial<Grade>) =>
    set({ grading: s.grading.map((g, j) => (j === i ? { ...g, ...patch } : g)) });
  const setWeek = (i: number, patch: Partial<Week>) =>
    set({ weeks: s.weeks.map((w, j) => (j === i ? { ...w, ...patch } : w)) });
  const setEvent = (i: number, patch: Partial<CourseEvent>) =>
    set({ events: s.events.map((e, j) => (j === i ? { ...e, ...patch } : e)) });

  const submit = (event: FormEvent) => {
    event.preventDefault();
    onSave(unkeyed(s));
  };

  return (
    <form onSubmit={submit}>
      <section className="card">
        <h2>과목 정보</h2>
        <label className="field">
          <span>개요</span>
          <AutoTextarea rows={3} value={s.overview} onChange={(e) => set({ overview: e.target.value })} />
        </label>
        <label className="field">
          <span>교재</span>
          <input value={s.textbook} onChange={(e) => set({ textbook: e.target.value })} />
        </label>
        <div className="inline-form">
          <label className="field">
            <span>학수번호</span>
            <input maxLength={40} value={s.code} onChange={(e) => set({ code: e.target.value })} />
          </label>
          <label className="field">
            <span>교수</span>
            <input maxLength={60} value={s.professor} onChange={(e) => set({ professor: e.target.value })} />
          </label>
        </div>
        <ImportancePicker value={s.importance} onChange={(importance) => set({ importance })} />
        <p className="muted">중요도가 높을수록 플래너가 시험 범위 한 단원에 시간을 더 주고 일찍 시작합니다.</p>
        <h3>수업 시간</h3>
        <MeetingsFields meetings={s.meetings} onChange={(meetings) => set({ meetings })} />
      </section>

      <section className="card">
        <h2>성적 비율</h2>
        {s.grading.map((g, i) => (
          <div className="inline-form edit-row" key={g._k}>
            <label className="field">
              <span>항목</span>
              <input required value={g.name} onChange={(e) => setGrade(i, { name: e.target.value })} />
            </label>
            <label className="field">
              <span>비율(%)</span>
              <input
                type="number"
                min={0}
                max={100}
                required
                value={g.weight}
                onChange={(e) => setGrade(i, { weight: Number(e.target.value) })}
              />
            </label>
            <button
              type="button"
              className="button button-quiet"
              onClick={() => set({ grading: s.grading.filter((_, j) => j !== i) })}
            >
              빼기
            </button>
          </div>
        ))}
        <button
          type="button"
          className="button"
          onClick={() => set({ grading: [...s.grading, withKey({ name: '', weight: 0 })] })}
        >
          항목 추가
        </button>
      </section>

      <section className="card">
        <h2>시험·과제 일정</h2>
        {s.events.map((ev, i) => (
          <div className="edit-row" key={ev._k}>
            {notes[i] && <p className={notes[i] === 'moved' ? 'notice' : 'muted'}>{noteText[notes[i]]}</p>}
            <div className="inline-form">
              <label className="field">
                <span>종류</span>
                <select value={ev.kind} onChange={(e) => setEvent(i, { kind: e.target.value as EventKind })}>
                  {Object.entries(EVENT_KINDS).map(([value, label]) => (
                    <option key={value} value={value}>
                      {label}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                <span>이름</span>
                <input required value={ev.title} onChange={(e) => setEvent(i, { title: e.target.value })} />
              </label>
              <label className="field">
                <span>날짜</span>
                <input type="date" value={ev.date} onChange={(e) => setEvent(i, { date: e.target.value })} />
              </label>
              <label className="field">
                <span>시각</span>
                <input type="time" value={ev.time} onChange={(e) => setEvent(i, { time: e.target.value })} />
              </label>
            </div>
            {ev.kind === 'assignment' ? (
              <label className="field">
                <span>예상 작업 시간(분, 비우면 120분)</span>
                <input
                  type="number"
                  min={0}
                  max={6000}
                  value={ev.minutes || ''}
                  onChange={(e) => setEvent(i, { minutes: Number(e.target.value) })}
                />
              </label>
            ) : (
              <div className="inline-form">
                <label className="field">
                  <span>범위 시작 주</span>
                  <input
                    type="number"
                    min={0}
                    max={30}
                    value={ev.scope_from || ''}
                    onChange={(e) => setEvent(i, { scope_from: Number(e.target.value) })}
                  />
                </label>
                <label className="field">
                  <span>범위 끝 주</span>
                  <input
                    type="number"
                    min={0}
                    max={30}
                    value={ev.scope_to || ''}
                    onChange={(e) => setEvent(i, { scope_to: Number(e.target.value) })}
                  />
                </label>
                <label className="field">
                  <span>시험 범위</span>
                  <input value={ev.scope_text} onChange={(e) => setEvent(i, { scope_text: e.target.value })} />
                </label>
              </div>
            )}
            {ev.kind !== 'assignment' && (
              <div className="inline-form">
                <label className="field">
                  <span>장소</span>
                  <input maxLength={100} value={ev.place} onChange={(e) => setEvent(i, { place: e.target.value })} />
                </label>
                <label className="field">
                  <span>방식(오픈북, 계산기 등)</span>
                  <input maxLength={200} value={ev.format} onChange={(e) => setEvent(i, { format: e.target.value })} />
                </label>
                <label className="field">
                  <span>비중(%)</span>
                  <input
                    type="number"
                    min={0}
                    max={100}
                    value={ev.weight || ''}
                    onChange={(e) => setEvent(i, { weight: Number(e.target.value) })}
                  />
                </label>
              </div>
            )}
            <button
              type="button"
              className="button button-quiet"
              onClick={() => set({ events: s.events.filter((_, j) => j !== i) })}
            >
              이 일정 빼기
            </button>
          </div>
        ))}
        <button type="button" className="button" onClick={() => set({ events: [...s.events, withKey(emptyEvent())] })}>
          일정 추가
        </button>
      </section>

      <section className="card">
        <h2>주차 표</h2>
        {s.weeks.map((w, i) => (
          <div className="edit-row" key={w._k}>
            <div className="inline-form">
              <label className="field">
                <span>주</span>
                <input
                  type="number"
                  min={1}
                  max={30}
                  required
                  value={w.week}
                  onChange={(e) => setWeek(i, { week: Number(e.target.value) })}
                />
              </label>
              <label className="field">
                <span>날짜</span>
                <input type="date" value={w.date} onChange={(e) => setWeek(i, { date: e.target.value })} />
              </label>
              <label className="field">
                <span>주제</span>
                <input value={w.topic} onChange={(e) => setWeek(i, { topic: e.target.value })} />
              </label>
            </div>
            <label className="field">
              <span>핵심 질문</span>
              <input value={w.question} onChange={(e) => setWeek(i, { question: e.target.value })} />
            </label>
            {materials && materials.length > 0 && (
              <fieldset className="checks">
                <legend className="muted">연결된 자료</legend>
                {materials.map((m) => (
                  <label className="check" key={m.id}>
                    <input
                      type="checkbox"
                      checked={w.material_ids.includes(m.id)}
                      onChange={(e) =>
                        setWeek(i, {
                          material_ids: e.target.checked
                            ? [...w.material_ids, m.id]
                            : w.material_ids.filter((id) => id !== m.id),
                        })
                      }
                    />
                    <span>{m.name}</span>
                  </label>
                ))}
              </fieldset>
            )}
            <button
              type="button"
              className="button button-quiet"
              onClick={() => set({ weeks: s.weeks.filter((_, j) => j !== i) })}
            >
              이 주 빼기
            </button>
          </div>
        ))}
        <button
          type="button"
          className="button"
          onClick={() =>
            set({
              weeks: [
                ...s.weeks,
                withKey({
                  week: Math.min(30, (s.weeks.at(-1)?.week ?? 0) + 1),
                  date: '',
                  topic: '',
                  question: '',
                  material_ids: [] as number[],
                }),
              ],
            })
          }
        >
          주 추가
        </button>
      </section>

      <div className="actions">
        <button type="submit" className="button button-primary" disabled={busy}>
          {busy ? '저장하는 중…' : saveLabel}
        </button>
      </div>
    </form>
  );
}
