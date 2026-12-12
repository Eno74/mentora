import { useState } from 'react';
import { api } from '../lib/api.ts';
import {
  type BoardItem,
  type BoardSection,
  boardSections,
  currentWeek,
  ITEM_STATUSES,
  ITEM_TYPES,
  type ItemStatus,
  type ItemType,
  itemMatches,
  nextExam,
} from '../lib/courseBoard.ts';
import { clock, dayOf, dDay, shortDay, today, WEEKDAYS } from '../lib/dates.ts';
import { CATEGORY_TEXT, HandPlaced, MaterialMenu, useAfterDelete, usePendingDeletes } from '../lib/MaterialMenu.tsx';
import { basisText, isEstimate, pagesText } from '../lib/weekPages.ts';
import { isActive, problemText } from '../lib/messages.ts';
import {
  type ChatSession,
  type CourseEvent,
  type CourseHomeDetail,
  type DateChange,
  documentType,
  type Job,
  type Meeting,
  type PlanItem,
  paged,
} from '../lib/model.ts';
import { courseTerm, termLabel } from '../lib/semester.ts';
import { Glyph, type GlyphName } from '../lib/shell.tsx';
import type { AddTab } from './AddDialog.tsx';
import { courseTasks, TASK_STATES, type Task, type TaskState } from '../lib/courseTasks.ts';
import { noticeChanged } from '../lib/noticeExams.ts';
import { replanQuietly } from './CourseInfoPages.tsx';
import { NoticeSource } from './NoticeExamsPage.tsx';
import { EVENT_KINDS } from './SyllabusEditor.tsx';

/** "12월 15일 10:30", or '날짜 미정'. */
export function when(date: string, time: string): string {
  if (!date) return '날짜 미정';
  return `${shortDay(date)}${time ? ` ${time}` : ''}`;
}

export function scopeText(e: CourseEvent): string {
  const weeks = e.scope_from > 0 ? `${e.scope_from}–${e.scope_to}주차` : '';
  return [weeks, e.scope_text].filter(Boolean).join(' · ');
}

/** "IT관 301호 · 오픈북 · 비중 30%": where and how an exam is taken, and its part of the grade. */
export function examFacts(e: CourseEvent): string {
  return [e.place, e.format, e.weight > 0 ? `비중 ${e.weight}%` : ''].filter(Boolean).join(' · ');
}

/** The "공지로 바뀜" badge of an event a notice changes, linking to where it is confirmed. */
export function NoticeBadge({ courseId }: { courseId: number }) {
  return (
    <a className="badge badge-extra" href={`#/courses/${courseId}/notices`}>
      공지로 바뀜
    </a>
  );
}

/** The class times in one line, such as "화 10:30–11:45 · 목 10:30–11:45". */
export function meetingsText(meetings: Meeting[]): string {
  return meetings.map((m) => `${WEEKDAYS[m.weekday]} ${m.start}–${m.end}${m.place && ` ${m.place}`}`).join(' · ');
}

/** "중요도 4/5 · 중간 30% · 기말 35%": the course's importance and the grading in one small line. */
export function gradeText(course: CourseHomeDetail): string {
  const grading = course.info.grading.map((g) => `${g.name} ${g.weight}%`);
  return [`중요도 ${course.info.importance}/5`, ...grading].join(' · ');
}

/** "과제 · 신뢰 구간", or the title alone when it already says what it is ("퀴즈 2"). */
export function eventTitle(e: CourseEvent): string {
  return e.title.includes(EVENT_KINDS[e.kind]) ? e.title : `${EVENT_KINDS[e.kind]} · ${e.title}`;
}

function eventGlyph(e: CourseEvent): GlyphName {
  return e.kind === 'exam' || e.kind === 'quiz' ? 'exam' : 'assignment';
}

/**
 * The course at a glance, after a school's online classroom: the semester, name, class times, course number and
 * professor, the nearest exam, and the way back to the lecture page read last.
 */
export function CourseHero({ course }: { course: CourseHomeDetail }) {
  const day = today();
  const exam = nextExam(course, day);
  const changed = noticeChanged(course.notice_exams);
  const grade = gradeText(course);
  const term = courseTerm(course);
  const last = course.last_place;
  const lastMaterial = last && course.material_list.find((m) => m.id === last.material_id);
  const studied = new Set(course.marks.materials);
  // Without a page read yet: the first lecture PDF of the weeks not checked as studied.
  const target =
    lastMaterial ||
    boardSections(course)
      .flatMap((s) => s.items)
      .find(
        (i): i is Extract<BoardItem, { kind: 'material' }> =>
          i.kind === 'material' && paged(i.material) && !studied.has(i.material.id),
      )?.material;
  const resume = lastMaterial && last ? `#/materials/${last.material_id}` : target ? `#/materials/${target.id}` : '';

  return (
    <section className="card course-hero">
      <div className="hero-main">
        <div className="hero-title">
          <p className="hero-meta">
            {[term && termLabel(term), course.info.code, course.info.professor].filter(Boolean).join(' · ')}
          </p>
          <h1>{course.name}</h1>
          {course.info.meetings.length > 0 && <p className="hero-times">{meetingsText(course.info.meetings)}</p>}
        </div>
        {exam && (
          <div className="hero-exam">
            <span className="hero-exam-label">가장 가까운 시험</span>
            <span className="hero-exam-title">{eventTitle(exam)}</span>
            <span className="d-day">{dDay(day, exam.date)}</span>
            {changed.has(exam.id) && <NoticeBadge courseId={course.id} />}
            <span className="muted">
              {when(exam.date, exam.time)}
              {scopeText(exam) && ` · ${scopeText(exam)}`}
              {examFacts(exam) && ` · ${examFacts(exam)}`}
            </span>
          </div>
        )}
      </div>
      <div className="hero-foot">
        <p className="hero-grade">{grade}</p>
        {resume && target && (
          <span className="hero-resume">
            <span className="muted">
              {target.name}
              {lastMaterial && last ? ` · ${last.page}쪽` : ''}
            </span>
            <a className="button button-primary" href={resume}>
              이어서 공부하기
              <Glyph name="arrow" />
            </a>
          </span>
        )}
      </div>
    </section>
  );
}

/** A check at the end of an item's row: studied, or over. */
function Mark({ done, label, onChange }: { done: boolean; label: string; onChange: (done: boolean) => void }) {
  return (
    <button
      type="button"
      className={done ? 'mark mark-done' : 'mark'}
      aria-pressed={done}
      title={label}
      onClick={() => onChange(!done)}
    >
      <Glyph name="check" size={16} />
      <span className="mark-label">{label}</span>
    </button>
  );
}

const STATE_BADGE: Record<Exclude<TaskState, ''>, string> = {
  submitted: 'badge badge-done',
  missing: 'badge badge-failed',
  over: 'badge badge-explain',
  done: 'badge badge-done',
};

/**
 * "과제·시험·프로젝트" under the hero: the course's assignments, exams, quizzes, projects and presentations from the
 * syllabus, the LMS's deadlines and notices or the student's own, nearest first, each with when it is, how far off,
 * its submission as the LMS shows it, the scope and room of an exam, where it comes from and the files that go with
 * it. The ones over or checked off are folded away.
 */
export function CourseTasks({ course, refresh }: { course: CourseHomeDetail; refresh: () => Promise<void> }) {
  const day = today();
  const [error, setError] = useState('');
  const [showPast, setShowPast] = useState(false);
  const tasks = courseTasks(course, day);
  const changed = noticeChanged(course.notice_exams);
  const fresh = course.notice_exams.filter((n) => n.event_id === 0).length;
  const ahead = tasks.filter((t) => !t.past);
  const past = tasks.filter((t) => t.past);
  const mark = async (task: Task, done: boolean) => {
    setError('');
    try {
      await api.markEventDone(task.event.id, done);
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  const row = (t: Task) => {
    const e = t.event;
    const exam = e.kind === 'exam' || e.kind === 'quiz';
    return (
      <li className="item-row" key={e.id}>
        <span className={`item-icon item-icon-${eventGlyph(e)}`}>
          <Glyph name={eventGlyph(e)} />
        </span>
        <span className="item-body">
          <span className="row-title">
            <span className="badge">{t.kind}</span> {e.title}{' '}
            {t.state && <span className={STATE_BADGE[t.state]}>{TASK_STATES[t.state]}</span>}{' '}
            {changed.has(e.id) && <NoticeBadge courseId={course.id} />}
          </span>
          <span className="item-meta">
            {e.date
              ? `${e.kind === 'assignment' ? '마감 ' : ''}${when(e.date, e.time)} · ${dDay(day, e.date)}`
              : '날짜 미정'}
            {exam && scopeText(e) && ` · 범위 ${scopeText(e)}`}
            {exam && examFacts(e) && ` · ${examFacts(e)}`}
          </span>
          {(e.source_title || t.lmsUrl) && (
            <span className="item-meta">
              {e.source_title && <NoticeSource title={e.source_title} url={e.source_url} posted={e.source_at} />}
              {e.source_title && t.lmsUrl && ' · '}
              {t.lmsUrl && (
                <a href={t.lmsUrl} target="_blank" rel="noreferrer">
                  학교 LMS에서 보기
                </a>
              )}
            </span>
          )}
          {t.files.length > 0 && (
            <span className="item-meta week-links">
              {t.files.map((m) => (
                <span key={m.id}>
                  <a href={`#/materials/${m.id}`}>{m.name}</a>
                  <MaterialMenu
                    material={m}
                    courseId={course.id}
                    weeks={course.weeks}
                    week={course.weeks.find((w) => w.material_ids.includes(m.id))?.week ?? 0}
                    events={course.events}
                    onChanged={refresh}
                  />
                </span>
              ))}
            </span>
          )}
        </span>
        <Mark
          done={t.state === 'done' || course.marks.events.includes(e.id)}
          label="끝남"
          onChange={(done) => void mark(t, done)}
        />
      </li>
    );
  };

  return (
    <section className="card course-board course-tasks">
      <div className="title-row">
        <h2>과제·시험·프로젝트</h2>
        <a className="button button-quiet" href={`#/courses/${course.id}/edit`}>
          일정 고치기
        </a>
      </div>
      {error && <p className="error">{error}</p>}
      {fresh > 0 && (
        <p className="notice">
          학교 LMS 공지에 아직 넣지 않은 일정이 {fresh}개 있습니다.{' '}
          <a href={`#/courses/${course.id}/notices`}>확인하고 넣기</a>
        </p>
      )}
      {tasks.length === 0 ? (
        <p className="muted">
          아직 없습니다. 강의계획서를 올리거나 학교 LMS를 연결하면 과제·시험 날짜를 읽어 오고, 일정 고치기에서 직접 넣을
          수도 있습니다.
        </p>
      ) : (
        <>
          {ahead.length > 0 ? (
            <ul className="board-list">{ahead.map(row)}</ul>
          ) : (
            <p className="muted">남은 과제·시험이 없습니다.</p>
          )}
          {past.length > 0 && (
            <button
              type="button"
              className="button button-quiet"
              aria-expanded={showPast}
              onClick={() => setShowPast((open) => !open)}
            >
              지난 것 {past.length}개 {showPast ? '접기' : '보기'}
            </button>
          )}
          {showPast && <ul className="board-list">{past.map(row)}</ul>}
        </>
      )}
    </section>
  );
}

function noteText(note: Job | undefined): string {
  if (!note) return '노트 없음';
  if (isActive(note)) return '노트 만드는 중';
  return note.status === 'done' ? '노트 있음' : '노트 실패';
}

function ItemRow({
  item,
  day,
  course,
  week,
  onMark,
  refresh,
}: {
  item: BoardItem;
  day: string;
  course: CourseHomeDetail;
  /** The week the row is shown in; 0: none. */
  week: number;
  onMark: (item: BoardItem, done: boolean) => void;
  refresh: () => Promise<void>;
}) {
  if (item.kind === 'material') {
    const m = item.material;
    const pages = item.pages;
    const meta = [
      pages
        ? `${pagesText(pages)} / ${m.pages}쪽`
        : paged(m)
          ? `${documentType(m)} ${m.pages}쪽`
          : '텍스트',
      pages && pages.basis !== 'user' ? basisText(pages) : '',
      paged(m) ? noteText(item.note) : '',
      item.transcripts.length > 0 ? `녹취 ${item.transcripts.length}개` : '',
      m.category !== 'lecture' ? CATEGORY_TEXT[m.category] : '',
    ].filter(Boolean);
    return (
      <li className={item.studied ? 'item-row item-done' : 'item-row'}>
        <span className="item-icon">
          <Glyph name="file" />
        </span>
        <span className="item-body">
          {paged(m) ? (
            <a className="row-title" href={pages ? `#/materials/${m.id}/week/${week}` : `#/materials/${m.id}`}>
              {m.name}
            </a>
          ) : (
            <span className="row-title">{m.name}</span>
          )}
          <span className="item-meta">
            {meta.join(' · ')} <HandPlaced material={m} />
            {pages && pages.basis === 'user' && (
              <span className="badge hand-placed" title="이 주차의 쪽 범위를 손으로 정함: 자동 정리가 바꾸지 않습니다">
                손으로 정함
              </span>
            )}
            {pages && isEstimate(pages) && (
              <a className="muted" href={`#/courses/${course.id}/progress`}>
                {' '}
                확인하기
              </a>
            )}
          </span>
        </span>
        <Mark done={item.studied} label="공부함" onChange={(done) => onMark(item, done)} />
        <MaterialMenu
          material={m}
          courseId={course.id}
          weeks={course.weeks}
          week={week}
          events={course.events}
          onChanged={refresh}
        />
      </li>
    );
  }
  if (item.kind === 'summary') {
    const j = item.job;
    return (
      <li className="item-row">
        <span className="item-icon item-icon-note">
          <Glyph name="note" />
        </span>
        <span className="item-body">
          <a className="row-title" href={`#/jobs/${j.id}`}>
            {j.result?.title || '요약 노트'}
          </a>
          <span className="item-meta">요약 노트 · 자료 {j.material_ids.length}개</span>
        </span>
      </li>
    );
  }
  if (item.kind === 'video') {
    return (
      <li className="item-row">
        <span className="item-icon">
          <Glyph name="video" />
        </span>
        <span className="item-body">
          <span className="row-title">{item.video.title}</span>
          <span className="item-meta">온라인 강의 · 학교 LMS에서 보기(출석은 학교 LMS에서만 인정)</span>
        </span>
      </li>
    );
  }
  const e = item.event;
  const due = e.date
    ? `${e.kind === 'assignment' ? '마감 ' : ''}${when(e.date, e.time)} · ${dDay(day, e.date)}`
    : '날짜 미정';
  return (
    <li className={item.done ? 'item-row item-done' : 'item-row'}>
      <span className={`item-icon item-icon-${eventGlyph(e)}`}>
        <Glyph name={eventGlyph(e)} />
      </span>
      <span className="item-body">
        <span className="row-title">{eventTitle(e)}</span>
        <span className="item-meta">{[due, scopeText(e) && `범위 ${scopeText(e)}`].filter(Boolean).join(' · ')}</span>
      </span>
      <Mark done={item.done} label="끝남" onChange={(done) => onMark(item, done)} />
    </li>
  );
}

function weekTitle(s: BoardSection): string {
  return s.week === 0 ? '기타' : `${s.week}주`;
}

function rangeText(s: BoardSection): string {
  if (s.week === 0) return '주차에 넣지 않은 자료·일정';
  return s.from ? `${shortDay(s.from)} – ${shortDay(s.to)}` : '';
}

/** One alert line: an icon, what it is, and a date or an action at the right. */
function Alert({ glyph, children, side }: { glyph: GlyphName; children: React.ReactNode; side?: React.ReactNode }) {
  return (
    <li className="alert-row">
      <span className={`item-icon item-icon-${glyph}`}>
        <Glyph name={glyph} />
      </span>
      <span className="item-body">{children}</span>
      {side && <span className="alert-side">{side}</span>}
    </li>
  );
}

const DAY_MS = 86_400_000;

/**
 * The body of the course's home: the syllabus and the alerts over it, the filter chips, the week bar, and the weeks
 * folded open with their materials, notes and dates.
 */
export function CourseBoard({
  course,
  examMentions,
  refresh,
  onAdd,
}: {
  course: CourseHomeDetail;
  /** How many paragraphs of the course's transcripts are about the exam. */
  examMentions: number;
  refresh: () => Promise<void>;
  onAdd: (tab: AddTab) => void;
}) {
  const day = today();
  const [error, setError] = useState('');
  const [syllabusOpen, setSyllabusOpen] = useState(false);
  const [types, setTypes] = useState<ReadonlySet<ItemType>>(new Set());
  const [statuses, setStatuses] = useState<ReadonlySet<ItemStatus>>(new Set());
  const [folded, setFolded] = useState<ReadonlySet<number>>(new Set());

  const deleting = new Set(usePendingDeletes().map((p) => p.id));
  useAfterDelete(refresh);
  const sections = boardSections(course);
  const filtering = types.size > 0 || statuses.size > 0;
  const shown = sections
    .map((s) => ({ ...s, items: s.items.filter((i) => itemMatches(i, types, statuses)) }))
    .filter((s) => !filtering || s.items.length > 0);
  const thisWeek = currentWeek(sections, day);

  const act = async (work: () => Promise<unknown>) => {
    setError('');
    try {
      await work();
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    }
  };
  const mark = (item: BoardItem, done: boolean) => {
    if (item.kind === 'material') void act(() => api.markStudied(item.material.id, done));
    if (item.kind === 'event') void act(() => api.markEventDone(item.event.id, done));
  };
  const decide = (change: DateChange, accept: boolean) =>
    void act(async () => {
      await (accept ? api.acceptChange(change.id) : api.rejectChange(change.id));
      if (accept) await replanQuietly();
    });
  const toggle = <T,>(set: ReadonlySet<T>, value: T): ReadonlySet<T> => {
    const next = new Set(set);
    if (!next.delete(value)) next.add(value);
    return next;
  };
  const goTo = (week: number) => {
    setFolded((current) => {
      const next = new Set(current);
      next.delete(week);
      return next;
    });
    document.getElementById(`week-${week}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  };

  const info = course.info;
  const hasSyllabus = Boolean(info.overview || info.textbook || info.grading.length || course.weeks.length);
  const syllabusMeta = [
    info.overview && '개요',
    info.textbook && '교재',
    info.grading.length > 0 && '성적 비율',
    course.weeks.length > 0 && `주차 ${course.weeks.length}개`,
  ].filter(Boolean);
  const syllabusJobs = course.jobs.filter(
    (j) => j.kind === 'syllabus' && (isActive(j) || j.status === 'failed' || Date.now() - j.finished_at < 3 * DAY_MS),
  );
  const failedNotes = course.jobs.filter((j) => j.kind === 'lecture_note' && j.status === 'failed');
  const latestNote = new Map<number, Job>();
  for (const j of course.jobs) {
    const material = j.material_ids[0];
    if (j.kind === 'lecture_note' && material !== undefined && !latestNote.has(material)) latestNote.set(material, j);
  }

  return (
    <>
      {error && <p className="error">{error}</p>}
      <section className="card course-board">
        <ul className="board-list">
          <li className="syllabus-row">
            <span className="item-icon item-icon-syllabus">
              <Glyph name="syllabus" />
            </span>
            <span className="item-body">
              <span className="row-title">강의계획서</span>
              <span className="item-meta">
                {hasSyllabus ? syllabusMeta.join(' · ') : '아직 없습니다. 올리면 주차·시험 날짜를 읽어 둡니다.'}
              </span>
            </span>
            {hasSyllabus ? (
              <button
                type="button"
                className="button button-quiet"
                aria-expanded={syllabusOpen}
                onClick={() => setSyllabusOpen((open) => !open)}
              >
                {syllabusOpen ? '닫기' : '열기'}
              </button>
            ) : (
              <button type="button" className="button button-quiet" onClick={() => onAdd('syllabus')}>
                올리기
              </button>
            )}
          </li>
          {syllabusOpen && (
            <li className="syllabus-body">
              {info.overview && <p>{info.overview}</p>}
              <dl className="facts">
                {info.textbook && (
                  <>
                    <dt>교재</dt>
                    <dd>{info.textbook}</dd>
                  </>
                )}
                {info.meetings.length > 0 && (
                  <>
                    <dt>수업</dt>
                    <dd>{meetingsText(info.meetings)}</dd>
                  </>
                )}
                {info.grading.length > 0 && (
                  <>
                    <dt>성적</dt>
                    <dd>{info.grading.map((g) => `${g.name} ${g.weight}%`).join(' · ')}</dd>
                  </>
                )}
              </dl>
              <a className="button button-quiet" href={`#/courses/${course.id}/settings`}>
                설정에서 고치기
              </a>
            </li>
          )}

          {course.changes.map((change) => (
            <Alert
              key={`c${change.id}`}
              glyph="bell"
              side={
                <span className="actions">
                  <button
                    type="button"
                    className="button button-small button-primary"
                    onClick={() => decide(change, true)}
                  >
                    변경 승인
                  </button>
                  <button type="button" className="button button-small" onClick={() => decide(change, false)}>
                    기존 유지
                  </button>
                </span>
              }
            >
              <span className="row-title">일정 변경 제안 · {change.title}</span>
              <span className="item-meta">
                {when(change.old_date, change.old_time)} → {when(change.new_date, change.new_time)} · {change.source}
              </span>
            </Alert>
          ))}
          {course.notice_exams.length > 0 && (
            <Alert
              glyph="bell"
              side={
                <a className="button button-small button-primary" href={`#/courses/${course.id}/notices`}>
                  확인하고 반영
                </a>
              }
            >
              <span className="row-title">
                공지로 바뀐 시험·일정 {course.notice_exams.length}개{' '}
                {course.notice_exams.some((n) => n.estimated) && <span className="badge badge-explain">추정</span>}
              </span>
              <span className="item-meta">
                {course.notice_exams.map((n) => `${n.title} (${n.notice_title})`).join(' · ')}
              </span>
            </Alert>
          )}
          {syllabusJobs.map((j) => (
            <Alert
              key={`s${j.id}`}
              glyph="syllabus"
              side={
                j.status === 'done' ? (
                  <a className="button button-small" href={`#/courses/${course.id}/import/${j.id}`}>
                    확인하고 저장
                  </a>
                ) : j.status === 'failed' ? (
                  <button type="button" className="button button-small" onClick={() => onAdd('syllabus')}>
                    다시 시도
                  </button>
                ) : (
                  <span className="muted">읽는 중…</span>
                )
              }
            >
              <span className="row-title">
                강의계획서 {j.status === 'done' ? '읽기 끝' : j.status === 'failed' ? '읽기 실패' : '읽는 중'}
              </span>
              <span className="item-meta">{j.result?.title || '저장하기 전에 확인 화면에서 고칠 수 있습니다.'}</span>
            </Alert>
          ))}
          {examMentions > 0 && (
            <Alert
              glyph="transcript"
              side={
                <a className="button button-small button-quiet" href={`#/courses/${course.id}/exam`}>
                  시험 대비
                </a>
              }
            >
              <span className="row-title">녹취에서 시험 언급 {examMentions}개</span>
              <span className="item-meta">교수님이 수업 중에 시험 이야기를 한 문단</span>
            </Alert>
          )}
          {failedNotes
            .filter((j) => latestNote.get(j.material_ids[0] ?? 0) === j)
            .map((j) => (
              <Alert
                key={`n${j.id}`}
                glyph="note"
                side={
                  <a className="button button-small" href={`#/materials/${j.material_ids[0]}`}>
                    이어서 만들기
                  </a>
                }
              >
                <span className="row-title">노트를 끝까지 만들지 못함</span>
                <span className="item-meta">{course.material_list.find((m) => m.id === j.material_ids[0])?.name}</span>
              </Alert>
            ))}
        </ul>
      </section>

      <fieldset className="chips">
        <legend className="visually-hidden">보기 거르기</legend>
        {(Object.keys(ITEM_TYPES) as ItemType[]).map((t) => (
          <button
            key={t}
            type="button"
            className="chip"
            aria-pressed={types.has(t)}
            onClick={() => setTypes((set) => toggle(set, t))}
          >
            {ITEM_TYPES[t]}
          </button>
        ))}
        <span className="chips-gap" aria-hidden="true" />
        {(Object.keys(ITEM_STATUSES) as ItemStatus[]).map((s) => (
          <button
            key={s}
            type="button"
            className="chip"
            aria-pressed={statuses.has(s)}
            onClick={() => setStatuses((set) => toggle(set, s))}
          >
            {ITEM_STATUSES[s]}
          </button>
        ))}
        <span className="chips-gap" aria-hidden="true" />
        <a className="chip" href={`#/organize/${course.id}`}>
          자동 정리
        </a>
        <a className="chip" href={`#/courses/${course.id}/progress`}>
          주차별 진도
        </a>
      </fieldset>

      {shown.some((s) => s.items.length > 0) && (
        <nav className="week-bar" aria-label="주차 이동">
          {shown
            .filter((s) => s.items.length > 0)
            .map((s) => (
              <button
                key={s.week}
                type="button"
                className={s.week === thisWeek && s.week !== 0 ? 'week-chip week-chip-now' : 'week-chip'}
                aria-label={s.week === 0 ? '기타로 가기' : `${s.week}주로 가기`}
                aria-current={s.week === thisWeek && s.week !== 0 ? 'date' : undefined}
                onClick={() => goTo(s.week)}
              >
                {s.week === 0 ? '기타' : s.week}
              </button>
            ))}
        </nav>
      )}

      {sections.length === 0 && (
        <p className="notice">
          아직 주차도 자료도 없습니다.{' '}
          <button type="button" className="link-button" onClick={() => onAdd('syllabus')}>
            강의계획서
          </button>
          나{' '}
          <button type="button" className="link-button" onClick={() => onAdd('material')}>
            강의자료
          </button>
          를 올려 보세요.
        </p>
      )}
      {filtering && shown.length === 0 && <p className="muted">고른 조건에 맞는 항목이 없습니다.</p>}

      {shown.map((s) => {
        const open = !folded.has(s.week);
        return (
          <section
            key={s.week}
            id={`week-${s.week}`}
            className={s.week === thisWeek && s.week !== 0 ? 'card week week-now' : 'card week'}
            aria-labelledby={`week-${s.week}-title`}
          >
            <div className="week-head">
              <h2 id={`week-${s.week}-title`}>
                <span className="week-no">{weekTitle(s)}</span>
                {rangeText(s) && <span className="week-range">{rangeText(s)}</span>}
                {s.week === thisWeek && s.week !== 0 && <span className="badge badge-now">이번 주</span>}
              </h2>
              <button
                type="button"
                className="button button-quiet week-fold"
                aria-expanded={open}
                aria-controls={`week-${s.week}-items`}
                onClick={() => setFolded((set) => toggle(set, s.week))}
              >
                <span className="visually-hidden">{open ? '접기' : '펼치기'}</span>
                <Glyph name="chevron" />
              </button>
            </div>
            {(s.topic || s.question) && (
              <p className="week-topic">
                {s.topic}
                {s.question && <span className="muted"> · {s.question}</span>}
              </p>
            )}
            {open && (
              <ul className="week-items" id={`week-${s.week}-items`}>
                {s.items.length === 0 ? (
                  <li className="muted week-empty">이 주에 올린 자료가 없습니다.</li>
                ) : (
                  s.items
                    .filter((item) => item.kind !== 'material' || !deleting.has(item.material.id))
                    .map((item) => (
                      <ItemRow
                        key={item.key}
                        item={item}
                        day={day}
                        course={course}
                        week={s.week}
                        onMark={mark}
                        refresh={refresh}
                      />
                    ))
                )}
              </ul>
            )}
          </section>
        );
      })}
    </>
  );
}

/** A recent thing in the course: a new material, memories waiting to be saved, a conversation. */
export interface RecentEntry {
  key: string;
  glyph: GlyphName;
  title: string;
  href: string;
  at: number;
}

/** The right column: today's plan for this course, and what is new in it. */
export function CourseAside({
  courseId,
  plan,
  recent,
  onToggle,
}: {
  courseId: number;
  /** null while the planner is read. */
  plan: PlanItem[] | null;
  recent: RecentEntry[];
  onToggle: (item: PlanItem) => void;
}) {
  return (
    <>
      <section className="card aside-card">
        <div className="title-row">
          <h2>할 일</h2>
          <a className="button button-small button-quiet" href="#/planner">
            플래너
          </a>
        </div>
        {plan === null ? (
          <p className="muted">불러오는 중…</p>
        ) : plan.length === 0 ? (
          <p className="muted">오늘 이 과목 계획은 없습니다.</p>
        ) : (
          <ul className="list">
            {plan.map((item) => (
              <li className="row" key={item.id}>
                <label className="check">
                  <input type="checkbox" checked={item.done} onChange={() => onToggle(item)} />
                  <span>
                    <span className={item.done ? 'row-title muted' : 'row-title'}>{item.title}</span>
                    <span className="muted">
                      {clock(item.start)}–{clock(item.end)}
                    </span>
                  </span>
                </label>
              </li>
            ))}
          </ul>
        )}
      </section>
      <section className="card aside-card">
        <h2>최근</h2>
        {recent.length === 0 ? (
          <p className="muted">새 소식이 없습니다.</p>
        ) : (
          <ul className="list recent-list">
            {recent.map((r) => (
              <li key={r.key} className="recent-row">
                <span className={`item-icon item-icon-${r.glyph}`}>
                  <Glyph name={r.glyph} />
                </span>
                <a className="row-title" href={r.href}>
                  {r.title}
                </a>
                <span className="muted">{r.at ? shortDay(dayOf(new Date(r.at))) : ''}</span>
              </li>
            ))}
          </ul>
        )}
        <p className="aside-more">
          <a href={`#/courses/${courseId}/memory`}>메모리</a> ·{' '}
          <a href={`#/courses/${courseId}/remarks`}>녹취 모아보기</a>
        </p>
      </section>
    </>
  );
}

/** The newest things of the course for the right column, newest first. */
export function recentEntries(
  course: CourseHomeDetail,
  suggestions: number,
  chats: ChatSession[],
  now: number,
): RecentEntry[] {
  const entries: RecentEntry[] = [
    ...course.material_list
      .filter((m) => now - m.created_at < 14 * DAY_MS)
      .map((m) => ({
        key: `m${m.id}`,
        glyph: 'file' as const,
        title: `새 자료 · ${m.name}`,
        href: paged(m) ? `#/materials/${m.id}` : `#/courses/${course.id}/settings`,
        at: m.created_at,
      })),
    ...chats.map((c) => ({
      key: `c${c.id}`,
      glyph: 'chat' as const,
      title: `대화 · ${c.title || '제목 없는 대화'}`,
      href: `#/materials/${c.material_id}/${c.start_page || 1}`,
      at: c.updated_at,
    })),
  ]
    .sort((a, b) => b.at - a.at)
    .slice(0, 5);
  if (suggestions > 0) {
    entries.unshift({
      key: 'suggestions',
      glyph: 'memory',
      title: `메모리 제안 ${suggestions}개 · 저장할지 골라 주세요`,
      href: `#/courses/${course.id}/memory`,
      at: 0,
    });
  }
  return entries;
}
