import { useCallback, useEffect, useState, useSyncExternalStore } from 'react';
import { ApiError, api } from '../lib/api.ts';
import { today } from '../lib/dates.ts';
import { failureText, isActive, modelText, problemText, statusText } from '../lib/messages.ts';
import type {
  Config,
  Inbox,
  InboxBy,
  InboxChoice,
  InboxCourse,
  InboxItem,
  InboxKind,
  InboxResult,
  StoredKey,
} from '../lib/model.ts';
import { UploadZone, uploads } from '../lib/Uploads.tsx';
import { PdfPicker } from './Transcripts.tsx';

const POLL_MS = 2000;

const KIND_TEXT: Record<InboxKind, string> = {
  material: '강의자료',
  transcript: '녹취',
  syllabus: '강의계획서',
  timetable: '시간표 캡처',
};

const BY_TEXT: Record<InboxBy, string> = { user: '직접', rule: '규칙', model: 'AI', '': '' };

/** The choice the student made so far, which a correction of one value keeps. */
function currentChoice(item: InboxItem): InboxChoice {
  return {
    kind: item.kind_by === 'user' ? item.kind : '',
    course_id: item.course_by === 'user' ? item.course_id : 0,
    week: item.week_by === 'user' ? item.week : -1,
    material_ids: item.material_by === 'user' ? item.material_ids : null,
  };
}

/** Whether the rules (and a model) left the file's course or week open, so a model may be asked. */
function needsModel(item: InboxItem): boolean {
  if (item.course_by === 'user' && (item.week_by === 'user' || item.no_week_table)) return false;
  if (item.course_id === 0) return true;
  const weekly = item.kind === 'material' || item.kind === 'transcript';
  return weekly && !item.no_week_table && item.week === 0 && item.week_by !== 'user';
}

/** A guess under this is shown as one to check. */
const SURE = 0.5;

/** What applying a file did, in words; '' when it was applied. */
function resultText(result: InboxResult): string {
  if (result.ok) return '';
  if (
    (result.kind === 'syllabus' || result.kind === 'timetable') &&
    ['unknown_provider', 'key_missing'].includes(result.code ?? '')
  ) {
    return '강의계획서와 시간표 캡처는 내 API 키로 읽습니다. 설정에서 키를 저장한 뒤 적용하세요.';
  }
  if (result.code === 'internal') return '적용하지 못했습니다. 다시 시도하세요.';
  return problemText(new ApiError(0, result.code ?? 'unknown'));
}

/**
 * The files dropped in, before any of them reaches a course: what each is, its course and week and why they were
 * guessed, least sure first. The student corrects what is wrong and applies one file or all of them.
 */
export function InboxPage({ config }: { config: Config }) {
  const [inbox, setInbox] = useState<Inbox | null>(null);
  const [keys, setKeys] = useState<StoredKey[]>([]);
  const [provider, setProvider] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  /** Why the last apply left a file waiting, by file. */
  const [left, setLeft] = useState<Record<number, string>>({});
  const [applied, setApplied] = useState<InboxResult[]>([]);
  const arrived = useSyncExternalStore(uploads.subscribe, () => uploads.arrived);

  const refresh = useCallback(async () => {
    try {
      setInbox(await api.inbox());
    } catch (failure) {
      setError(problemText(failure));
    }
  }, []);

  // Read again whenever another dropped file arrives.
  useEffect(() => {
    void arrived;
    void refresh();
  }, [arrived, refresh]);

  useEffect(() => {
    api.keys().then(
      (list) => {
        setKeys(list);
        setProvider((current) => current || (list[0]?.provider ?? ''));
      },
      () => {},
    );
  }, []);

  const sorting = inbox?.job ? isActive(inbox.job) : false;
  useEffect(() => {
    if (!sorting) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [sorting, refresh]);

  if (inbox === null) {
    return error ? <p className="error">{error}</p> : <p className="muted">불러오는 중…</p>;
  }

  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;
  const courseOf = (id: number) => inbox.courses.find((c) => c.id === id);
  const open = inbox.items.filter(needsModel);
  const syllabi = inbox.items.filter((i) => i.kind === 'syllabus' || i.kind === 'timetable');

  const choose = async (item: InboxItem, patch: Partial<InboxChoice>) => {
    setError('');
    try {
      setInbox(await api.setInboxChoice(item.id, { ...currentChoice(item), ...patch }));
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  const apply = async (ids: number[]) => {
    setBusy(true);
    setError('');
    try {
      const { results } = await api.applyInbox(ids, provider, today());
      setLeft((current) => {
        const next = { ...current };
        for (const r of results) {
          if (r.ok) delete next[r.id];
          else next[r.id] = resultText(r);
        }
        return next;
      });
      setApplied((current) => [...current, ...results.filter((r) => r.ok)]);
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  const discard = async (item: InboxItem) => {
    if (!window.confirm(`"${item.name}"을(를) 올린 파일에서 지울까요?`)) return;
    try {
      await api.discardInbox(item.id);
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  const askModel = async () => {
    setError('');
    try {
      await api.sortInbox(provider);
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  return (
    <>
      <h1>올린 파일 정리</h1>
      <p className="muted">
        파일마다 종류·과목·주차를 알아서 정해 두었습니다. 확신이 낮은 것이 위에 있습니다. 틀린 칸은 고치고 적용하세요.
        적용하기 전에는 어느 과목에도 들어가지 않습니다.
      </p>
      <UploadZone config={config} />
      {error && <p className="error">{error}</p>}
      <AppliedNotice results={applied} courseOf={courseOf} onDismiss={() => setApplied([])} />

      {inbox.items.length === 0 ? (
        <p className="muted">정리할 파일이 없습니다.</p>
      ) : (
        <section className="card">
          {syllabi.length > 0 && (
            <div className="notice">
              강의계획서가 섞여 있습니다. 나머지 파일의 주차는 그 계획서의 주차표로 미리 맞춰 두었습니다.{' '}
              {keys.length === 0 ? (
                <>
                  강의계획서는 내 API 키로 읽고 확인 화면에서 저장합니다. <a href="#/settings">설정에서 키 저장하기</a>
                </>
              ) : (
                <>
                  강의계획서를 먼저 적용하면 내 API 키로 읽기 시작하고, 끝나면 확인하고 저장합니다.{' '}
                  <button
                    type="button"
                    className="button"
                    disabled={busy}
                    onClick={() => apply(syllabi.map((i) => i.id))}
                  >
                    강의계획서 먼저 적용
                  </button>
                </>
              )}
            </div>
          )}
          <div className="inbox-bar">
            <ModelSort
              open={open.length}
              keys={keys}
              provider={provider}
              providerLabel={providerLabel}
              onProvider={setProvider}
              job={inbox.job}
              onStart={askModel}
            />
            <button
              type="button"
              className="button button-primary"
              disabled={busy}
              onClick={() => apply(inbox.items.map((i) => i.id))}
            >
              모두 적용 ({inbox.items.length}개)
            </button>
          </div>
          <div className="inbox-scroll">
            <table className="inbox-table">
              <thead>
                <tr>
                  <th>파일</th>
                  <th>종류</th>
                  <th>과목</th>
                  <th>주차</th>
                  <th>근거</th>
                  <th>확신도</th>
                  <th>
                    <span className="sr-only">동작</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {inbox.items.map((item) => (
                  <InboxRow
                    key={item.id}
                    item={item}
                    inbox={inbox}
                    maxPdfs={config.transcript_materials}
                    problem={left[item.id] ?? ''}
                    busy={busy}
                    onChoose={(patch) => choose(item, patch)}
                    onApply={() => apply([item.id])}
                    onDiscard={() => discard(item)}
                  />
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
    </>
  );
}

/** Asks a model about the files the rules could not place, with the student's key, on their button. */
function ModelSort({
  open,
  keys,
  provider,
  providerLabel,
  onProvider,
  job,
  onStart,
}: {
  open: number;
  keys: StoredKey[];
  provider: string;
  providerLabel: (name: string) => string;
  onProvider: (name: string) => void;
  job: Inbox['job'];
  onStart: () => void;
}) {
  if (job && isActive(job)) {
    return (
      <p className="muted inbox-model">
        <span className="badge badge-running">{statusText(job.status)}</span> AI가 모르는 파일 {open}개를 보는 중…
      </p>
    );
  }
  const failed = job?.status === 'failed' ? failureText(job) : '';
  if (open === 0) {
    return <p className="muted inbox-model">모든 파일의 과목과 주차가 정해졌습니다.</p>;
  }
  if (keys.length === 0) {
    return (
      <p className="muted inbox-model">
        과목·주차를 못 정한 파일 {open}개는 직접 골라 주세요. API 키를 저장하면 AI에게 물어볼 수 있습니다.
      </p>
    );
  }
  return (
    <div className="inline-form inbox-model">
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
      <button type="button" className="button" onClick={onStart}>
        {failed ? '다시 시도' : `모르는 ${open}개만 AI에게 묻기`}
      </button>
      {failed && <span className="error">{failed}</span>}
    </div>
  );
}

function Tag({ by }: { by: InboxBy }) {
  if (!by) return null;
  return <span className={`inbox-by inbox-by-${by}`}>{BY_TEXT[by]}</span>;
}

function weekLabel(course: InboxCourse | undefined, week: number): string {
  const w = course?.weeks.find((x) => x.week === week);
  if (!w) return `${week}주차`;
  return `${week}주차${w.date ? ` · ${w.date.slice(5).replace('-', '/')}` : ''}${w.topic ? ` · ${w.topic}` : ''}`;
}

function InboxRow({
  item,
  inbox,
  maxPdfs,
  problem,
  busy,
  onChoose,
  onApply,
  onDiscard,
}: {
  item: InboxItem;
  inbox: Inbox;
  /** How many PDFs one transcript may go with. */
  maxPdfs: number;
  problem: string;
  busy: boolean;
  onChoose: (patch: Partial<InboxChoice>) => void;
  onApply: () => void;
  onDiscard: () => void;
}) {
  const course = inbox.courses.find((c) => c.id === item.course_id);
  const weekly = item.kind === 'material' || item.kind === 'transcript';
  const unsure = item.confidence < SURE;
  const pairs = inbox.items.filter((i) => item.pair_item_ids.includes(i.id));
  const weekValue = item.week === 0 && item.week_by !== 'user' ? 'unknown' : String(item.week);

  return (
    <tr className={unsure ? 'inbox-unsure' : undefined}>
      <td className="inbox-file">
        <span className="row-title">{item.name}</span>
        <span className="muted">
          {item.format.toUpperCase()}
          {item.pages > 0 && ` · ${item.pages}쪽`}
          {item.taken_at && ` · 녹음 ${item.taken_at}`}
        </span>
      </td>
      <td>
        <select
          aria-label={`${item.name}의 종류`}
          value={item.kind}
          onChange={(e) => onChoose({ kind: e.target.value as InboxKind })}
        >
          {item.kinds.map((k) => (
            <option key={k} value={k}>
              {KIND_TEXT[k]}
            </option>
          ))}
        </select>
        <Tag by={item.kind_by} />
      </td>
      <td>
        <select
          aria-label={`${item.name}의 과목`}
          value={item.course_id}
          // Another course has other weeks and other PDFs: those go back to the guess.
          onChange={(e) => onChoose({ course_id: Number(e.target.value), week: -1, material_ids: null })}
        >
          {item.course_id === 0 && <option value={0}>모름 · 골라 주세요</option>}
          {inbox.courses.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
        <Tag by={item.course_by} />
      </td>
      <td>
        {!weekly || item.course_id === 0 ? (
          <span className="muted">—</span>
        ) : item.no_week_table ? (
          <span className="muted">강의계획서 없음 · 비워 둠</span>
        ) : (
          <>
            <select
              aria-label={`${item.name}의 주차`}
              value={weekValue}
              onChange={(e) => onChoose({ week: Number(e.target.value) })}
            >
              {weekValue === 'unknown' && <option value="unknown">모름</option>}
              <option value={0}>주차 없음</option>
              {course?.weeks.map((w) => (
                <option key={w.week} value={w.week}>
                  {weekLabel(course, w.week)}
                </option>
              ))}
            </select>
            <Tag by={item.week_by} />
            {course?.from_syllabus && <span className="muted">함께 올린 강의계획서 기준</span>}
            {item.suggested_week > 0 && (
              <span className="inbox-suggest">
                <span className="inbox-by inbox-by-model">추정</span> {item.suggested_week}주차{' '}
                <button
                  type="button"
                  className="button button-quiet"
                  onClick={() => onChoose({ week: item.suggested_week, material_ids: null })}
                >
                  이 주차로
                </button>
              </span>
            )}
          </>
        )}
        {item.kind === 'transcript' && item.course_id !== 0 && (
          <TranscriptPair
            item={item}
            course={course}
            pairNames={pairs.map((p) => p.name)}
            max={maxPdfs}
            onChoose={onChoose}
          />
        )}
      </td>
      <td className="inbox-reason">{item.reason}</td>
      <td>
        <span className={unsure ? 'inbox-confidence inbox-confidence-low' : 'inbox-confidence'}>
          {Math.round(item.confidence * 100)}%
        </span>
        {unsure && <span className="muted">확인 필요</span>}
      </td>
      <td>
        <span className="actions inbox-actions">
          <button type="button" className="button" disabled={busy || item.course_id === 0} onClick={onApply}>
            적용
          </button>
          <button type="button" className="button button-quiet" onClick={onDiscard}>
            버리기
          </button>
        </span>
        {problem && <span className="error inbox-problem">{problem}</span>}
      </td>
    </tr>
  );
}

/**
 * The lecture PDFs a transcript goes with, in the order the class went through them: those of its week, chosen with
 * the week, or those the student ticks; PDFs waiting here for the same week go along when applied together.
 */
function TranscriptPair({
  item,
  course,
  pairNames,
  max,
  onChoose,
}: {
  item: InboxItem;
  course: InboxCourse | undefined;
  pairNames: string[];
  max: number;
  onChoose: (patch: Partial<InboxChoice>) => void;
}) {
  const materials = course?.materials ?? [];
  const names = [
    ...item.material_ids.map((id) => materials.find((m) => m.id === id)?.name ?? ''),
    ...pairNames.map((n) => `${n} (함께 적용)`),
  ].filter(Boolean);
  if (materials.length === 0 && pairNames.length === 0) {
    return <span className="muted inbox-pair">같이 볼 강의 PDF가 없습니다. PDF를 먼저 올리세요.</span>;
  }
  return (
    <details className="inbox-pair">
      <summary>
        <span className="muted">같이 볼 PDF</span> {names.length > 0 ? names.join(' → ') : '골라 주세요'}{' '}
        <Tag by={item.material_by} />
      </summary>
      {materials.length > 0 && (
        <PdfPicker
          pdfs={materials}
          selected={item.material_ids}
          max={max}
          onChange={(ids) => onChoose({ material_ids: ids })}
        />
      )}
    </details>
  );
}

/** What the last applies put where, with the buttons that start the costly work left to the student. */
function AppliedNotice({
  results,
  courseOf,
  onDismiss,
}: {
  results: InboxResult[];
  courseOf: (id: number) => InboxCourse | undefined;
  onDismiss: () => void;
}) {
  if (results.length === 0) return null;
  const courses = [...new Set(results.map((r) => r.course_id))];
  const transcripts = results.filter((r) => r.kind === 'transcript').length;
  const reads = results.filter((r) => r.job_id);
  return (
    <div className="notice">
      <p>
        {results.length}개를 과목에 넣었습니다:{' '}
        {courses.map((id, i) => (
          <span key={id}>
            {i > 0 && ', '}
            <a href={`#/courses/${id}`}>{courseOf(id)?.name ?? '과목'}</a>
          </span>
        ))}
        .{transcripts > 0 && ' 녹취를 쪽에 붙이는 일과 노트 만들기는 과목 화면에서 버튼을 눌러 시작합니다.'}
      </p>
      {reads.map((r) => (
        <p key={r.id}>
          강의계획서를 읽는 중입니다.{' '}
          <a href={`#/courses/${r.course_id}/import/${r.job_id}`}>끝나면 확인하고 저장하기</a>
        </p>
      ))}
      <button type="button" className="button button-quiet" onClick={onDismiss}>
        닫기
      </button>
    </div>
  );
}
