import { useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { problemText, statusText } from '../lib/messages.ts';
import type { Config, LinkNote, LinkProposal, TranscriptLink, TranscriptLinks } from '../lib/model.ts';
import { CourseHeader, CourseLoading, useCourseDetail } from './CourseFrame.tsx';
import { ProviderField } from './Transcripts.tsx';

/** "강의노트 3장.pdf p.3–4 (3주차 자료)". */
function noteLine(n: { name: string; week: number; from: number; to: number }): string {
  const pages = n.from === 0 ? '아직 붙은 쪽 없음' : n.from === n.to ? `p.${n.from}` : `p.${n.from}–${n.to}`;
  return `${n.name} ${pages}${n.week > 0 ? ` (${n.week}주차 자료)` : ''}`;
}

/** The notes chosen for a transcript by hand, in the order the class went through them (the course's order). */
function NotesEditor({
  notes,
  chosen,
  busy,
  onSave,
  onCancel,
}: {
  notes: readonly LinkNote[];
  chosen: readonly number[];
  busy: boolean;
  onSave: (ids: number[]) => void;
  onCancel: () => void;
}) {
  const [picked, setPicked] = useState<ReadonlySet<number>>(new Set(chosen));
  // The course's order: by week, then as uploaded.
  const ordered = [...notes].sort((a, b) => (a.week || 99) - (b.week || 99) || a.id - b.id);
  return (
    <div className="inline-form">
      <fieldset className="field">
        <legend>이 녹취가 다룬 강의노트(수업 순서대로)</legend>
        {ordered.map((n) => (
          <label key={n.id} className="check">
            <input
              type="checkbox"
              checked={picked.has(n.id)}
              onChange={(e) =>
                setPicked((set) => {
                  const next = new Set(set);
                  if (e.target.checked) next.add(n.id);
                  else next.delete(n.id);
                  return next;
                })
              }
            />
            <span>
              {n.name}{' '}
              <span className="muted">
                · {n.week > 0 ? `${n.week}주차` : '주차 없음'} · {n.pages}쪽
              </span>
            </span>
          </label>
        ))}
      </fieldset>
      <span className="actions">
        <button
          type="button"
          className="button button-primary"
          disabled={busy || picked.size === 0}
          onClick={() => onSave(ordered.filter((n) => picked.has(n.id)).map((n) => n.id))}
        >
          이 노트로 정하기
        </button>
        <button type="button" className="button button-quiet" onClick={onCancel}>
          그만두기
        </button>
      </span>
    </div>
  );
}

function LinkRow({
  t,
  notes,
  busy,
  run,
  ask,
  askWith,
}: {
  t: TranscriptLink;
  notes: readonly LinkNote[];
  busy: boolean;
  run: (work: () => Promise<TranscriptLinks | undefined>, message: string) => void;
  /** Asks the model which notes the transcript covers; absent without a key. */
  ask?: (t: TranscriptLink) => Promise<LinkProposal | null>;
  /** The name of the provider asked. */
  askWith: string;
}) {
  const [editing, setEditing] = useState(false);
  // What the model answered when the student asked; it stands in for the words' proposal.
  const [asked, setAsked] = useState<LinkProposal | null>(null);
  const [asking, setAsking] = useState(false);
  const proposal = asked && asked.material_ids.length > 0 ? asked : t.proposal;
  const proposed = proposal?.material_ids.map((id) => notes.find((n) => n.id === id)?.name ?? `#${id}`) ?? [];
  const canAsk = ask && t.unsure && t.by !== 'user' && asked === null && t.status !== 'queued' && t.status !== 'running';
  return (
    <li className="row">
      <span>
        <span className="row-title">
          {t.week > 0 ? `${t.week}주차 · ` : ''}
          {t.name}
        </span>
        <span className="muted">
          {t.notes.map(noteLine).join(' → ') || '붙은 강의노트 없음'}{' '}
          {t.by === 'user' && <span className="badge hand-placed">손으로 정함</span>}
        </span>
        <span className="muted">
          <span className={`badge badge-${t.status}`}>{statusText(t.status)}</span>
          {t.pending > 0 && ` · AI가 정할 문단 ${t.pending}개`}
        </span>
        {proposal?.by === 'model' ? (
          <span className="muted">
            <span className="inbox-by inbox-by-model">AI</span> AI가 고른 노트: {proposed.join(' → ')} ·{' '}
            {proposal.reason.replace(/^AI: /, '')}
          </span>
        ) : (
          proposal && (
            <span className="muted">
              {!proposal.sure && <span className="inbox-by inbox-by-model">추정</span>} 녹취 내용으로 보면:{' '}
              {proposed.join(' → ')} · {proposal.reason}
            </span>
          )
        )}
        {asked && asked.material_ids.length === 0 && <span className="muted">AI도 정하지 못했습니다 · {asked.reason}</span>}
        {editing && (
          <NotesEditor
            notes={notes}
            chosen={t.notes.map((n) => n.id)}
            busy={busy}
            onCancel={() => setEditing(false)}
            onSave={(ids) => {
              setEditing(false);
              run(
                () => api.setTranscriptNotes(t.id, { material_ids: ids }),
                `"${t.name}"을(를) 고른 노트에 붙였습니다.`,
              );
            }}
          />
        )}
      </span>
      <span className="actions">
        {proposal && (
          <button
            type="button"
            className="button button-small"
            disabled={busy}
            onClick={() =>
              run(
                () => api.setTranscriptNotes(t.id, { material_ids: proposal.material_ids }),
                `"${t.name}"을(를) 제안대로 붙였습니다.`,
              )
            }
          >
            제안대로
          </button>
        )}
        {canAsk && (
          <button
            type="button"
            className="button button-small button-quiet"
            disabled={busy || asking}
            onClick={() => {
              setAsking(true);
              void ask(t)
                .then(setAsked)
                .finally(() => setAsking(false));
            }}
          >
            {asking ? 'AI에게 묻는 중…' : `AI에게 노트 묻기 · ${askWith}`}
          </button>
        )}
        <button
          type="button"
          className="button button-small button-quiet"
          disabled={busy}
          onClick={() => setEditing(true)}
        >
          바꾸기
        </button>
        {t.by === 'user' && (
          <button
            type="button"
            className="button button-small button-quiet"
            disabled={busy}
            onClick={() =>
              run(
                () => api.setTranscriptNotes(t.id, { auto: true }),
                `"${t.name}"을(를) 녹취 내용으로 다시 붙였습니다.`,
              )
            }
          >
            자동으로
          </button>
        )}
      </span>
    </li>
  );
}

/**
 * Which lecture notes each class transcript of the course went with, and the pages of each its words are on. A note
 * handed out in one week and taught over several gets the transcripts of all those weeks; the note itself stays whole
 * in its week. A link the student sets is theirs; linking by the words again leaves it alone.
 */
export function TranscriptLinksPage({ id, config }: { id: number; config: Config }) {
  const { course, keys, error: courseError, refresh } = useCourseDetail(id);
  const [data, setData] = useState<TranscriptLinks | null>(null);
  const [error, setError] = useState('');
  const [done, setDone] = useState('');
  const [busy, setBusy] = useState(false);
  const [provider, setProvider] = useState('');

  useEffect(() => {
    if (!provider && keys[0]) setProvider(keys[0].provider);
  }, [keys, provider]);

  const load = useCallback(async () => {
    try {
      setData(await api.transcriptLinks(id));
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [id]);
  // Read again whenever a transcript is added, placed further or done.
  const transcriptState = course?.transcripts.map((t) => `${t.id}:${t.status}:${t.pending}`).join(',') ?? '';
  // biome-ignore lint/correctness/useExhaustiveDependencies: transcriptState is what says the list changed
  useEffect(() => {
    void load();
  }, [load, transcriptState]);

  if (!course) return <CourseLoading error={courseError} />;
  const providerLabel = (name: string) => config.providers.find((p) => p.name === name)?.label ?? name;

  const run = (work: () => Promise<TranscriptLinks | undefined>, message: string) => {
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

  const list = [...(data?.transcripts ?? [])].sort((a, b) => (a.week || 99) - (b.week || 99) || a.id - b.id);
  const waiting = list.filter((t) => t.status === 'waiting' || t.status === 'queued' || t.status === 'running').length;
  const open = list.filter((t) => t.pending > 0 && (t.status === 'ready' || t.status === 'failed')).length;
  const proposals = list.filter((t) => t.proposal?.sure && t.by !== 'user').length;
  // Only with a key: the model reads the names and starts of the notes and the start and end of the class.
  const ask = provider
    ? async (t: TranscriptLink) => {
        setError('');
        try {
          return await api.askTranscriptNotes(t.id, provider);
        } catch (failure) {
          setError(problemText(failure));
          return null;
        }
      }
    : undefined;

  return (
    <>
      <CourseHeader id={id} name={course.name} title="녹취 ↔ 강의노트 연결" current="progress" />
      <p className="muted">
        녹취마다 실제로 다룬 강의노트에 붙습니다. 3주차에 올라온 강의노트를 3·4주에 걸쳐 수업했으면 3주차와 4주차 녹취가
        모두 그 노트에 붙어, 노트 화면에서 쪽마다 주차와 함께 교수님 말씀이 나옵니다. 강의노트는 올라온 주차에 그대로
        있습니다. 손으로 정한 연결은 다시 연결해도 바뀌지 않습니다.
      </p>
      {error && <p className="error">{error}</p>}
      {done && <p className="notice">{done}</p>}

      <section className="card">
        <div className="title-row">
          <h2>녹취 {list.length}개</h2>
          <button
            type="button"
            className="button button-primary"
            disabled={busy || proposals === 0}
            onClick={() =>
              run(
                () => api.relinkTranscripts(id),
                '녹취 내용이 분명히 가리키는 노트로 다시 붙였습니다. 손으로 정한 것은 그대로입니다. 자동 정리에서 한 번 되돌릴 수 있습니다.',
              )
            }
          >
            {proposals > 0 ? `녹취 ${proposals}개 내용대로 다시 연결` : '모두 내용대로 연결됨'}
          </button>
        </div>
        {data === null ? (
          <p className="muted">읽는 중…</p>
        ) : list.length === 0 ? (
          <p className="muted">아직 녹취가 없습니다. 녹취를 올리면 내용이 다루는 강의노트에 붙습니다.</p>
        ) : (
          <ul className="list">
            {list.map((t) => (
              // A row starts over (without the model's answer) once its notes change.
              <LinkRow
                key={`${t.id}:${t.notes.map((n) => n.id).join(',')}`}
                t={t}
                notes={data.notes}
                busy={busy}
                run={run}
                ask={ask}
                askWith={providerLabel(provider)}
              />
            ))}
          </ul>
        )}
      </section>

      {(open > 0 || waiting > 0) && (
        <section className="card">
          <h2>AI로 쪽 짝짓기</h2>
          <p className="muted help">
            글과 순서로 쪽을 못 정한 문단이 남은 녹취 {open}개 · 차례를 기다리거나 짝짓는 중 {waiting}개. 한 번에 하나씩
            차례로 돌고, 끝나는 대로 위 쪽 범위가 바뀝니다.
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
        </section>
      )}
    </>
  );
}
