import { useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { nowMinutes, today } from '../lib/dates.ts';
import { dateTime, failureText, isActive, problemText } from '../lib/messages.ts';
import type { CourseHomeDetail, Job, Syllabus } from '../lib/model.ts';
import { SyllabusEditor } from './SyllabusEditor.tsx';

/**
 * After the course's dates changed, a plan the student already has is made again from today (date arithmetic,
 * no model). Someone who never made a plan gets none: the planner screen shows its first plan before saving it.
 */
export async function replanQuietly(): Promise<void> {
  try {
    const day = today();
    const planner = await api.planner(day, day, day);
    if (planner.state.built_on !== '') await api.applyPlan(day, nowMinutes());
  } catch {
    // The planner screen shows its own state; a failure here leaves the old plan.
  }
}

function useCourse(id: number) {
  const [course, setCourse] = useState<CourseHomeDetail | null>(null);
  const [error, setError] = useState('');
  useEffect(() => {
    api.course(id).then(setCourse, (failure) => setError(problemText(failure)));
  }, [id]);
  return { course, error };
}

/** The editor of a course's information, as saved. */
export function CourseEditPage({ id }: { id: number }) {
  const { course, error: loadError } = useCourse(id);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  if (!course) return loadError ? <p className="error">{loadError}</p> : <p className="muted">불러오는 중…</p>;

  const save = async (syllabus: Syllabus) => {
    setBusy(true);
    setError('');
    try {
      await api.saveCourseInfo(id, syllabus);
      await replanQuietly();
      window.location.hash = `#/courses/${id}`;
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };

  return (
    <>
      <p className="crumb">
        <a href={`#/courses/${id}`}>{course.name}</a>
      </p>
      <h1>과목 정보 고치기</h1>
      {error && <p className="error">{error}</p>}
      <SyllabusEditor
        initial={{ ...course.info, weeks: course.weeks, events: course.events }}
        materials={course.material_list}
        saveLabel="저장"
        busy={busy}
        onSave={save}
      />
      {error && <p className="error">{error}</p>}
    </>
  );
}

/**
 * The confirm screen of a syllabus that was read: every value can be corrected, and nothing reaches the
 * course before the student saves. A date the course already has is not overwritten; it becomes a change to
 * approve on the course's home.
 */
export function CourseImportPage({ id, jobId }: { id: number; jobId: number }) {
  const { course, error: loadError } = useCourse(id);
  const [job, setJob] = useState<Job | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let timer = 0;
    const load = () =>
      api.job(jobId).then(
        (j) => {
          setJob(j);
          if (isActive(j)) timer = window.setTimeout(load, 2000);
        },
        (failure) => setError(problemText(failure)),
      );
    void load();
    return () => window.clearTimeout(timer);
  }, [jobId]);

  if (!course || !job) {
    return loadError || error ? <p className="error">{loadError || error}</p> : <p className="muted">불러오는 중…</p>;
  }
  if (job.course_id !== id || job.kind !== 'syllabus') return <p className="error">찾을 수 없습니다.</p>;

  const save = async (syllabus: Syllabus) => {
    setBusy(true);
    setError('');
    try {
      await api.applySyllabus(id, syllabus, `${dateTime(job.created_at)}에 읽은 강의계획서`);
      await replanQuietly();
      window.location.hash = `#/courses/${id}`;
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };

  const read = job.result?.syllabus;
  return (
    <>
      <p className="crumb">
        <a href={`#/courses/${id}`}>{course.name}</a> · 과목 등록
      </p>
      <h1>추출한 값 확인</h1>
      {isActive(job) && <p className="notice">강의계획서를 읽는 중입니다. 이 화면은 자동으로 바뀝니다.</p>}
      {job.status === 'failed' && (
        <p className="error">
          {failureText(job)} <a href={`#/courses/${id}`}>과목으로 돌아가 다시 시도하기</a>
        </p>
      )}
      {read && (
        <>
          <p className="muted">
            {job.result?.title && `읽은 과목 이름: ${job.result.title} · `}
            아래 값은 아직 저장되지 않았습니다. 틀린 곳을 고친 뒤 저장하세요.
          </p>
          {error && <p className="error">{error}</p>}
          <SyllabusEditor
            initial={{
              ...read,
              importance: course.info.importance,
              code: course.info.code,
              professor: course.info.professor,
            }}
            saved={course.events}
            saveLabel="과목에 저장"
            busy={busy}
            onSave={save}
          />
          {error && <p className="error">{error}</p>}
        </>
      )}
    </>
  );
}
