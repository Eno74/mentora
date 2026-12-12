import { type FormEvent, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { CourseTermSettings } from '../lib/CourseTermMenu.tsx';
import { dDay, today } from '../lib/dates.ts';
import { MemorySection } from '../lib/Memory.tsx';
import { HandPlaced, MaterialMenu, useAfterDelete, usePendingDeletes } from '../lib/MaterialMenu.tsx';
import {
  dateTime,
  failureText,
  isActive,
  materialSummary,
  modelText,
  problemText,
  statusText,
} from '../lib/messages.ts';
import { type Config, type Job, paged, type Remarks } from '../lib/model.ts';
import { RemarkList } from '../lib/Remarks.tsx';
import { CourseHeader, CourseLoading, useCourseDetail } from './CourseFrame.tsx';
import { noticeChanged } from '../lib/noticeExams.ts';
import { pagesText } from '../lib/weekPages.ts';
import { eventTitle, examFacts, NoticeBadge, scopeText, when } from './CourseHome.tsx';
import { NoticeSource } from './NoticeExamsPage.tsx';
import { CourseImportancePicker } from './Importance.tsx';
import { courseRemark } from './Transcripts.tsx';

/** The course's memories, on a page of their own. */
export function CourseMemoryPage({ id }: { id: number }) {
  const { course, error } = useCourseDetail(id);
  if (!course) return <CourseLoading error={error} />;
  return (
    <>
      <CourseHeader id={id} name={course.name} title="메모리" current="memory" />
      <MemorySection courseId={id} />
    </>
  );
}

/**
 * Getting ready for the course's exams: each exam with its scope and how much of it is studied, then what the
 * transcripts say about the exam and the exam memories.
 */
export function CourseExamPage({ id }: { id: number }) {
  const { course, error } = useCourseDetail(id);
  const [remarks, setRemarks] = useState<Remarks | null>(null);
  const [remarksError, setRemarksError] = useState('');
  useEffect(() => {
    api.remarks(id).then(setRemarks, (failure) => setRemarksError(problemText(failure)));
  }, [id]);
  if (!course) return <CourseLoading error={error} />;

  const day = today();
  const done = new Set(course.marks.events);
  const studied = new Set(course.marks.materials);
  const changed = noticeChanged(course.notice_exams);
  const exams = course.events
    .filter((e) => e.kind === 'exam' || e.kind === 'quiz')
    // The ones still ahead first, soonest first; then the ones past or checked off.
    .sort((a, b) => {
      const pastA = done.has(a.id) || (a.date !== '' && a.date < day);
      const pastB = done.has(b.id) || (b.date !== '' && b.date < day);
      if (pastA !== pastB) return pastA ? 1 : -1;
      return (a.date || '9999').localeCompare(b.date || '9999');
    });

  return (
    <>
      <CourseHeader id={id} name={course.name} title="시험 대비" current="exam" />
      {course.notice_exams.length > 0 && (
        <p className="notice">
          학교 LMS 공지에 시험·일정 정보가 {course.notice_exams.length}개 있습니다.{' '}
          <a href={`#/courses/${id}/notices`}>확인하고 반영하기</a>
        </p>
      )}
      {exams.length === 0 && (
        <p className="muted">시험·퀴즈 일정이 없습니다. 강의계획서를 올리거나 설정에서 과목 정보를 고쳐 넣으세요.</p>
      )}
      {exams.map((e) => {
        const weeks = course.weeks.filter((w) => e.scope_from > 0 && e.scope_from <= w.week && w.week <= e.scope_to);
        const materials = weeks.flatMap((w) => w.material_ids);
        const read = materials.filter((m) => studied.has(m)).length;
        return (
          <section key={e.id} className={done.has(e.id) ? 'card exam-card exam-over' : 'card exam-card'}>
            <h2>
              {eventTitle(e)}
              {e.date && <span className="d-day">{dDay(day, e.date)}</span>}
              {changed.has(e.id) && <NoticeBadge courseId={id} />}
            </h2>
            <p className="muted">
              {when(e.date, e.time)}
              {scopeText(e) && ` · 범위 ${scopeText(e)}`}
              {examFacts(e) && ` · ${examFacts(e)}`}
              {materials.length > 0 && ` · 범위 자료 ${materials.length}개 중 ${read}개 공부함`}
            </p>
            {e.source_title && (
              <p className="muted">
                <NoticeSource title={e.source_title} url={e.source_url} posted={e.source_at} />
              </p>
            )}
            {weeks.length > 0 && (
              <ul className="list">
                {weeks.map((w) => (
                  <li key={w.week} className="row">
                    <span>
                      <span className="row-title">
                        {w.week}주 · {w.topic || '주제 없음'}
                      </span>
                      {w.question && <span className="muted">{w.question}</span>}
                    </span>
                    <span className="week-links">
                      {w.material_ids.map((m) => {
                        const material = course.material_list.find((x) => x.id === m);
                        if (!material) return null;
                        // A lecture PDF over several weeks: the pages of this week of the exam's scope.
                        const range = course.week_pages.find((p) => p.material_id === m && p.week === w.week);
                        return (
                          <a key={m} href={range ? `#/materials/${m}/${range.from}` : `#/materials/${m}`}>
                            {studied.has(m) ? '✓ ' : ''}
                            {material.name}
                            {range && ` ${pagesText(range)}`}
                          </a>
                        );
                      })}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>
        );
      })}

      {remarksError && <p className="error">{remarksError}</p>}
      {remarks && (
        <>
          <section className="card">
            <h2>출제 경향 메모리</h2>
            {remarks.memories.length === 0 ? (
              <p className="muted">
                없습니다. <a href={`#/courses/${id}/memory`}>메모리</a>에 "자료 밖 내용도 시험에 나옴" 같은 것을 적어 둘
                수 있습니다.
              </p>
            ) : (
              <ul className="list">
                {remarks.memories.map((m) => (
                  <li key={m.id} className="remark-text">
                    {m.text}
                    {m.course_id === 0 && <span className="muted"> · 모든 과목</span>}
                  </li>
                ))}
              </ul>
            )}
          </section>
          <section className="card">
            <h2>녹취의 시험 언급 {remarks.exam.length}개</h2>
            {remarks.exam.length === 0 ? (
              <p className="muted">녹취에서 시험 이야기를 찾지 못했습니다.</p>
            ) : (
              <RemarkList remarks={remarks.exam.map(courseRemark)} />
            )}
          </section>
        </>
      )}
    </>
  );
}

/**
 * The course's settings: its importance, the materials and notes with what is done to them, and the danger zone with the
 * course's information editor and its deletion.
 */
export function CourseSettingsPage({ id, config }: { id: number; config: Config }) {
  const { course, keys, error, setError, refresh } = useCourseDetail(id);
  const [selected, setSelected] = useState<ReadonlySet<number>>(new Set());
  const [provider, setProvider] = useState('');
  const [busy, setBusy] = useState(false);
  const deleting = new Set(usePendingDeletes().map((p) => p.id));
  useAfterDelete(refresh);
  if (!course) return <CourseLoading error={error} />;

  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;
  const chosenProvider = provider || keys[0]?.provider || '';
  const chosen = course.material_list.filter((m) => selected.has(m.id)).map((m) => m.id);
  const notes = course.jobs.filter((j) => j.kind === 'summary' || j.kind === 'lecture_note');

  const act = async (work: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    try {
      await work();
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };
  const summarize = (event: FormEvent) => {
    event.preventDefault();
    void act(async () => {
      await api.startSummary(id, chosenProvider, chosen);
      setSelected(new Set());
    });
  };
  const cancel = (job: Job) => void act(() => api.cancelJob(job.id));
  const removeCourse = async () => {
    if (!window.confirm(`과목 "${course.name}"과 그 자료, 노트를 모두 지울까요?`)) return;
    try {
      await api.deleteCourse(id);
      window.location.hash = '#/';
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <>
      <CourseHeader id={id} name={course.name} title="설정" current="settings" />
      {error && <p className="error">{error}</p>}

      <section className="card">
        <h2>중요도와 성적 비율</h2>
        <div className="inline-form">
          <CourseImportancePicker courseId={id} saved={course.info.importance} />
          <p className="muted">
            {course.info.grading.length === 0
              ? '성적 비율이 없습니다.'
              : course.info.grading.map((g) => `${g.name} ${g.weight}%`).join(' · ')}
          </p>
        </div>
        <p className="muted help">
          중요도가 높을수록 플래너가 시험 범위 한 단원에 시간을 더 주고 일찍 시작합니다. 시간이 모자라면 중요도가 낮은
          과목일수록 더 많이 줄입니다. 계획이 있으면 중요도를 바꿀 때 바로 다시 짜고, 알림에서 한 번 되돌릴 수
          있습니다.
        </p>
      </section>

      <section className="card">
        <h2>학기</h2>
        <CourseTermSettings course={course} onChanged={refresh} />
      </section>

      <section className="card">
        <h2>자료와 노트</h2>
        <p className="muted help">
          고른 자료로 요약 노트를 만들 수 있습니다. 강의 노트는 강의 화면에서 만듭니다.{' '}
          <a href={`#/organize/${id}`}>자동 정리</a>
        </p>
        {course.material_list.length === 0 ? (
          <p className="muted">아직 올린 자료가 없습니다.</p>
        ) : (
          <ul className="list">
            {course.material_list
              .filter((m) => !deleting.has(m.id))
              .map((m) => (
                <li key={m.id} className="row">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={selected.has(m.id)}
                      onChange={() =>
                        setSelected((current) => {
                          const next = new Set(current);
                          if (!next.delete(m.id)) next.add(m.id);
                          return next;
                        })
                      }
                    />
                    <span>
                      <span className="row-title">{m.name}</span>
                      <span className="muted">
                        {materialSummary(m)} <HandPlaced material={m} />
                      </span>
                    </span>
                  </label>
                  <span className="actions">
                    {paged(m) && (
                      <a className="button button-quiet" href={`#/materials/${m.id}`}>
                        강의 보기
                      </a>
                    )}
                    <MaterialMenu
                      material={m}
                      courseId={id}
                      weeks={course.weeks}
                      week={course.weeks.find((w) => w.material_ids.includes(m.id))?.week ?? 0}
                      events={course.events}
                      onChanged={refresh}
                    />
                  </span>
                </li>
              ))}
          </ul>
        )}
        {keys.length === 0 ? (
          <p className="notice">
            요약 노트를 만들려면 API 키가 필요합니다. <a href="#/settings">설정에서 키 저장하기</a>
          </p>
        ) : (
          course.material_list.length > 0 && (
            <form className="inline-form summary-form" onSubmit={summarize}>
              <label className="field">
                <span>제공자</span>
                <select value={chosenProvider} onChange={(e) => setProvider(e.target.value)}>
                  {keys.map((key) => (
                    <option key={key.provider} value={key.provider}>
                      {providerLabel(key.provider)} · {modelText(key.model)}
                    </option>
                  ))}
                </select>
              </label>
              <button type="submit" className="button button-primary" disabled={busy || chosen.length === 0}>
                고른 자료 {chosen.length}개 요약하기
              </button>
            </form>
          )
        )}
        {notes.length > 0 && (
          <>
            <h3>노트</h3>
            <ul className="list">
              {notes.map((job) => (
                <li key={job.id} className="row">
                  <span>
                    <span className={`badge badge-${job.status}`}>{statusText(job.status)}</span>{' '}
                    {job.kind === 'lecture_note' ? (
                      <a className="row-title" href={`#/materials/${job.material_ids[0]}`}>
                        강의 노트 ·{' '}
                        {job.result?.title || course.material_list.find((m) => m.id === job.material_ids[0])?.name}
                      </a>
                    ) : job.status === 'done' ? (
                      <a className="row-title" href={`#/jobs/${job.id}`}>
                        {job.result?.title || '제목 없는 노트'}
                      </a>
                    ) : (
                      <span className="row-title">요약 · 자료 {job.material_ids.length}개</span>
                    )}
                    <span className="muted">
                      {providerLabel(job.provider)} · {dateTime(job.created_at)}
                    </span>
                    {job.status === 'failed' && <span className="error">{failureText(job)}</span>}
                  </span>
                  {isActive(job) && (
                    <button type="button" className="button button-quiet" onClick={() => cancel(job)}>
                      취소
                    </button>
                  )}
                </li>
              ))}
            </ul>
          </>
        )}
      </section>

      <section className="card danger-zone">
        <h2>위험 구역</h2>
        <div className="row">
          <span>
            <span className="row-title">과목 정보 고치기</span>
            <span className="muted">개요·교재·수업 시간·주차·시험 날짜를 직접 고칩니다. 쓴 그대로 저장됩니다.</span>
          </span>
          <a className="button" href={`#/courses/${id}/edit`}>
            정보 고치기
          </a>
        </div>
        <div className="row">
          <span>
            <span className="row-title">과목 지우기</span>
            <span className="muted">자료·노트·녹취·대화·메모리까지 모두 지워지고 되돌릴 수 없습니다.</span>
          </span>
          <button type="button" className="button button-danger" onClick={removeCourse}>
            과목 지우기
          </button>
        </div>
      </section>
    </>
  );
}
