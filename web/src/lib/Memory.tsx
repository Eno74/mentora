import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from './api.ts';
import { saveChatSession } from './chatDraft.ts';
import {
  beforeText,
  changeLine,
  evidenceHref,
  KIND_LABELS,
  kindsFor,
  LEVEL_LABELS,
  SOURCE_LABELS,
} from './memoryLabels.ts';
import { dateTime, problemText } from './messages.ts';
import type { Memory, MemoryChange, MemoryInput, MemoryKind, MemoryLevel, MemoryList, MemoryRef } from './model.ts';
import { Glyph } from './shell.tsx';

const MAX_TEXT = 500;
const MAX_CONCEPT = 80;

/** What a piece of evidence was: the conversation or the past exam question that showed the memory. */
function EvidenceChip({ evidence }: { evidence: MemoryRef }) {
  const href = evidenceHref(evidence);
  const label = `${evidence.kind === 'chat' ? '대화' : '기출'} · ${evidence.label}`;
  if (!href) return <span className="memory-evidence">{label}</span>;
  return (
    <a
      className="memory-evidence"
      href={href}
      title={dateTime(evidence.at)}
      onClick={() => {
        // The lecture opens the tutor on this conversation.
        if (evidence.kind === 'chat' && evidence.material) saveChatSession(evidence.material, evidence.id);
      }}
    >
      {label}
    </a>
  );
}

/** The fields of a memory, as the student writes a new one or changes one. */
function MemoryForm({
  initial,
  course,
  submit,
  onCancel,
  onSave,
}: {
  initial: MemoryInput;
  course: boolean;
  submit: string;
  onCancel?: () => void;
  onSave: (input: MemoryInput) => Promise<void>;
}) {
  const [input, setInput] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const set = (change: Partial<MemoryInput>) => setInput((i) => ({ ...i, ...change }));
  const named = input.kind === 'concept' || input.kind === 'mistake';

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      await onSave({
        ...input,
        concept: named ? input.concept : '',
        level: input.kind === 'concept' ? input.level || 'confused' : '',
      });
      if (!onCancel) setInput(initial);
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className="memory-form" onSubmit={save}>
      <div className="inline-form">
        <label className="field">
          <span>종류</span>
          <select value={input.kind} onChange={(e) => set({ kind: e.target.value as MemoryKind })}>
            {kindsFor(course).map((k) => (
              <option key={k} value={k}>
                {KIND_LABELS[k]}
              </option>
            ))}
          </select>
        </label>
        {named && (
          <label className="field">
            <span>개념</span>
            <input
              value={input.concept}
              maxLength={MAX_CONCEPT}
              required
              placeholder="예: 가상 함수"
              onChange={(e) => set({ concept: e.target.value })}
            />
          </label>
        )}
        {input.kind === 'concept' && (
          <label className="field">
            <span>이해</span>
            <select value={input.level || 'confused'} onChange={(e) => set({ level: e.target.value as MemoryLevel })}>
              {(Object.keys(LEVEL_LABELS) as MemoryLevel[]).map((l) => (
                <option key={l} value={l}>
                  {LEVEL_LABELS[l]}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      <label className="field">
        <span>내용</span>
        <input
          name="memory"
          value={input.text}
          maxLength={MAX_TEXT}
          required
          placeholder={course ? '예: 이 과목은 자료 밖 내용도 시험에 나옴' : '예: 용어는 영어 원어를 괄호로 병기'}
          onChange={(e) => set({ text: e.target.value })}
        />
      </label>
      <label className="check">
        <input type="checkbox" checked={input.locked} onChange={(e) => set({ locked: e.target.checked })} />
        <span>잠금: AI가 고치거나 지우지 않음</span>
      </label>
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button type="submit" className="button button-primary" disabled={busy}>
          {submit}
        </button>
        {onCancel && (
          <button type="button" className="button button-quiet" onClick={onCancel}>
            취소
          </button>
        )}
      </div>
    </form>
  );
}

const inputOf = (m: Memory): MemoryInput => ({
  course_id: m.course_id,
  kind: m.kind,
  concept: m.concept,
  level: m.level,
  text: m.text,
  enabled: m.enabled,
  locked: m.locked,
});

/** One memory: on or off, locked or not, changed in place, or deleted, with what showed it. */
function MemoryRow({ memory, onChanged }: { memory: Memory; onChanged: () => Promise<void> }) {
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState('');

  const update = async (change: Partial<MemoryInput>) => {
    setError('');
    try {
      await api.updateMemory(memory.id, { ...inputOf(memory), ...change });
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    }
  };
  const remove = async () => {
    if (!window.confirm(`메모리 "${memory.text}"를 지울까요?`)) return;
    try {
      await api.deleteMemory(memory.id);
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  if (editing) {
    return (
      <li className="row">
        <MemoryForm
          initial={inputOf(memory)}
          course={memory.course_id !== 0}
          submit="저장"
          onCancel={() => setEditing(false)}
          onSave={async (input) => {
            await api.updateMemory(memory.id, input);
            setEditing(false);
            await onChanged();
          }}
        />
      </li>
    );
  }
  return (
    <li className="row memory-row">
      <label className="check switch">
        <input
          type="checkbox"
          checked={memory.enabled}
          aria-label={memory.enabled ? '끄기' : '켜기'}
          onChange={(e) => void update({ enabled: e.target.checked })}
        />
        <span>
          <span>
            {memory.concept && <span className="memory-concept">{memory.concept}</span>}
            {memory.level && <span className={`badge memory-level-${memory.level}`}>{LEVEL_LABELS[memory.level]}</span>}{' '}
            <span className={memory.enabled ? 'row-title' : 'row-title muted'}>{memory.text}</span>
          </span>
          <span className="muted">
            {memory.locked ? '잠금 · ' : ''}
            {SOURCE_LABELS[memory.source]} · {dateTime(memory.updated_at)}
            {memory.enabled ? '' : ' · 꺼 둠'}
          </span>
          {memory.evidence.length > 0 && (
            <span className="memory-evidence-list">
              {memory.evidence.map((r) => (
                <EvidenceChip key={`${r.kind}:${r.id}`} evidence={r} />
              ))}
            </span>
          )}
          {error && <span className="error">{error}</span>}
        </span>
      </label>
      <span className="actions">
        <button
          type="button"
          className={memory.locked ? 'button button-quiet memory-locked' : 'button button-quiet'}
          aria-pressed={memory.locked}
          title={memory.locked ? 'AI가 고치거나 지우지 않습니다. 누르면 풉니다.' : '누르면 AI가 고치거나 지우지 않습니다.'}
          onClick={() => void update({ locked: !memory.locked })}
        >
          {memory.locked ? '잠금 해제' : '잠금'}
        </button>
        <button type="button" className="button button-quiet" onClick={() => setEditing(true)}>
          고치기
        </button>
        <button type="button" className="button button-quiet" onClick={remove}>
          지우기
        </button>
      </span>
    </li>
  );
}

/**
 * The memory for every course (settings), or of one course (its page): what the models are given with every tutor
 * answer, lecture note and marking of the course. The AI keeps it by itself unless turned off; the student reads,
 * changes, deletes and locks it here.
 */
export function MemorySection({ courseId }: { courseId?: number }) {
  const course = courseId !== undefined && courseId !== 0;
  const [list, setList] = useState<MemoryList | null>(null);
  const [error, setError] = useState('');

  const refresh = useCallback(async () => {
    try {
      setList(await api.memories(courseId));
      setError('');
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [courseId]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const setAuto = async (auto: boolean) => {
    try {
      await api.setMemoryAuto(auto);
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    }
  };

  const kinds = kindsFor(course);
  const fresh: MemoryInput = {
    course_id: courseId ?? 0,
    kind: kinds[0] ?? 'other',
    concept: '',
    level: '',
    text: '',
    enabled: true,
    locked: true,
  };

  return (
    <section className="card memory-section">
      <h2>{course ? '이 과목 메모리' : '메모리'}</h2>
      <p className="muted help">
        {course
          ? '이 과목에서 개념마다 얼마나 아는지, 자주 틀리는 것, 교수님 출제 경향. AI 튜터 답변·정리 노트·기출 채점에 모든 과목 메모리와 함께 들어가고, 둘이 다르면 이쪽을 따릅니다.'
          : '모든 과목에 쓰는 메모리: 전공·학년, 좋아하는 설명 방식, 공부 습관과 일정. AI 튜터 답변·정리 노트·기출 채점에 함께 들어갑니다. 과목마다 다른 것은 과목의 "메모리"에 있습니다.'}
      </p>
      {list !== null && (
        <label className="check switch memory-auto">
          <input type="checkbox" checked={list.auto} onChange={(e) => void setAuto(e.target.checked)} />
          <span>
            <span className="row-title">AI가 알아서 관리</span>
            <span className="muted">
              AI 튜터 대화가 끝나고, 기출 풀이를 채점한 뒤 작은 모델이 메모리를 더하고 고치고 지웁니다. 잠근 항목은 건드리지
              않습니다. 꺼도 대화에서 "기억해"·"잊어"라고 하면 바로 반영합니다.
            </span>
          </span>
        </label>
      )}
      {list === null ? (
        <p className="muted">불러오는 중…</p>
      ) : list.memories.length === 0 ? (
        <p className="muted">아직 메모리가 없습니다.</p>
      ) : (
        kinds
          .map((k) => ({ kind: k, memories: list.memories.filter((m) => m.kind === k) }))
          .concat(
            // A kind of the other scope, from before (a memory moved between scopes keeps its kind).
            [{ kind: 'other' as MemoryKind, memories: list.memories.filter((m) => !kinds.includes(m.kind)) }],
          )
          .filter((g) => g.memories.length > 0)
          .map((g, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: a kind may head two groups (its own and the leftovers)
            <div key={i} className="memory-group">
              <h3>{KIND_LABELS[g.kind]}</h3>
              <ul className="list">
                {g.memories.map((m) => (
                  <MemoryRow key={`${m.id}:${m.updated_at}`} memory={m} onChanged={refresh} />
                ))}
              </ul>
            </div>
          ))
      )}
      {list !== null && list.recent.length > 0 && (
        <details className="memory-recent">
          <summary>AI가 최근 바꾼 것 ({list.recent.length})</summary>
          <ul>
            {list.recent.map((c) => (
              <li key={c.id}>
                <span>{changeLine(c)}</span>
                {beforeText(c) && <span className="muted"> (전: {beforeText(c)})</span>}{' '}
                <span className="muted">
                  {SOURCE_LABELS[c.source]} · {dateTime(c.created_at)}
                </span>
              </li>
            ))}
          </ul>
        </details>
      )}
      <div className="memory-add">
        <h3>새 메모리</h3>
        <MemoryForm
          initial={fresh}
          course={course}
          submit="추가"
          onSave={async (input) => {
            await api.addMemory(input);
            await refresh();
          }}
        />
      </div>
      {error && <p className="error">{error}</p>}
    </section>
  );
}

/**
 * The mark under a message of a conversation whose memory changed there: folded, "메모리 업데이트됨"; open, what
 * changed and a way to the course's memory.
 */
export function MemoryMark({ changes, courseId }: { changes: MemoryChange[]; courseId: number }) {
  return (
    <details className="chat-memory">
      <summary>
        <Glyph name="memory" size={14} />
        메모리 업데이트됨{changes.length > 1 ? ` · ${changes.length}` : ''}
      </summary>
      <ul>
        {changes.map((c) => (
          <li key={c.id}>
            {changeLine(c)}
            {beforeText(c) && <span className="muted"> (전: {beforeText(c)})</span>}
          </li>
        ))}
      </ul>
      <a href={changes.some((c) => c.course_id !== 0) ? `#/courses/${courseId}/memory` : '#/settings'}>메모리 보기</a>
    </details>
  );
}
