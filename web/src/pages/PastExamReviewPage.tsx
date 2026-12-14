import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { AutoTextarea } from '../lib/AutoTextarea.tsx';
import { failureText, problemText } from '../lib/messages.ts';
import type {
  PastExamDetail,
  PastKind,
  PastMeta,
  PastQuestion,
  PastQuestionEdit,
  PastQuestionKind,
  PastRegion,
} from '../lib/model.ts';
import { refHref, refLabel, refTitle } from '../lib/chat.ts';
import { Notes } from '../lib/Notes.tsx';
import { predictPlanText } from '../lib/PastPredict.tsx';
import { figuresOf, PastFigureView, PastPagePicker, PastRegions } from '../lib/PastSource.tsx';
import { linesOf, PAST_KINDS, PAST_TERMS, pageCount, QUESTION_KINDS, questionKindText } from '../lib/pastExams.ts';
import { addFigure, removeFigure } from '../lib/pastMarks.ts';
import { Dialog } from '../lib/popup.tsx';
import { Glyph } from '../lib/shell.tsx';
import { CourseHeader, CourseLoading, useCourseDetail } from './CourseFrame.tsx';
import { ProviderPick, usePastProvider } from '../lib/ProviderPick.tsx';
import { jobLine } from './PastExams.tsx';

const POLL_MS = 2000;

const blank: PastQuestionEdit = {
  number: '',
  kind: 'short',
  topic: '',
  points: 0,
  body: '',
  choices: [],
  answer: '',
  explanation: '',
  regions: [],
  figures: [],
  line_from: 0,
  line_to: 0,
};

/**
 * A past exam's questions as a model read them, for the student to check: each beside the area of the original it
 * was read from, to correct, delete or add to. Reading the exam again replaces them.
 */
export function PastExamPage({
  id,
  examId,
  providers,
}: {
  id: number;
  examId: number;
  providers: { name: string; label: string }[];
}) {
  const { course, keys, error: courseError } = useCourseDetail(id);
  const [detail, setDetail] = useState<PastExamDetail | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState<number | 'new' | null>(null);
  const [provider, setProvider] = usePastProvider(keys);
  const providerLabel = (name: string) => providers.find((p) => p.name === name)?.label ?? name;

  const refresh = useCallback(async () => {
    try {
      setDetail(await api.pastExam(examId));
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [examId]);
  useEffect(() => {
    void refresh();
  }, [refresh]);

  const active = detail?.exam.job?.status === 'queued' || detail?.exam.job?.status === 'running';
  // A set waiting in the line starts without the page asking: it is looked at until it has been read.
  const polling = active || (detail?.exam.waiting ?? 0) > 0;
  useEffect(() => {
    if (!polling) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [polling, refresh]);

  if (!course) return <CourseLoading error={courseError} />;
  const generated = detail?.exam.origin === 'generated';
  const head = (
    <CourseHeader id={id} name={course.name} title={generated ? '예상 문제 검토' : '기출 검토'} current="exam" />
  );
  if (!detail) {
    return (
      <>
        {head}
        {error ? <p className="error">{error}</p> : <p className="muted">불러오는 중…</p>}
      </>
    );
  }
  const { exam, questions, text } = detail;
  const pages = pageCount(exam.files);

  const act = async (work: () => Promise<unknown>) => {
    setBusy(true);
    setError('');
    try {
      await work();
      await refresh();
      return true;
    } catch (failure) {
      setError(problemText(failure));
      return false;
    } finally {
      setBusy(false);
    }
  };
  const extract = () => {
    if (
      questions.length > 0 &&
      !window.confirm(
        '다시 추출하면 문항이 새로 추출한 것으로 바뀝니다. 직접 고치거나 추가한 문항은 그대로 두고, 번호가 같은 문항의 풀이 기록은 남습니다. 계속할까요?',
      )
    ) {
      return;
    }
    void act(() => api.extractPastExam(exam.id, provider));
  };
  const extractOne = (question: PastQuestion) => {
    const name = question.number || question.position;
    if (
      question.edited &&
      !window.confirm(
        `${name}번은 직접 고친 문항입니다. 다시 추출하면 고친 내용이 새로 추출한 내용으로 바뀝니다. 계속할까요?`,
      )
    ) {
      return;
    }
    void act(() => api.extractPastExam(exam.id, provider, question.id));
  };
  const busyWith = active || exam.waiting > 0;
  const rereading = (question: PastQuestion) =>
    (active && exam.job?.question_id === question.id) || (exam.waiting > 0 && exam.wait_question === question.id);
  const remove = (question: PastQuestion) => {
    if (!window.confirm(`${question.number || question.position}번 문항과 그 풀이 기록을 지울까요?`)) return;
    void act(() => api.deletePastQuestion(question.id));
  };

  return (
    <>
      {head}
      <p className="crumb">
        <a href={`#/courses/${id}/exam`}>← 시험 대비</a>
      </p>
      {error && <p className="error">{error}</p>}

      <MetaCard
        key={`${exam.name}/${exam.year}/${exam.term}/${exam.kind}/${exam.credit}`}
        detail={detail}
        busy={busy}
        onSave={(meta) => act(() => api.savePastExam(exam.id, meta))}
      />

      <section className="card">
        <div className="past-head">
          <h2>문항 {questions.length}개</h2>
          <div className="actions">
            {questions.length > 0 && (
              <a className="button button-primary" href={`#/past/${exam.id}`}>
                이 세트 풀기
              </a>
            )}
          </div>
        </div>
        {generated && exam.plan && (
          <p className="muted">
            <span className="badge badge-predict">예상</span> {predictPlanText(exam.plan)}
            {exam.plan.follow_past && ' (기출 유형 비율대로)'}
          </p>
        )}
        {active && !exam.job?.question_id && (
          <p className="notice">
            {generated ? '예상 문제를 만드는 중입니다.' : '문제를 추출하는 중입니다.'} 끝나면 여기에 나타납니다.
          </p>
        )}
        {exam.waiting > 0 && !exam.wait_question && (
          <p className="notice">
            {generated ? '만들' : '추출'} 차례를 기다리는 중입니다({exam.waiting}번째).
          </p>
        )}
        {exam.job?.status === 'failed' && (
          <p className="error">
            {generated ? '만들기' : '추출'} 실패: {failureText(exam.job)}
          </p>
        )}
        {jobLine(exam) && <p className="muted">{jobLine(exam)}</p>}
        {exam.pictures && <p className="muted">그림으로 된 기출입니다. 그림을 읽는 모델로만 추출할 수 있습니다.</p>}
        {generated ? (
          keys.length > 0 && (
            <div className="inline-form past-extract">
              <ProviderPick
                keys={keys}
                value={provider}
                providerLabel={providerLabel}
                onChange={setProvider}
                label="만들 모델"
              />
              <button
                type="button"
                className="button"
                disabled={busy || busyWith}
                onClick={() => {
                  if (
                    questions.length === 0 ||
                    window.confirm(
                      '다시 만들면 문항이 새로 만든 것으로 바뀌고, 지금 문항의 풀이 기록은 지워집니다. 직접 고치거나 추가한 문항은 그대로 둡니다. 계속할까요?',
                    )
                  ) {
                    void act(() => api.extractPastExam(exam.id, provider));
                  }
                }}
              >
                다시 만들기
              </button>
            </div>
          )
        ) : keys.length === 0 ? (
          <p className="notice">
            문제를 추출하려면 API 키가 필요합니다. <a href="#/settings">설정에서 키 저장하기</a>
          </p>
        ) : (
          <div className="inline-form past-extract">
            <ProviderPick
              keys={keys}
              value={provider}
              providerLabel={providerLabel}
              onChange={setProvider}
              label="추출에 쓸 모델"
            />
            <button type="button" className="button" disabled={busy || busyWith} onClick={extract}>
              {questions.length > 0 ? '다시 추출' : '문제 추출'}
            </button>
          </div>
        )}
        {generated ? (
          <p className="muted help">
            AI가 이 과목의 기출과 범위 자료로 만든 예상 문제입니다. 모범 답안·해설도 AI가 쓴 것이라 틀릴 수 있으니 근거
            자료와 견주어 보고 고치세요.
          </p>
        ) : (
          <p className="muted help">
            추출한 문항은 틀릴 수 있습니다. 원본 영역과 나란히 보고 고치거나, 그 문항만 다시 추출하세요. 정답·해설은
            자료에 있는 것만 가져오고, 없으면 비워 둡니다(풀 때 AI가 수업자료를 참고해 '추정' 답을 씁니다). 문제 속
            그림은 원본에서 잘라 문제에 붙입니다.
          </p>
        )}
      </section>

      {questions.map((q) =>
        editing === q.id ? (
          <QuestionForm
            key={q.id}
            title={`${q.number || q.position}번 고치기`}
            initial={q}
            detail={detail}
            pages={pages}
            busy={busy}
            onCancel={() => setEditing(null)}
            onSave={async (edit) => {
              if (await act(() => api.savePastQuestion(q.id, edit))) setEditing(null);
            }}
          />
        ) : (
          <section key={q.id} className="card past-question" aria-label={`${q.number || q.position}번 문항`}>
            <div className="past-head">
              <h3 className="past-question-title">
                {q.number || q.position}번 <span className="badge badge-muted">{questionKindText(q.kind)}</span>{' '}
                {q.topic && <span className="badge badge-note_rule">{q.topic}</span>}{' '}
                {q.points > 0 && <span className="muted">{q.points}점</span>}{' '}
                {q.edited && <span className="muted">· 고침</span>}
              </h3>
              <div className="actions">
                {rereading(q) ? (
                  <span className="badge badge-muted">{active ? '다시 추출 중' : '다시 추출 대기'}</span>
                ) : (
                  keys.length > 0 &&
                  !generated && (
                    <button
                      type="button"
                      className="button button-quiet"
                      disabled={busy || busyWith}
                      onClick={() => extractOne(q)}
                    >
                      이 문항 다시 추출
                    </button>
                  )
                )}
                <button type="button" className="button button-quiet" disabled={busy} onClick={() => setEditing(q.id)}>
                  고치기
                </button>
                <button type="button" className="button button-quiet" disabled={busy} onClick={() => remove(q)}>
                  지우기
                </button>
              </div>
            </div>
            <div className="past-compare">
              <div className="past-read">
                <Notes
                  markdown={q.body}
                  figure={figuresOf(exam.id, exam.files, q.figures, q.number || String(q.position))}
                />
                {q.choices.length > 0 && (
                  <ol className="past-choice-list">
                    {q.choices.map((c, i) => (
                      // biome-ignore lint/suspicious/noArrayIndexKey: the choices of a question, in their order
                      <li key={i}>{c}</li>
                    ))}
                  </ol>
                )}
                <AnswerBlock question={q} predicted={generated} />
                <PastBasis question={q} />
              </div>
              {(q.regions.length > 0 || q.line_from > 0) && (
                <div className="past-original">
                  <p className="muted past-original-label">원본</p>
                  <PastRegions
                    examId={exam.id}
                    files={exam.files}
                    regions={q.regions}
                    number={q.number || String(q.position)}
                  />
                  {q.line_from > 0 && (
                    <>
                      <pre className="past-lines">{linesOf(text, q.line_from, q.line_to)}</pre>
                      <p className="muted">
                        원문 {q.line_from}–{q.line_to}줄
                      </p>
                    </>
                  )}
                </div>
              )}
            </div>
          </section>
        ),
      )}

      {editing === 'new' ? (
        <QuestionForm
          title="문항 추가"
          initial={blank}
          detail={detail}
          pages={pages}
          busy={busy}
          onCancel={() => setEditing(null)}
          onSave={async (edit) => {
            if (await act(() => api.addPastQuestion(exam.id, edit))) setEditing(null);
          }}
        />
      ) : (
        <p>
          <button type="button" className="button" disabled={busy} onClick={() => setEditing('new')}>
            + 문항 직접 추가
          </button>
        </p>
      )}
    </>
  );
}

/**
 * What a written ("예상") question stands on: the pages of the course's materials it is based on, as chips that open
 * them, and the past questions it is most like, which open their set.
 */
export function PastBasis({ question }: { question: Pick<PastQuestion, 'refs' | 'similar'> }) {
  if (question.refs.length === 0 && question.similar.length === 0) return null;
  return (
    <div className="past-answer past-basis">
      <p className="past-answer-label">근거</p>
      {question.refs.length > 0 && (
        <div className="actions past-refs">
          <span className="muted">자료</span>
          {question.refs.map((r) => (
            <a
              key={`${r.material_id}/${r.page}`}
              className="button chat-ref"
              href={refHref(r)}
              target="_blank"
              rel="noopener"
              title={`${refTitle(r)} · 새 탭에서 열기`}
            >
              <Glyph name="file" size={14} />
              <span>{refLabel(r)}</span>
            </a>
          ))}
        </div>
      )}
      {question.similar.length > 0 && (
        <div className="actions past-refs">
          <span className="muted">비슷한 기출</span>
          {question.similar.map((s) => (
            <a
              key={s.question_id}
              className="button chat-ref"
              href={`#/past/${s.exam_id}`}
              title="그 기출을 탭으로 열기"
            >
              <Glyph name="exam" size={14} />
              <span>
                {s.label} {s.number}번
              </span>
            </a>
          ))}
        </div>
      )}
    </div>
  );
}

/** The answer and explanation of a question as kept: the exam's own, else a model's estimate, else none. */
export function AnswerBlock({ question, predicted = false }: { question: PastQuestion; predicted?: boolean }) {
  const choice = (answer: string) => {
    const n = Number(answer);
    return question.kind === 'choice' && Number.isInteger(n) && n >= 1 && n <= question.choices.length
      ? `${n}. ${question.choices[n - 1]}`
      : answer;
  };
  if (!question.has_answer && !question.est_answer && !question.explanation) {
    return <p className="muted past-answer">정답: 자료에 없음</p>;
  }
  return (
    <div className="past-answer">
      {question.has_answer ? (
        <>
          <p className="past-answer-label">{predicted ? '모범 답안' : '정답'}</p>
          <Notes markdown={choice(question.answer)} lines />
        </>
      ) : (
        question.est_answer && (
          <>
            <p className="past-answer-label">
              모범 답안 <span className="badge badge-warn">추정</span>
            </p>
            <Notes markdown={question.est_answer} lines />
          </>
        )
      )}
      {question.explanation && (
        <>
          <p className="past-answer-label">해설</p>
          <Notes markdown={question.explanation} lines />
        </>
      )}
    </div>
  );
}

/** The name, year, semester, kind and credit of a past exam, to correct. */
function MetaCard({
  detail,
  busy,
  onSave,
}: {
  detail: PastExamDetail;
  busy: boolean;
  onSave: (meta: PastMeta) => void;
}) {
  const { exam } = detail;
  const [meta, setMeta] = useState<PastMeta>({
    name: exam.name,
    year: exam.year,
    term: exam.term,
    kind: exam.kind,
    credit: exam.credit,
  });
  const changed =
    meta.name !== exam.name ||
    meta.year !== exam.year ||
    meta.term !== exam.term ||
    meta.kind !== exam.kind ||
    meta.credit !== exam.credit;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    onSave(meta);
  };
  return (
    <section className="card">
      <h2>
        {exam.label} {exam.origin === 'paste' && <span className="badge badge-muted">붙여넣기</span>}
      </h2>
      <form className="inline-form past-meta" onSubmit={submit}>
        <label className="field past-meta-name">
          <span>이름</span>
          <input
            type="text"
            value={meta.name}
            maxLength={120}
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
          <span>출처</span>
          <input
            type="text"
            value={meta.credit}
            maxLength={60}
            placeholder="에타, 직접 정리 …"
            onChange={(e) => setMeta({ ...meta, credit: e.target.value })}
          />
        </label>
        <button type="submit" className="button" disabled={busy || !changed}>
          저장
        </button>
      </form>
      <p className="muted">
        {exam.files.map((f) => f.name).join(', ')}
        {pageCount(exam.files) > 0 && ` · ${pageCount(exam.files)}쪽`}
      </p>
    </section>
  );
}

/** A question to write or correct: its text, kind, choices, answer and where it is in the original. */
function QuestionForm({
  title,
  initial,
  detail,
  pages,
  busy,
  onCancel,
  onSave,
}: {
  title: string;
  initial: PastQuestionEdit;
  detail: PastExamDetail;
  pages: number;
  busy: boolean;
  onCancel: () => void;
  onSave: (edit: PastQuestionEdit) => void;
}) {
  const [edit, setEdit] = useState<PastQuestionEdit>({
    number: initial.number,
    kind: initial.kind,
    topic: initial.topic,
    points: initial.points,
    body: initial.body,
    choices: initial.choices,
    answer: initial.answer,
    explanation: initial.explanation,
    regions: initial.regions,
    figures: initial.figures,
    line_from: initial.line_from,
    line_to: initial.line_to,
  });
  const [choices, setChoices] = useState(initial.choices.join('\n'));
  const [picking, setPicking] = useState<'region' | 'figure' | null>(null);
  const textSource = detail.exam.files.some((f) => f.kind === 'text');
  const submit = (event: FormEvent) => {
    event.preventDefault();
    onSave({ ...edit, choices: edit.kind === 'choice' ? choices.split('\n').filter((c) => c.trim() !== '') : [] });
  };
  return (
    <section className="card past-question past-editing" aria-label={title}>
      <h3>{title}</h3>
      <form onSubmit={submit}>
        <div className="inline-form past-meta">
          <label className="field past-meta-short">
            <span>번호</span>
            <input
              type="text"
              value={edit.number}
              maxLength={40}
              onChange={(e) => setEdit({ ...edit, number: e.target.value })}
            />
          </label>
          <label className="field past-meta-short">
            <span>유형</span>
            <select value={edit.kind} onChange={(e) => setEdit({ ...edit, kind: e.target.value as PastQuestionKind })}>
              {QUESTION_KINDS.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          <label className="field past-meta-name">
            <span>주제</span>
            <input
              type="text"
              value={edit.topic}
              maxLength={80}
              onChange={(e) => setEdit({ ...edit, topic: e.target.value })}
            />
          </label>
          <label className="field past-meta-short">
            <span>배점</span>
            <input
              type="number"
              min={0}
              max={1000}
              step="0.5"
              value={edit.points || ''}
              onChange={(e) => setEdit({ ...edit, points: Number(e.target.value) || 0 })}
            />
          </label>
        </div>
        <label className="field">
          <span>문제 (마크다운: 코드는 ``` 블록, 수식은 $…$, 그림은 ⟦그림 1⟧, 빈칸은 ⟦(A)⟧)</span>
          <AutoTextarea
            className="past-code-text"
            rows={8}
            value={edit.body}
            required
            onChange={(e) => setEdit({ ...edit, body: e.target.value })}
          />
        </label>
        {edit.kind === 'choice' && (
          <label className="field">
            <span>보기 (한 줄에 하나)</span>
            <AutoTextarea rows={5} value={choices} onChange={(e) => setChoices(e.target.value)} />
          </label>
        )}
        <label className="field">
          <span>
            {edit.kind === 'choice'
              ? '정답 (보기 번호, 여럿이면 2,4)'
              : edit.kind === 'ox'
                ? '정답 (O 또는 X)'
                : '정답 (자료에 없으면 비워 두기)'}
          </span>
          <AutoTextarea
            className={edit.kind === 'code' ? 'past-code' : 'past-code-text'}
            rows={2}
            value={edit.answer}
            onChange={(e) => setEdit({ ...edit, answer: e.target.value })}
          />
        </label>
        <label className="field">
          <span>해설</span>
          <AutoTextarea
            rows={3}
            value={edit.explanation}
            onChange={(e) => setEdit({ ...edit, explanation: e.target.value })}
          />
        </label>
        {textSource && (
          <div className="inline-form past-meta">
            <label className="field past-meta-short">
              <span>원문 첫 줄</span>
              <input
                type="number"
                min={0}
                value={edit.line_from || ''}
                onChange={(e) => setEdit({ ...edit, line_from: Number(e.target.value) || 0 })}
              />
            </label>
            <label className="field past-meta-short">
              <span>원문 끝 줄</span>
              <input
                type="number"
                min={0}
                value={edit.line_to || ''}
                onChange={(e) => setEdit({ ...edit, line_to: Number(e.target.value) || 0 })}
              />
            </label>
          </div>
        )}
        {pages > 0 && (
          <div className="past-region-edit">
            <p className="muted">원본 영역 {edit.regions.length}개</p>
            <ul className="list">
              {edit.regions.map((r, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: the areas of a question, in their order
                <li key={i} className="row">
                  <span>
                    {r.page}쪽 · 가로 {Math.round(r.x * 100)}–{Math.round((r.x + r.w) * 100)}% · 세로{' '}
                    {Math.round(r.y * 100)}–{Math.round((r.y + r.h) * 100)}%
                  </span>
                  <button
                    type="button"
                    className="button button-quiet"
                    onClick={() => setEdit({ ...edit, regions: edit.regions.filter((_, j) => j !== i) })}
                  >
                    빼기
                  </button>
                </li>
              ))}
            </ul>
            <button type="button" className="button" onClick={() => setPicking('region')}>
              원본에서 영역 잡기
            </button>
          </div>
        )}
        {pages > 0 && (
          <div className="past-region-edit">
            <p className="muted">문제 속 그림 {edit.figures.length}개 · 문제의 ⟦그림 N⟧ 자리에 보입니다</p>
            <ul className="list past-figure-list">
              {edit.figures.map((f, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: the figures of a question, in their order
                <li key={i} className="row">
                  <span className="past-figure-thumb">
                    <PastFigureView
                      examId={detail.exam.id}
                      files={detail.exam.files}
                      figure={f}
                      label={`그림 ${i + 1}`}
                    />
                  </span>
                  <span>
                    그림 {i + 1} · {f.page}쪽
                  </span>
                  <button
                    type="button"
                    className="button button-quiet"
                    onClick={() => setEdit({ ...edit, ...removeFigure(edit.body, edit.figures, i) })}
                  >
                    빼기
                  </button>
                </li>
              ))}
            </ul>
            <button
              type="button"
              className="button"
              disabled={edit.figures.length >= 8}
              onClick={() => setPicking('figure')}
            >
              원본에서 그림 잘라 넣기
            </button>
          </div>
        )}
        <div className="actions dialog-actions">
          <button type="button" className="button button-quiet" onClick={onCancel}>
            취소
          </button>
          <button type="submit" className="button button-primary" disabled={busy || edit.body.trim() === ''}>
            저장
          </button>
        </div>
      </form>
      {picking === 'region' && (
        <RegionDialog
          title="원본에서 영역 잡기"
          hint="문항이 있는 곳을 끌어서 고르세요"
          detail={detail}
          pages={pages}
          regions={edit.regions}
          onClose={() => setPicking(null)}
          onPick={(region) => {
            setEdit({ ...edit, regions: [...edit.regions, region].slice(-8) });
            setPicking(null);
          }}
        />
      )}
      {picking === 'figure' && (
        <RegionDialog
          title="원본에서 그림 잘라 넣기"
          hint="그림을 끌어서 고르세요. 문제 끝에 ⟦그림 N⟧으로 붙고, 자리는 옮길 수 있습니다"
          detail={detail}
          pages={pages}
          regions={edit.figures.length > 0 ? edit.figures : edit.regions}
          onClose={() => setPicking(null)}
          onPick={(figure) => {
            setEdit({ ...edit, ...addFigure(edit.body, edit.figures, figure) });
            setPicking(null);
          }}
        />
      )}
    </section>
  );
}

/** A page of the original to drag an area on. */
function RegionDialog({
  title,
  hint,
  detail,
  pages,
  regions,
  onClose,
  onPick,
}: {
  title: string;
  hint: string;
  detail: PastExamDetail;
  pages: number;
  regions: PastRegion[];
  onClose: () => void;
  onPick: (region: PastRegion) => void;
}) {
  const [page, setPage] = useState(regions[0]?.page ?? 1);
  return (
    <Dialog title={title} className="add-dialog past-region-dialog" onClose={onClose}>
      <div className="inline-form past-extract">
        <button type="button" className="button" disabled={page <= 1} onClick={() => setPage(page - 1)}>
          ← 이전 쪽
        </button>
        <span className="muted">
          {page} / {pages}쪽 · {hint}
        </span>
        <button type="button" className="button" disabled={page >= pages} onClick={() => setPage(page + 1)}>
          다음 쪽 →
        </button>
      </div>
      <PastPagePicker examId={detail.exam.id} files={detail.exam.files} page={page} marked={regions} onPick={onPick} />
    </Dialog>
  );
}
