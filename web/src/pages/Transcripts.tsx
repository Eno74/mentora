import { type FormEvent, useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../lib/api.ts';
import { dateTime, failureText, modelText, problemText, statusText } from '../lib/messages.ts';
import type { Material, Remark, Remarks, StoredKey, Transcript } from '../lib/model.ts';
import { RemarkList, type ShownRemark } from '../lib/Remarks.tsx';
import { isPlacing, privacyText } from '../lib/transcript.ts';

const TRANSCRIPT_FILES = '.txt,.srt,.vtt,text/plain,text/vtt';

/** A file input and its button; `onUpload` gets the chosen file. */
function UploadForm({
  label,
  disabled,
  onUpload,
  children,
}: {
  label: string;
  disabled?: boolean;
  onUpload: (file: File) => Promise<void>;
  children?: React.ReactNode;
}) {
  const input = useRef<HTMLInputElement>(null);
  const [uploading, setUploading] = useState(false);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    const file = input.current?.files?.[0];
    if (!file) return;
    setUploading(true);
    try {
      await onUpload(file);
      if (input.current) input.current.value = '';
    } finally {
      setUploading(false);
    }
  };
  return (
    <form className="inline-form" onSubmit={submit}>
      {children}
      <label className="field">
        <span>{label}</span>
        <input ref={input} type="file" name="file" required accept={TRANSCRIPT_FILES} />
      </label>
      <button type="submit" className="button" disabled={uploading || disabled}>
        {uploading ? '올리는 중…' : '녹취 올리기'}
      </button>
    </form>
  );
}

/** One transcript: what it holds, what was taken out, and the model run for the paragraphs left open. */
function TranscriptRow({
  transcript: t,
  canPlace,
  busy,
  onPlace,
  onCancel,
  onDelete,
  title,
}: {
  transcript: Transcript;
  canPlace: boolean;
  busy: boolean;
  onPlace: () => void;
  onCancel: () => void;
  onDelete: () => void;
  title?: React.ReactNode;
}) {
  const privacy = privacyText(t);
  return (
    <li className="row">
      <span>
        <span className={`badge badge-${t.status}`}>{statusText(t.status)}</span>{' '}
        {title ?? <span className="row-title">{t.name}</span>}
        <span className="muted">
          {t.format.toUpperCase()} · 문단 {t.paragraphs}개
          {t.pending > 0 ? ` · AI가 정할 문단 ${t.pending}개` : ' · 모든 문단을 쪽에 붙임'}
          {t.model && ` · ${t.model}`}
          {t.input_tokens + t.output_tokens > 0 &&
            ` · 토큰 ${(t.input_tokens + t.output_tokens).toLocaleString('ko-KR')}개`}
          {` · ${dateTime(t.created_at)}`}
        </span>
        {privacy && <span className="muted">{privacy}</span>}
        {t.status === 'failed' && (
          <span className="error">
            {failureText({ error: t.error })} 정한 문단은 저장돼 있어 이어서 정리할 수 있습니다.
          </span>
        )}
      </span>
      <span className="actions">
        {isPlacing(t) ? (
          <button type="button" className="button button-quiet" onClick={onCancel}>
            취소
          </button>
        ) : (
          t.pending > 0 &&
          canPlace && (
            <button type="button" className="button button-primary" disabled={busy} onClick={onPlace}>
              {t.status === 'failed' ? `남은 ${t.pending}개 이어서 정리` : `남은 ${t.pending}개 AI로 정리`}
            </button>
          )
        )}
        <button type="button" className="button button-quiet" onClick={onDelete}>
          지우기
        </button>
      </span>
    </li>
  );
}

/** What starting, cancelling and deleting a transcript's run needs; shared by the lecture screen and the course page. */
function useTranscriptActions(provider: string, refresh: () => Promise<void>) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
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
  return {
    busy,
    error,
    setError,
    place: (t: Transcript) => act(() => api.placeTranscript(t.id, provider)),
    cancel: (t: Transcript) => act(() => api.cancelJob(t.job_id)),
    remove: (t: Transcript) => {
      if (!window.confirm(`녹취 "${t.name}"을(를) 지울까요? 쪽마다 붙은 교수님 말씀도 함께 지워집니다.`)) return;
      void act(() => api.deleteTranscript(t.id));
    },
    upload: async (materialId: number, file: File) => {
      setError('');
      try {
        await api.uploadTranscript(materialId, file);
        await refresh();
      } catch (failure) {
        setError(problemText(failure));
      }
    },
  };
}

/** The provider choice, or where to store a key when there is none. */
function ProviderField({
  keys,
  provider,
  providerLabel,
  onProvider,
}: {
  keys: StoredKey[];
  provider: string;
  providerLabel: (name: string) => string;
  onProvider: (name: string) => void;
}) {
  if (keys.length === 0) {
    return (
      <p className="notice">
        애매한 문단을 AI로 정리하려면 API 키가 필요합니다. <a href="#/settings">설정에서 키 저장하기</a>
      </p>
    );
  }
  return (
    <div className="inline-form">
      <label className="field">
        <span>제공자</span>
        <select value={provider} onChange={(e) => onProvider(e.target.value)}>
          {keys.map((key) => (
            <option key={key.provider} value={key.provider}>
              {providerLabel(key.provider)} · {modelText(key.model)}
            </option>
          ))}
        </select>
      </label>
    </div>
  );
}

const howItWorks =
  '녹취를 문단으로 나눠 글과 순서로 먼저 쪽에 붙이고, 애매한 문단만 AI에 보냅니다. AI는 버튼을 눌러야 돌아갑니다. 출석 부르기처럼 이름이 이어지는 부분은 저장하기 전에 빼고, 녹취는 이 계정에서만 볼 수 있습니다.';

/** The transcripts of one material, on its lecture screen. */
export function MaterialTranscripts({
  materialId,
  transcripts,
  keys,
  provider,
  providerLabel,
  onProvider,
  refresh,
}: {
  materialId: number;
  transcripts: Transcript[];
  keys: StoredKey[];
  provider: string;
  providerLabel: (name: string) => string;
  onProvider: (name: string) => void;
  refresh: () => Promise<void>;
}) {
  const actions = useTranscriptActions(provider, refresh);
  return (
    <div className="note-controls">
      <p className="muted">{howItWorks}</p>
      <UploadForm label="녹취 파일 (txt, srt, vtt)" onUpload={(file) => actions.upload(materialId, file)} />
      {transcripts.some((t) => t.pending > 0) && (
        <ProviderField keys={keys} provider={provider} providerLabel={providerLabel} onProvider={onProvider} />
      )}
      {actions.error && <p className="error">{actions.error}</p>}
      {transcripts.length > 0 && (
        <ul className="list">
          {transcripts.map((t) => (
            <TranscriptRow
              key={t.id}
              transcript={t}
              canPlace={keys.length > 0}
              busy={actions.busy}
              onPlace={() => actions.place(t)}
              onCancel={() => actions.cancel(t)}
              onDelete={() => actions.remove(t)}
            />
          ))}
        </ul>
      )}
    </div>
  );
}

/** The course page's transcripts: upload one for a lecture PDF of the course, and the list of all of them. */
export function CourseTranscripts({
  courseId,
  materials,
  transcripts,
  offMaterial,
  keys,
  providerLabel,
  refresh,
}: {
  courseId: number;
  materials: Material[];
  transcripts: Transcript[];
  offMaterial: string;
  keys: StoredKey[];
  providerLabel: (name: string) => string;
  refresh: () => Promise<void>;
}) {
  const pdfs = materials.filter((m) => m.kind === 'pdf');
  const [materialId, setMaterialId] = useState(0);
  const [provider, setProvider] = useState('');
  const chosen = pdfs.some((m) => m.id === materialId) ? materialId : (pdfs[0]?.id ?? 0);
  const actions = useTranscriptActions(provider || keys[0]?.provider || '', refresh);

  return (
    <>
      <section className="card">
        <div className="title-row">
          <h2>수업 녹취</h2>
          <a className="button button-quiet" href={`#/courses/${courseId}/remarks`}>
            교수님 말씀 모아 보기
          </a>
        </div>
        <p className="muted">{howItWorks}</p>
        {pdfs.length === 0 ? (
          <p className="muted">녹취는 PDF 강의자료와 짝지어 올립니다. 먼저 PDF 자료를 올려 주세요.</p>
        ) : (
          <UploadForm label="녹취 파일 (txt, srt, vtt)" onUpload={(file) => actions.upload(chosen, file)}>
            <label className="field">
              <span>짝지을 강의자료</span>
              <select value={chosen} onChange={(e) => setMaterialId(Number(e.target.value))}>
                {pdfs.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
              </select>
            </label>
          </UploadForm>
        )}
        {transcripts.some((t) => t.pending > 0) && (
          <ProviderField
            keys={keys}
            provider={provider || keys[0]?.provider || ''}
            providerLabel={providerLabel}
            onProvider={setProvider}
          />
        )}
        {actions.error && <p className="error">{actions.error}</p>}
        {transcripts.length === 0 ? (
          <p className="muted">아직 올린 녹취가 없습니다.</p>
        ) : (
          <ul className="list">
            {transcripts.map((t) => (
              <TranscriptRow
                key={t.id}
                transcript={t}
                title={
                  <a className="row-title" href={`#/materials/${t.material_id}`}>
                    {t.name} · {t.material_name}
                  </a>
                }
                canPlace={keys.length > 0}
                busy={actions.busy}
                onPlace={() => actions.place(t)}
                onCancel={() => actions.cancel(t)}
                onDelete={() => actions.remove(t)}
              />
            ))}
          </ul>
        )}
      </section>
      <OffMaterialNote courseId={courseId} saved={offMaterial} onSaved={refresh} />
    </>
  );
}

/** The course setting: does the exam ask what the materials do not have? Courses differ, so the student writes it down. */
function OffMaterialNote({
  courseId,
  saved,
  onSaved,
}: {
  courseId: number;
  saved: string;
  onSaved: () => Promise<void>;
}) {
  const [text, setText] = useState(saved);
  const [state, setState] = useState<'idle' | 'saving' | 'saved'>('idle');
  const [error, setError] = useState('');

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setState('saving');
    setError('');
    try {
      await api.setOffMaterial(courseId, text);
      await onSaved();
      setState('saved');
    } catch (failure) {
      setError(problemText(failure));
      setState('idle');
    }
  };

  return (
    <section className="card">
      <h2>자료 밖 내용 출제 여부</h2>
      <p className="muted">
        이 과목 시험에 강의자료에 없는 내용(수업 중 말로만 한 것)이 나오는지 메모해 두세요. 교수님 말씀 모아 보기에 함께
        보입니다. 예: 작년 후기로는 자료 밖 내용도 한두 문제 나옴.
      </p>
      <form onSubmit={save}>
        <label className="field">
          <span>메모</span>
          <textarea
            name="off_material"
            rows={3}
            maxLength={1000}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setState('idle');
            }}
          />
        </label>
        <div className="actions">
          <button type="submit" className="button" disabled={state === 'saving' || text === saved}>
            {state === 'saving' ? '저장 중…' : '메모 저장'}
          </button>
          {state === 'saved' && <span className="muted">저장했습니다.</span>}
        </div>
      </form>
      {error && <p className="error">{error}</p>}
    </section>
  );
}

/** Where a remark of the course was said: its lecture and page, linked, and the transcript. */
function courseRemark(r: Remark): ShownRemark {
  return {
    ...r,
    id: `${r.transcript_id}:${r.seq}`,
    where: (
      <>
        <a href={`#/materials/${r.material_id}/${r.page}`}>
          {r.material_name} {r.page}쪽
        </a>{' '}
        · {r.transcript_name}
      </>
    ),
  };
}

/** Everything the course's transcripts say that its materials do not, and everything they say about the exam. */
export function RemarksPage({ id }: { id: number }) {
  const [remarks, setRemarks] = useState<Remarks | null>(null);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    try {
      setRemarks(await api.remarks(id));
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load]);

  if (remarks === null) {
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
        <a href="#/">과목</a> / <a href={`#/courses/${remarks.course_id}`}>{remarks.course_name}</a>
      </p>
      <h1>교수님 말씀 모아 보기</h1>
      <p className="muted">
        이 과목의 수업 녹취에서 시험 이야기와 강의자료에 없는 말만 모았습니다. "추정"은 AI로 정리하기 전에 글과 순서로
        짐작한 것입니다.
      </p>

      <section className="card">
        <h2>자료 밖 내용 출제 여부</h2>
        {remarks.off_material ? (
          <p className="remark-text">{remarks.off_material}</p>
        ) : (
          <p className="muted">
            메모가 없습니다. <a href={`#/courses/${remarks.course_id}`}>과목 화면</a>에서 적어 둘 수 있습니다.
          </p>
        )}
      </section>

      <section className="card">
        <h2>시험 언급 {remarks.exam.length}개</h2>
        {remarks.exam.length === 0 ? (
          <p className="muted">녹취에서 시험 이야기를 찾지 못했습니다.</p>
        ) : (
          <RemarkList remarks={remarks.exam.map(courseRemark)} />
        )}
      </section>

      <section className="card">
        <h2>자료에 없는 말 {remarks.extra.length}개</h2>
        {remarks.extra.length === 0 ? (
          <p className="muted">강의자료에 없는 말로 분류된 문단이 없습니다.</p>
        ) : (
          <RemarkList remarks={remarks.extra.map(courseRemark)} />
        )}
      </section>
    </>
  );
}
