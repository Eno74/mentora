import { type FormEvent, useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { AutoTextarea } from '../lib/AutoTextarea.tsx';
import { refHref, refLabel, refTitle } from '../lib/chat.ts';
import { queueTutorQuote } from '../lib/chatDraft.ts';
import { modelProblemText, modelText, problemText } from '../lib/messages.ts';
import {
  type ChatRef,
  type CourseHomeDetail,
  type DraftAttachment,
  type PastAttempt,
  type PastQuestion,
  type PastResult,
  type PastSitting,
  type PastSolveQuestion,
  type PastWrongItem,
  paged,
  type StoredKey,
} from '../lib/model.ts';
import { Notes } from '../lib/Notes.tsx';
import { figuresOf, PastRegions } from '../lib/PastSource.tsx';
import {
  accuracyText,
  answerText,
  choiceAnswer,
  choiceNumbers,
  questionKindText,
  resultText,
  tutorQuote,
} from '../lib/pastExams.ts';
import { Glyph } from '../lib/shell.tsx';
import { CourseHeader, CourseLoading, useCourseDetail } from './CourseFrame.tsx';
import { AnswerBlock } from './PastExamReviewPage.tsx';
import { ProviderPick, usePastProvider } from './PastExams.tsx';

/**
 * Asks the AI tutor of a material about a question, with `quote` (the question and the answer given) attached. Without
 * one, the lecture of the material opens on its tutor.
 */
export type AskTutor = (materialId: number, quote: DraftAttachment) => void;

/** The material the AI tutor is opened on for a question: the page of the course it is about, else where the student read last. */
export function tutorTarget(refs: ChatRef[], course: CourseHomeDetail): { materialId: number; href: string } | null {
  const ref = refs[0];
  if (ref) return { materialId: ref.material_id, href: refHref(ref) };
  const last = course.last_place?.material_id ?? 0;
  const material =
    course.material_list.find((m) => m.id === last) ?? course.material_list.find(paged) ?? course.material_list[0];
  return material ? { materialId: material.id, href: `#/materials/${material.id}` } : null;
}

/**
 * The pages of the course's materials a question is about: those `given` (by its marking) first, then those found for
 * it; null until they are found (and for no question, 0).
 */
export function useQuestionRefs(questionId: number, given: ChatRef[]): ChatRef[] | null {
  const [found, setFound] = useState<ChatRef[] | null>(null);
  useEffect(() => {
    let current = true;
    setFound(null);
    if (questionId === 0) return;
    api.pastRefs(questionId).then(
      (out) => {
        if (current) setFound(out.refs);
      },
      () => {
        if (current) setFound([]);
      },
    );
    return () => {
      current = false;
    };
  }, [questionId]);
  if (found === null) return null;
  const refs = [...given];
  for (const r of found) {
    if (!refs.some((x) => x.material_id === r.material_id && x.page === r.page)) refs.push(r);
  }
  return refs;
}

/**
 * The pages of the course's materials a question is about, as chips that open them, and "AI 튜터에 묻기": the lecture
 * of the best match opens on its AI tutor with the question quoted, as "질문하기" quotes a selection. Without `ask`
 * (in a past exam's tab, whose tutor has the question on screen quoted already) only the chips.
 */
export function QuestionHelp({
  question,
  answer,
  given,
  course,
  onAsk,
  ask: withAsk = true,
}: {
  question: PastSolveQuestion;
  /** The student's answer, quoted with the question. */
  answer: string;
  /** The pages the marking was given, shown first. */
  given: ChatRef[];
  course: CourseHomeDetail;
  onAsk?: AskTutor;
  ask?: boolean;
}) {
  const refs = useQuestionRefs(question.id, given) ?? given;
  const target = tutorTarget(refs, course);
  const ask = () => {
    if (!target) return;
    const quote = tutorQuote(question.exam_label, question, answer);
    if (onAsk) {
      onAsk(target.materialId, quote);
      return;
    }
    queueTutorQuote(target.materialId, quote);
    window.location.hash = target.href;
  };
  return (
    <div className="past-help">
      {refs.length > 0 && (
        <div className="actions past-refs">
          <span className="muted">관련 수업자료</span>
          {refs.map((r) => (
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
      {withAsk && (
        <button
          type="button"
          className="button"
          disabled={!target}
          title={
            target
              ? '관련 강의자료의 AI 튜터에 이 문제를 인용해 묻습니다'
              : '과목에 강의자료를 올리면 물어볼 수 있습니다'
          }
          onClick={ask}
        >
          AI 튜터에 묻기
        </button>
      )}
    </div>
  );
}

/**
 * Whether "원본 보기" is open: closed until the student opens it, then as they last left it, on every question of every
 * past exam.
 */
const ORIGINAL_KEY = 'mentora.past.original';

/**
 * The question as it is asked: what set it is of, its text, and the area of the original it was read from (not where
 * the original is shown `beside` it).
 */
function QuestionBody({ question, beside }: { question: PastSolveQuestion; beside: boolean }) {
  const [original, setOriginal] = useState(() => localStorage.getItem(ORIGINAL_KEY) === '1');
  return (
    <>
      <p className="past-question-meta">
        <span className="badge badge-muted">{question.exam_label}</span>{' '}
        <strong>{question.number || question.position}번</strong>{' '}
        <span className="badge badge-muted">{questionKindText(question.kind)}</span>{' '}
        {question.topic && <span className="badge badge-note_rule">{question.topic}</span>}{' '}
        {question.points > 0 && <span className="muted">{question.points}점</span>}
      </p>
      <Notes
        markdown={question.body}
        figure={figuresOf(
          question.exam_id,
          question.files,
          question.figures,
          question.number || String(question.position),
        )}
      />
      {!beside && question.regions.length > 0 && (
        <details
          className="past-original"
          open={original}
          onToggle={(event) => {
            const open = event.currentTarget.open;
            setOriginal(open);
            localStorage.setItem(ORIGINAL_KEY, open ? '1' : '0');
          }}
        >
          <summary>원본 보기</summary>
          <PastRegions
            examId={question.exam_id}
            files={question.files}
            regions={question.regions}
            number={question.number || String(question.position)}
          />
        </details>
      )}
      {!beside && question.lines !== '' && (
        <details className="past-original">
          <summary>
            원문 보기 ({question.line_from}–{question.line_to}줄)
          </summary>
          <pre className="past-lines">{question.lines}</pre>
        </details>
      )}
    </>
  );
}

const resultClass: Record<PastResult, string> = { correct: 'badge-ok', partial: 'badge-warn', wrong: 'badge-error' };

/** How an answer was marked: the mark, the answer to compare with, the explanation and what a model said of it. */
function ResultPanel({ question, attempt }: { question: PastQuestion; attempt: PastAttempt }) {
  return (
    <div className={`past-result past-result-${attempt.result}`}>
      <p className="past-result-head">
        <span className={`badge ${resultClass[attempt.result]}`}>{resultText(attempt.result)}</span>{' '}
        {attempt.estimated && (
          <span className="badge badge-warn" title="자료에 정답이 없어 AI가 수업자료를 참고해 쓴 답으로 채점했습니다">
            추정
          </span>
        )}{' '}
        <span className="muted">
          {attempt.graded_by === 'exact' && '정답과 비교'}
          {attempt.graded_by === 'model' &&
            `AI 채점${attempt.model ? ` · ${modelText(attempt.model)}` : ''} · ${attempt.score}점`}
          {attempt.graded_by === 'self' && '직접 채점'}
        </span>
      </p>
      <div className="past-answer">
        <p className="past-answer-label">내 답</p>
        {attempt.answer === '' ? (
          <p className="muted">답하지 않음</p>
        ) : (
          <pre className={question.kind === 'code' ? 'past-given past-given-code' : 'past-given'}>
            {answerText(question, attempt.answer)}
          </pre>
        )}
      </div>
      <AnswerBlock question={question} />
      {attempt.feedback && (
        <div className="past-answer">
          <p className="past-answer-label">피드백</p>
          <Notes markdown={attempt.feedback} />
        </div>
      )}
    </div>
  );
}

/** The input a kind of question is answered with. */
function AnswerInput({
  question,
  value,
  disabled,
  onChange,
}: {
  question: PastSolveQuestion;
  value: string;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  if (question.kind === 'choice' && question.choices.length > 0) {
    const picked = choiceNumbers(value);
    return (
      <fieldset className="past-choices" disabled={disabled}>
        <legend className="muted past-legend">답을 고르세요 (여럿이면 모두)</legend>
        {question.choices.map((choice, i) => (
          <button
            // biome-ignore lint/suspicious/noArrayIndexKey: the choices of a question, in their order
            key={i}
            type="button"
            className="past-choice"
            aria-pressed={picked.includes(i + 1)}
            onClick={() =>
              onChange(choiceAnswer(picked.includes(i + 1) ? picked.filter((n) => n !== i + 1) : [...picked, i + 1]))
            }
          >
            <span className="past-choice-mark">{i + 1}</span>
            <span>{choice}</span>
          </button>
        ))}
      </fieldset>
    );
  }
  if (question.kind === 'ox') {
    return (
      <fieldset className="past-ox" disabled={disabled}>
        <legend className="muted past-legend">참이면 O, 거짓이면 X</legend>
        {(['O', 'X'] as const).map((mark) => (
          <button
            key={mark}
            type="button"
            className="past-choice past-ox-mark"
            aria-pressed={value === mark}
            onClick={() => onChange(mark)}
          >
            {mark}
          </button>
        ))}
      </fieldset>
    );
  }
  if (question.kind === 'short' || question.kind === 'choice') {
    return (
      <label className="field">
        <span>{question.kind === 'choice' ? '답 (보기 번호)' : '답'}</span>
        <input
          type="text"
          value={value}
          disabled={disabled}
          maxLength={500}
          autoComplete="off"
          onChange={(e) => onChange(e.target.value)}
        />
      </label>
    );
  }
  // Code keeps the code face as it is; an output (and why) or a blank is in it with Korean at its own width; an essay is
  // in the page's face.
  const code = question.kind !== 'essay';
  return (
    <label className="field">
      <span>{question.kind === 'code_output' ? '출력 (컴파일 에러면 그렇게 쓰고 이유를)' : '답'}</span>
      <AutoTextarea
        className={question.kind === 'code' ? 'past-code' : code ? 'past-code-text' : undefined}
        rows={4}
        value={value}
        disabled={disabled}
        maxLength={6000}
        spellCheck={!code}
        onChange={(e) => onChange(e.target.value)}
      />
    </label>
  );
}

/** Where a sitting was left: the first question not answered in it; -1 when every one is. */
export function firstUnanswered(sitting: PastSitting): number {
  const answered = new Set(sitting.attempts.map((a) => a.question_id));
  return sitting.questions.findIndex((q) => !answered.has(q.id));
}

/** A sitting with an answer given, or marked again: the answer kept, the question as the answer showed it. */
export function withAnswer(sitting: PastSitting, attempt: PastAttempt, question: PastQuestion): PastSitting {
  return {
    ...sitting,
    attempts: [...sitting.attempts.filter((a) => a.id !== attempt.id), attempt],
    questions: sitting.questions.map((q) => (q.id === question.id ? { ...q, ...question } : q)),
  };
}

/**
 * A sitting: the questions of a set, a mix or the wrong ones, one at a time. An answer is marked at once where it can
 * be compared with the exam's own; else by a model with the student's key, or by the student after seeing the answer.
 */
export function PastRunPage({
  id,
  runId,
  providers,
}: {
  id: number;
  runId: number;
  providers: { name: string; label: string }[];
}) {
  const { course, keys, error: courseError } = useCourseDetail(id);
  const [sitting, setSitting] = useState<PastSitting | null>(null);
  const [error, setError] = useState('');
  const [at, setAt] = useState(0);
  const [done, setDone] = useState(false);

  useEffect(() => {
    let current = true;
    api.pastRun(runId).then(
      (loaded) => {
        if (!current) return;
        setSitting(loaded);
        const next = firstUnanswered(loaded);
        setAt(Math.max(next, 0));
        setDone(next < 0 && loaded.questions.length > 0);
      },
      (failure) => {
        if (current) setError(problemText(failure));
      },
    );
    return () => {
      current = false;
    };
  }, [runId]);

  if (!course) return <CourseLoading error={courseError} />;
  const head = <CourseHeader id={id} name={course.name} title={sitting?.run.title ?? '기출 풀기'} current="exam" />;
  if (!sitting) {
    return (
      <>
        {head}
        {error ? <p className="error">{error}</p> : <p className="muted">불러오는 중…</p>}
      </>
    );
  }
  return (
    <>
      {head}
      <p className="crumb">
        <a href={`#/courses/${id}/exam`}>← 시험 대비</a>
      </p>
      <Sitting
        courseId={id}
        sitting={sitting}
        onSitting={(update) => setSitting((s) => (s ? update(s) : s))}
        at={at}
        onAt={setAt}
        done={done}
        onDone={setDone}
        keys={keys}
        providers={providers}
        course={course}
      />
    </>
  );
}

/**
 * The questions of a sitting, one at a time, with their pills to move between them and, once every one is answered,
 * how it went. Where it is (`at`, `done`) and the answers being written (`drafts`) are its owner's: a tab of the study
 * screen keeps them while another tab is on screen. `beside`: the original is shown beside the questions.
 */
export function Sitting({
  courseId,
  sitting,
  onSitting,
  at,
  onAt,
  done,
  onDone,
  keys,
  providers,
  course,
  drafts,
  onDraft,
  beside = false,
  onAsk,
}: {
  courseId: number;
  sitting: PastSitting;
  onSitting: (update: (s: PastSitting) => PastSitting) => void;
  at: number;
  onAt: (at: number) => void;
  done: boolean;
  onDone: (done: boolean) => void;
  keys: StoredKey[];
  providers: { name: string; label: string }[];
  course: CourseHomeDetail;
  drafts?: Readonly<Record<number, string>>;
  onDraft?: (questionId: number, value: string) => void;
  beside?: boolean;
  onAsk?: AskTutor;
}) {
  const answered = useCallback(
    (attempt: PastAttempt, question: PastQuestion) => onSitting((s) => withAnswer(s, attempt, question)),
    [onSitting],
  );
  const { questions, attempts } = sitting;
  const last = new Map<number, PastAttempt>();
  for (const a of [...attempts].sort((x, y) => x.id - y.id)) last.set(a.question_id, a);
  const correct = [...last.values()].filter((a) => a.result === 'correct').length;
  const question = questions[Math.min(at, questions.length - 1)];
  if (question === undefined) {
    return (
      <p className="muted">
        이 풀이의 문항이 모두 지워졌습니다. <a href={`#/courses/${courseId}/exam`}>시험 대비로</a>
      </p>
    );
  }
  const go = (i: number) => {
    onAt(i);
    onDone(false);
  };

  return (
    <>
      <div className="past-progress">
        <span>
          {last.size} / {questions.length}문항 풂 · {accuracyText(correct, last.size)}
        </span>
        <progress value={last.size} max={questions.length} />
      </div>
      <nav className="past-pills" aria-label="문항 이동">
        {questions.map((q, i) => {
          const result = last.get(q.id)?.result;
          return (
            <button
              key={q.id}
              type="button"
              className={`past-pill${result ? ` past-pill-${result}` : ''}`}
              aria-current={!done && i === at ? 'true' : undefined}
              aria-label={`${i + 1}번째 문항${result ? ` · ${resultText(result)}` : ''}`}
              onClick={() => go(i)}
            >
              {i + 1}
            </button>
          );
        })}
      </nav>

      {done ? (
        <section className="card past-summary" aria-label="결과">
          <h2>다 풀었습니다</h2>
          <p className="past-score">{accuracyText(correct, last.size)}</p>
          <ul className="list">
            {questions
              .filter((q) => last.get(q.id)?.result !== 'correct')
              .map((q) => (
                <li key={q.id} className="row">
                  <button type="button" className="row-link past-row-button" onClick={() => go(questions.indexOf(q))}>
                    <span className="row-title">
                      {q.exam_label} {q.number || q.position}번{' '}
                      <span className={`badge ${resultClass[last.get(q.id)?.result ?? 'wrong']}`}>
                        {resultText(last.get(q.id)?.result ?? 'wrong')}
                      </span>
                    </span>
                    <span className="muted">{q.body.replace(/\s+/g, ' ').slice(0, 80)}</span>
                  </button>
                </li>
              ))}
          </ul>
          <div className="actions">
            <a className="button" href={`#/courses/${courseId}/exam`}>
              시험 대비로
            </a>
            {correct < last.size && (
              <a className="button button-primary" href={`#/courses/${courseId}/past-wrong`}>
                틀린 문제 모아보기
              </a>
            )}
          </div>
        </section>
      ) : (
        <QuestionCard
          key={question.id}
          question={question}
          runId={sitting.run.id}
          attempt={last.get(question.id) ?? null}
          keys={keys}
          providers={providers}
          course={course}
          isLast={at >= questions.length - 1}
          onAnswered={answered}
          onNext={() => {
            if (at < questions.length - 1) onAt(at + 1);
            else onDone(true);
          }}
          draft={drafts?.[question.id] ?? ''}
          onDraft={onDraft ? (value) => onDraft(question.id, value) : undefined}
          beside={beside}
          onAsk={onAsk}
        />
      )}
    </>
  );
}

/** One question of a sitting: asked, answered, marked. */
function QuestionCard({
  question,
  runId,
  attempt,
  keys,
  providers,
  course,
  isLast,
  onAnswered,
  onNext,
  draft,
  onDraft,
  beside,
  onAsk,
}: {
  question: PastSolveQuestion;
  runId: number;
  attempt: PastAttempt | null;
  keys: StoredKey[];
  providers: { name: string; label: string }[];
  course: CourseHomeDetail;
  isLast: boolean;
  onAnswered: (attempt: PastAttempt, question: PastQuestion) => void;
  onNext: () => void;
  /** The answer being written, kept by the sitting's owner while the question is away. */
  draft: string;
  onDraft?: (value: string) => void;
  beside: boolean;
  onAsk?: AskTutor;
}) {
  const [value, setDraftValue] = useState(draft);
  const setValue = (next: string) => {
    setDraftValue(next);
    onDraft?.(next);
  };
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  // Answering again a question already answered; and the answer shown to mark one's own answer by.
  const [again, setAgain] = useState(false);
  const [shown, setShown] = useState<PastQuestion | null>(null);
  const [provider, setProvider] = usePastProvider(keys);
  const providerLabel = (name: string) => providers.find((p) => p.name === name)?.label ?? name;
  const marked = attempt !== null && !again;

  const send = async (extra: { self?: PastResult; model?: boolean }) => {
    setBusy(true);
    setError('');
    try {
      const out = await api.answerPast(question.id, {
        run_id: runId,
        answer: value,
        provider: extra.self ? undefined : provider || undefined,
        ...extra,
      });
      onAnswered(out.attempt, out.question);
      onDraft?.('');
      setAgain(false);
      setShown(null);
    } catch (failure) {
      setError(modelProblemText(failure));
    } finally {
      setBusy(false);
    }
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (question.instant || provider) void send({});
    else void reveal();
  };
  // Without a key, what a model would mark is marked by the student: the answer is shown first.
  const reveal = async () => {
    setBusy(true);
    setError('');
    try {
      setShown(await api.pastQuestion(question.id));
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };
  const remark = async (result: PastResult) => {
    if (!attempt) return;
    setBusy(true);
    setError('');
    try {
      onAnswered(await api.remarkPast(attempt.id, result), question);
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  const byModel = !question.instant;
  return (
    <section className="card past-question" aria-label={`${question.number || question.position}번 문항`}>
      <QuestionBody question={question} beside={beside} />
      {marked && attempt ? (
        <>
          <ResultPanel question={question} attempt={attempt} />
          <QuestionHelp
            question={question}
            answer={attempt.answer}
            given={attempt.refs}
            course={course}
            onAsk={onAsk}
            ask={!beside}
          />
          {error && <p className="error">{error}</p>}
          <div className="actions past-next">
            {attempt.result !== 'correct' && (
              <button
                type="button"
                className="button button-quiet"
                disabled={busy}
                onClick={() => void remark('correct')}
              >
                내 답이 맞음
              </button>
            )}
            {attempt.result === 'correct' && attempt.graded_by !== 'exact' && (
              <button
                type="button"
                className="button button-quiet"
                disabled={busy}
                onClick={() => void remark('wrong')}
              >
                틀림으로 고치기
              </button>
            )}
            {attempt.graded_by === 'exact' && attempt.result === 'wrong' && attempt.answer !== '' && provider && (
              <button
                type="button"
                className="button button-quiet"
                disabled={busy}
                title="표현이 달라 틀렸다고 나온 답을 AI가 다시 봅니다"
                onClick={() => {
                  setValue(attempt.answer);
                  setBusy(true);
                  setError('');
                  api.answerPast(question.id, { run_id: runId, answer: attempt.answer, provider, model: true }).then(
                    (out) => {
                      onAnswered(out.attempt, out.question);
                      setBusy(false);
                    },
                    (failure) => {
                      setError(modelProblemText(failure));
                      setBusy(false);
                    },
                  );
                }}
              >
                {busy ? '채점 중…' : 'AI로 다시 채점'}
              </button>
            )}
            <button
              type="button"
              className="button"
              disabled={busy}
              onClick={() => {
                setValue('');
                setAgain(true);
              }}
            >
              다시 풀기
            </button>
            <button type="button" className="button button-primary" onClick={onNext}>
              {isLast ? '결과 보기' : '다음 문제 →'}
            </button>
          </div>
        </>
      ) : (
        <form className="past-answer-form" onSubmit={submit}>
          <AnswerInput question={question} value={value} disabled={busy || shown !== null} onChange={setValue} />
          {shown !== null ? (
            <div className="past-result">
              <AnswerBlock question={shown} />
              <p className="muted">정답과 견주어 직접 채점하세요.</p>
              <div className="actions">
                {(['correct', 'partial', 'wrong'] as const).map((result) => (
                  <button
                    key={result}
                    type="button"
                    className="button"
                    disabled={busy}
                    onClick={() => void send({ self: result })}
                  >
                    {resultText(result)}
                  </button>
                ))}
              </div>
            </div>
          ) : (
            <>
              {byModel && keys.length > 0 && (
                <p className="muted help">
                  {question.has_answer
                    ? '이 문항은 AI가 채점합니다(내 API 키, 답 하나에 한 번 호출).'
                    : '자료에 정답이 없는 문항입니다. AI가 수업자료를 참고해 모범 답안을 쓰고 채점하며, 결과에 ‘추정’으로 표시됩니다.'}
                </p>
              )}
              {byModel && keys.length === 0 && (
                <p className="muted help">
                  AI 채점은 API 키가 있어야 합니다. 정답을 보고 직접 채점하거나{' '}
                  <a href="#/settings">설정에서 키를 저장</a>하세요.
                </p>
              )}
              {error && <p className="error">{error}</p>}
              <div className="actions past-next">
                {byModel && keys.length > 1 && (
                  <ProviderPick
                    keys={keys}
                    value={provider}
                    providerLabel={providerLabel}
                    onChange={setProvider}
                    label="채점 모델"
                  />
                )}
                <button type="button" className="button button-quiet" disabled={busy} onClick={() => void reveal()}>
                  정답 보고 직접 채점
                </button>
                <button type="submit" className="button button-primary" disabled={busy || value.trim() === ''}>
                  {busy ? '채점 중…' : byModel && !provider ? '정답 보기' : '채점'}
                </button>
              </div>
            </>
          )}
        </form>
      )}
    </section>
  );
}

/** The questions of the course last answered wrong or partly right, each with that answer, to read and to do again. */
export function PastWrongPage({ id }: { id: number }) {
  const { course, error: courseError } = useCourseDetail(id);
  const [items, setItems] = useState<PastWrongItem[] | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api.pastWrong(id).then(
      (out) => setItems(out.items),
      (failure) => setError(problemText(failure)),
    );
  }, [id]);
  if (!course) return <CourseLoading error={courseError} />;
  const again = async () => {
    setBusy(true);
    try {
      const run = await api.startPastRun(id, { mode: 'wrong' });
      window.location.hash = `#/courses/${id}/solve/${run.id}`;
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };
  return (
    <>
      <CourseHeader id={id} name={course.name} title="틀린 문제" current="exam" />
      <p className="crumb">
        <a href={`#/courses/${id}/exam`}>← 시험 대비</a>
      </p>
      {error && <p className="error">{error}</p>}
      {items === null && !error && <p className="muted">불러오는 중…</p>}
      {items !== null && items.length === 0 && <p className="muted">마지막으로 푼 답이 틀린 문항이 없습니다.</p>}
      {items !== null && items.length > 0 && (
        <p className="past-stats">
          <span>마지막으로 푼 답이 틀렸거나 부분 정답인 문항 {items.length}개</span>
          <button type="button" className="button button-primary" disabled={busy} onClick={() => void again()}>
            {items.length}문항 다시 풀기
          </button>
        </p>
      )}
      {items?.map(({ question, attempt }) => (
        <section
          key={question.id}
          className="card past-question"
          aria-label={`${question.exam_label} ${question.number || question.position}번`}
        >
          <QuestionBody question={question} beside={false} />
          <ResultPanel question={question} attempt={attempt} />
          <QuestionHelp question={question} answer={attempt.answer} given={attempt.refs} course={course} />
        </section>
      ))}
    </>
  );
}
