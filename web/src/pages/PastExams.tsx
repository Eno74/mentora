import { type DragEvent, type FormEvent, useCallback, useEffect, useState, useSyncExternalStore } from 'react';
import { ApiError, api } from '../lib/api.ts';
import { AutoTextarea } from '../lib/AutoTextarea.tsx';
import { dateTime, failureText, modelText, problemText } from '../lib/messages.ts';
import type {
  CourseHomeDetail,
  PastExam,
  PastKind,
  PastMeta,
  PastOverview,
  PastQuestionKind,
  PastRunRequest,
  StoredKey,
} from '../lib/model.ts';
import {
  accuracyText,
  draftPastExams,
  draftProblem,
  isPicture,
  MAX_PAST_FILES,
  mergeDrafts,
  PAST_KINDS,
  PAST_TERMS,
  type PastDraft,
  type PictureGrouping,
  pastFileTaken,
  QUESTION_KINDS,
  splitDraft,
} from '../lib/pastExams.ts';
import { PredictDialog, predictPlanText } from '../lib/PastPredict.tsx';
import { type PastUpload, PastUploadQueue, type PastUploadState, pending, retryable } from '../lib/pastUploads.ts';
import { Dialog } from '../lib/popup.tsx';
import { ProviderPick, usePastProvider } from '../lib/ProviderPick.tsx';
import { Glyph } from '../lib/shell.tsx';
import { carriesFiles, droppedFiles, ignored } from '../lib/uploads.ts';

const POLL_MS = 2000;
/** What the file box takes: documents, texts and pictures of pages. */
const PAST_FILES = '.pdf,.hwp,.hwpx,.pptx,.txt,.md,.markdown,image/png,image/jpeg,image/webp';
/** Where past exams usually come from, offered as the student types. */
const CREDITS = ['에타', '직접 정리', '교수님 배포', '선배 족보'];

/** The one queue of the app: past exams being uploaded go on while the student moves to another page of it. */
export const pastUploads = new PastUploadQueue(api);

/** What reading a past exam's questions found and took, in a line. */
export function jobLine(exam: PastExam): string {
  const job = exam.job;
  if (job?.status !== 'done') return '';
  const tokens = job.input_tokens + job.output_tokens;
  const one = job.question_id > 0;
  const each =
    !one && job.questions > 0 ? ` · 문항당 약 ${Math.round(tokens / job.questions).toLocaleString('ko-KR')}` : '';
  const what = exam.origin === 'generated' ? '만드는 데' : one ? '문항 하나 다시 추출에' : '추출에';
  return `${what} ${tokens.toLocaleString('ko-KR')} 토큰(입력 ${job.input_tokens.toLocaleString('ko-KR')} · 출력 ${job.output_tokens.toLocaleString('ko-KR')})${each}${job.model ? ` · ${modelText(job.model)}` : ''}`;
}

/** Whether the reading of a past exam's questions is in the job queue: waiting there to start, or running. */
function reading(exam: PastExam): boolean {
  return exam.job?.status === 'queued' || exam.job?.status === 'running';
}

/**
 * The course's past exams on its exam page: uploading them, one or many at once, having their questions read (the
 * server reads them in the student's line, a few at a time, with the page open or not), answering a set or a mix, the
 * questions answered wrong, and the record of sittings.
 */
export function PastExamSection({
  courseId,
  course,
  keys,
  providerLabel,
}: {
  courseId: number;
  /** The course with its weeks and materials, for the scope of expected questions; null while it is read. */
  course: CourseHomeDetail | null;
  keys: StoredKey[];
  providerLabel: (name: string) => string;
}) {
  const [overview, setOverview] = useState<PastOverview | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [dialog, setDialog] = useState<'upload' | 'mix' | 'predict' | null>(null);
  const [provider, setProvider] = usePastProvider(keys);
  const uploads = useSyncExternalStore(pastUploads.subscribe, pastUploads.snapshot).filter(
    (u) => u.courseId === courseId,
  );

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

  // Each upload that gets in shows in the list, and again once the reading of its questions is asked for.
  const arrived = uploads.reduce((n, u) => n + (u.state !== 'done' ? 0 : u.asking ? 1 : 2), 0);
  useEffect(() => {
    if (arrived > 0) void refresh();
  }, [arrived, refresh]);
  // What is in is read by the server either way; files not sent yet go with the page.
  const sending = uploads.some(pending);
  useEffect(() => {
    if (!sending) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [sending]);

  const exams = overview?.exams ?? [];
  const lined = exams.some((e) => e.waiting > 0 || reading(e));
  useEffect(() => {
    if (!lined) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [lined, refresh]);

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
  const extract = (exam: PastExam) => void act(() => api.extractPastExam(exam.id, provider));
  // One after another, so they wait in the line in the order of the list.
  const extractAll = (list: PastExam[]) =>
    void act(async () => {
      let refused: unknown = null;
      for (const exam of list) {
        try {
          await api.extractPastExam(exam.id, provider);
        } catch (failure) {
          refused ??= failure;
        }
      }
      if (refused) throw refused;
    });
  const unread = exams.filter((e) => e.origin !== 'generated' && e.questions === 0 && e.waiting === 0 && !reading(e));
  const pastQuestions = exams.reduce((n, e) => n + (e.origin === 'generated' ? 0 : e.questions), 0);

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
          {course && (
            <button type="button" className="button" onClick={() => setDialog('predict')}>
              예상 문제 만들기
            </button>
          )}
          <button type="button" className="button button-primary" onClick={() => setDialog('upload')}>
            기출 올리기
          </button>
        </div>
      </div>
      {error && <p className="error">{error}</p>}
      {uploads.length > 0 && (
        <PastUploadPanel
          courseId={courseId}
          uploads={uploads}
          exams={exams}
          canRead={keys.length > 0}
          busy={busy}
          onExtract={extract}
          onRetryExtract={(upload) => void act(() => pastUploads.retryExtract(upload.key, provider))}
        />
      )}
      {overview === null && !error && <p className="muted">불러오는 중…</p>}
      {overview !== null && exams.length === 0 && uploads.length === 0 && (
        <p className="muted">
          지난 시험지(PDF·한글·사진)나 에타에서 복사한 글, 정리해 둔 마크다운을 올리면 문제를 문항으로 뽑아 한 문제씩
          풀고 채점받을 수 있습니다. 여러 개를 한꺼번에 올려도 됩니다.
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
            const active = reading(exam);
            const waiting = exam.waiting > 0;
            const canceled = exam.job?.error?.code === 'canceled';
            const generated = exam.origin === 'generated';
            const work = generated ? '만들기' : '추출';
            return (
              <li key={exam.id} className={generated ? 'row past-row past-row-predicted' : 'row past-row'}>
                <span className="past-row-text">
                  <span className="row-title">
                    {generated && <span className="badge badge-predict">예상</span>}{' '}
                    {generated ? exam.name : exam.label}{' '}
                    {exam.origin === 'paste' && <span className="badge badge-muted">붙여넣기</span>}{' '}
                    {exam.credit && <span className="badge badge-muted">출처 {exam.credit}</span>}
                  </span>
                  <span className="muted">
                    {!generated && exam.label !== exam.name && `${exam.name} · `}
                    {generated && exam.plan && `${predictPlanText(exam.plan, exam.questions === 0)} · `}
                    {exam.questions > 0
                      ? `문항 ${exam.questions}개 · ${accuracyText(exam.correct, exam.answered)}`
                      : waiting
                        ? `${work} 차례를 기다리는 중…`
                        : active
                          ? generated
                            ? '예상 문제를 만드는 중…'
                            : '문제를 추출하는 중…'
                          : generated
                            ? '아직 만들지 않았습니다'
                            : '아직 문제를 추출하지 않았습니다'}
                  </span>
                  {exam.job?.status === 'failed' && !waiting && !active && canceled && (
                    <span className="muted">{generated ? '만들기를' : '추출을'} 취소했습니다.</span>
                  )}
                  {exam.job?.status === 'failed' && !waiting && !active && !canceled && (
                    <span className="error">
                      {work} 실패: {failureText(exam.job)}
                    </span>
                  )}
                  {exam.job?.status === 'done' && exam.questions === 0 && !waiting && (
                    <span className="muted">
                      {generated
                        ? '문항을 만들지 못했습니다. 다시 만들어 보세요.'
                        : '문항을 찾지 못했습니다. 검토 화면에서 직접 넣거나 다시 추출하세요.'}
                    </span>
                  )}
                  {exam.pictures && exam.questions === 0 && !active && !waiting && (
                    <span className="muted">그림으로 된 기출이라 그림을 읽는 모델로 추출해야 합니다.</span>
                  )}
                </span>
                <span className="actions">
                  {exam.questions > 0 && (
                    <button
                      type="button"
                      className="button button-primary"
                      disabled={busy}
                      onClick={() => {
                        window.location.hash = `#/past/${exam.id}`;
                      }}
                    >
                      풀기
                    </button>
                  )}
                  {exam.questions === 0 && !active && !waiting && keys.length > 0 && (
                    <button
                      type="button"
                      className="button button-primary"
                      disabled={busy}
                      onClick={() => extract(exam)}
                    >
                      {generated ? '다시 만들기' : exam.job?.status === 'failed' ? '다시 추출' : '문제 추출'}
                    </button>
                  )}
                  {waiting && (
                    <span className="badge badge-queued">
                      {work} 대기 {exam.waiting}번째
                    </span>
                  )}
                  {active && <span className="badge badge-running">{generated ? '만드는 중' : '추출 중'}</span>}
                  {(waiting || active) && (
                    <button
                      type="button"
                      className="button button-quiet"
                      aria-label={`${exam.label} ${work} 취소`}
                      disabled={busy}
                      onClick={() => void act(() => api.stopPastExtract(exam.id))}
                    >
                      취소
                    </button>
                  )}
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
      {exams.some((e) => e.questions === 0 && e.origin !== 'generated') &&
        (keys.length === 0 ? (
          <p className="notice">
            문제를 추출하려면 API 키가 필요합니다. <a href="#/settings">설정에서 키 저장하기</a>
          </p>
        ) : (
          (keys.length > 1 || unread.length > 1) && (
            <div className="inline-form past-extract-all">
              {keys.length > 1 && (
                <ProviderPick
                  keys={keys}
                  value={provider}
                  providerLabel={providerLabel}
                  onChange={setProvider}
                  label="추출에 쓸 모델"
                />
              )}
              {unread.length > 1 && (
                <button type="button" className="button" disabled={busy} onClick={() => extractAll(unread)}>
                  추출 안 된 {unread.length}개 모두 추출
                </button>
              )}
            </div>
          )
        ))}
      {overview !== null && overview.runs.length > 0 && (
        <>
          <h3>풀이 기록</h3>
          <ul className="list past-runs">
            {overview.runs.map((run) => (
              <li key={run.id} className="row">
                <a
                  className="row-link"
                  href={
                    run.mode === 'set' && run.exam_id !== 0
                      ? `#/past/${run.exam_id}/${run.id}`
                      : `#/courses/${courseId}/solve/${run.id}`
                  }
                >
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
      {dialog === 'predict' && course && (
        <PredictDialog
          course={course}
          pastQuestions={pastQuestions}
          onClose={() => setDialog(null)}
          onStarted={() => {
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

const uploadText: Record<PastUploadState, string> = {
  waiting: '차례 기다림',
  uploading: '올리는 중',
  reading: '파일 읽는 중',
  done: '올림',
  failed: '실패',
};

const uploadBadge: Record<PastUploadState, string> = {
  waiting: 'badge-queued',
  uploading: 'badge-running',
  reading: 'badge-running',
  done: 'badge-done',
  failed: 'badge-failed',
};

/**
 * The past exams being uploaded to the course, one row each, with how far it got: its files going up, then the reading
 * of its questions on the server, and what failed with a way to try again.
 */
function PastUploadPanel({
  courseId,
  uploads,
  exams,
  canRead,
  busy,
  onExtract,
  onRetryExtract,
}: {
  courseId: number;
  uploads: PastUpload[];
  exams: PastExam[];
  canRead: boolean;
  busy: boolean;
  onExtract: (exam: PastExam) => void;
  onRetryExtract: (upload: PastUpload) => void;
}) {
  const going = uploads.filter(pending).length;
  return (
    <section className="past-uploads" aria-label="올리는 기출">
      <div className="past-uploads-head">
        <strong>
          {going > 0
            ? `기출 올리는 중 · ${uploads.length - going}/${uploads.length}`
            : `기출 올리기 끝 · ${uploads.length}개`}
        </strong>
        {going === 0 && (
          <button
            type="button"
            className="button button-quiet button-small"
            onClick={() => pastUploads.clearDone(courseId)}
          >
            닫기
          </button>
        )}
      </div>
      <p className="muted past-uploads-help">
        {going > 0
          ? '올리기는 이 창을 닫으면 멈춥니다. 다 올라간 기출의 문제 추출은 서버가 차례로 하니 페이지를 떠나도 됩니다.'
          : '문제 추출은 서버가 차례로 합니다. 페이지를 떠나도 계속됩니다.'}
      </p>
      <ul className="past-upload-list">
        {uploads.map((upload) => {
          const exam = exams.find((e) => e.id === upload.exam?.id) ?? upload.exam;
          const files = upload.draft.files;
          const percent = upload.size > 0 ? Math.round((upload.sent / upload.size) * 100) : 0;
          let state = '';
          let failed = false;
          if (upload.state === 'done' && exam) {
            if (upload.asking) state = '문제 추출 차례에 세우는 중…';
            else if (exam.waiting > 0) state = `추출 대기 ${exam.waiting}번째`;
            else if (reading(exam)) state = '문제 추출 중…';
            else if (exam.job?.status === 'done') state = `문항 ${exam.questions}개 추출`;
            else if (exam.job?.status === 'failed') {
              failed = exam.job.error?.code !== 'canceled';
              state = failed ? `추출 실패: ${failureText(exam.job)}` : '추출 취소함';
            } else if (!upload.provider) state = '올리기만 함';
          }
          return (
            <li key={upload.key} className="past-upload">
              <span className={`badge ${uploadBadge[upload.state]}`}>{uploadText[upload.state]}</span>
              <span className="past-upload-name" title={files.map((f) => f.name).join('\n')}>
                {upload.draft.meta.name}
                {files.length > 1 && <span className="muted"> · 사진 {files.length}장</span>}
              </span>
              {upload.state === 'uploading' && (
                <>
                  <progress
                    className="past-upload-progress"
                    max={100}
                    value={percent}
                    aria-label={`${upload.draft.meta.name} 올린 정도`}
                  />
                  <span className="muted past-upload-percent">{percent}%</span>
                </>
              )}
              {state && <span className={failed ? 'past-upload-problem' : 'past-upload-state'}>{state}</span>}
              {upload.pausedUntil > 0 && (
                <span className="past-upload-note muted">요청이 몰려 잠시 기다렸다가 이어서 올립니다.</span>
              )}
              {upload.problem && <span className="past-upload-problem">{problemText(upload.problem)}</span>}
              {upload.extractProblem && (
                <span className="past-upload-problem">
                  문제 추출을 시작하지 못했습니다. {problemText(upload.extractProblem)}
                </span>
              )}
              <span className="actions past-upload-actions">
                {retryable(upload) && (
                  <button
                    type="button"
                    className="button button-quiet button-small"
                    onClick={() => pastUploads.retry(upload.key)}
                  >
                    다시 올리기
                  </button>
                )}
                {upload.state === 'failed' && (
                  <button
                    type="button"
                    className="button button-quiet button-small"
                    aria-label={`${upload.draft.meta.name} 목록에서 빼기`}
                    onClick={() => pastUploads.remove(upload.key)}
                  >
                    빼기
                  </button>
                )}
                {canRead && upload.extractProblem && (
                  <button
                    type="button"
                    className="button button-quiet button-small"
                    disabled={busy}
                    onClick={() => onRetryExtract(upload)}
                  >
                    다시 추출
                  </button>
                )}
                {canRead && !upload.extractProblem && failed && exam && exam.questions === 0 && (
                  <button
                    type="button"
                    className="button button-quiet button-small"
                    disabled={busy}
                    onClick={() => onExtract(exam)}
                  >
                    다시 추출
                  </button>
                )}
              </span>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** "Leave as it is" in the controls that change the year, semester or kind of several drafts at once. */
const KEEP = '*';

function draftKey(draft: PastDraft): string {
  return draft.files.map((f) => `${f.name}/${f.size}/${f.lastModified}`).join('|');
}

/**
 * Uploading past exams: files (PDFs, HWP documents, texts or Markdown files, pictures of pages; several at once, mixed)
 * or text pasted in. Each exam of the files is filled in with its year, semester and kind from its name, to correct one
 * by one or several at once; pictures are made into exams by name, all into one, or one each, and can be put together
 * or apart by hand. Once confirmed the files go up on the app's queue (pastUploads) and, when asked for, their
 * questions wait in the student's line on the server.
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
  const [grouping, setGrouping] = useState<PictureGrouping>('name');
  const [drafts, setDrafts] = useState<PastDraft[]>([]);
  const [selected, setSelected] = useState<number[]>([]);
  const [bulk, setBulk] = useState({ year: '', term: KEEP, kind: KEEP });
  const [text, setText] = useState('');
  const [meta, setMeta] = useState<PastMeta>({ name: '', year: 0, term: '', kind: 'other', credit: '' });
  const [credit, setCredit] = useState('');
  const [extract, setExtract] = useState(keys.length > 0);
  const [over, setOver] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const take = (picked: File[]) => {
    const fresh = picked.filter(
      (f) =>
        !ignored(f.name) &&
        !files.some((g) => g.name === f.name && g.size === f.size && g.lastModified === f.lastModified),
    );
    const usable = fresh.filter(pastFileTaken);
    const room = Math.max(0, MAX_PAST_FILES - files.length);
    const added = usable.slice(0, room);
    const notes: string[] = [];
    const refused = fresh.filter((f) => !pastFileTaken(f));
    if (refused[0]) {
      notes.push(
        `올릴 수 없는 형식이라 ${refused.length}개를 뺐습니다(${refused[0].name}${refused.length > 1 ? ' 외' : ''}).`,
      );
    }
    if (usable.length > room) notes.push(`한 번에 ${MAX_PAST_FILES}개까지라 ${usable.length - room}개를 뺐습니다.`);
    setNotice(notes.join(' '));
    if (added.length === 0) return;
    setError('');
    setFiles([...files, ...added]);
    setDrafts([...drafts, ...draftPastExams(added, grouping)]);
    setSelected([]);
  };
  const drop = async (event: DragEvent) => {
    if (!carriesFiles(event.dataTransfer)) return;
    // Handled here: the window-wide drop of the inbox leaves it alone.
    event.preventDefault();
    setOver(false);
    take(await droppedFiles(event.dataTransfer));
  };

  const regroup = (next: PictureGrouping) => {
    setGrouping(next);
    setDrafts(draftPastExams(files, next, drafts));
    setSelected([]);
  };
  const edit = (indexes: number[], patch: Partial<PastMeta>) =>
    setDrafts(drafts.map((d, i) => (indexes.includes(i) ? { ...d, meta: { ...d.meta, ...patch }, edited: true } : d)));
  const leaveOut = (indexes: number[]) => {
    const gone = drafts.filter((_, i) => indexes.includes(i)).flatMap((d) => d.files);
    setDrafts(drafts.filter((_, i) => !indexes.includes(i)));
    setFiles(files.filter((f) => !gone.includes(f)));
    setSelected([]);
  };
  const targets = selected.length > 0 ? selected : drafts.map((_, i) => i);
  const applyBulk = () => {
    const patch: Partial<PastMeta> = {};
    if (bulk.year !== '') patch.year = Number(bulk.year) || 0;
    if (bulk.term !== KEEP) patch.term = bulk.term;
    if (bulk.kind !== KEEP) patch.kind = bulk.kind as PastKind;
    edit(targets, patch);
  };
  const pictures = files.filter(isPicture).length;
  const mergeable = selected.length > 1 && selected.every((i) => drafts[i]?.files.every(isPicture));
  const problems = drafts.map(draftProblem);
  const reads = extract && keys.length > 0 && provider !== '';

  const ready = tab === 'file' ? drafts.length > 0 && problems.every((p) => p === '') : text.trim() !== '';
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!ready) return;
    if (tab === 'file') {
      pastUploads.add(
        courseId,
        drafts.map((d) => ({ ...d, meta: { ...d.meta, credit } })),
        reads ? provider : '',
      );
      onDone();
      return;
    }
    setBusy(true);
    setError('');
    try {
      const exam = await api.pastePastExam(courseId, { ...meta, credit }, text);
      if (reads) {
        try {
          await api.extractPastExam(exam.id, provider);
        } catch (failure) {
          // The exam is in; why its questions are not being read shows where it is listed.
          window.alert(`기출은 올렸지만 문제 추출을 시작하지 못했습니다. ${problemText(failure)}`);
        }
      }
      onDone();
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };

  const count = tab === 'file' ? drafts.length : 1;
  const metaFields = (value: PastMeta, onChange: (patch: Partial<PastMeta>) => void, placeholder: string) => (
    <div className="inline-form past-meta">
      <label className="field past-meta-name">
        <span>이름</span>
        <input
          type="text"
          value={value.name}
          maxLength={120}
          placeholder={placeholder}
          onChange={(e) => onChange({ name: e.target.value })}
        />
      </label>
      <label className="field past-meta-short past-meta-year">
        <span>연도</span>
        <input
          type="number"
          inputMode="numeric"
          min={1990}
          max={2100}
          value={value.year || ''}
          placeholder="모름"
          onChange={(e) => onChange({ year: Number(e.target.value) || 0 })}
        />
      </label>
      <label className="field past-meta-short">
        <span>학기</span>
        <select value={value.term} onChange={(e) => onChange({ term: e.target.value })}>
          {PAST_TERMS.map(([term, label]) => (
            <option key={term} value={term}>
              {label}
            </option>
          ))}
        </select>
      </label>
      <label className="field past-meta-short">
        <span>시험 종류</span>
        <select value={value.kind} onChange={(e) => onChange({ kind: e.target.value as PastKind })}>
          {PAST_KINDS.map(([kind, label]) => (
            <option key={kind} value={kind}>
              {label}
            </option>
          ))}
        </select>
      </label>
    </div>
  );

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
          <>
            <label
              className={`drop${drafts.length > 0 ? ' past-drop-more' : ''}${over ? ' drop-over' : ''}`}
              onDragOver={(event) => {
                if (!carriesFiles(event.dataTransfer)) return;
                event.preventDefault();
                setOver(true);
              }}
              onDragLeave={() => setOver(false)}
              onDrop={(event) => void drop(event)}
            >
              <Glyph name="upload" size={22} />
              <span className="drop-title">
                {drafts.length === 0
                  ? '파일을 끌어 놓거나 눌러서 고르기'
                  : `파일 ${files.length}개 · 기출 ${drafts.length}개 — 더 놓거나 눌러서 추가`}
              </span>
              {drafts.length === 0 && (
                <span className="muted">
                  여러 개를 한꺼번에: PDF · 한글(hwp·hwpx) · 텍스트(.txt·.md) · 쪽을 찍은 사진. 섞여 있어도 됩니다.
                </span>
              )}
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
            {notice && <p className="muted help">{notice}</p>}
            {drafts.length > 0 && (
              <>
                <p className="muted help">
                  연도·학기·시험 종류는 파일 이름에서 짐작해 채웠습니다. 다르면 하나씩, 또는 골라서 한 번에 고치세요.
                </p>
                {pictures > 1 && (
                  <label className="field past-group">
                    <span>사진 묶기</span>
                    <select value={grouping} onChange={(e) => regroup(e.target.value as PictureGrouping)}>
                      <option value="name">이름이 같은 사진끼리 시험 하나로</option>
                      <option value="one">사진을 모두 시험 하나로</option>
                      <option value="each">사진 한 장이 시험 하나</option>
                    </select>
                  </label>
                )}
                {drafts.length > 1 && (
                  <fieldset className="past-bulk">
                    <legend className="sr-only">한 번에 고치기</legend>
                    <label className="check past-bulk-all">
                      <input
                        type="checkbox"
                        checked={selected.length === drafts.length}
                        onChange={(e) => setSelected(e.target.checked ? drafts.map((_, i) => i) : [])}
                      />
                      <span>{selected.length > 0 ? `${selected.length}개 고름` : '모두 고르기'}</span>
                    </label>
                    <div className="inline-form past-meta">
                      <label className="field past-meta-short past-meta-year">
                        <span>연도</span>
                        <input
                          type="number"
                          inputMode="numeric"
                          min={1990}
                          max={2100}
                          value={bulk.year}
                          placeholder="그대로"
                          aria-label="한 번에 바꿀 연도"
                          onChange={(e) => setBulk({ ...bulk, year: e.target.value })}
                        />
                      </label>
                      <label className="field past-meta-short">
                        <span>학기</span>
                        <select
                          value={bulk.term}
                          aria-label="한 번에 바꿀 학기"
                          onChange={(e) => setBulk({ ...bulk, term: e.target.value })}
                        >
                          <option value={KEEP}>그대로</option>
                          {PAST_TERMS.map(([term, label]) => (
                            <option key={term} value={term}>
                              {label}
                            </option>
                          ))}
                        </select>
                      </label>
                      <label className="field past-meta-short">
                        <span>시험 종류</span>
                        <select
                          value={bulk.kind}
                          aria-label="한 번에 바꿀 시험 종류"
                          onChange={(e) => setBulk({ ...bulk, kind: e.target.value })}
                        >
                          <option value={KEEP}>그대로</option>
                          {PAST_KINDS.map(([kind, label]) => (
                            <option key={kind} value={kind}>
                              {label}
                            </option>
                          ))}
                        </select>
                      </label>
                      <button
                        type="button"
                        className="button"
                        disabled={bulk.year === '' && bulk.term === KEEP && bulk.kind === KEEP}
                        onClick={applyBulk}
                      >
                        {selected.length > 0 ? `고른 ${selected.length}개에 적용` : '모두에 적용'}
                      </button>
                    </div>
                    {selected.length > 0 && (
                      <div className="actions">
                        {mergeable && (
                          <button
                            type="button"
                            className="button button-small"
                            onClick={() => {
                              setDrafts(mergeDrafts(drafts, selected));
                              setSelected([]);
                            }}
                          >
                            고른 사진을 시험 하나로 묶기
                          </button>
                        )}
                        <button
                          type="button"
                          className="button button-quiet button-small"
                          onClick={() => leaveOut(selected)}
                        >
                          고른 {selected.length}개 빼기
                        </button>
                      </div>
                    )}
                  </fieldset>
                )}
                <ul className="past-drafts" aria-label="올릴 기출">
                  {drafts.map((draft, i) => {
                    const [first] = draft.files;
                    const title = draft.meta.name || first?.name || '';
                    const problem = problems[i];
                    return (
                      <li key={draftKey(draft)} className="past-draft">
                        <div className="past-draft-head">
                          {drafts.length > 1 && (
                            <input
                              type="checkbox"
                              checked={selected.includes(i)}
                              aria-label={`${title} 고르기`}
                              onChange={(e) =>
                                setSelected(e.target.checked ? [...selected, i] : selected.filter((x) => x !== i))
                              }
                            />
                          )}
                          <span className="past-draft-files" title={draft.files.map((f) => f.name).join('\n')}>
                            {draft.files.length > 1
                              ? `사진 ${draft.files.length}장 · ${first?.name} 외`
                              : (first?.name ?? '')}
                          </span>
                          {draft.files.length > 1 && (
                            <button
                              type="button"
                              className="button button-quiet button-small"
                              onClick={() => {
                                setDrafts(splitDraft(drafts, i));
                                setSelected([]);
                              }}
                            >
                              한 장씩 나누기
                            </button>
                          )}
                          <button
                            type="button"
                            className="button button-quiet button-small"
                            aria-label={`${title} 빼기`}
                            onClick={() => leaveOut([i])}
                          >
                            빼기
                          </button>
                        </div>
                        {metaFields(draft.meta, (patch) => edit([i], patch), '파일 이름')}
                        {problem && <p className="error">{problemText(new ApiError(0, problem))}</p>}
                      </li>
                    );
                  })}
                </ul>
              </>
            )}
          </>
        ) : (
          <>
            <label className="field past-paste">
              <span>기출 글</span>
              <AutoTextarea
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
            {metaFields(meta, (patch) => setMeta({ ...meta, ...patch }), '붙여넣은 기출')}
          </>
        )}
        <label className="field past-credit">
          <span>출처 (선택{tab === 'file' && drafts.length > 1 ? ', 모두에' : ''})</span>
          <input
            type="text"
            list="past-credits"
            value={credit}
            maxLength={60}
            placeholder="에타, 직접 정리 …"
            onChange={(e) => setCredit(e.target.value)}
          />
          <datalist id="past-credits">
            {CREDITS.map((c) => (
              <option key={c} value={c} />
            ))}
          </datalist>
        </label>
        {keys.length === 0 ? (
          <p className="muted help">
            문제 추출은 API 키가 있어야 합니다. 지금은 올리기만 하고, <a href="#/settings">설정에서 키를 저장</a>한 뒤
            추출할 수 있습니다.
          </p>
        ) : (
          <div className="inline-form past-extract">
            <label className="check">
              <input type="checkbox" checked={extract} onChange={(e) => setExtract(e.target.checked)} />
              <span>
                올린 뒤 바로 문제 추출 (내 API 키 사용
                {count > 1 ? ', 서버가 한두 개씩 차례로 — 페이지를 떠나도 계속' : ''})
              </span>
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
            {busy ? '올리는 중…' : `${count > 1 ? `기출 ${count}개 ` : ''}${reads ? '올리고 문제 추출' : '올리기'}`}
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
