import { useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { dateTime, failureText, isActive, modelText, problemText, statusText } from '../lib/messages.ts';
import type { Job } from '../lib/model.ts';
import { Notes } from '../lib/Notes.tsx';

const POLL_MS = 2000;

export function JobPage({ id }: { id: number }) {
  const [job, setJob] = useState<Job | null>(null);
  const [error, setError] = useState('');

  const refresh = useCallback(async () => {
    try {
      setJob(await api.job(id));
      setError('');
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [id]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const active = job !== null && isActive(job);
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [active, refresh]);

  if (job === null) {
    return error ? (
      <p className="error">
        {error} <a href="#/">과목 목록으로</a>
      </p>
    ) : (
      <p className="muted">불러오는 중…</p>
    );
  }

  return (
    <>
      <p className="crumb">
        <a href={`#/courses/${job.course_id}`}>과목으로</a>
      </p>
      <h1>{job.result?.title || '요약 노트'}</h1>
      <p className="muted">
        <span className={`badge badge-${job.status}`}>{statusText(job.status)}</span> {dateTime(job.created_at)}
        {job.result && (
          <>
            {' '}
            · {modelText(job.result.model)}
            {job.result.parts > 1 && ` · 자료를 ${job.result.parts}부분으로 나눠 읽고 합침`} · 토큰{' '}
            {(job.result.input_tokens + job.result.output_tokens).toLocaleString('ko-KR')}개
          </>
        )}
      </p>
      {error && <p className="error">{error}</p>}
      {isActive(job) && <p className="notice">노트를 만드는 중입니다. 이 화면은 자동으로 바뀝니다.</p>}
      {job.status === 'failed' && <p className="error">{failureText(job)}</p>}
      {job.kind === 'lecture_note' ? (
        <p>
          <a href={`#/materials/${job.material_ids[0]}`}>강의 화면에서 노트 보기</a>
        </p>
      ) : (
        job.status === 'done' && <Notes markdown={job.result?.notes_md ?? ''} />
      )}
    </>
  );
}
