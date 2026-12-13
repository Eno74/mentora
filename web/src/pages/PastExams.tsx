import { type DragEvent, type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { dateTime, failureText, modelText, problemText } from '../lib/messages.ts';
import type {
  PastExam,
  PastKind,
  PastMeta,
  PastOverview,
  PastQuestionKind,
  PastRunRequest,
  StoredKey,
} from '../lib/model.ts';
import { accuracyText, guessPastMeta, PAST_KINDS, PAST_TERMS, QUESTION_KINDS } from '../lib/pastExams.ts';
import { Dialog } from '../lib/popup.tsx';
import { Glyph } from '../lib/shell.tsx';

const POLL_MS = 2000;
const PROVIDER_KEY = 'mentora.past.provider';
/** What the file box takes: documents, texts and pictures of pages. */
const PAST_FILES = '.pdf,.hwp,.hwpx,.pptx,.txt,.md,.markdown,image/png,image/jpeg,image/webp';
const PICTURE = /^image\/(png|jpeg|webp)$/;
/** Where past exams usually come from, offered as the student types. */
const CREDITS = ['에타', '직접 정리', '교수님 배포', '선배 족보'];

/** The provider whose key reads and marks past exams: the one picked last, else the first with a key. */
export function usePastProvider(keys: StoredKey[]): [string, (provider: string) => void] {
  const [picked, setPicked] = useState(() => localStorage.getItem(PROVIDER_KEY) ?? '');
  const provider = keys.some((k) => k.provider === picked) ? picked : (keys[0]?.provider ?? '');
  const pick = (name: string) => {
    localStorage.setItem(PROVIDER_KEY, name);
    setPicked(name);
  };
  return [provider, pick];
}

export function ProviderPick({
  keys,
  value,
  providerLabel,
  onChange,
  label = '제공자',
}: {
  keys: StoredKey[];
  value: string;
  providerLabel: (name: string) => string;
  onChange: (name: string) => void;
  label?: string;
}) {
  return (
    <label className="field past-provider">
      <span>{label}</span>
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {keys.map((key) => (
          <option key={key.provider} value={key.provider}>
            {providerLabel(key.provider)} · {modelText(key.model)}
          </option>
        ))}
      </select>
    </label>
  );
}

/** What reading a past exam's questions found and took, in a line. */
export function jobLine(exam: PastExam): string {
  const job = exam.job;
  if (job?.status !== 'done') return '';
  const tokens = job.input_tokens + job.output_tokens;
  const each = job.questions > 0 ? ` · 문항당 약 ${Math.round(tokens / job.questions).toLocaleString('ko-KR')}` : '';
  return `추출에 ${tokens.toLocaleString('ko-KR')} 토큰(입력 ${job.input_tokens.toLocaleString('ko-KR')} · 출력 ${job.output_tokens.toLocaleString('ko-KR')})${each}${job.model ? ` · ${modelText(job.model)}` : ''}`;
}

/**
 * The course's past exams on its exam page: uploading one, having its questions read, answering a set or a mix, the
 * questions answered wrong, and the record of sittings.
 */
export function PastExamSection({
  courseId,
  keys,
  providerLabel,
}: {
  courseId: number;
  keys: StoredKey[];
  providerLabel: (name: string) => string;
}) {
  const [overview, setOverview] = useState<PastOverview | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [dialog, setDialog] = useState<'upload' | 'mix' | null>(null);
  const [provider, setProvider] = usePastProvider(keys);

  const refresh = useCallback(async () => {
    try {
      setOverview(await api.pastExams(courseId));
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [courseId]);
  useEffect(() => {
    void refresh();
  }, [refresh]);

  const reading = overview?.exams.some((e) => e.job?.status === 'queued' || e.job?.status === 'running') ?? false;
  useEffect(() => {
    if (!reading) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [reading, refresh]);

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
  const start = async (request: PastRunRequest) => {
    setBusy(true);
    setError('');
    try {
      const run = await api.startPastRun(courseId, request);
      window.location.hash = `#/courses/${courseId}/solve/${run.id}`;
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };
  const remove = (exam: PastExam) => {
    if (!window.confirm(`기출 "${exam.label}"과 그 문항, 풀이 기록을 모두 지울까요?`)) return;
    void act(() => api.deletePastExam(exam.id));
  };

  const exams = overview?.exams ?? [];
  return (
    <section className="card past-card" aria-label="기출문제">
      <div className="past-head">
        <h2>기출문제</h2>
        <div className="actions">
          {overview !== null && overview.questions > 0 && (
            <button type="button" className="button" disabled={busy} onClick={() => setDialog('mix')}>
              섞어서 풀기
            </button>
          )}
          <button type="button" className="button button-primary" onClick={() => setDialog('upload')}>
            기출 올리기
          </button>
        </div>
      </div>
      {error && <p className="error">{error}</p>}
      {overview === null && !error && <p className="muted">불러오는 중…</p>}
      {overview !== null && exams.length === 0 && (
        <p className="muted">
          지난 시험지(PDF·한글·사진)나 에타에서 복사한 글, 정리해 둔 마크다운을 올리면 문제를 문항으로 뽑아 한 문제씩
          풀고 채점받을 수 있습니다.
        </p>
      )}
      {overview !== null && overview.questions > 0 && (
        <p className="past-stats">
          <span>
            세트 {exams.length}개 · 문항 {overview.questions}개
          </span>
          <span>{accuracyText(overview.correct, overview.answered)}</span>
          {overview.wrong > 0 && (
            <span className="past-wrong-links">
              <a href={`#/courses/${courseId}/past-wrong`}>틀린 문제 {overview.wrong}개 모아보기</a>
              <button
                type="button"
                className="button button-small"
                disabled={busy}
                onClick={() => void start({ mode: 'wrong' })}
              >
                다시 풀기
              </button>
            </span>
          )}
        </p>
      )}
      {exams.length > 0 && (
        <ul className="list past-list">
          {exams.map((exam) => {
            const active = exam.job?.status === 'queued' || exam.job?.status === 'running';
            return (
              <li key={exam.id} className="row past-row">
                <span className="past-row-text">
                  <span className="row-title">
                    {exam.label} {exam.origin === 'paste' && <span className="badge badge-muted">붙여넣기</span>}{' '}
                    {exam.credit && <span className="badge badge-muted">출처 {exam.credit}</span>}
                  </span>
                  <span className="muted">
                    {exam.label !== exam.name && `${exam.name} · `}
                    {exam.questions > 0
                      ? `문항 ${exam.questions}개 · ${accuracyText(exam.correct, exam.answered)}`
                      : active
                        ? '문제를 추출하는 중…'
                        : '아직 문제를 추출하지 않았습니다'}
                  </span>
                  {exam.job?.status === 'failed' && <span className="error">추출 실패: {failureText(exam.job)}</span>}
                  {exam.job?.status === 'done' && exam.questions === 0 && (
                    <span className="muted">문항을 찾지 못했습니다. 검토 화면에서 직접 넣거나 다시 추출하세요.</span>
                  )}
                  {exam.pictures && exam.questions === 0 && !active && (
                    <span className="muted">그림으로 된 기출이라 그림을 읽는 모델로 추출해야 합니다.</span>
                  )}
                </span>
                <span className="actions">
                  {exam.questions > 0 && (
                    <button
                      type="button"
                      className="button button-primary"
                      disabled={busy}
                      onClick={() => void start({ mode: 'set', exam_id: exam.id })}
                    >
                      풀기
                    </button>
                  )}
                  {exam.questions === 0 && !active && keys.length > 0 && (
                    <button
                      type="button"
                      className="button button-primary"
                      disabled={busy}
                      onClick={() => void act(() => api.extractPastExam(exam.id, provider))}
                    >
                      {exam.job?.status === 'failed' ? '다시 추출' : '문제 추출'}
                    </button>
                  )}
                  {active && <span className="badge badge-running">추출 중</span>}
                  <a className="button button-quiet" href={`#/courses/${courseId}/past/${exam.id}`}>
                    검토
                  </a>
                  <button
                    type="button"
                    className="button button-quiet"
                    aria-label={`${exam.label} 지우기`}
                    disabled={busy}
                    onClick={() => remove(exam)}
                  >
                    지우기
                  </button>
                </span>
              </li>
            );
          })}
        </ul>
      )}
      {exams.some((e) => e.questions === 0) &&
        (keys.length === 0 ? (
          <p className="notice">
            문제를 추출하려면 API 키가 필요합니다. <a href="#/settings">설정에서 키 저장하기</a>
          </p>
        ) : (
          keys.length > 1 && (
            <ProviderPick
              keys={keys}
              value={provider}
              providerLabel={providerLabel}
              onChange={setProvider}
              label="추출에 쓸 모델"
            />
          )
        ))}
      {overview !== null && overview.runs.length > 0 && (
        <>
          <h3>풀이 기록</h3>
          <ul className="list past-runs">
            {overview.runs.map((run) => (
              <li key={run.id} className="row">
                <a className="row-link" href={`#/courses/${courseId}/solve/${run.id}`}>
                  <span className="row-title">{run.title}</span>
                  <span className="muted">
                    {dateTime(run.created_at)} · {run.questions.length}문항 중 {run.answered}문항 풂 · 정답{' '}
                    {run.correct}개{run.partial > 0 && ` · 부분 정답 ${run.partial}개`}
                  </span>
                </a>
              </li>
            ))}
          </ul>
        </>
      )}

      {dialog === 'upload' && (
        <PastUploadDialog
          courseId={courseId}
          keys={keys}
          provider={provider}
          providerLabel={providerLabel}
          onProvider={setProvider}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            void refresh();
          }}
        />
      )}
      {dialog === 'mix' && overview !== null && (
        <PastMixDialog
          overview={overview}
          busy={busy}
          onClose={() => setDialog(null)}
          onStart={(request) => void start(request)}
        />
      )}
    </section>
  );
}

/**
 * Uploading a past exam: a file (a PDF, an HWP document, a text or Markdown file) or pictures of its pages, or text
 * pasted in, with its year, semester, kind and where it is from. The questions are read only when asked for.
 */
function PastUploadDialog({
  courseId,
  keys,
  provider,
  providerLabel,
  onProvider,
  onClose,
  onDone,
}: {
  courseId: number;
  keys: StoredKey[];
  provider: string;
  providerLabel: (name: string) => string;
  onProvider: (name: string) => void;
  onClose: () => void;
  onDone: () => void;
}) {
  const [tab, setTab] = useState<'file' | 'paste'>('file');
  const [files, setFiles] = useState<File[]>([]);
  const [text, setText] = useState('');
  const [meta, setMeta] = useState<PastMeta>({ name: '', year: 0, term: '', kind: 'other', credit: '' });
  const [extract, setExtract] = useState(keys.length > 0);
  const [over, setOver] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const take = (picked: File[]) => {
    if (picked.length === 0) return;
    if (picked.length > 1 && !picked.every((f) => PICTURE.test(f.type))) {
      setError('여러 개를 한 번에 올릴 수 있는 것은 쪽을 찍은 그림뿐입니다. 문서는 하나씩 올려 주세요.');
      return;
    }
    setError('');
    const sorted = [...picked].sort((a, b) => a.name.localeCompare(b.name, 'ko', { numeric: true }));
    const [first] = sorted;
    if (!first) return;
    setFiles(sorted);
    const guess = guessPastMeta(first.name);
    setMeta((m) => ({
      ...m,
      name: m.name || first.name.replace(/\.[A-Za-z0-9]{1,5}$/, ''),
      year: m.year || guess.year,
      term: m.term || guess.term,
      kind: m.kind === 'other' ? guess.kind : m.kind,
    }));
  };
  const drop = (event: DragEvent) => {
    event.preventDefault();
    setOver(false);
    take([...event.dataTransfer.files]);
  };

  const ready = tab === 'file' ? files.length > 0 : text.trim() !== '';
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!ready) return;
    setBusy(true);
    setError('');
    try {
      let exam: PastExam;
      if (tab === 'paste') {
        exam = await api.pastePastExam(courseId, meta, text);
      } else {
        const [first, ...rest] = files;
        if (!first) return;
        exam = await api.uploadPastExam(courseId, meta, first);
        try {
          for (const picture of rest) exam = await api.addPastPicture(exam.id, picture);
        } catch (failure) {
          // A set with only some of its pages would be read as if it were whole.
          await api.deletePastExam(exam.id).catch(() => {});
          throw failure;
        }
      }
      if (extract && provider) {
        try {
          await api.extractPastExam(exam.id, provider);
        } catch (failure) {
          // The exam is in; why its questions are not being read shows where it is listed.
          setError(problemText(failure));
          window.alert(`기출은 올렸지만 문제 추출을 시작하지 못했습니다. ${problemText(failure)}`);
        }
      }
      onDone();
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };

  return (
    <Dialog
      title="기출 올리기"
      className="add-dialog past-dialog"
      dirty={files.length > 0 || text !== ''}
      onClose={onClose}
    >
      <div className="segmented add-tabs" role="tablist">
        {(
          [
            ['file', '파일'],
            ['paste', '텍스트 붙여넣기'],
          ] as const
        ).map(([value, label]) => (
          <button
            key={value}
            type="button"
            role="tab"
            aria-selected={tab === value}
            className={tab === value ? 'add-tab add-tab-current' : 'add-tab'}
            onClick={() => setTab(value)}
          >
            {label}
          </button>
        ))}
      </div>
      <form onSubmit={submit}>
        {tab === 'file' ? (
          <label
            className={over ? 'drop drop-over' : 'drop'}
            onDragOver={(event) => {
              event.preventDefault();
              setOver(true);
            }}
            onDragLeave={() => setOver(false)}
            onDrop={drop}
          >
            <Glyph name="upload" size={22} />
            <span className="drop-title">
              {files[0] === undefined
                ? '파일을 끌어 놓거나 눌러서 고르기'
                : files.length === 1
                  ? files[0].name
                  : `${files[0].name} 외 ${files.length - 1}장`}
            </span>
            <span className="muted">PDF · 한글(hwp·hwpx) · 텍스트(.txt·.md) · 쪽을 찍은 사진 여러 장</span>
            <input
              type="file"
              className="drop-input"
              accept={PAST_FILES}
              multiple
              aria-label="기출 파일"
              onChange={(event) => {
                take([...(event.target.files ?? [])]);
                event.target.value = '';
              }}
            />
          </label>
        ) : (
          <label className="field past-paste">
            <span>기출 글</span>
            <textarea
              rows={10}
              value={text}
              placeholder={
                '에타에서 복사한 기출이나 정리해 둔 마크다운을 그대로 붙여 넣으세요.\n\n1. 스택과 큐의 차이를 설명하시오.\n정답: …'
              }
              onChange={(e) => setText(e.target.value)}
            />
            <span className="muted help">
              코드 블록(```), 표, 수식($x^2$)은 문항에 그대로 보입니다. 정답·해설이 글에 있으면 함께 가져옵니다.
            </span>
          </label>
        )}
        <div className="inline-form past-meta">
          <label className="field past-meta-name">
            <span>이름</span>
            <input
              type="text"
              value={meta.name}
              maxLength={120}
              placeholder={tab === 'paste' ? '붙여넣은 기출' : '파일 이름'}
              onChange={(e) => setMeta({ ...meta, name: e.target.value })}
            />
          </label>
          <label className="field past-meta-short">
            <span>연도</span>
            <input
              type="number"
              inputMode="numeric"
              min={1990}
              max={2100}
              value={meta.year || ''}
              placeholder="모름"
              onChange={(e) => setMeta({ ...meta, year: Number(e.target.value) || 0 })}
            />
          </label>
          <label className="field past-meta-short">
            <span>학기</span>
            <select value={meta.term} onChange={(e) => setMeta({ ...meta, term: e.target.value })}>
              {PAST_TERMS.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          <label className="field past-meta-short">
            <span>시험 종류</span>
            <select value={meta.kind} onChange={(e) => setMeta({ ...meta, kind: e.target.value as PastKind })}>
              {PAST_KINDS.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          <label className="field past-meta-name">
            <span>출처 (선택)</span>
            <input
              type="text"
              list="past-credits"
              value={meta.credit}
              maxLength={60}
              placeholder="에타, 직접 정리 …"
              onChange={(e) => setMeta({ ...meta, credit: e.target.value })}
            />
            <datalist id="past-credits">
              {CREDITS.map((c) => (
                <option key={c} value={c} />
              ))}
            </datalist>
          </label>
        </div>
        {keys.length === 0 ? (
          <p className="muted help">
            문제 추출은 API 키가 있어야 합니다. 지금은 올리기만 하고, <a href="#/settings">설정에서 키를 저장</a>한 뒤
            추출할 수 있습니다.
          </p>
        ) : (
          <div className="inline-form past-extract">
            <label className="check">
              <input type="checkbox" checked={extract} onChange={(e) => setExtract(e.target.checked)} />
              <span>올린 뒤 바로 문제 추출 (내 API 키 사용)</span>
            </label>
            {extract && (
              <ProviderPick
                keys={keys}
                value={provider}
                providerLabel={providerLabel}
                onChange={onProvider}
                label="모델"
              />
            )}
          </div>
        )}
        {error && <p className="error">{error}</p>}
        <div className="actions dialog-actions">
          <button type="button" className="button button-quiet" onClick={onClose}>
            취소
          </button>
          <button type="submit" className="button button-primary" disabled={busy || !ready}>
            {busy ? '올리는 중…' : extract && keys.length > 0 ? '올리고 문제 추출' : '올리기'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** Picking a mix: the years, kinds of exam, topics and kinds of question to draw from, and how many. */
function PastMixDialog({
  overview,
  busy,
  onClose,
  onStart,
}: {
  overview: PastOverview;
  busy: boolean;
  onClose: () => void;
  onStart: (request: PastRunRequest) => void;
}) {
  const [years, setYears] = useState<number[]>([]);
  const [kinds, setKinds] = useState<PastKind[]>([]);
  const [topics, setTopics] = useState<string[]>([]);
  const [types, setTypes] = useState<PastQuestionKind[]>([]);
  const [wrongOnly, setWrongOnly] = useState(false);
  const [limit, setLimit] = useState(20);
  const examKinds = PAST_KINDS.filter(([kind]) => overview.exams.some((e) => e.kind === kind && e.questions > 0));

  const submit = (event: FormEvent) => {
    event.preventDefault();
    onStart({ mode: wrongOnly ? 'wrong' : 'mix', years, kinds, topics, types, limit });
  };
  const group = <T extends string | number>(
    legend: string,
    options: [T, string][],
    chosen: T[],
    onChange: (next: T[]) => void,
  ) =>
    options.length > 1 && (
      <fieldset className="chips past-filter">
        <legend className="muted past-legend">{legend}</legend>
        {options.map(([value, label]) => (
          <button
            key={value}
            type="button"
            className="chip"
            aria-pressed={chosen.includes(value)}
            onClick={() => onChange(chosen.includes(value) ? chosen.filter((v) => v !== value) : [...chosen, value])}
          >
            {label}
          </button>
        ))}
      </fieldset>
    );

  return (
    <Dialog title="섞어서 풀기" className="add-dialog past-dialog" onClose={onClose}>
      <form onSubmit={submit}>
        <p className="muted">고르지 않은 항목은 전부 포함합니다. 문항 순서는 섞입니다.</p>
        {group(
          '연도',
          overview.years.map((y) => [y, `${y}`] as [number, string]),
          years,
          setYears,
        )}
        {group('시험', examKinds, kinds, setKinds)}
        {group(
          '주제',
          overview.topics.map((t) => [t, t] as [string, string]),
          topics,
          setTopics,
        )}
        {group('유형', QUESTION_KINDS, types, setTypes)}
        <div className="inline-form past-extract">
          {overview.wrong > 0 && (
            <label className="check">
              <input type="checkbox" checked={wrongOnly} onChange={(e) => setWrongOnly(e.target.checked)} />
              <span>틀린 문제만 ({overview.wrong}개)</span>
            </label>
          )}
          <label className="field past-meta-short">
            <span>문항 수</span>
            <select value={limit} onChange={(e) => setLimit(Number(e.target.value))}>
              <option value={10}>10문항</option>
              <option value={20}>20문항</option>
              <option value={30}>30문항</option>
              <option value={0}>전부</option>
            </select>
          </label>
        </div>
        <div className="actions dialog-actions">
          <button type="button" className="button button-quiet" onClick={onClose}>
            취소
          </button>
          <button type="submit" className="button button-primary" disabled={busy}>
            풀기 시작
          </button>
        </div>
      </form>
    </Dialog>
  );
}
