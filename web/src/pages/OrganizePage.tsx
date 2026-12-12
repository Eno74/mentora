import { useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { dateTime, problemText } from '../lib/messages.ts';
import type { InboxCourse, Organizing, Proposal, TranscriptProposal } from '../lib/model.ts';

/** A guess under this is shown as one to check. */
const SURE = 0.5;

interface Row extends Proposal {
  include: boolean;
}

interface TranscriptRow extends TranscriptProposal {
  include: boolean;
}

function weekLabel(course: InboxCourse | undefined, week: number): string {
  if (week === 0) return '없음';
  const w = course?.weeks.find((x) => x.week === week);
  return `${week}주차${w?.topic ? ` · ${w.topic}` : ''}`;
}

/**
 * "자동 정리" of the materials already uploaded, on the same kind of confirm table as the inbox: where each would go and
 * why, least sure first. Materials placed by hand are shown but not ticked. Nothing moves before the student applies,
 * and the last run can be undone once.
 */
export function OrganizePage({ courseId }: { courseId?: number }) {
  const [data, setData] = useState<Organizing | null>(null);
  const [rows, setRows] = useState<Row[]>([]);
  const [transcripts, setTranscripts] = useState<TranscriptRow[]>([]);
  const [error, setError] = useState('');
  const [done, setDone] = useState('');
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      const got = await api.organize(courseId);
      setData(got);
      setRows(got.proposals.map((p) => ({ ...p, include: !p.locked })));
      // An estimate links nothing until the student ticks it.
      setTranscripts(got.transcripts.map((p) => ({ ...p, include: !p.locked && !p.estimated })));
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [courseId]);

  useEffect(() => {
    void load();
  }, [load]);

  if (data === null) return error ? <p className="error">{error}</p> : <p className="muted">자료를 살펴보는 중…</p>;

  const courseOf = (id: number) => data.courses.find((c) => c.id === id);
  const scope = courseId ? courseOf(courseId)?.name : undefined;
  const chosen = rows.filter((r) => r.include);
  const linked = transcripts.filter((r) => r.include);
  const update = (id: number, patch: Partial<Row>) =>
    setRows((current) => current.map((r) => (r.material_id === id ? { ...r, ...patch } : r)));
  const updateTranscript = (id: number, patch: Partial<TranscriptRow>) =>
    setTranscripts((current) => current.map((r) => (r.transcript_id === id ? { ...r, ...patch } : r)));

  const run = async (work: () => Promise<string>) => {
    setBusy(true);
    setError('');
    setDone('');
    try {
      const message = await work();
      await load();
      setDone(message);
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };
  const apply = () =>
    void run(async () => {
      await api.applyOrganize(
        chosen.map((r) => ({
          material_id: r.material_id,
          course_id: r.to_course,
          week: r.to_week,
          ...(r.to_event > 0 ? { event_id: r.to_event } : {}),
        })),
        linked.map((r) => ({ transcript_id: r.transcript_id, material_ids: r.material_ids })),
      );
      const said = [
        chosen.length > 0 && `자료 ${chosen.length}개를 옮겼습니다.`,
        linked.length > 0 &&
          `녹취 ${linked.length}개를 그 주차 자료에 다시 붙였습니다. 애매한 문단은 과목 화면에서 AI로 정리합니다.`,
      ];
      return `${said.filter(Boolean).join(' ')} 마음에 안 들면 되돌리세요.`;
    });
  const undo = () =>
    void run(async () => {
      const { restored } = await api.undoOrganize();
      return `${restored}개를 원래 자리로 되돌렸습니다.`;
    });

  return (
    <>
      <p className="crumb">
        <a href={courseId ? `#/courses/${courseId}` : '#/'}>{scope ?? '과목'}</a>
      </p>
      <h1>{scope ? `${scope} 자동 정리` : '전체 자동 정리'}</h1>
      <p className="muted">
        이미 올린 자료를 {scope ? '주차별로' : '과목과 주차별로'} 다시 나눠 봤습니다. 녹취는 그 주차의 강의자료에
        붙입니다. 바뀌는 것만 보이고, 확신이 낮은 것이 위에 있습니다. 손으로 정한 것과 추정은 표시만 하고 고르지
        않았습니다. 적용하기 전에는 아무것도 바뀌지 않습니다.
      </p>
      {error && <p className="error">{error}</p>}
      {done && <p className="notice">{done}</p>}
      {data.undo_at > 0 && (
        <p className="notice">
          {dateTime(data.undo_at)}에 한 자동 정리를 한 번 되돌릴 수 있습니다.{' '}
          <button type="button" className="button" disabled={busy} onClick={undo}>
            되돌리기
          </button>
        </p>
      )}
      {rows.length === 0 && transcripts.length === 0 ? (
        <p className="muted">옮길 자료가 없습니다. 모두 제자리에 있습니다.</p>
      ) : (
        <div className="inbox-bar">
          <p className="muted inbox-model">
            {rows.length + transcripts.length}개 중 {chosen.length + linked.length}개 고름
          </p>
          <button
            type="button"
            className="button button-primary"
            disabled={busy || chosen.length + linked.length === 0}
            onClick={apply}
          >
            고른 {chosen.length + linked.length}개 적용
          </button>
        </div>
      )}
      {transcripts.length > 0 && (
        <section className="card">
          <h2>녹취 ↔ 주차 자료</h2>
          <p className="muted help">
            다시 붙이면 문단을 새 자료의 쪽에 글과 순서로 다시 놓습니다. AI가 놓았던 문단은 다시 AI 정리가 필요할 수
            있습니다.
          </p>
          <div className="inbox-scroll">
            <table className="inbox-table">
              <thead>
                <tr>
                  <th>
                    <span className="sr-only">적용</span>
                  </th>
                  <th>녹취</th>
                  <th>지금</th>
                  <th>주차 · 붙일 자료</th>
                  <th>근거</th>
                  <th>확신도</th>
                </tr>
              </thead>
              <tbody>
                {transcripts.map((r) => {
                  const unsure = r.confidence < SURE;
                  return (
                    <tr key={r.transcript_id} className={unsure ? 'inbox-unsure' : undefined}>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${r.name} 적용`}
                          checked={r.include}
                          onChange={(e) => updateTranscript(r.transcript_id, { include: e.target.checked })}
                        />
                      </td>
                      <td className="inbox-file">
                        <span className="row-title">{r.name}</span>
                        {r.locked && <span className="badge hand-placed">손으로 정함</span>}
                      </td>
                      <td className="muted">{r.from_materials.map((m) => m.name).join(' → ')}</td>
                      <td>
                        {r.estimated && <span className="inbox-by inbox-by-model">추정</span>}{' '}
                        {weekLabel(courseOf(r.course_id), r.week)} ·{' '}
                        {r.material_ids
                          .map((id) => courseOf(r.course_id)?.materials.find((m) => m.id === id)?.name ?? '자료')
                          .join(' → ')}
                      </td>
                      <td className="inbox-reason">{r.reason}</td>
                      <td>
                        <span className={unsure ? 'inbox-confidence inbox-confidence-low' : 'inbox-confidence'}>
                          {Math.round(r.confidence * 100)}%
                        </span>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </section>
      )}
      {rows.length > 0 && (
        <section className="card">
          <div className="inbox-scroll">
            <table className="inbox-table">
              <thead>
                <tr>
                  <th>
                    <span className="sr-only">적용</span>
                  </th>
                  <th>자료</th>
                  <th>지금</th>
                  <th>과목</th>
                  <th>주차</th>
                  <th>근거</th>
                  <th>확신도</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => {
                  const unsure = r.confidence < SURE;
                  const target = courseOf(r.to_course);
                  const weeks = target?.weeks ?? [];
                  return (
                    <tr key={r.material_id} className={unsure ? 'inbox-unsure' : undefined}>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${r.name} 적용`}
                          checked={r.include}
                          onChange={(e) => update(r.material_id, { include: e.target.checked })}
                        />
                      </td>
                      <td className="inbox-file">
                        <span className="row-title">{r.name}</span>
                        {r.locked && <span className="badge hand-placed">손으로 정함</span>}
                      </td>
                      <td className="muted">
                        {courseOf(r.from_course)?.name} · {weekLabel(courseOf(r.from_course), r.from_week)}
                      </td>
                      <td>
                        {courseId ? (
                          target?.name
                        ) : (
                          <select
                            aria-label={`${r.name}의 과목`}
                            value={r.to_course}
                            onChange={(e) => update(r.material_id, { to_course: Number(e.target.value), to_week: 0 })}
                          >
                            {data.courses.map((c) => (
                              <option key={c.id} value={c.id}>
                                {c.name}
                              </option>
                            ))}
                          </select>
                        )}
                      </td>
                      {r.to_event > 0 ? (
                        <td>과제·시험 · {r.event_title}</td>
                      ) : (
                        <td>
                          <select
                            aria-label={`${r.name}의 주차`}
                            value={r.to_week}
                            onChange={(e) =>
                              update(r.material_id, { to_week: Number(e.target.value), estimated: false })
                            }
                          >
                            <option value={0}>없음</option>
                            {weeks.map((w) => (
                              <option key={w.week} value={w.week}>
                                {weekLabel(target, w.week)}
                              </option>
                            ))}
                            {r.to_week > 0 && !weeks.some((w) => w.week === r.to_week) && (
                              <option value={r.to_week}>{r.to_week}주차</option>
                            )}
                          </select>
                          {r.estimated && <span className="inbox-by inbox-by-model">추정</span>}
                        </td>
                      )}
                      <td className="inbox-reason">{r.reason}</td>
                      <td>
                        <span className={unsure ? 'inbox-confidence inbox-confidence-low' : 'inbox-confidence'}>
                          {Math.round(r.confidence * 100)}%
                        </span>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </section>
      )}
    </>
  );
}
