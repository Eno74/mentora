import { type FormEvent, useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../lib/api.ts';
import { dateTime, failureText, modelText, problemText, statusText } from '../lib/messages.ts';
import type { Config, Material, Remark, Remarks, StoredKey, Transcript, TranscriptEstimate } from '../lib/model.ts';
import { RemarkList, type ShownRemark } from '../lib/Remarks.tsx';
import { isPlacing, privacyText } from '../lib/transcript.ts';
import { CourseHeader, CourseLoading, useCourseDetail } from './CourseFrame.tsx';

export const TRANSCRIPT_FILES = '.txt,.srt,.vtt,text/plain,text/vtt';

/** Why the server would refuse the file for its size, checked before the upload starts; '' when it is within bounds. */
export function transcriptTooLarge(file: File, config: Config): string {
  return file.size > config.transcript_mb * 1024 * 1024
    ? `녹취 파일은 ${config.transcript_mb}MB까지 올릴 수 있습니다. 수업 하나씩 나눠서 올려 주세요.`
    : '';
}

/**
 * The lecture PDFs a transcript is paired with, in the order they were picked; the first PDF until the student picks.
 * PDFs no longer in the course drop out.
 */
export function usePickedPdfs(pdfs: readonly Material[]): [number[], (ids: number[]) => void] {
  const [picked, setPicked] = useState<number[] | null>(null);
  const selected = (picked ?? pdfs.slice(0, 1).map((m) => m.id)).filter((id) => pdfs.some((m) => m.id === id));
  return [selected, setPicked];
}

/** Checkboxes for the PDFs a class went through; with more than one picked, each shows its place in the order. */
export function PdfPicker({
  pdfs,
  selected,
  max,
  onChange,
}: {
  pdfs: readonly Material[];
  selected: number[];
  max: number;
  onChange: (ids: number[]) => void;
}) {
  return (
    <fieldset className="checks">
      <legend className="muted">
        짝지을 강의자료 · 한 수업이 여러 자료에 걸치면 다룬 순서대로 고르세요 (최대 {max}개)
      </legend>
      {pdfs.map((m) => {
        const at = selected.indexOf(m.id);
        return (
          <label className="check" key={m.id}>
            <input
              type="checkbox"
              checked={at >= 0}
              disabled={at < 0 && selected.length >= max}
              onChange={() => onChange(at >= 0 ? selected.filter((id) => id !== m.id) : [...selected, m.id])}
            />
            <span>
              {at >= 0 && selected.length > 1 && `${at + 1}. `}
              {m.name}
            </span>
          </label>
        );
      })}
    </fieldset>
  );
}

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

/**
 * One transcript: what it holds, what was taken out, and the model run for the paragraphs left open. The run starts
 * only after its estimate is shown.
 */
function TranscriptRow({
  transcript: t,
  canPlace,
  busy,
  estimate,
  onEstimate,
  onDismiss,
  onPlace,
  onCancel,
  onDelete,
  title,
}: {
  transcript: Transcript;
  canPlace: boolean;
  busy: boolean;
  /** The estimate asked for, shown until the run starts or the student says no. */
  estimate?: TranscriptEstimate;
  onEstimate: () => void;
  onDismiss: () => void;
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
          {t.failed > 0 && ` (그중 AI가 정하지 못한 문단 ${t.failed}개)`}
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
        {t.status === 'done' && t.failed > 0 && (
          <span className="error">
            모델의 답이 한 번에 쓸 수 있는 길이를 넘어, 한 문단씩 나눠서도 정하지 못한 문단이 {t.failed}개 있습니다.
            나머지는 모두 정했습니다.
          </span>
        )}
        {estimate && !isPlacing(t) && (
          <span className="notice">
            예상 비용: 문단 {estimate.paragraphs}개를 AI에 {estimate.runs}번 나눠 보내고, 입력 약{' '}
            {estimate.input_tokens.toLocaleString('ko-KR')} 토큰 · 출력 약{' '}
            {estimate.output_tokens.toLocaleString('ko-KR')} 토큰을 씁니다. 답을 다시 받아야 하면 더 듭니다.
          </span>
        )}
      </span>
      <span className="actions">
        {isPlacing(t) ? (
          <button type="button" className="button button-quiet" onClick={onCancel}>
            취소
          </button>
        ) : estimate ? (
          <>
            <button type="button" className="button button-primary" disabled={busy} onClick={onPlace}>
              이대로 시작
            </button>
            <button type="button" className="button button-quiet" onClick={onDismiss}>
              그만두기
            </button>
          </>
        ) : (
          t.pending > 0 &&
          canPlace && (
            <button type="button" className="button button-primary" disabled={busy} onClick={onEstimate}>
              {t.status === 'failed'
                ? `남은 ${t.pending}개 이어서 정리`
                : t.failed === t.pending
                  ? `문단 ${t.failed}개 다시 시도`
                  : `남은 ${t.pending}개 AI로 정리`}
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
function useTranscriptActions(provider: string, config: Config, refresh: () => Promise<void>) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  // The estimate shown before a run starts: of one transcript, with one provider.
  const [estimate, setEstimate] = useState<{ id: number; provider: string; value: TranscriptEstimate } | null>(null);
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
  const rowProps = (t: Transcript) => ({
    transcript: t,
    busy,
    estimate: estimate?.id === t.id && estimate.provider === provider ? estimate.value : undefined,
    onEstimate: async () => {
      setBusy(true);
      setError('');
      try {
        setEstimate({ id: t.id, provider, value: await api.estimateTranscript(t.id, provider) });
      } catch (failure) {
        setError(problemText(failure));
      } finally {
        setBusy(false);
      }
    },
    onDismiss: () => setEstimate(null),
    onPlace: () => {
      setEstimate(null);
      void act(() => api.placeTranscript(t.id, provider));
    },
    onCancel: () => void act(() => api.cancelJob(t.job_id)),
    onDelete: () => {
      if (!window.confirm(`녹취 "${t.name}"을(를) 지울까요? 쪽마다 붙은 교수님 말씀도 함께 지워집니다.`)) return;
      void act(() => api.deleteTranscript(t.id));
    },
  });
  return {
    error,
    rowProps,
    upload: async (materialIds: number[], file: File) => {
      const tooLarge = transcriptTooLarge(file, config);
      setError(tooLarge);
      if (tooLarge) return;
      try {
        await api.uploadTranscript(materialIds, file);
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
  config,
  transcripts,
  keys,
  provider,
  providerLabel,
  onProvider,
  refresh,
}: {
  materialId: number;
  config: Config;
  transcripts: Transcript[];
  keys: StoredKey[];
  provider: string;
  providerLabel: (name: string) => string;
  onProvider: (name: string) => void;
  refresh: () => Promise<void>;
}) {
  const actions = useTranscriptActions(provider, config, refresh);
  return (
    <div className="note-controls">
      <p className="muted">
        {howItWorks} 한 수업이 강의자료 여러 개에 걸치면 과목의 녹취 모아보기에서 자료를 함께 골라 올리세요.
      </p>
      <UploadForm
        label={`녹취 파일 (txt, srt, vtt · 최대 ${config.transcript_mb}MB)`}
        onUpload={(file) => actions.upload([materialId], file)}
      />
      {transcripts.some((t) => t.pending > 0) && (
        <ProviderField keys={keys} provider={provider} providerLabel={providerLabel} onProvider={onProvider} />
      )}
      {actions.error && <p className="error">{actions.error}</p>}
      {transcripts.length > 0 && (
        <ul className="list">
          {transcripts.map((t) => (
            <TranscriptRow
              key={t.id}
              {...actions.rowProps(t)}
              canPlace={keys.length > 0}
              title={
                t.materials.length > 1 ? (
                  <span className="row-title">
                    {t.name} · {t.materials.map((m) => m.name).join(' → ')}
                  </span>
                ) : undefined
              }
            />
          ))}
        </ul>
      )}
    </div>
  );
}

/** The course's transcripts: upload one for a lecture PDF of the course, and the list of all of them. */
export function CourseTranscripts({
  materials,
  config,
  transcripts,
  keys,
  providerLabel,
  refresh,
}: {
  materials: Material[];
  config: Config;
  transcripts: Transcript[];
  keys: StoredKey[];
  providerLabel: (name: string) => string;
  refresh: () => Promise<void>;
}) {
  const pdfs = materials.filter((m) => m.kind === 'pdf');
  const [chosen, setChosen] = usePickedPdfs(pdfs);
  const [provider, setProvider] = useState('');
  const actions = useTranscriptActions(provider || keys[0]?.provider || '', config, refresh);

  return (
    <section className="card">
      <h2>수업 녹취</h2>
      <p className="muted help">
        글과 순서로 쪽에 붙이고, 애매한 문단만 버튼을 눌러 AI로 정리합니다. 출석 부르기는 빼고 저장합니다.
      </p>
      {pdfs.length === 0 ? (
        <p className="muted">녹취는 PDF 강의자료와 짝지어 올립니다. 먼저 PDF 자료를 올려 주세요.</p>
      ) : (
        <UploadForm
          label={`녹취 파일 (txt, srt, vtt · 최대 ${config.transcript_mb}MB)`}
          disabled={chosen.length === 0}
          onUpload={(file) => actions.upload(chosen, file)}
        >
          <PdfPicker pdfs={pdfs} selected={chosen} max={config.transcript_materials} onChange={setChosen} />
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
              {...actions.rowProps(t)}
              title={
                <span className="row-title">
                  {t.name} ·{' '}
                  {t.materials.map((m, i) => (
                    <span key={m.id}>
                      {i > 0 && ' → '}
                      <a href={`#/materials/${m.id}`}>{m.name}</a>
                    </span>
                  ))}
                </span>
              }
              canPlace={keys.length > 0}
            />
          ))}
        </ul>
      )}
    </section>
  );
}

/** Where a remark of the course was said: its lecture and page, linked, and the transcript. */
export function courseRemark(r: Remark): ShownRemark {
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

/**
 * The course's transcripts: the list with their AI runs, then everything they say that the materials do not and
 * everything they say about the exam.
 */
export function RemarksPage({ id, config }: { id: number; config: Config }) {
  const { course, keys, error: courseError, refresh } = useCourseDetail(id);
  const [remarks, setRemarks] = useState<Remarks | null>(null);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    try {
      setRemarks(await api.remarks(id));
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [id]);

  // Read again whenever the transcripts change: one added, removed or placed further.
  const transcriptState = course?.transcripts.map((t) => `${t.id}:${t.status}:${t.pending}`).join(',') ?? '';
  // biome-ignore lint/correctness/useExhaustiveDependencies: transcriptState is what says the list changed
  useEffect(() => {
    void load();
  }, [load, transcriptState]);

  if (!course) return <CourseLoading error={courseError} />;
  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;

  return (
    <>
      <CourseHeader id={id} name={course.name} title="녹취 모아보기" current="remarks" />
      <CourseTranscripts
        materials={course.material_list}
        config={config}
        transcripts={course.transcripts}
        keys={keys}
        providerLabel={providerLabel}
        refresh={refresh}
      />
      {error && <p className="error">{error}</p>}
      {remarks && (
        <>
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
            <p className="muted help">"추정"은 AI로 정리하기 전에 글과 순서로 짐작한 것입니다.</p>
            {remarks.extra.length === 0 ? (
              <p className="muted">강의자료에 없는 말로 분류된 문단이 없습니다.</p>
            ) : (
              <RemarkList remarks={remarks.extra.map(courseRemark)} />
            )}
          </section>
        </>
      )}
    </>
  );
}
