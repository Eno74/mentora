import { type FormEvent, useEffect, useState } from 'react';
import { api } from './api.ts';
import { today } from './dates.ts';
import { problemText } from './messages.ts';
import type {
  Config,
  CourseEvent,
  CourseHomeDetail,
  Material,
  PastExam,
  PastKind,
  PredictDifficulty,
  PredictGroup,
  PredictPlan,
  StoredKey,
} from './model.ts';
import { PAST_KINDS } from './pastExams.ts';
import { Dialog } from './popup.tsx';
import { ProviderPick, usePastProvider } from './ProviderPick.tsx';

/** The kinds of question a set's mix is picked by, as the page names them. */
export const PREDICT_GROUPS: [PredictGroup, string][] = [
  ['choice', '객관식'],
  ['ox', 'OX'],
  ['short', '단답·빈칸'],
  ['essay', '서술'],
  ['code', '코드'],
];

export const PREDICT_DIFFICULTIES: [PredictDifficulty, string][] = [
  ['easy', '쉽게'],
  ['similar', '기출 수준'],
  ['hard', '어렵게'],
];

/** How many questions a set has at most (study.MaxPredictQuestions). */
export const MAX_PREDICT = 40;

const COUNTS = [5, 10, 15, 20, 30, 40];
const DEFAULT_WEIGHTS: Record<PredictGroup, number> = { choice: 4, ox: 2, short: 2, essay: 2, code: 0 };

/**
 * How many questions of each kind a mix makes of `count`, as the server shares them (study.apportion): by the weights,
 * the largest remainders first, and the order of PREDICT_GROUPS between equal ones.
 */
export function predictCounts(
  count: number,
  weights: Partial<Record<PredictGroup, number>>,
): Record<PredictGroup, number> {
  const out: Record<PredictGroup, number> = { choice: 0, ox: 0, short: 0, essay: 0, code: 0 };
  const total = PREDICT_GROUPS.reduce((n, [g]) => n + (weights[g] ?? 0), 0);
  if (total === 0) return out;
  const rests: { group: PredictGroup; rest: number }[] = [];
  let given = 0;
  for (const [g] of PREDICT_GROUPS) {
    const w = weights[g] ?? 0;
    if (w === 0) continue;
    out[g] = Math.floor((count * w) / total);
    given += out[g];
    rests.push({ group: g, rest: (count * w) % total });
  }
  rests.sort((a, b) => b.rest - a.rest);
  for (let i = 0; given < count; i++, given++) {
    const r = rests[i % rests.length];
    if (r) out[r.group]++;
  }
  return out;
}

/** "객관식 4 · OX 2 · 서술 2": the kinds of a mix that have questions. */
export function mixText(mix: Partial<Record<PredictGroup, number>>): string {
  return PREDICT_GROUPS.filter(([g]) => (mix[g] ?? 0) > 0)
    .map(([g, label]) => `${label} ${mix[g]}`)
    .join(' · ');
}

/** What a generated set was asked for, in a line: "10문항 · 기출 수준 · 객관식 4 · 서술 2" (without its count). */
export function predictPlanText(plan: PredictPlan, count = true): string {
  const difficulty = PREDICT_DIFFICULTIES.find(([d]) => d === plan.difficulty)?.[1] ?? '';
  return [count ? `${plan.count}문항` : '', difficulty, mixText(plan.mix), plan.weak ? '약한 개념 위주' : '']
    .filter(Boolean)
    .join(' · ');
}

/** The kind of exam an event is, by its title: 중간 and 기말 by their words, a quiz as a quiz. */
function examKind(e: CourseEvent): PastKind {
  if (/중간|mid/i.test(e.title)) return 'midterm';
  if (/기말|final/i.test(e.title)) return 'final';
  return e.kind === 'quiz' ? 'quiz' : 'other';
}

interface ScopeWeek {
  week: number;
  label: string;
  materials: Material[];
}

/** The course's materials by the weeks of its table, then those of no week: what a scope is picked from. */
function scopeWeeks(course: CourseHomeDetail): { weeks: ScopeWeek[]; others: Material[] } {
  const byId = new Map(course.material_list.filter((m) => m.category !== 'transcript').map((m) => [m.id, m]));
  const weeks: ScopeWeek[] = [];
  for (const w of course.weeks) {
    const materials = w.material_ids.flatMap((id) => {
      const m = byId.get(id);
      if (!m) return [];
      byId.delete(id);
      return [m];
    });
    if (materials.length > 0)
      weeks.push({ week: w.week, label: w.topic ? `${w.week}주 · ${w.topic}` : `${w.week}주`, materials });
  }
  return { weeks, others: [...byId.values()] };
}

/**
 * "예상 문제 만들기": the scope (the weeks of an exam, or weeks and materials picked), how many questions, their kinds
 * (as the past exams have them, or a mix), how hard, and the model whose key writes them. The set waits in the line
 * of the course's past exams and is written on the server; `onStarted` gets it as it starts.
 */
export function PredictDialog({
  course,
  pastQuestions,
  onClose,
  onStarted,
}: {
  course: CourseHomeDetail;
  /** How many questions the course's past exams (not generated sets) have: their mix is offered when there are some. */
  pastQuestions: number;
  onClose: () => void;
  onStarted: (exam: PastExam) => void;
}) {
  const [keys, setKeys] = useState<StoredKey[] | null>(null);
  const [config, setConfig] = useState<Config | null>(null);
  const [provider, setProvider] = usePastProvider(keys ?? []);
  useEffect(() => {
    api.keys().then(setKeys, () => setKeys([]));
    api.config().then(setConfig, () => {});
  }, []);
  const providerLabel = (name: string) => config?.providers.find((p) => p.name === name)?.label ?? name;

  const { weeks: groups, others } = scopeWeeks(course);
  const day = today();
  const exams = course.events
    .filter((e) => (e.kind === 'exam' || e.kind === 'quiz') && e.scope_from > 0 && e.scope_to >= e.scope_from)
    .sort((a, b) => (a.date || '9999').localeCompare(b.date || '9999'));
  const examWeeks = (e: CourseEvent) =>
    groups.filter((g) => e.scope_from <= g.week && g.week <= e.scope_to).map((g) => g.week);
  const first = exams.find((e) => (!e.date || e.date >= day) && examWeeks(e).length > 0);

  const [weeks, setWeeks] = useState<Set<number>>(() => new Set(first ? examWeeks(first) : groups.map((g) => g.week)));
  const [picked, setPicked] = useState<Set<number>>(
    () => new Set(first || groups.length > 0 ? [] : others.map((m) => m.id)),
  );
  const [kind, setKind] = useState<PastKind>(first ? examKind(first) : 'other');
  const [count, setCount] = useState(10);
  const [follow, setFollow] = useState(pastQuestions > 0);
  const [weights, setWeights] = useState(DEFAULT_WEIGHTS);
  const [difficulty, setDifficulty] = useState<PredictDifficulty>('similar');
  const [weak, setWeak] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const inScope = new Set([
    ...groups.filter((g) => weeks.has(g.week)).flatMap((g) => g.materials.map((m) => m.id)),
    ...picked,
  ]);
  const toggleWeek = (g: ScopeWeek) => {
    const next = new Set(weeks);
    const ids = new Set(picked);
    if (next.has(g.week)) next.delete(g.week);
    else {
      next.add(g.week);
      for (const m of g.materials) ids.delete(m.id);
    }
    setWeeks(next);
    setPicked(ids);
  };
  const toggleMaterial = (m: Material, week?: ScopeWeek) => {
    const ids = new Set(picked);
    if (week && weeks.has(week.week)) {
      // Taking one material out of a week picked: the week's others stay, one by one.
      const next = new Set(weeks);
      next.delete(week.week);
      setWeeks(next);
      for (const other of week.materials) if (other.id !== m.id) ids.add(other.id);
    } else if (ids.has(m.id)) ids.delete(m.id);
    else ids.add(m.id);
    setPicked(ids);
  };
  const pickExam = (e: CourseEvent) => {
    setWeeks(new Set(examWeeks(e)));
    setPicked(new Set());
    setKind(examKind(e));
  };
  const counts = predictCounts(count, weights);
  const noMix = !follow && PREDICT_GROUPS.every(([g]) => weights[g] === 0);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      const exam = await api.predictPastExam(course.id, {
        provider,
        kind,
        weeks: [...weeks].sort((a, b) => a - b),
        material_ids: [...picked],
        count,
        mix: follow ? undefined : weights,
        difficulty,
        weak,
      });
      onStarted(exam);
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };

  return (
    <Dialog title="예상 문제 만들기" className="add-dialog past-dialog predict-dialog" onClose={onClose}>
      <form onSubmit={(event) => void submit(event)}>
        <p className="muted">
          이 과목의 기출(유형·말투·배점·자주 나온 주제)과 범위의 수업자료·정리 노트·녹취(교수님 말씀)를 보고 시험에 나올
          만한 문제를 만듭니다. 문항마다 근거(자료 쪽, 비슷한 기출)와 모범 답안·해설이 붙고, 기출처럼 풀고 채점합니다.
          페이지를 떠나도 서버에서 계속 만듭니다.
        </p>

        <fieldset className="predict-scope">
          <legend className="past-legend">범위</legend>
          {exams.length > 0 && (
            <div className="chips">
              {exams.map((e) => (
                <button
                  key={e.id}
                  type="button"
                  className="chip"
                  aria-pressed={
                    picked.size === 0 && examWeeks(e).length === weeks.size && examWeeks(e).every((w) => weeks.has(w))
                  }
                  onClick={() => pickExam(e)}
                >
                  {e.title} 범위 ({e.scope_from}~{e.scope_to}주)
                </button>
              ))}
            </div>
          )}
          {groups.length === 0 && others.length === 0 ? (
            <p className="muted">과목에 자료가 없습니다. 수업자료를 먼저 올리세요.</p>
          ) : (
            <ul className="predict-weeks">
              {groups.map((g) => (
                <li key={g.week}>
                  <label className="check">
                    <input type="checkbox" checked={weeks.has(g.week)} onChange={() => toggleWeek(g)} />
                    <span>{g.label}</span>
                  </label>
                  <ul className="predict-materials">
                    {g.materials.map((m) => (
                      <li key={m.id}>
                        <label className="check">
                          <input
                            type="checkbox"
                            checked={weeks.has(g.week) || picked.has(m.id)}
                            onChange={() => toggleMaterial(m, g)}
                          />
                          <span>{m.name}</span>
                        </label>
                      </li>
                    ))}
                  </ul>
                </li>
              ))}
              {others.length > 0 && (
                <li>
                  <span className="muted">{groups.length > 0 ? '주차 없는 자료' : '자료'}</span>
                  <ul className="predict-materials">
                    {others.map((m) => (
                      <li key={m.id}>
                        <label className="check">
                          <input type="checkbox" checked={picked.has(m.id)} onChange={() => toggleMaterial(m)} />
                          <span>{m.name}</span>
                        </label>
                      </li>
                    ))}
                  </ul>
                </li>
              )}
            </ul>
          )}
          <p className="muted">범위 자료 {inScope.size}개</p>
        </fieldset>

        <div className="inline-form predict-row">
          <label className="field past-meta-short">
            <span>시험</span>
            <select value={kind} onChange={(e) => setKind(e.target.value as PastKind)}>
              {PAST_KINDS.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          <label className="field past-meta-short">
            <span>문항 수</span>
            <select value={count} onChange={(e) => setCount(Number(e.target.value))}>
              {COUNTS.filter((n) => n <= MAX_PREDICT).map((n) => (
                <option key={n} value={n}>
                  {n}문항
                </option>
              ))}
            </select>
          </label>
        </div>

        <fieldset className="predict-mix">
          <legend className="past-legend">유형 비율</legend>
          <div className="chips">
            <button
              type="button"
              className="chip"
              aria-pressed={follow}
              disabled={pastQuestions === 0}
              title={pastQuestions === 0 ? '올린 기출이 없습니다' : '올린 기출의 유형 비율대로 나눕니다'}
              onClick={() => setFollow(true)}
            >
              기출 유형 비율대로
            </button>
            <button type="button" className="chip" aria-pressed={!follow} onClick={() => setFollow(false)}>
              직접 정하기
            </button>
          </div>
          {!follow && (
            <div className="predict-weights">
              {PREDICT_GROUPS.map(([g, label]) => (
                <label key={g} className="field">
                  <span>{label}</span>
                  <input
                    type="number"
                    min={0}
                    max={10}
                    value={weights[g]}
                    onChange={(e) =>
                      setWeights({
                        ...weights,
                        [g]: Math.max(0, Math.min(10, Math.round(Number(e.target.value) || 0))),
                      })
                    }
                  />
                </label>
              ))}
              <p className="muted predict-counts">
                {noMix ? '비율을 하나 이상 정하세요.' : `${count}문항: ${mixText(counts)}`}
              </p>
            </div>
          )}
        </fieldset>

        <fieldset className="chips predict-difficulty">
          <legend className="past-legend">난이도</legend>
          {PREDICT_DIFFICULTIES.map(([value, label]) => (
            <button
              key={value}
              type="button"
              className="chip"
              aria-pressed={difficulty === value}
              onClick={() => setDifficulty(value)}
            >
              {label}
            </button>
          ))}
        </fieldset>

        <label className="check predict-weak">
          <input type="checkbox" checked={weak} onChange={(e) => setWeak(e.target.checked)} />
          <span>
            약한 개념 비중 올리기
            <span className="muted"> — 메모리에서 헷갈림·모름인 개념과 자주 틀리는 것을 절반쯤 냅니다</span>
          </span>
        </label>

        {keys !== null && keys.length === 0 && (
          <p className="notice">
            예상 문제는 내 API 키로 만듭니다. <a href="#/settings">설정에서 키 저장하기</a>
          </p>
        )}
        {keys !== null && keys.length > 1 && (
          <ProviderPick
            keys={keys}
            value={provider}
            providerLabel={providerLabel}
            onChange={setProvider}
            label="만들 모델"
          />
        )}
        {error && <p className="error">{error}</p>}
        <div className="actions dialog-actions">
          <button type="button" className="button button-quiet" onClick={onClose}>
            취소
          </button>
          <button
            type="submit"
            className="button button-primary"
            disabled={busy || !provider || inScope.size === 0 || noMix}
          >
            {busy ? '보내는 중…' : `${count}문항 만들기`}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
