import { type FormEvent, useRef, useState } from 'react';
import { api } from '../lib/api.ts';
import { dDay, shortDay, today, WEEKDAYS } from '../lib/dates.ts';
import { dateTime, failureText, isActive, modelText, problemText, statusText } from '../lib/messages.ts';
import type { CourseEvent, CourseHomeDetail, DateChange, Goal, Job, Meeting, StoredKey } from '../lib/model.ts';
import { replanQuietly } from './CourseInfoPages.tsx';
import { EVENT_KINDS } from './SyllabusEditor.tsx';

export const GOALS: Record<Goal, string> = { '': '정하지 않음', a_plus: 'A+', pass: '패스' };

function when(date: string, time: string): string {
  if (!date) return '날짜 미정';
  return `${shortDay(date)}${time ? ` ${time}` : ''}`;
}

function scopeText(e: CourseEvent): string {
  const weeks = e.scope_from > 0 ? `${e.scope_from}–${e.scope_to}주차` : '';
  return [weeks, e.scope_text].filter(Boolean).join(' · ');
}

/** The class times in one line, such as "화 10:30–11:45 · 목 10:30–11:45". */
export function meetingsText(meetings: Meeting[]): string {
  return meetings.map((m) => `${WEEKDAYS[m.weekday]} ${m.start}–${m.end}${m.place && ` ${m.place}`}`).join(' · ');
}

/**
 * The course at a glance (after the owner's "<과목> MOC" note), beside the rest of its home: overview and grading,
 * the next exam with its scope, and the exam and assignment dates.
 */
export function CourseSummary({ course, refresh }: { course: CourseHomeDetail; refresh: () => Promise<void> }) {
  const [error, setError] = useState('');
  const day = today();
  const nextExam = course.events.find((e) => (e.kind === 'exam' || e.kind === 'quiz') && e.date >= day);

  const setGoal = async (goal: Goal) => {
    try {
      await api.setGoal(course.id, goal);
      await replanQuietly();
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <>
      {error && <p className="error">{error}</p>}
      {nextExam && (
        <section className="card notice exam-card">
          <h2>
            {nextExam.title} <span className="d-day">{dDay(day, nextExam.date)}</span>
          </h2>
          <p>{when(nextExam.date, nextExam.time)}</p>
          {scopeText(nextExam) && <p>시험 범위: {scopeText(nextExam)}</p>}
        </section>
      )}

      <section className="card">
        <div className="title-row">
          <h2>과목 개요</h2>
          <a className="button button-quiet" href={`#/courses/${course.id}/edit`}>
            과목 정보 고치기
          </a>
        </div>
        {(course.info.code || course.info.professor) && (
          <p className="muted">{[course.info.code, course.info.professor].filter(Boolean).join(' · ')}</p>
        )}
        {course.info.meetings.length > 0 && <p className="muted">{meetingsText(course.info.meetings)}</p>}
        <p>{course.info.overview || <span className="muted">아직 개요가 없습니다.</span>}</p>
        {course.info.textbook && <p className="muted">교재: {course.info.textbook}</p>}
        <h3>성적 비율</h3>
        <p>
          {course.info.grading.length === 0 ? (
            <span className="muted">없음</span>
          ) : (
            course.info.grading.map((g) => `${g.name} ${g.weight}%`).join('  ')
          )}
        </p>
        <label className="field">
          <span>목표</span>
          <select value={course.info.goal} onChange={(e) => void setGoal(e.target.value as Goal)}>
            {Object.entries(GOALS).map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
        </label>
      </section>

      <section className="card">
        <h2>시험·과제 일정</h2>
        {course.events.length === 0 ? (
          <p className="muted">일정이 없습니다.</p>
        ) : (
          <ul className="list">
            {course.events.map((e) => (
              <li className="row" key={e.id}>
                <span>
                  <span className="badge">{EVENT_KINDS[e.kind]}</span> <span className="row-title">{e.title}</span>
                  {scopeText(e) && <span className="muted">범위: {scopeText(e)}</span>}
                </span>
                <span className="muted">
                  {when(e.date, e.time)}
                  {e.date && ` · ${dDay(day, e.date)}`}
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </>
  );
}

/**
 * The rest of the course's home: date changes waiting for approval, the week table with its materials and notes,
 * and the syllabus import.
 */
export function CourseHome({
  course,
  keys,
  providerLabel,
  refresh,
}: {
  course: CourseHomeDetail;
  keys: StoredKey[];
  providerLabel: (name: string) => string;
  refresh: () => Promise<void>;
}) {
  const [error, setError] = useState('');
  const materialName = new Map(course.material_list.map((m) => [m.id, m.name]));
  const notesOf = (ids: number[]) =>
    course.jobs.filter(
      (j) => j.kind === 'summary' && j.status === 'done' && j.material_ids.some((id) => ids.includes(id)),
    );

  const decide = async (change: DateChange, accept: boolean) => {
    setError('');
    try {
      await (accept ? api.acceptChange(change.id) : api.rejectChange(change.id));
      if (accept) await replanQuietly();
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <>
      {error && <p className="error">{error}</p>}
      {course.changes.map((change) => (
        <section className="card" key={change.id}>
          <h2>일정 변경 제안</h2>
          <p className="muted">{change.source}</p>
          <div className="compare">
            <div>
              <h3>기존 일정</h3>
              <p>{change.title}</p>
              <p>{when(change.old_date, change.old_time)}</p>
            </div>
            <div>
              <h3>변경 제안</h3>
              <p>{change.title}</p>
              <p>{when(change.new_date, change.new_time)}</p>
            </div>
          </div>
          <p className="muted">승인하면 플래너가 시험까지 남은 시간을 다시 배치합니다.</p>
          <div className="actions">
            <button type="button" className="button button-primary" onClick={() => decide(change, true)}>
              변경 승인
            </button>
            <button type="button" className="button" onClick={() => decide(change, false)}>
              기존 일정 유지
            </button>
          </div>
        </section>
      ))}

      <section className="card">
        <h2>주차별 강의</h2>
        {course.weeks.length === 0 ? (
          <p className="muted">주차 표가 없습니다. 강의계획서를 올리거나 과목 정보에서 직접 넣으세요.</p>
        ) : (
          <ul className="list">
            {course.weeks.map((w) => (
              <li className="row week-row" key={w.week}>
                <span className="muted">
                  {w.week}주{w.date && ` · ${shortDay(w.date)}`}
                </span>
                <span className="grow">
                  <span className="row-title">{w.topic || '주제 없음'}</span>
                  {w.question && <span className="muted">{w.question}</span>}
                </span>
                <span className="week-links">
                  {w.material_ids.map((id) =>
                    course.material_list.find((m) => m.id === id)?.kind === 'pdf' ? (
                      <a key={id} href={`#/materials/${id}`}>
                        {materialName.get(id)}
                      </a>
                    ) : (
                      <span className="muted" key={id}>
                        {materialName.get(id)}
                      </span>
                    ),
                  )}
                  {notesOf(w.material_ids).map((j) => (
                    <a key={j.id} href={`#/jobs/${j.id}`}>
                      {j.result?.title || '노트'}
                    </a>
                  ))}
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <SyllabusImport course={course} keys={keys} providerLabel={providerLabel} refresh={refresh} />
    </>
  );
}

/** Upload a syllabus or timetable picture and have it read with the student's key, on their button. */
function SyllabusImport({
  course,
  keys,
  providerLabel,
  refresh,
}: {
  course: CourseHomeDetail;
  keys: StoredKey[];
  providerLabel: (name: string) => string;
  refresh: () => Promise<void>;
}) {
  const [provider, setProvider] = useState(keys[0]?.provider ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const fileInput = useRef<HTMLInputElement>(null);
  const jobs = course.jobs.filter((j) => j.kind === 'syllabus');
  const chosen = provider || keys[0]?.provider || '';

  const start = async (event: FormEvent) => {
    event.preventDefault();
    const file = fileInput.current?.files?.[0];
    if (!file) return;
    setBusy(true);
    setError('');
    try {
      const upload = await api.uploadImport(course.id, file);
      await api.startExtract(course.id, upload.id, chosen, today());
      if (fileInput.current) fileInput.current.value = '';
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  const retry = async (job: Job) => {
    setError('');
    try {
      await api.startExtract(course.id, job.import_id ?? 0, job.provider, today());
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <section className="card">
      <h2>강의계획서·시간표 가져오기</h2>
      <p className="muted">
        강의계획서(PDF, 텍스트)나 시간표 캡처(PNG, JPEG, WebP)를 올리면 내 API 키로 과목 정보와 날짜를 읽습니다. 읽은
        값은 확인 화면에서 고친 뒤에야 저장되고, 이미 있는 날짜는 덮어쓰지 않고 변경 제안으로 남습니다. 그림은 그림을
        읽을 수 있는 모델에서만 됩니다.
      </p>
      <p className="muted">
        에브리타임 시간표는 API 키 없이 공유 링크로 가져올 수 있습니다.{' '}
        <a href="#/timetable">에타 시간표 링크로 가져오기</a>
      </p>
      {keys.length === 0 ? (
        <p className="notice">
          저장된 API 키가 없습니다. <a href="#/settings">설정에서 키 저장하기</a>
        </p>
      ) : (
        <form className="inline-form" onSubmit={start}>
          <label className="field">
            <span>파일</span>
            <input
              ref={fileInput}
              type="file"
              required
              accept=".pdf,.txt,.md,.png,.jpg,.jpeg,.webp,application/pdf,text/plain,image/png,image/jpeg,image/webp"
            />
          </label>
          <label className="field">
            <span>제공자</span>
            <select value={chosen} onChange={(e) => setProvider(e.target.value)}>
              {keys.map((key) => (
                <option key={key.provider} value={key.provider}>
                  {providerLabel(key.provider)} · {modelText(key.model)}
                </option>
              ))}
            </select>
          </label>
          <button type="submit" className="button button-primary" disabled={busy}>
            {busy ? '올리는 중…' : '올리고 읽기 시작'}
          </button>
        </form>
      )}
      {error && <p className="error">{error}</p>}
      {jobs.length > 0 && (
        <ul className="list">
          {jobs.map((job) => (
            <li key={job.id} className="row">
              <span>
                <span className={`badge badge-${job.status}`}>{statusText(job.status)}</span>{' '}
                <span className="row-title">{job.result?.title || '강의계획서 읽기'}</span>
                <span className="muted">
                  {providerLabel(job.provider)} · {dateTime(job.created_at)}
                </span>
                {job.status === 'failed' && <span className="error">{failureText(job)}</span>}
              </span>
              {job.status === 'done' && (
                <a className="button" href={`#/courses/${course.id}/import/${job.id}`}>
                  확인하고 저장
                </a>
              )}
              {job.status === 'failed' && job.import_id && (
                <button type="button" className="button" onClick={() => retry(job)}>
                  다시 시도
                </button>
              )}
              {isActive(job) && <span className="muted">읽는 중…</span>}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
