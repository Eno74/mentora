import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from './api.ts';
import { dateTime, problemText } from './messages.ts';
import type { Memory, MemoryKind, MemoryList, MemorySource, MemorySuggestion } from './model.ts';

const kinds: Record<MemoryKind, string> = { note_rule: '노트 규칙', exam: '출제 경향', other: '기타 선호' };

const sources: Record<MemorySource, string> = {
  user: '직접 씀',
  chat: 'AI 대화에서',
  transcript: '녹취에서',
  note: '노트 작업에서',
};

/** Where a suggestion was found: "녹취에서 · 1주차.srt". */
function foundIn(s: MemorySuggestion): string {
  return s.origin ? `${sources[s.source]} · ${s.origin}` : sources[s.source];
}

function KindSelect({ value, onChange }: { value: MemoryKind; onChange: (kind: MemoryKind) => void }) {
  return (
    <label className="field">
      <span>종류</span>
      <select value={value} onChange={(e) => onChange(e.target.value as MemoryKind)}>
        {(Object.keys(kinds) as MemoryKind[]).map((k) => (
          <option key={k} value={k}>
            {kinds[k]}
          </option>
        ))}
      </select>
    </label>
  );
}

const MAX_TEXT = 500;

/**
 * A memory the app proposes. Nothing is remembered until the student saves it, in words, kind and scope they may change
 * first. `courseId` is the course on screen, offered as the scope; without it the suggestion's own scope is kept.
 */
export function SuggestionCard({
  suggestion,
  courseId,
  onDone,
}: {
  suggestion: MemorySuggestion;
  courseId?: number;
  onDone: (saved: Memory | null) => void;
}) {
  const course = suggestion.course_id || courseId || 0;
  const [text, setText] = useState(suggestion.text);
  const [kind, setKind] = useState<MemoryKind>(suggestion.kind);
  const [scope, setScope] = useState(course);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const act = async (work: () => Promise<Memory | null>) => {
    setBusy(true);
    setError('');
    try {
      onDone(await work());
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };
  const save = (event: FormEvent) => {
    event.preventDefault();
    void act(() => api.acceptSuggestion(suggestion.id, { course_id: scope, kind, text }));
  };

  return (
    <form className="notice memory-suggestion" onSubmit={save}>
      <p>
        메모리에 저장할까요? <span className="muted">{foundIn(suggestion)}</span>
      </p>
      <label className="field">
        <span>내용</span>
        <input value={text} maxLength={MAX_TEXT} required onChange={(e) => setText(e.target.value)} />
      </label>
      <div className="inline-form">
        <KindSelect value={kind} onChange={setKind} />
        {course !== 0 && (
          <label className="field">
            <span>범위</span>
            <select value={scope} onChange={(e) => setScope(Number(e.target.value))}>
              <option value={course}>이 과목</option>
              <option value={0}>모든 과목</option>
            </select>
          </label>
        )}
      </div>
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button type="submit" className="button button-primary" disabled={busy}>
          저장
        </button>
        <button
          type="button"
          className="button button-quiet"
          disabled={busy}
          onClick={() => void act(() => api.dismissSuggestion(suggestion.id).then(() => null))}
        >
          저장 안 함
        </button>
      </div>
    </form>
  );
}

/** One memory: on or off, changed in place, or deleted. */
function MemoryRow({ memory, onChanged }: { memory: Memory; onChanged: () => Promise<void> }) {
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(memory.text);
  const [kind, setKind] = useState(memory.kind);
  const [error, setError] = useState('');

  const update = async (change: Partial<Pick<Memory, 'kind' | 'text' | 'enabled'>>) => {
    setError('');
    try {
      const { course_id, kind, text, enabled } = { ...memory, ...change };
      await api.updateMemory(memory.id, { course_id, kind, text, enabled });
      setEditing(false);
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
        <form
          className="grow"
          onSubmit={(event) => {
            event.preventDefault();
            void update({ kind, text });
          }}
        >
          <label className="field">
            <span>내용</span>
            <input value={text} maxLength={MAX_TEXT} required onChange={(e) => setText(e.target.value)} />
          </label>
          <div className="inline-form">
            <KindSelect value={kind} onChange={setKind} />
          </div>
          {error && <p className="error">{error}</p>}
          <div className="actions">
            <button type="submit" className="button button-primary">
              저장
            </button>
            <button
              type="button"
              className="button button-quiet"
              onClick={() => {
                setText(memory.text);
                setKind(memory.kind);
                setEditing(false);
              }}
            >
              취소
            </button>
          </div>
        </form>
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
          <span className={`badge badge-${memory.kind}`}>{kinds[memory.kind]}</span>{' '}
          <span className={memory.enabled ? 'row-title' : 'row-title muted'}>{memory.text}</span>
          <span className="muted">
            {sources[memory.source]} · {dateTime(memory.updated_at)}
            {memory.enabled ? '' : ' · 꺼 둠'}
          </span>
          {error && <span className="error">{error}</span>}
        </span>
      </label>
      <span className="actions">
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
 * The memories for every course (settings), or of one course (its home): what the models are given with every lecture
 * note, transcript, chat answer and syllabus of the course, and the suggestions waiting for the student.
 */
export function MemorySection({ courseId }: { courseId?: number }) {
  const [list, setList] = useState<MemoryList | null>(null);
  const [kind, setKind] = useState<MemoryKind>('note_rule');
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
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

  const add = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      await api.addMemory({ course_id: courseId ?? 0, kind, text, enabled: true });
      setText('');
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="card memory-section">
      <h2>{courseId ? '이 과목 메모리' : '메모리'}</h2>
      {courseId ? (
        <p className="muted help">
          이 과목의 노트·녹취 정리·대화·강의계획서 읽기에 함께 주는 한 줄 메모. 전체 메모리와 다르면 이쪽을 따르고, 끈
          것은 주지 않습니다.
        </p>
      ) : (
        <p className="muted">
          모든 과목의 강의 노트, 녹취 정리, AI 대화, 강의계획서 읽기에 함께 주는 짧은 메모입니다. 과목마다 다른 것은 과목의
          "메모리"에 적으세요. 한 줄에 하나씩, 끈 메모리는 주지 않습니다. 이미 만든 노트는 바뀌지 않습니다.
        </p>
      )}
      {list === null ? (
        <p className="muted">불러오는 중…</p>
      ) : (
        <>
          {list.suggestions.map((s) => (
            <SuggestionCard key={s.id} suggestion={s} courseId={courseId} onDone={() => void refresh()} />
          ))}
          {list.memories.length === 0 ? (
            <p className="muted">아직 메모리가 없습니다.</p>
          ) : (
            <ul className="list">
              {list.memories.map((m) => (
                <MemoryRow key={`${m.id}:${m.updated_at}`} memory={m} onChanged={refresh} />
              ))}
            </ul>
          )}
        </>
      )}
      <form className="memory-add" onSubmit={add}>
        <label className="field">
          <span>새 메모리</span>
          <input
            name="memory"
            required
            maxLength={MAX_TEXT}
            placeholder={courseId ? '예: 이 과목은 자료 밖 내용도 시험에 나옴' : '예: 용어는 영어 원어를 괄호로 병기'}
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </label>
        <div className="inline-form">
          <KindSelect value={kind} onChange={setKind} />
          <button type="submit" className="button" disabled={busy}>
            추가
          </button>
        </div>
      </form>
      {error && <p className="error">{error}</p>}
    </section>
  );
}
