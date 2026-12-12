import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import {
  addDays,
  clock,
  dayLabel,
  dDay,
  minutesOf,
  monthStart,
  nowMinutes,
  shortDay,
  today,
  WEEKDAYS,
  weekday,
  weekStart,
} from '../lib/dates.ts';
import { problemText } from '../lib/messages.ts';
import { useImportanceRefresh } from '../lib/ImportanceNotice.tsx';
import type { Block, BlockKind, Planner, PlanItem, PlanProposal } from '../lib/model.ts';
import { noticeChanged } from '../lib/noticeExams.ts';
import { replanQuietly } from './CourseInfoPages.tsx';
import { NoticeBadge } from './CourseHome.tsx';
import { CourseImportancePicker, IMPORTANCE } from './Importance.tsx';
import { EVENT_KINDS } from './SyllabusEditor.tsx';

function usePlanner(from: string, to: string) {
  const [planner, setPlanner] = useState<Planner | null>(null);
  const [error, setError] = useState('');
  const load = useCallback(async () => {
    try {
      setPlanner(await api.planner(from, to, today()));
      setError('');
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [from, to]);
  useEffect(() => {
    void load();
  }, [load]);
  useImportanceRefresh(load);
  return { planner, error, load };
}

function courseName(planner: Planner, id: number): string {
  return planner.courses.find((c) => c.id === id)?.name ?? '';
}

const minutes = (item: PlanItem) => item.end - item.start;

function PlannerNav({ current }: { current: 'today' | 'calendar' | 'time' }) {
  const link = (page: typeof current, href: string, label: string) => (
    <a href={href} aria-current={current === page ? 'page' : undefined}>
      {label}
    </a>
  );
  return (
    <nav className="segmented" aria-label="플래너">
      {link('today', '#/planner', '오늘')}
      {link('calendar', '#/calendar', '캘린더')}
      {link('time', '#/planner/time', '시간·중요도 설정')}
    </nav>
  );
}

/** Today's plan: check off what is done; what a past day left undone waits for a new plan. */
export function PlannerPage() {
  const day = today();
  const { planner, error, load } = usePlanner(day, addDays(day, 6));
  const [actionError, setActionError] = useState('');
  if (!planner) return error ? <p className="error">{error}</p> : <p className="muted">불러오는 중…</p>;

  const todays = planner.items.filter((i) => i.date === day);
  const total = todays.reduce((sum, i) => sum + minutes(i), 0);
  const toggle = async (item: PlanItem) => {
    setActionError('');
    try {
      await api.setDone(item.id, !item.done);
      await load();
    } catch (failure) {
      setActionError(problemText(failure));
    }
  };
  const soon = planner.events.filter((e) => e.kind !== 'other');
  const changed = noticeChanged(planner.notice_exams);

  return (
    <>
      <PlannerNav current="today" />
      <p className="muted">
        {dayLabel(day)} · 총 {total}분
      </p>
      <div className="title-row">
        <h1>오늘 할 일</h1>
        <a className="button" href="/api/planner/calendar.ics" download="mentora.ics">
          .ics 내보내기
        </a>
      </div>
      {(error || actionError) && <p className="error">{error || actionError}</p>}
      {planner.state.built_on === '' && (
        <p className="notice">
          아직 계획이 없습니다. 과목에 시험·과제 날짜를 넣고 <a href="#/planner/time">내 시간</a>을 정한 뒤{' '}
          <a href="#/planner/replan">계획을 짜세요</a>.
        </p>
      )}

      <div className="columns">
        <section className="card columns-main">
          <h2>오늘의 계획</h2>
          {todays.length === 0 ? (
            <p className="muted">오늘 할 일이 없습니다.</p>
          ) : (
            <ul className="list">
              {todays.map((item) => (
                <li className="row" key={item.id}>
                  <label className="check">
                    <input type="checkbox" checked={item.done} onChange={() => toggle(item)} />
                    <span>
                      <span className="row-title">
                        {clock(item.start)} {item.title}
                      </span>
                      <span className="muted">{courseName(planner, item.course_id)}</span>
                    </span>
                  </label>
                  <span className="muted">{minutes(item)}분</span>
                </li>
              ))}
            </ul>
          )}
        </section>

        <div className="columns-aside">
          <section className="card">
            <h2>밀린 활동</h2>
            {planner.state.missed > 0 ? (
              <p>지난 날 끝내지 못한 것이 {planner.state.missed}개 있습니다. 남은 날에 다시 나눠 넣으세요.</p>
            ) : (
              <p className="muted">밀린 것이 없습니다.</p>
            )}
            {planner.state.unplaced.length > 0 && (
              <div className="notice">
                <p>마감 전에 넣을 시간이 없어 계획에 들어가지 못한 것:</p>
                <ul>
                  {planner.state.unplaced.map((u) => (
                    <li key={`${u.event_id}-${u.title}`}>
                      {courseName(planner, u.course_id)} {u.title} ({u.minutes}분, {shortDay(u.due)}까지)
                    </li>
                  ))}
                </ul>
                <p>막힌 시간을 줄이거나 하루 공부 시간을 늘린 뒤 다시 짜 보세요.</p>
              </div>
            )}
            <div className="actions">
              <a className={`button${planner.state.missed > 0 ? ' button-primary' : ''}`} href="#/planner/replan">
                {planner.state.missed > 0 ? '밀린 일 다시 짜기' : '계획 다시 짜기'}
              </a>
              <a className="button" href="#/planner/time">
                시간·중요도 설정
              </a>
            </div>
          </section>

          {planner.notice_exams.length > 0 && (
            <section className="card">
              <h2>공지로 바뀐 시험</h2>
              <p className="muted">학교 LMS 공지에서 읽었습니다. 적용하면 계획을 바로 다시 짭니다.</p>
              <ul className="list">
                {planner.notice_exams.map((n) => (
                  <li className="row" key={n.id}>
                    <span>
                      <span className="badge badge-extra">{n.event_id > 0 ? '공지로 바뀜' : '새 일정'}</span>{' '}
                      <a className="row-title" href={`#/courses/${n.course_id}/notices`}>
                        {courseName(planner, n.course_id)} {n.title}
                      </a>
                    </span>
                    <span className="muted">{n.date ? `${shortDay(n.date)} ${n.time}` : n.notice_title}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}

          <section className="card">
            <h2>다가오는 시험·과제</h2>
            {soon.length === 0 ? (
              <p className="muted">일주일 안에 날짜가 있는 일정이 없습니다.</p>
            ) : (
              <ul className="list">
                {soon.map((e) => (
                  <li className="row" key={e.id}>
                    <span>
                      <span className="badge">{EVENT_KINDS[e.kind]}</span>{' '}
                      <a className="row-title" href={`#/courses/${e.course_id}`}>
                        {courseName(planner, e.course_id)} {e.title}
                      </a>{' '}
                      {changed.has(e.id) && <NoticeBadge courseId={e.course_id} />}
                    </span>
                    <span className="muted">
                      {shortDay(e.date)} {e.time} · {dDay(day, e.date)}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </div>
      </div>
    </>
  );
}

function itemLine(item: PlanItem) {
  return `${shortDay(item.date)} ${clock(item.start)}`;
}

/**
 * The new plan beside the old one: nothing changes until the student applies it. Parts checked off stay
 * done; the rest, missed days included, is spread over the days left around blocked time and classes. Each
 * course's importance can be changed here to see how the new plan shares the time out.
 */
export function ReplanPage() {
  const day = today();
  const [proposal, setProposal] = useState<PlanProposal | null>(null);
  const [current, setCurrent] = useState<Planner | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      const [p, c] = await Promise.all([api.proposePlan(day, nowMinutes()), api.planner(day, addDays(day, 62), day)]);
      setProposal(p);
      setCurrent(c);
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [day]);
  useEffect(() => {
    void load();
  }, [load]);
  useImportanceRefresh(load);

  if (!proposal || !current) return error ? <p className="error">{error}</p> : <p className="muted">불러오는 중…</p>;

  // Compare by task: where each task was in the old plan and where the new one puts it, and for how long.
  const byTask = (items: PlanItem[]) => {
    const m = new Map<string, { first: PlanItem; minutes: number }>();
    for (const i of items) {
      const seen = m.get(i.task);
      if (seen) seen.minutes += minutes(i);
      else m.set(i.task, { first: i, minutes: minutes(i) });
    }
    return m;
  };
  const oldPlan = byTask([...proposal.missed, ...current.items.filter((i) => !i.done)]);
  const newPlan = byTask(proposal.items);
  const moved = [...newPlan.values()].filter((n) => {
    const o = oldPlan.get(n.first.task);
    return !o || o.first.date !== n.first.date || o.first.start !== n.first.start || o.minutes !== n.minutes;
  });
  const missedMinutes = proposal.missed.reduce((sum, i) => sum + minutes(i), 0);
  const short = proposal.courses.some((c) => c.planned < c.wanted);

  const apply = async () => {
    setBusy(true);
    setError('');
    try {
      await api.applyPlan(day, nowMinutes());
      window.location.hash = '#/planner';
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };

  return (
    <>
      <PlannerNav current="today" />
      <p className="muted">
        미완료 {new Set(proposal.missed.map((i) => i.task)).size}개 · 총 {missedMinutes}분
      </p>
      <div className="title-row">
        <h1>{proposal.missed.length > 0 ? '밀린 일 다시 짜기' : '계획 짜기'}</h1>
        <button type="button" className="button button-primary" onClick={apply} disabled={busy}>
          새 계획 적용
        </button>
      </div>
      {error && <p className="error">{error}</p>}
      <div className="compare">
        <section className="card">
          <h2>기존 계획</h2>
          {moved.filter((n) => oldPlan.has(n.first.task)).length === 0 ? (
            <p className="muted">옮겨지는 것이 없습니다.</p>
          ) : (
            <ul className="list">
              {moved
                .filter((n) => oldPlan.has(n.first.task))
                .map((n) => {
                  const o = oldPlan.get(n.first.task) as { first: PlanItem; minutes: number };
                  return (
                    <li className="row" key={n.first.task}>
                      <span className="muted">{itemLine(o.first)}</span>
                      <span className="row-title grow">
                        {courseName(current, o.first.course_id)} {o.first.title}
                      </span>
                      <span className="muted">
                        {o.minutes}분{o.first.date < day ? ' · 밀림' : ''}
                      </span>
                    </li>
                  );
                })}
            </ul>
          )}
        </section>
        <section className="card">
          <h2>새 계획</h2>
          {moved.length === 0 ? (
            <p className="muted">바뀌는 것이 없습니다.</p>
          ) : (
            <ul className="list">
              {moved.map((n) => (
                <li className="row" key={n.first.task}>
                  <span className="muted">{itemLine(n.first)}</span>
                  <span className="row-title grow">
                    {courseName(current, n.first.course_id)} {n.first.title}
                  </span>
                  <span className="muted">{n.minutes}분</span>
                </li>
              ))}
            </ul>
          )}
          <p className="muted">막힌 시간과 수업 시간을 제외했습니다. 체크한 것은 그대로 둡니다.</p>
        </section>
      </div>
      {proposal.courses.length > 0 && (
        <section className="card">
          <h2>과목별 중요도와 시간</h2>
          <p className="muted">
            중요도를 바꾸면 계획을 바로 다시 짜고, 알림에서 한 번 되돌릴 수 있습니다.
            {short && ' 시간이 모자라 단원 시간을 줄였습니다: 중요도가 낮은 과목일수록 더 많이 줄입니다.'}
          </p>
          <table className="share-table">
            <thead>
              <tr>
                <th scope="col">과목</th>
                <th scope="col">중요도</th>
                <th scope="col">기존 계획</th>
                <th scope="col">새 계획</th>
              </tr>
            </thead>
            <tbody>
              {proposal.courses.map((c) => (
                <tr key={c.course_id}>
                  <th scope="row">{courseName(current, c.course_id)}</th>
                  <td>
                    <CourseImportancePicker
                      legend={`${courseName(current, c.course_id)} 중요도`}
                      courseId={c.course_id}
                      saved={c.importance}
                    />
                  </td>
                  <td>{c.saved}분</td>
                  <td>
                    {c.planned}분{c.planned < c.wanted && <span className="muted"> (필요 {c.wanted}분에서 줄임)</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
      {proposal.unplaced.length > 0 && (
        <div className="notice">
          <p>마감 전에 넣을 시간이 없는 것:</p>
          <ul>
            {proposal.unplaced.map((u) => (
              <li key={`${u.event_id}-${u.title}`}>
                {courseName(current, u.course_id)} {u.title} ({u.minutes}분, {shortDay(u.due)}까지)
              </li>
            ))}
          </ul>
        </div>
      )}
    </>
  );
}

/** A week or a month of exams, assignments and the plan; a day's details beside it. */
export function CalendarPage() {
  const [mode, setMode] = useState<'week' | 'month'>('week');
  const [anchor, setAnchor] = useState(today());
  const [selected, setSelected] = useState(today());
  const from = mode === 'week' ? weekStart(anchor) : weekStart(monthStart(anchor));
  const count = mode === 'week' ? 7 : 42;
  const days = Array.from({ length: count }, (_, i) => addDays(from, i));
  const last = addDays(from, count - 1);
  const { planner, error } = usePlanner(from, last);

  const move = (step: number) => {
    if (mode === 'week') setAnchor(addDays(anchor, 7 * step));
    else {
      const [y = 1970, m = 1] = anchor.split('-').map(Number);
      const d = new Date(y, m - 1 + step, 1);
      setAnchor(`${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-01`);
    }
  };

  const changed = noticeChanged(planner?.notice_exams ?? []);
  const entries = (day: string) => {
    if (!planner) return [];
    const events = planner.events
      .filter((e) => e.date === day)
      .map((e) => ({
        key: `e${e.id}`,
        time: e.time,
        text: `${EVENT_KINDS[e.kind]} · ${courseName(planner, e.course_id)} ${e.title}${changed.has(e.id) ? ' (공지로 바뀜)' : ''}`,
        minutes: 0,
        strong: true,
      }));
    const classes = planner.courses.flatMap((c) =>
      c.meetings
        .filter((m) => m.weekday === weekday(day))
        .map((m) => ({
          key: `c${c.id}${m.start}`,
          time: m.start,
          text: `수업 · ${c.name}`,
          minutes: 0,
          strong: false,
        })),
    );
    const items = planner.items
      .filter((i) => i.date === day)
      .map((i) => ({
        key: `p${i.id}`,
        time: clock(i.start),
        text: `${i.done ? '✓ ' : ''}${courseName(planner, i.course_id)} ${i.title}`,
        minutes: minutes(i),
        strong: false,
      }));
    return [...events, ...classes, ...items].sort((a, b) => (a.time || '00:00').localeCompare(b.time || '00:00'));
  };

  return (
    <>
      <PlannerNav current="calendar" />
      <p className="muted">
        {shortDay(from)} – {shortDay(last)}
      </p>
      <div className="title-row">
        <h1>{mode === 'week' ? '주간 캘린더' : `${Number(anchor.slice(5, 7))}월 캘린더`}</h1>
        <div className="actions">
          <button type="button" className="button" onClick={() => move(-1)}>
            이전
          </button>
          <button type="button" className="button" onClick={() => move(1)}>
            다음
          </button>
          <button
            type="button"
            className="button button-primary"
            onClick={() => setMode(mode === 'week' ? 'month' : 'week')}
          >
            {mode === 'week' ? '월 보기' : '주 보기'}
          </button>
          <a className="button" href="/api/planner/calendar.ics" download="mentora.ics">
            .ics 내보내기
          </a>
        </div>
      </div>
      {error && <p className="error">{error}</p>}
      <div className="columns">
        <section className="card columns-main">
          <div className={mode === 'week' ? 'cal-grid cal-week' : 'cal-grid'}>
            {['월', '화', '수', '목', '금', '토', '일'].map((name) => (
              <span className="cal-head" key={name}>
                {name}
              </span>
            ))}
            {days.map((day) => {
              const list = entries(day);
              const outside = mode === 'month' && day.slice(0, 7) !== anchor.slice(0, 7);
              return (
                <button
                  type="button"
                  key={day}
                  className={`cal-day${day === selected ? ' cal-selected' : ''}${outside ? ' muted' : ''}`}
                  aria-pressed={day === selected}
                  onClick={() => setSelected(day)}
                >
                  <span className={day === today() ? 'cal-today' : ''}>{Number(day.slice(8))}</span>
                  {list.slice(0, mode === 'week' ? 6 : 3).map((e) => (
                    <span key={e.key} className={`cal-entry${e.strong ? ' row-title' : ''}`}>
                      {e.text}
                    </span>
                  ))}
                  {list.length > (mode === 'week' ? 6 : 3) && (
                    <span className="muted">+{list.length - (mode === 'week' ? 6 : 3)}</span>
                  )}
                </button>
              );
            })}
          </div>
        </section>
        <section className="card columns-aside">
          <h2>{dayLabel(selected)} 일정</h2>
          {entries(selected).length === 0 ? (
            <p className="muted">일정이 없습니다.</p>
          ) : (
            <ul className="list">
              {entries(selected).map((e) => (
                <li className="row" key={e.key}>
                  <span className="muted">{e.time || '하루 종일'}</span>
                  <span className="grow">{e.text}</span>
                  <span className="muted">{e.minutes ? `${e.minutes}분` : ''}</span>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>
    </>
  );
}

const BLOCK_KINDS: Record<BlockKind, string> = { sleep: '수면', work: '알바', other: '기타' };
// Shown Monday first; the bit of a weekday is 1 << (0 Sunday ... 6 Saturday).
const WEEK_ORDER = [1, 2, 3, 4, 5, 6, 0];

/** The student's time: the study day, blocked times (sleep, work, …) and each course's importance. */
export function TimePage() {
  const day = today();
  const { planner, error: loadError, load } = usePlanner(day, day);
  const [start, setStart] = useState('');
  const [end, setEnd] = useState('');
  const [dailyMax, setDailyMax] = useState(0);
  const [blocks, setBlocks] = useState<Block[]>([]);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!planner) return;
    setStart(clock(planner.settings.day_start));
    setEnd(clock(planner.settings.day_end));
    setDailyMax(planner.settings.daily_max);
    setBlocks(planner.blocks);
  }, [planner]);

  if (!planner) return loadError ? <p className="error">{loadError}</p> : <p className="muted">불러오는 중…</p>;

  const setBlock = (i: number, patch: Partial<Block>) =>
    setBlocks(blocks.map((b, j) => (j === i ? { ...b, ...patch } : b)));

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    setSaved(false);
    try {
      await api.saveTime(
        { day_start: minutesOf(start) ?? 0, day_end: minutesOf(end) ?? 0, daily_max: dailyMax },
        blocks,
      );
      await replanQuietly();
      await load();
      setSaved(true);
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PlannerNav current="time" />
      <p className="muted">플래너 설정</p>
      <h1>시간·중요도 설정</h1>
      {error && <p className="error">{error}</p>}
      <form onSubmit={save}>
        <section className="card">
          <h2>공부하는 시간</h2>
          <div className="inline-form">
            <label className="field">
              <span>하루 시작</span>
              <input type="time" required value={start} onChange={(e) => setStart(e.target.value)} />
            </label>
            <label className="field">
              <span>하루 끝</span>
              <input type="time" required value={end} onChange={(e) => setEnd(e.target.value)} />
            </label>
            <label className="field">
              <span>하루 최대 공부(분)</span>
              <input
                type="number"
                min={30}
                max={960}
                required
                value={dailyMax}
                onChange={(e) => setDailyMax(Number(e.target.value))}
              />
            </label>
          </div>
          <p className="muted">
            수업 시간은 과목 정보의 수업 시간에서 가져와 비워 둡니다. 그 사이 공강에 공부를 넣습니다.
          </p>
        </section>

        <section className="card">
          <h2>막힌 시간</h2>
          {blocks.map((b, i) => (
            <div className="edit-row" key={b.id || `n${i}`}>
              <div className="inline-form">
                <label className="field">
                  <span>이름</span>
                  <input value={b.label} onChange={(e) => setBlock(i, { label: e.target.value })} />
                </label>
                <label className="field">
                  <span>종류</span>
                  <select value={b.kind} onChange={(e) => setBlock(i, { kind: e.target.value as BlockKind })}>
                    {Object.entries(BLOCK_KINDS).map(([value, label]) => (
                      <option key={value} value={value}>
                        {label}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>시작</span>
                  <input
                    type="time"
                    required
                    value={clock(b.start)}
                    onChange={(e) => setBlock(i, { start: minutesOf(e.target.value) ?? b.start })}
                  />
                </label>
                <label className="field">
                  <span>끝(시작보다 이르면 다음 날)</span>
                  <input
                    type="time"
                    required
                    value={clock(b.end % (24 * 60))}
                    onChange={(e) => setBlock(i, { end: minutesOf(e.target.value) || 24 * 60 })}
                  />
                </label>
              </div>
              <fieldset className="checks">
                <legend className="muted">반복 요일</legend>
                {WEEK_ORDER.map((d) => (
                  <label className="check" key={d}>
                    <input
                      type="checkbox"
                      checked={(b.days & (1 << d)) !== 0}
                      onChange={(e) => setBlock(i, { days: e.target.checked ? b.days | (1 << d) : b.days & ~(1 << d) })}
                    />
                    <span>{WEEKDAYS[d]}</span>
                  </label>
                ))}
              </fieldset>
              <button
                type="button"
                className="button button-quiet"
                onClick={() => setBlocks(blocks.filter((_, j) => j !== i))}
              >
                빼기
              </button>
            </div>
          ))}
          <button
            type="button"
            className="button"
            onClick={() =>
              setBlocks([...blocks, { id: 0, label: '', kind: 'work', days: 0b0111110, start: 18 * 60, end: 22 * 60 }])
            }
          >
            시간대 추가
          </button>
        </section>
        <div className="actions">
          <button type="submit" className="button button-primary" disabled={busy}>
            {busy ? '저장하는 중…' : '설정 저장'}
          </button>
          {saved && <span className="muted">저장했습니다.</span>}
        </div>
      </form>

      <section className="card">
        <h2>과목별 중요도</h2>
        <p className="muted">
          중요도(1~5)가 높을수록 시험 범위 한 단원에 시간을 더 주고 일찍 시작합니다: 1은 단원당 {IMPORTANCE[1].unit}분을
          시험 {IMPORTANCE[1].days}일 전부터, 3은 {IMPORTANCE[3].unit}분을 {IMPORTANCE[3].days}일 전부터, 5는{' '}
          {IMPORTANCE[5].unit}분을 {IMPORTANCE[5].days}일 전부터. 시간이 모자라면 중요도가 낮은 과목일수록 더 많이
          줄입니다. 계획이 있으면 중요도를 바꿀 때 바로 다시 짜고, 알림에서 한 번 되돌릴 수 있습니다.
        </p>
        {planner.courses.length === 0 ? (
          <p className="muted">과목이 없습니다.</p>
        ) : (
          <ul className="list">
            {planner.courses.map((c) => (
              <li className="row" key={c.id}>
                <CourseImportancePicker legend={c.name} courseId={c.id} saved={c.importance} />
              </li>
            ))}
          </ul>
        )}
      </section>
    </>
  );
}
