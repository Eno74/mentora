import { type FormEvent, useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../lib/api.ts';
import {
  dateTime,
  failureText,
  isActive,
  materialSummary,
  modelText,
  problemText,
  statusText,
} from '../lib/messages.ts';
import type { Config, CourseHomeDetail, Job, StoredKey } from '../lib/model.ts';
import { CourseHome } from './CourseHome.tsx';
import { CourseTranscripts } from './Transcripts.tsx';

const POLL_MS = 2000;

export function CoursePage({ id, config }: { id: number; config: Config }) {
  const [course, setCourse] = useState<CourseHomeDetail | null>(null);
  const [keys, setKeys] = useState<StoredKey[]>([]);
  const [selected, setSelected] = useState<ReadonlySet<number>>(new Set());
  const [provider, setProvider] = useState('');
  const [loadError, setLoadError] = useState('');
  const [uploadError, setUploadError] = useState('');
  const [jobError, setJobError] = useState('');
  const [uploading, setUploading] = useState(false);
  const [starting, setStarting] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);

  const refresh = useCallback(async () => {
    try {
      setCourse(await api.course(id));
      setLoadError('');
    } catch (failure) {
      setLoadError(problemText(failure));
    }
  }, [id]);

  useEffect(() => {
    void refresh();
    api.keys().then(
      (list) => {
        setKeys(list);
        setProvider((current) => current || (list[0]?.provider ?? ''));
      },
      () => {},
    );
  }, [refresh]);

  // While a job is waiting or running, ask again every two seconds.
  const active = course?.jobs.some(isActive) ?? false;
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [active, refresh]);

  if (course === null) {
    return loadError ? (
      <p className="error">
        {loadError} <a href="#/">과목 목록으로</a>
      </p>
    ) : (
      <p className="muted">불러오는 중…</p>
    );
  }

  const upload = async (event: FormEvent) => {
    event.preventDefault();
    const file = fileInput.current?.files?.[0];
    if (!file) return;
    setUploading(true);
    setUploadError('');
    try {
      const material = await api.uploadMaterial(id, file);
      setSelected((current) => new Set(current).add(material.id));
      if (fileInput.current) fileInput.current.value = '';
      await refresh();
    } catch (failure) {
      setUploadError(problemText(failure));
    } finally {
      setUploading(false);
    }
  };

  const toggle = (materialId: number) => {
    setSelected((current) => {
      const next = new Set(current);
      if (!next.delete(materialId)) next.add(materialId);
      return next;
    });
  };

  const removeMaterial = async (materialId: number, name: string) => {
    if (!window.confirm(`자료 "${name}"을(를) 지울까요?`)) return;
    try {
      await api.deleteMaterial(materialId);
      setSelected((current) => {
        const next = new Set(current);
        next.delete(materialId);
        return next;
      });
      await refresh();
    } catch (failure) {
      setUploadError(problemText(failure));
    }
  };

  const start = async (event: FormEvent) => {
    event.preventDefault();
    setStarting(true);
    setJobError('');
    try {
      // Only materials that still exist; one may have been deleted since it was ticked.
      const ids = course.material_list.filter((m) => selected.has(m.id)).map((m) => m.id);
      await api.startSummary(id, provider, ids);
      await refresh();
    } catch (failure) {
      setJobError(problemText(failure));
    } finally {
      setStarting(false);
    }
  };

  const cancel = async (job: Job) => {
    try {
      await api.cancelJob(job.id);
      await refresh();
    } catch (failure) {
      setJobError(problemText(failure));
    }
  };

  const removeCourse = async () => {
    if (!window.confirm(`과목 "${course.name}"과 그 자료, 노트를 모두 지울까요?`)) return;
    try {
      await api.deleteCourse(id);
      window.location.hash = '#/';
    } catch (failure) {
      setLoadError(problemText(failure));
    }
  };

  const notes = course.jobs.filter((job) => job.kind === 'summary');
  const chosen = course.material_list.filter((m) => selected.has(m.id)).length;
  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;

  return (
    <>
      <p className="crumb">
        <a href="#/">과목</a>
      </p>
      <div className="title-row">
        <h1>{course.name}</h1>
        <button type="button" className="button button-danger" onClick={removeCourse}>
          과목 지우기
        </button>
      </div>
      {loadError && <p className="error">{loadError}</p>}
      <CourseHome course={course} keys={keys} providerLabel={providerLabel} refresh={refresh} />

      <section className="card">
        <h2>자료</h2>
        <p className="muted">
          PDF(최대 {config.upload_mb}MB, {config.pdf_pages}쪽)와 텍스트·Markdown 파일을 올릴 수 있습니다. 스캔한
          이미지로 된 PDF는 텍스트가 없어 받지 않습니다.
        </p>
        <form className="inline-form" onSubmit={upload}>
          <label className="field">
            <span>파일</span>
            <input ref={fileInput} type="file" name="file" required accept=".pdf,.txt,.md,application/pdf,text/plain" />
          </label>
          <button type="submit" className="button" disabled={uploading}>
            {uploading ? '올리는 중…' : '올리기'}
          </button>
        </form>
        {uploadError && <p className="error">{uploadError}</p>}
        {course.material_list.length === 0 ? (
          <p className="muted">아직 올린 자료가 없습니다.</p>
        ) : (
          <ul className="list">
            {course.material_list.map((material) => (
              <li key={material.id} className="row">
                <label className="check">
                  <input type="checkbox" checked={selected.has(material.id)} onChange={() => toggle(material.id)} />
                  <span>
                    <span className="row-title">{material.name}</span>
                    <span className="muted">{materialSummary(material)}</span>
                  </span>
                </label>
                <span className="actions">
                  {material.kind === 'pdf' && (
                    <a className="button button-quiet" href={`#/materials/${material.id}`}>
                      강의 보기
                    </a>
                  )}
                  <button
                    type="button"
                    className="button button-quiet"
                    onClick={() => removeMaterial(material.id, material.name)}
                  >
                    지우기
                  </button>
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="card">
        <h2>요약 노트 만들기</h2>
        {keys.length === 0 ? (
          <p className="notice">
            저장된 API 키가 없습니다. <a href="#/settings">설정에서 키 저장하기</a>
          </p>
        ) : (
          <form className="inline-form" onSubmit={start}>
            <label className="field">
              <span>제공자</span>
              <select name="provider" value={provider} onChange={(e) => setProvider(e.target.value)}>
                {keys.map((key) => (
                  <option key={key.provider} value={key.provider}>
                    {providerLabel(key.provider)} · {modelText(key.model)}
                  </option>
                ))}
              </select>
            </label>
            <button type="submit" className="button button-primary" disabled={starting || chosen === 0}>
              고른 자료 {chosen}개 요약하기
            </button>
          </form>
        )}
        {jobError && <p className="error">{jobError}</p>}
      </section>

      <CourseTranscripts
        courseId={id}
        materials={course.material_list}
        transcripts={course.transcripts}
        offMaterial={course.off_material}
        keys={keys}
        providerLabel={providerLabel}
        refresh={refresh}
      />

      <NoteRules courseId={id} saved={course.note_rules} onSaved={refresh} />

      <section className="card">
        <h2>노트</h2>
        {notes.length === 0 ? (
          <p className="muted">아직 만든 노트가 없습니다.</p>
        ) : (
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
        )}
      </section>
    </>
  );
}

/** The course's own rules for its lecture notes, added to what the model is told for every new note. */
function NoteRules({ courseId, saved, onSaved }: { courseId: number; saved: string; onSaved: () => Promise<void> }) {
  const [text, setText] = useState(saved);
  const [state, setState] = useState<'idle' | 'saving' | 'saved'>('idle');
  const [error, setError] = useState('');

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setState('saving');
    setError('');
    try {
      await api.setNoteRules(courseId, text);
      await onSaved();
      setState('saved');
    } catch (failure) {
      setError(problemText(failure));
      setState('idle');
    }
  };

  return (
    <section className="card">
      <h2>강의 노트 규칙</h2>
      <p className="muted">
        이 과목의 강의 노트를 만들 때 모델에게 함께 주는 규칙입니다. 예: 용어는 영어 원어를 괄호로 병기, 시험에 나온다고
        한 부분은 따로 표시. 이미 만든 노트는 바뀌지 않고 새로 만드는 판부터 적용됩니다.
      </p>
      <form onSubmit={save}>
        <label className="field">
          <span>규칙</span>
          <textarea
            name="note_rules"
            rows={5}
            maxLength={4000}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setState('idle');
            }}
          />
        </label>
        <div className="actions">
          <button type="submit" className="button" disabled={state === 'saving' || text === saved}>
            {state === 'saving' ? '저장 중…' : '규칙 저장'}
          </button>
          {state === 'saved' && <span className="muted">저장했습니다.</span>}
        </div>
      </form>
      {error && <p className="error">{error}</p>}
    </section>
  );
}
