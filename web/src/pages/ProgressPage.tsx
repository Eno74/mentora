import { type KeyboardEvent, type PointerEvent, useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../lib/api.ts';
import { problemText } from '../lib/messages.ts';
import type { Config, InboxWeek, Progress, ProgressMaterial, ProgressTranscript, WeekPages } from '../lib/model.ts';
import { barBox, basisText, isEstimate, moveEdge, pageAt, pagesText } from '../lib/weekPages.ts';
import { CourseHeader, CourseLoading, useCourseDetail } from './CourseFrame.tsx';
import { ProviderField } from './Transcripts.tsx';

const TRANSCRIPT_STATUS: Record<ProgressTranscript['status'], string> = {
  used: '쪽 범위에 반영',
  waiting: '대기 · AI 짝짓기 차례 기다림',
  placing: '대기 · AI가 쪽에 붙이는 중',
  no_week: '주차를 몰라 빠짐',
  no_pages: '쪽에 붙은 문단이 없어 빠짐',
};

function weekName(weeks: readonly InboxWeek[], week: number): string {
  const w = weeks.find((x) => x.week === week);
  return `${week}주차${w?.topic ? ` · ${w.topic}` : ''}`;
}

/**
 * The pages one week went through, as a bar over the whole PDF with a handle at each end to drag, and the page numbers
 * to type. A change is saved as the student's own once the drag ends or the number is entered.
 */
function WeekRow({
  range,
  pages,
  label,
  busy,
  onSave,
  onClear,
}: {
  range: WeekPages;
  pages: number;
  label: string;
  busy: boolean;
  onSave: (from: number, to: number) => void;
  onClear: () => void;
}) {
  const [draft, setDraft] = useState({ from: range.from, to: range.to });
  const track = useRef<HTMLDivElement>(null);
  const dragging = useRef<'from' | 'to' | null>(null);
  const box = barBox(draft.from, draft.to, pages);
  const save = (next: { from: number; to: number }) => {
    if (next.from !== range.from || next.to !== range.to) onSave(next.from, next.to);
  };

  const handle = (edge: 'from' | 'to') => ({
    role: 'slider',
    tabIndex: 0,
    'aria-label': `${label} ${edge === 'from' ? '시작' : '끝'} 쪽`,
    'aria-valuemin': 1,
    'aria-valuemax': pages,
    'aria-valuenow': draft[edge],
    className: `pages-handle pages-handle-${edge}`,
    style: { left: `${edge === 'from' ? box.left : box.left + box.width}%` },
    onPointerDown: (e: PointerEvent<HTMLSpanElement>) => {
      if (busy) return;
      dragging.current = edge;
      e.currentTarget.setPointerCapture(e.pointerId);
    },
    onPointerMove: (e: PointerEvent<HTMLSpanElement>) => {
      const bar = track.current?.getBoundingClientRect();
      if (dragging.current !== edge || !bar) return;
      setDraft((d) => moveEdge(d, edge, pageAt(e.clientX - bar.left, bar.width, pages)));
    },
    onPointerUp: () => {
      if (dragging.current !== edge) return;
      dragging.current = null;
      save(draft);
    },
    onKeyDown: (e: KeyboardEvent<HTMLSpanElement>) => {
      const step =
        e.key === 'ArrowLeft' || e.key === 'ArrowDown' ? -1 : e.key === 'ArrowRight' || e.key === 'ArrowUp' ? 1 : 0;
      if (step === 0 || busy) return;
      e.preventDefault();
      const next = moveEdge(draft, edge, Math.min(pages, Math.max(1, draft[edge] + step)));
      setDraft(next);
      save(next);
    },
  });

  const typed = (edge: 'from' | 'to', value: string) => {
    const n = Number(value);
    if (Number.isInteger(n) && n >= 1 && n <= pages) setDraft((d) => ({ ...d, [edge]: n }));
  };

  return (
    <li className="pages-row">
      <span className="pages-week">
        <span className="row-title">{label}</span>
        <span className="muted">
          {pagesText(draft)} ·{' '}
          {range.basis === 'user' ? (
            <span className="badge hand-placed">손으로 정함</span>
          ) : (
            <>
              {isEstimate(range) && <span className="inbox-by inbox-by-model">추정</span>} {basisText(range)}
            </>
          )}
        </span>
      </span>
      <div className="pages-track" ref={track}>
        <span className="pages-span" style={{ left: `${box.left}%`, width: `${box.width}%` }} />
        <span {...handle('from')} />
        <span {...handle('to')} />
      </div>
      <span className="pages-edit">
        <label>
          <span className="visually-hidden">{label} 시작 쪽</span>
          <input
            type="number"
            min={1}
            max={pages}
            value={draft.from}
            disabled={busy}
            onChange={(e) => typed('from', e.target.value)}
            onBlur={() => save(draft)}
            onKeyDown={(e) => e.key === 'Enter' && save(draft)}
          />
        </label>
        ~
        <label>
          <span className="visually-hidden">{label} 끝 쪽</span>
          <input
            type="number"
            min={1}
            max={pages}
            value={draft.to}
            disabled={busy}
            onChange={(e) => typed('to', e.target.value)}
            onBlur={() => save(draft)}
            onKeyDown={(e) => e.key === 'Enter' && save(draft)}
          />
        </label>
        {range.by === 'user' && (
          <button type="button" className="button button-small button-quiet" disabled={busy} onClick={onClear}>
            자동으로
          </button>
        )}
      </span>
    </li>
  );
}

/** One lecture PDF: its weeks with their pages, or the way to split it when it is whole in one week. */
function MaterialWeeks({
  m,
  weeks,
  busy,
  run,
}: {
  m: ProgressMaterial;
  weeks: readonly InboxWeek[];
  busy: boolean;
  run: (work: () => Promise<Progress>, message: string) => void;
}) {
  const later = weeks.filter((w) => w.week > m.week);
  const [until, setUntil] = useState(later[later.length - 1]?.week ?? 0);
  const ranges = [...m.ranges].sort((a, b) => a.week - b.week);
  return (
    <section className="card">
      <div className="title-row">
        <h2>
          <a href={`#/materials/${m.id}`}>{m.name}</a>
        </h2>
        <span className="muted">
          {m.pages}쪽{m.week > 0 ? ` · ${m.week}주차부터` : ' · 주차 없음'}
        </span>
      </div>
      {ranges.length > 0 ? (
        <>
          <ul className="pages-rows">
            {ranges.map((r) => (
              <WeekRow
                key={`${r.week}:${r.from}-${r.to}:${r.by}`}
                range={r}
                pages={m.pages}
                label={weekName(weeks, r.week)}
                busy={busy}
                onSave={(from, to) =>
                  run(
                    () => api.setWeekPages(m.id, r.week, from, to),
                    `${r.week}주차를 ${pagesText({ from, to })}로 정했습니다.`,
                  )
                }
                onClear={() => run(() => api.clearWeekPages(m.id, r.week), `${r.week}주차를 다시 자동으로 맞췄습니다.`)}
              />
            ))}
          </ul>
          <div className="actions">
            <button
              type="button"
              className="button button-quiet"
              disabled={busy}
              onClick={() => run(() => api.splitMaterial(m.id, -1), '한 주차에 통째로 두었습니다.')}
            >
              한 주차로 되돌리기
            </button>
          </div>
        </>
      ) : m.split_weeks === -1 ? (
        <p className="muted">
          한 주차에 통째로 두기로 했습니다.{' '}
          <button
            type="button"
            className="button button-small"
            disabled={busy}
            onClick={() => run(() => api.splitMaterial(m.id, 0), '녹취·LMS·주제로 다시 나눠 봤습니다.')}
          >
            자동으로 나누기
          </button>
        </p>
      ) : m.week === 0 ? (
        <p className="muted">주차가 없어 나누지 않았습니다. 과목 홈에서 ⋯ 메뉴로 주차를 먼저 정하세요.</p>
      ) : (
        <div className="inline-form">
          <p className="muted">{m.week}주차에 통째로 있습니다. 여러 주차에 걸친 강의노트면 끝 주차를 골라 나누세요.</p>
          {later.length > 0 && (
            <>
              <label className="field">
                <span>끝 주차</span>
                <select value={until} onChange={(e) => setUntil(Number(e.target.value))}>
                  {later.map((w) => (
                    <option key={w.week} value={w.week}>
                      {weekName(weeks, w.week)}
                    </option>
                  ))}
                </select>
              </label>
              <button
                type="button"
                className="button"
                disabled={busy || until === 0}
                onClick={() =>
                  run(
                    () => api.splitMaterial(m.id, until),
                    `${m.week}~${until}주차로 나눴습니다. 근거가 없는 주는 추정입니다.`,
                  )
                }
              >
                여러 주차로 나누기
              </button>
            </>
          )}
        </div>
      )}
    </section>
  );
}

/**
 * The pages of the course's lecture PDFs each week went through, to check and correct: each week with what its pages
 * went by ("3주차 녹취 기준", an estimate), a bar to drag its edges on and its page numbers to type. What the student
 * sets is theirs; working the pages out again (a new transcript, the LMS, the button) leaves it alone. Transcripts
 * still waiting for the model to place their paragraphs are placed one after another and count once they are done.
 */
export function ProgressPage({ id, config }: { id: number; config: Config }) {
  const { course, keys, error: courseError, refresh } = useCourseDetail(id);
  const [data, setData] = useState<Progress | null>(null);
  const [error, setError] = useState('');
  const [done, setDone] = useState('');
  const [busy, setBusy] = useState(false);
  const [provider, setProvider] = useState('');

  useEffect(() => {
    if (!provider && keys[0]) setProvider(keys[0].provider);
  }, [keys, provider]);

  const load = useCallback(async () => {
    try {
      setData(await api.progress(id));
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [id]);
  // Read again whenever a transcript is added, placed further or done: the pages follow it.
  const transcriptState = course?.transcripts.map((t) => `${t.id}:${t.status}:${t.pending}`).join(',') ?? '';
  // biome-ignore lint/correctness/useExhaustiveDependencies: transcriptState is what says the list changed
  useEffect(() => {
    void load();
  }, [load, transcriptState]);

  if (!course) return <CourseLoading error={courseError} />;
  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;

  const run = (work: () => Promise<Progress | undefined>, message: string) => {
    void (async () => {
      setBusy(true);
      setError('');
      setDone('');
      try {
        const got = await work();
        if (got) setData(got);
        else await load();
        await refresh();
        setDone(message);
      } catch (failure) {
        setError(problemText(failure));
      } finally {
        setBusy(false);
      }
    })();
  };

  const notes = data?.transcripts ?? [];
  const waiting = notes.filter((t) => t.status === 'waiting' || t.status === 'placing').length;
  const open = course.transcripts.filter(
    (t) => t.pending > 0 && (t.status === 'ready' || t.status === 'failed' || t.status === 'done'),
  ).length;
  const split = data?.materials.filter((m) => m.ranges.length > 0) ?? [];
  const whole = data?.materials.filter((m) => m.ranges.length === 0) ?? [];

  return (
    <>
      <CourseHeader id={id} name={course.name} title="주차별 진도" current="progress" />
      <p className="muted">
        한 파일에 여러 주 분량인 강의노트를 실제 수업 진도대로 주차마다 나눕니다. 그 주 수업 녹취가 붙은 쪽, LMS 주차
        목록의 자료·제목, 계획서 주제 순으로 근거를 쓰고, 근거가 없으면 남은 쪽을 고르게 나눠 "추정"으로 표시합니다.
        막대 끝을 끌거나 쪽 번호를 고치면 "손으로 정함"이 되고, 다시 나눠도 바뀌지 않습니다.
      </p>
      {error && <p className="error">{error}</p>}
      {done && <p className="notice">{done}</p>}

      <section className="card">
        <div className="title-row">
          <h2>녹취 {notes.length}개</h2>
          <button
            type="button"
            className="button button-primary"
            disabled={busy}
            onClick={() =>
              run(
                () => api.redoProgress(id),
                '모든 녹취와 LMS·계획서로 다시 나눴습니다. 손으로 정한 것은 그대로입니다.',
              )
            }
          >
            주차 다시 나누기
          </button>
        </div>
        {notes.length === 0 ? (
          <p className="muted">
            아직 녹취가 없습니다. 한 학기 녹취를 한꺼번에 올리면 주차마다 수업이 다룬 쪽을 근거로 나눕니다.
          </p>
        ) : (
          <>
            {(open > 0 || waiting > 0) && (
              <>
                <p className="muted">
                  글과 순서로 쪽을 못 정한 문단이 남은 녹취 {open}개 · 대기 {waiting}개. AI 짝짓기는 한 번에 하나씩
                  차례로 돌고, 끝나는 대로 이 화면의 쪽 범위가 바뀝니다.
                </p>
                <ProviderField keys={keys} provider={provider} providerLabel={providerLabel} onProvider={setProvider} />
                <div className="actions">
                  {open > 0 && keys.length > 0 && (
                    <button
                      type="button"
                      className="button"
                      disabled={busy || !provider}
                      onClick={() =>
                        run(async () => {
                          await api.placeTranscripts(id, provider);
                          return undefined;
                        }, '남은 녹취를 차례로 AI에 보냅니다.')
                      }
                    >
                      남은 녹취 {open}개 차례로 AI 짝짓기
                    </button>
                  )}
                  {waiting > 0 && (
                    <button
                      type="button"
                      className="button button-quiet"
                      disabled={busy}
                      onClick={() =>
                        run(async () => {
                          await api.stopPlacing(id);
                          return undefined;
                        }, '기다리던 녹취를 멈췄습니다. 지금 도는 하나는 끝까지 갑니다.')
                      }
                    >
                      기다리는 것 멈추기
                    </button>
                  )}
                </div>
              </>
            )}
            <table className="inbox-table">
              <thead>
                <tr>
                  <th>녹취</th>
                  <th>주차</th>
                  <th>상태</th>
                </tr>
              </thead>
              <tbody>
                {notes.map((t) => (
                  <tr key={t.id}>
                    <td>{t.name}</td>
                    <td>
                      {t.week > 0 ? (
                        <>
                          {t.estimated && <span className="inbox-by inbox-by-model">추정</span>} {t.week}주차
                        </>
                      ) : (
                        '—'
                      )}
                    </td>
                    <td className="muted">
                      {TRANSCRIPT_STATUS[t.status]}
                      {t.pending > 0 && ` · 미정 문단 ${t.pending}개`}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </>
        )}
      </section>

      {data === null ? (
        <p className="muted">쪽 범위를 읽는 중…</p>
      ) : (
        <>
          {split.map((m) => (
            <MaterialWeeks key={m.id} m={m} weeks={data.weeks} busy={busy} run={run} />
          ))}
          {whole.length > 0 && (
            <details className="card">
              <summary>한 주차에 통째로 있는 강의자료 {whole.length}개</summary>
              {whole.map((m) => (
                <MaterialWeeks key={m.id} m={m} weeks={data.weeks} busy={busy} run={run} />
              ))}
            </details>
          )}
          {split.length > 0 && keys.length > 0 && (
            <AskModel materials={split} busy={busy} provider={provider} run={run} />
          )}
        </>
      )}
    </>
  );
}

/** Has the model compare the week table's topics with the pages of one PDF: a clue weaker than transcripts and the LMS. */
function AskModel({
  materials,
  busy,
  provider,
  run,
}: {
  materials: ProgressMaterial[];
  busy: boolean;
  provider: string;
  run: (work: () => Promise<Progress>, message: string) => void;
}) {
  const [material, setMaterial] = useState(materials[0]?.id ?? 0);
  return (
    <section className="card">
      <h2>AI에게 진도 묻기</h2>
      <p className="muted help">
        녹취가 없는 주가 많을 때, 계획서 주차 주제와 쪽 제목을 AI가 비교해 주마다 시작 쪽을 짚습니다. 녹취·LMS 근거와
        손으로 정한 것이 먼저이고, 위의 키로 한 번 호출합니다.
      </p>
      <div className="inline-form">
        <label className="field">
          <span>강의자료</span>
          <select value={material} onChange={(e) => setMaterial(Number(e.target.value))}>
            {materials.map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
          </select>
        </label>
        <button
          type="button"
          className="button"
          disabled={busy || !provider || material === 0}
          onClick={() => run(() => api.askWeekPages(material, provider), 'AI가 짚은 시작 쪽을 근거로 다시 나눴습니다.')}
        >
          AI에게 묻기
        </button>
      </div>
    </section>
  );
}
