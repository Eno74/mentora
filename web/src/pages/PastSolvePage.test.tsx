// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, api } from '../lib/api.ts';
import { loadChatDraft } from '../lib/chatDraft.ts';
import type {
  CourseHomeDetail,
  PastAttempt,
  PastExam,
  PastOverview,
  PastQuestion,
  PastSitting,
  PastSolveQuestion,
  StoredKey,
} from '../lib/model.ts';
import { PastExamSection, pastUploads } from './PastExams.tsx';
import { PastRunPage, PastWrongPage } from './PastSolvePage.tsx';

const providers = [{ name: 'deepseek', label: 'DeepSeek' }];
const key: StoredKey = {
  provider: 'deepseek',
  model: 'deepseek-flash',
  last4: 'abcd',
  updated_at: 0,
  checked_at: 0,
  images: false,
};

function question(over: Partial<PastSolveQuestion>): PastSolveQuestion {
  return {
    id: 1,
    exam_id: 5,
    position: 1,
    number: '1',
    kind: 'choice',
    topic: '',
    points: 0,
    body: '다음 중 스케줄러는?',
    choices: ['FIFO', 'malloc', 'printf'],
    regions: [],
    figures: [],
    line_from: 0,
    line_to: 0,
    edited: false,
    has_answer: true,
    instant: true,
    revealed: false,
    answer: '',
    explanation: '',
    est_answer: '',
    exam_label: '2023 2학기 중간',
    exam_name: 'os.pdf',
    exam_origin: 'upload',
    refs: [],
    similar: [],
    files: [],
    lines: '',
    ...over,
  };
}

function attempt(over: Partial<PastAttempt>): PastAttempt {
  return {
    id: 11,
    run_id: 3,
    question_id: 1,
    answer: '1',
    result: 'correct',
    score: 100,
    graded_by: 'exact',
    estimated: false,
    feedback: '',
    model_answer: '',
    refs: [],
    input_tokens: 0,
    output_tokens: 0,
    created_at: 0,
    appeals: [],
    solved: 'first',
    tries: 1,
    ...over,
  };
}

const course = {
  id: 2,
  name: '운영체제',
  jobs: [],
  material_list: [{ id: 40, name: 'week3.pdf', kind: 'pdf', pages: 9 }],
  last_place: null,
} as unknown as CourseHomeDetail;

function sitting(questions: PastSolveQuestion[], attempts: PastAttempt[] = []): PastSitting {
  return {
    run: {
      id: 3,
      course_id: 2,
      mode: 'set',
      exam_id: 5,
      title: '2023 2학기 중간',
      questions: questions.map((q) => q.id),
      created_at: 0,
      answered: 0,
      correct: 0,
      partial: 0,
    },
    questions,
    attempts,
  };
}

function revealed(q: PastSolveQuestion, over: Partial<PastQuestion>): PastQuestion {
  return { ...q, revealed: true, ...over };
}

beforeAll(() => {
  // jsdom draws no modal dialogs; showing one only opens it.
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    this.open = true;
  };
});

beforeEach(() => {
  vi.spyOn(api, 'course').mockResolvedValue(course);
  vi.spyOn(api, 'keys').mockResolvedValue([key]);
  vi.spyOn(api, 'pastRefs').mockResolvedValue({ refs: [] });
});

afterEach(() => {
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
  window.location.hash = '';
  vi.restoreAllMocks();
});

describe('a sitting', () => {
  it('marks a choice at once, shows the answer only then, and goes on to the next question', async () => {
    const first = question({});
    const second = question({
      id: 2,
      position: 2,
      number: '2',
      kind: 'ox',
      body: '프로세스는 실행 중인 프로그램이다.',
      choices: [],
    });
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([first, second]));
    const answer = vi.spyOn(api, 'answerPast').mockResolvedValue({
      attempt: attempt({}),
      question: revealed(first, { answer: '1', explanation: 'FIFO는 스케줄링 방식이다.' }),
    });
    render(<PastRunPage id={2} runId={3} providers={providers} />);

    const choice = await screen.findByRole('button', { name: /FIFO/ });
    expect(screen.queryByText('FIFO는 스케줄링 방식이다.')).toBeNull();
    // Nothing picked: nothing to mark.
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '채점' }).disabled).toBe(true);
    fireEvent.click(choice);
    expect(choice.getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(screen.getByRole('button', { name: '채점' }));
    await screen.findByText('FIFO는 스케줄링 방식이다.');
    expect(answer).toHaveBeenCalledWith(1, { run_id: 3, answer: '1', provider: 'deepseek' });
    expect(screen.getByText('정답과 비교')).toBeTruthy();
    expect(screen.getByText(/1 \/ 2문항 풂 · 정답률 100% \(1\/1\)/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '다음 문제 →' }));
    expect(await screen.findByText('프로세스는 실행 중인 프로그램이다.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'O' })).toBeTruthy();
  });

  it('opens where it was left, and sums up once every question is answered', async () => {
    const first = question({ revealed: true, answer: '1' });
    const second = question({
      id: 2,
      position: 2,
      number: '2',
      kind: 'short',
      body: '프로세스를 만드는 호출은?',
      choices: [],
    });
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([first, second], [attempt({})]));
    vi.spyOn(api, 'answerPast').mockResolvedValue({
      attempt: attempt({ id: 12, question_id: 2, answer: 'exec', result: 'wrong', score: 0 }),
      question: revealed(second, { answer: 'fork' }),
    });
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    // The first question was answered before: the second one is asked.
    const input = await screen.findByRole<HTMLInputElement>('textbox', { name: '답' });
    fireEvent.change(input, { target: { value: 'exec' } });
    fireEvent.click(screen.getByRole('button', { name: '채점' }));
    await screen.findByText('오답');
    fireEvent.click(screen.getByRole('button', { name: '결과 보기' }));
    expect(await screen.findByText('다 풀었습니다')).toBeTruthy();
    expect(screen.getByText('정답률 50% (1/2)', { selector: '.past-score' })).toBeTruthy();
    expect(screen.getByRole('link', { name: '틀린 문제 모아보기' }).getAttribute('href')).toBe(
      '#/courses/2/past-wrong',
    );
  });

  it('shows what a model made of an essay, marked as estimated where the exam gave no answer', async () => {
    const essay = question({
      kind: 'essay',
      body: '문맥 교환을 설명하시오.',
      choices: [],
      has_answer: false,
      instant: false,
    });
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([essay]));
    vi.spyOn(api, 'pastRefs').mockResolvedValue({
      refs: [{ material_id: 40, name: 'week3.pdf', page: 4, source: 'material' }],
    });
    const answer = vi.spyOn(api, 'answerPast').mockResolvedValue({
      attempt: attempt({
        answer: '레지스터를 저장한다.',
        result: 'partial',
        score: 60,
        graded_by: 'model',
        estimated: true,
        model: 'deepseek-flash',
        feedback: '다음 프로세스의 상태를 **불러오는** 것도 써야 합니다.',
        model_answer: '상태를 저장하고 불러온다.',
      }),
      question: revealed(essay, { est_answer: '상태를 저장하고 불러온다.' }),
    });
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    fireEvent.change(await screen.findByRole('textbox', { name: '답' }), { target: { value: '레지스터를 저장한다.' } });
    expect(screen.getByText(/자료에 정답이 없는 문항입니다/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '채점' }));
    await screen.findByText('부분 정답');
    expect(answer).toHaveBeenCalledWith(1, { run_id: 3, answer: '레지스터를 저장한다.', provider: 'deepseek' });
    expect(screen.getAllByText('추정').length).toBe(2); // the mark, and the model answer
    expect(screen.getByText('상태를 저장하고 불러온다.')).toBeTruthy();
    expect(screen.getByText(/AI 채점 · deepseek-flash · 60점/)).toBeTruthy();

    // The pages of the course it is about, and the tutor of the best one with the question quoted.
    const chip = await screen.findByRole('link', { name: /week3 p\.4/ });
    expect(chip.getAttribute('href')).toBe('#/materials/40/4');
    fireEvent.click(screen.getByRole('button', { name: 'AI 튜터에 묻기' }));
    expect(window.location.hash).toBe('#/materials/40/4');
    const [quote] = loadChatDraft(40).attachments;
    expect(quote?.source).toBe('exam');
    expect(quote?.text).toBe('[기출 2023 2학기 중간 1번]\n문맥 교환을 설명하시오.\n\n내 답: 레지스터를 저장한다.');
  });

  it('marks only by comparing or by a model: without a key an essay waits for one, no answer to mark it by', async () => {
    const essay = question({ kind: 'essay', body: '문맥 교환을 설명하시오.', choices: [], instant: false });
    vi.spyOn(api, 'keys').mockResolvedValue([]);
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([essay]));
    const answer = vi.spyOn(api, 'answerPast');
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    fireEvent.change(await screen.findByRole('textbox', { name: '답' }), { target: { value: '저장' } });
    expect(screen.getByText(/API 키가 있어야 합니다/)).toBeTruthy();
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '채점' }).disabled).toBe(true);
    expect(screen.queryByRole('button', { name: /직접 채점|정답 보기/ })).toBeNull();
    expect(answer).not.toHaveBeenCalled();
  });

  it('shows no figure cut out of the original, but a link to the question in the original', async () => {
    const withFigure = question({
      body: '출력은?\n\n⟦그림 1⟧',
      figures: [{ page: 2, x: 0.1, y: 0.4, w: 0.5, h: 0.2 }],
      files: [{ id: 1, name: 'os.pdf', kind: 'pdf', pages: 3, size: 10 }],
    });
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([withFigure]));
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    const link = await screen.findByRole('link', { name: '그림: 원문 p.2' });
    expect(link.getAttribute('href')).toBe('#/past/5/q/1');
    expect(screen.queryByRole('img', { name: /그림 1/ })).toBeNull();
  });

  it('appeals a marking: a reason (or none), the button off while the model looks again, then the record with the score before', async () => {
    const essay = question({
      kind: 'essay',
      body: '문맥 교환을 설명하시오.',
      choices: [],
      instant: false,
      has_answer: true,
    });
    const marked = attempt({
      answer: '레지스터를 저장하고 다음 것을 불러온다.',
      result: 'partial',
      score: 50,
      graded_by: 'model',
      provider: 'deepseek',
      model: 'deepseek-flash',
      feedback: '불러오는 것이 빠졌습니다.',
    });
    vi.spyOn(api, 'pastRun').mockResolvedValue(
      sitting([revealed(essay, { answer: '상태를 저장하고 불러온다.' }) as PastSolveQuestion], [marked]),
    );
    const looked = Promise.withResolvers<{ attempt: PastAttempt; question: PastQuestion }>();
    const appeal = vi.spyOn(api, 'appealPast').mockReturnValue(looked.promise);
    const remark = vi.spyOn(api, 'remarkPast');
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    // Every question answered: the sitting opens on how it went.
    fireEvent.click(await screen.findByRole('button', { name: /^1번째 문항/ }));
    const button = await screen.findByRole<HTMLButtonElement>('button', { name: '이의 제기' });
    expect(button.title).toMatch(/점수를 고치거나, 그대로 두면 근거를 보여 줍니다/);
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '내 답이 맞음' }).title).toMatch(
      /AI에게 묻지 않고 바로/,
    );
    fireEvent.click(button);
    const reason = screen.getByRole<HTMLTextAreaElement>('textbox', { name: '이의 내용 (비워도 됨)' });
    expect(reason.rows).toBe(4);
    fireEvent.change(reason, { target: { value: '불러온다고 썼습니다.' } });
    fireEvent.click(screen.getByRole('button', { name: '보내기' }));
    expect(appeal).toHaveBeenCalledWith(11, { reason: '불러온다고 썼습니다.', provider: 'deepseek' });
    // While the model looks again, nothing can be sent or marked.
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '재검토 중…', expanded: true }).disabled).toBe(true);
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '내 답이 맞음' }).disabled).toBe(true);
    await act(async () =>
      looked.resolve({
        attempt: {
          ...marked,
          result: 'correct',
          score: 100,
          feedback: '저장과 불러오기를 다 썼습니다.',
          appeals: [
            {
              id: 1,
              reason: '불러온다고 썼습니다.',
              outcome: 'accepted',
              before_result: 'partial',
              before_score: 50,
              after_result: 'correct',
              after_score: 100,
              reply: '불러온다는 말이 있으므로 정답입니다 (week3.pdf p.4).',
              answer_before: '',
              answer_after: '',
              refs: [{ material_id: 40, name: 'week3.pdf', page: 4, source: 'material' }],
              model: 'deepseek-flash',
              input_tokens: 900,
              output_tokens: 300,
              created_at: 1,
            },
          ],
        },
        question: revealed(essay, { answer: '상태를 저장하고 불러온다.' }),
      }),
    );
    expect(screen.getByText('이의 제기 → 인정')).toBeTruthy();
    expect(screen.getByText(/이전 부분 정답 · 50점 → 정답 · 100점/)).toBeTruthy();
    expect(screen.getByText('내 이의: 불러온다고 썼습니다.')).toBeTruthy();
    expect(screen.getByText('저장과 불러오기를 다 썼습니다.')).toBeTruthy();
    expect(screen.getByText(/1 \/ 1문항 풂 · 정답률 100% \(1\/1\)/)).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: '이의 내용 (비워도 됨)' })).toBeNull();
    // Right now, still appealable: the model's mark can be looked at again.
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '이의 제기' }).disabled).toBe(false);
    expect(remark).not.toHaveBeenCalled();
  });

  it('turns appealing off without the key of the model that marked the answer, and says where to put it', async () => {
    const essay = question({ kind: 'essay', body: '설명하시오.', choices: [], instant: false });
    vi.spyOn(api, 'pastRun').mockResolvedValue(
      sitting(
        [revealed(essay, {}) as PastSolveQuestion],
        [attempt({ answer: '답', result: 'wrong', score: 0, graded_by: 'model', provider: 'openai', model: 'gpt' })],
      ),
    );
    const appeal = vi.spyOn(api, 'appealPast');
    render(<PastRunPage id={2} runId={3} providers={[...providers, { name: 'openai', label: 'OpenAI' }]} />);
    fireEvent.click(await screen.findByRole('button', { name: /^1번째 문항/ }));
    const button = await screen.findByRole<HTMLButtonElement>('button', { name: '이의 제기' });
    expect(button.disabled).toBe(true);
    expect(screen.getByText(/채점한 모델\(OpenAI\)이 다시 봅니다/)).toBeTruthy();
    expect(screen.getByRole('link', { name: '설정에서 키를 저장' }).getAttribute('href')).toBe('#/settings');
    expect(appeal).not.toHaveBeenCalled();
  });

  it('keeps the record of an upheld appeal: the score stays, with the reply', async () => {
    const choice = question({ revealed: true, answer: '1' });
    vi.spyOn(api, 'pastRun').mockResolvedValue(
      sitting(
        [choice],
        [
          attempt({
            answer: '2',
            result: 'wrong',
            score: 0,
            appeals: [
              {
                id: 2,
                reason: '',
                outcome: 'upheld',
                before_result: 'wrong',
                before_score: 0,
                after_result: 'wrong',
                after_score: 0,
                reply: '자료는 FIFO를 스케줄링 방식으로 듭니다.',
                answer_before: '',
                answer_after: '',
                refs: [],
                input_tokens: 0,
                output_tokens: 0,
                created_at: 1,
              },
            ],
          }),
        ],
      ),
    );
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    fireEvent.click(await screen.findByRole('button', { name: /^1번째 문항/ }));
    expect(await screen.findByText('이의 제기 → 유지')).toBeTruthy();
    expect(screen.getByText(/오답 · 0점 그대로/)).toBeTruthy();
    expect(screen.getByText('자료는 FIFO를 스케줄링 방식으로 듭니다.')).toBeTruthy();
    expect(screen.queryByText(/내 이의:/)).toBeNull();
    // Marked by comparing: the model picked for marking looks at it.
    fireEvent.click(screen.getByRole('button', { name: '이의 제기' }));
    const appeal = vi.spyOn(api, 'appealPast').mockRejectedValue(new ApiError(409, 'appeal_running'));
    fireEvent.click(screen.getByRole('button', { name: '보내기' }));
    expect(appeal).toHaveBeenCalledWith(11, { reason: '', provider: 'deepseek' });
    expect(await screen.findByText(/이미 보고 있습니다/)).toBeTruthy();
  });

  it('tells a question got right on a later try from one right at once, on its pill, its card and the count', async () => {
    const first = question({ revealed: true, answer: '1' });
    const second = question({
      id: 2,
      position: 2,
      number: '2',
      kind: 'ox',
      choices: [],
      body: '참인가?',
      revealed: true,
      answer: 'O',
    });
    const third = question({ id: 3, position: 3, number: '3', kind: 'ox', choices: [], body: '거짓인가?' });
    vi.spyOn(api, 'pastRun').mockResolvedValue(
      sitting(
        [first, second, third],
        [
          attempt({}),
          attempt({ id: 12, question_id: 2, answer: 'X', result: 'wrong', score: 0, solved: '', tries: 1 }),
          attempt({ id: 13, question_id: 2, answer: 'O', solved: 'retry', tries: 2 }),
        ],
      ),
    );
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    expect(
      await screen.findByText(/2 \/ 3문항 풂 · 정답률 100% \(2\/2\) · 첫 시도 정답 1 · 재시도 정답 1$/),
    ).toBeTruthy();
    const retried = screen.getByRole('button', { name: '2번째 문항 · 정답 · 2번째 시도에 정답' });
    expect(retried.className).toBe('past-pill past-pill-correct past-pill-retry');
    expect(retried.textContent).toBe('2');
    expect(screen.getByRole('button', { name: '1번째 문항 · 정답' }).className).toBe('past-pill past-pill-correct');
    fireEvent.click(retried);
    expect(await screen.findByText('↻ 2번째 시도에 정답')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '1번째 문항 · 정답' }));
    await screen.findByText('다음 중 스케줄러는?');
    expect(screen.queryByText(/번째 시도에 정답/)).toBeNull();
  });

  it('keeps an appeal apart from a retry', async () => {
    const first = question({ revealed: true, answer: '1' });
    vi.spyOn(api, 'pastRun').mockResolvedValue(
      sitting([first], [attempt({ graded_by: 'model', solved: 'appeal', tries: 2 })]),
    );
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    expect(await screen.findByText(/첫 시도 정답 0 · 재시도 정답 0 · 이의 인정 1$/)).toBeTruthy();
    const pill = screen.getByRole('button', { name: '1번째 문항 · 정답 · 이의 인정' });
    expect(pill.className).toBe('past-pill past-pill-correct past-pill-appeal');
    fireEvent.click(pill);
    expect(await screen.findByText('이의 인정', { selector: '.badge' })).toBeTruthy();
  });

  it('puts the number boxes in runs of ten, and a box still goes to its own question', async () => {
    const many = Array.from({ length: 12 }, (_, i) =>
      question({ id: i + 1, position: i + 1, number: String(i + 1), body: `${i + 1}번 문제 본문` }),
    );
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting(many));
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    const first = await screen.findByRole('group', { name: '1–10번' });
    const second = screen.getByRole('group', { name: '11–12번' });
    expect(
      within(first)
        .getAllByRole('button')
        .map((b) => b.textContent),
    ).toEqual(['1', '2', '3', '4', '5', '6', '7', '8', '9', '10']);
    expect(
      within(second)
        .getAllByRole('button')
        .map((b) => b.textContent),
    ).toEqual(['11', '12']);
    fireEvent.click(within(second).getByRole('button', { name: '11번째 문항' }));
    expect(await screen.findByText('11번 문제 본문')).toBeTruthy();
    expect(within(second).getByRole('button', { name: '11번째 문항' }).getAttribute('aria-current')).toBe('true');
  });

  it('lists apart, to go over, the questions got right only on a later try', async () => {
    const wrong = question({ revealed: true, answer: '1', body: '아직 틀린 문제' });
    const fixed = question({ id: 2, number: '2', revealed: true, answer: '1', body: '다시 풀어 맞힌 문제' });
    vi.spyOn(api, 'pastWrong').mockResolvedValue({
      items: [{ question: wrong, attempt: attempt({ answer: '2', result: 'wrong', score: 0, solved: '', tries: 2 }) }],
      retried: [{ question: fixed, attempt: attempt({ id: 12, question_id: 2, solved: 'retry', tries: 3 }) }],
    });
    render(<PastWrongPage id={2} />);
    expect(await screen.findByText('아직 틀린 문제')).toBeTruthy();
    expect(screen.getByRole('button', { name: '1문항 다시 풀기' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '↻ 재시도로 맞힌 문제 1' }));
    expect(await screen.findByText('다시 풀어 맞힌 문제')).toBeTruthy();
    expect(screen.queryByText('아직 틀린 문제')).toBeNull();
    expect(screen.getByText('↻ 3번째 시도에 정답')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /다시 풀기/ })).toBeNull();
    expect(screen.getByRole('button', { name: '↻ 재시도로 맞힌 문제 1' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('says why a marking by a model failed, in the words of the provider failure', async () => {
    const essay = question({ kind: 'essay', body: '설명하시오.', choices: [], instant: false });
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([essay]));
    vi.spyOn(api, 'answerPast').mockRejectedValue(new ApiError(502, 'provider_billing'));
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    fireEvent.change(await screen.findByRole('textbox', { name: '답' }), { target: { value: '답' } });
    fireEvent.click(screen.getByRole('button', { name: '채점' }));
    expect(await screen.findByText('제공자 계정의 잔액이나 사용 한도가 남아 있지 않습니다.')).toBeTruthy();
    // The answer is still there to send again.
    expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: '답' }).value).toBe('답');
  });
});

describe('how a question is shown', () => {
  const pictured = question({
    regions: [{ page: 1, x: 0.1, y: 0.1, w: 0.5, h: 0.2 }],
    files: [{ id: 7, name: 'p1.jpg', kind: 'image', pages: 1, size: 10 }],
  });
  const toggle = (details: HTMLDetailsElement, open: boolean) =>
    act(() => {
      details.open = open;
      details.dispatchEvent(new Event('toggle'));
    });

  it('keeps the original closed until the student opens it, then opens it on every question', async () => {
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([pictured]));
    vi.spyOn(api, 'pastExamFile').mockReturnValue(new Promise(() => {}));
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    const details = (await screen.findByText('원본 보기')).closest('details');
    if (!details) throw new Error('no details');
    expect(details.open).toBe(false);

    toggle(details, true);
    expect(localStorage.getItem('mentora.past.original')).toBe('1');
    cleanup();
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    const again = (await screen.findByText('원본 보기')).closest('details');
    expect(again?.open).toBe(true);

    // Closed again, it stays closed.
    if (again) toggle(again, false);
    expect(localStorage.getItem('mentora.past.original')).toBe('0');
  });

  it('grows the answer box with what is written, from four lines, without a handle to drag', async () => {
    const essay = question({ kind: 'essay', body: '문맥 교환을 설명하시오.', choices: [], instant: false });
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([essay]));
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    const box = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: '답' });
    expect(box.rows).toBe(4);
    expect(box.classList.contains('auto-height')).toBe(true);

    // Nothing is laid out here: the box says how tall its text is, and how wide it is.
    let tall = 0;
    let wide = 0;
    Object.defineProperty(box, 'scrollHeight', { configurable: true, get: () => tall });
    Object.defineProperty(box, 'clientWidth', { configurable: true, get: () => wide });
    tall = 240;
    fireEvent.change(box, { target: { value: '레지스터를\n저장하고\n다음 프로세스의\n상태를\n불러온다.' } });
    expect(box.style.height).toBe('240px');
    // A narrower window breaks the lines elsewhere.
    tall = 312;
    wide = 280;
    act(() => {
      window.dispatchEvent(new Event('resize'));
    });
    expect(box.style.height).toBe('312px');
  });
});

describe('the past exams of the exam page', () => {
  const overview: PastOverview = {
    exams: [
      {
        id: 5,
        course_id: 2,
        name: '[2023 Fall] OS_final',
        label: '2023 2학기 기말',
        year: 2023,
        term: '2',
        kind: 'final',
        origin: 'upload',
        credit: '에타',
        created_at: 0,
        files: [],
        pictures: false,
        waiting: 0,
        wait_question: 0,
        questions: 12,
        answered: 8,
        correct: 6,
        wrong: 2,
        job: { id: 1, status: 'done', question_id: 0, questions: 12, input_tokens: 5000, output_tokens: 3000 },
      },
      {
        id: 6,
        course_id: 2,
        name: '붙여넣은 기출',
        label: '2022 중간',
        year: 2022,
        term: '',
        kind: 'midterm',
        origin: 'paste',
        credit: '',
        created_at: 0,
        files: [],
        pictures: false,
        waiting: 0,
        wait_question: 0,
        questions: 0,
        answered: 0,
        correct: 0,
        wrong: 0,
        job: null,
      },
    ],
    runs: [
      {
        id: 3,
        course_id: 2,
        mode: 'set',
        exam_id: 5,
        title: '2023 2학기 기말',
        questions: [1, 2, 3],
        created_at: 0,
        answered: 3,
        correct: 2,
        partial: 1,
      },
    ],
    questions: 12,
    answered: 8,
    correct: 6,
    wrong: 2,
    topics: ['프로세스', '메모리'],
    years: [2023, 2022],
  };

  it('lists the sets with their record, opens a set as its tab, and has a set without questions read', async () => {
    vi.spyOn(api, 'pastExams').mockResolvedValue(overview);
    const start = vi.spyOn(api, 'startPastRun');
    const extract = vi
      .spyOn(api, 'extractPastExam')
      .mockResolvedValue(overview.exams[1] as PastOverview['exams'][number]);
    render(<PastExamSection courseId={2} course={null} keys={[key]} providerLabel={(name) => name} />);

    expect(await screen.findByText('세트 2개 · 문항 12개')).toBeTruthy();
    expect(screen.getByText('정답률 75% (6/8)')).toBeTruthy();
    expect(screen.getByText('출처 에타')).toBeTruthy();
    expect(screen.getByText('붙여넣기')).toBeTruthy();
    expect(screen.getByRole('link', { name: '틀린 문제 2개 모아보기' }).getAttribute('href')).toBe(
      '#/courses/2/past-wrong',
    );
    expect(screen.getByText(/3문항 중 3문항 풂 · 정답 2개 · 부분 정답 1개/)).toBeTruthy();
    // A sitting of a set opens in the set's tab.
    expect(screen.getByRole('link', { name: /2023 2학기 기말/ }).getAttribute('href')).toBe('#/past/5/3');

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: '문제 추출' }));
    });
    expect(extract).toHaveBeenCalledWith(6, 'deepseek');

    // A set is answered in its tab of the study screen, which starts the sitting.
    fireEvent.click(screen.getByRole('button', { name: '풀기' }));
    expect(window.location.hash).toBe('#/past/5');
    expect(start).not.toHaveBeenCalled();
  });

  it('asks for a key before a set can be read', async () => {
    vi.spyOn(api, 'pastExams').mockResolvedValue(overview);
    render(<PastExamSection courseId={2} course={null} keys={[]} providerLabel={(name) => name} />);
    expect(await screen.findByRole('link', { name: '설정에서 키 저장하기' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '문제 추출' })).toBeNull();
  });

  it('shows the sets waiting their turn to be read, takes one out of the line, and reads the rest at once', async () => {
    const unread = overview.exams[1] as PastExam;
    const waiting: PastExam = { ...unread, id: 7, label: '2021 기말', waiting: 2 };
    const running: PastExam = {
      ...unread,
      id: 8,
      label: '2020 중간',
      job: { id: 4, status: 'running', question_id: 0, questions: 0, input_tokens: 0, output_tokens: 0 },
    };
    const failed: PastExam = {
      ...unread,
      id: 9,
      label: '2019 기말',
      job: {
        id: 3,
        status: 'failed',
        question_id: 0,
        error: { code: 'provider_billing', message: '' },
        questions: 0,
        input_tokens: 0,
        output_tokens: 0,
      },
    };
    vi.spyOn(api, 'pastExams').mockResolvedValue({ ...overview, exams: [...overview.exams, waiting, running, failed] });
    const stop = vi.spyOn(api, 'stopPastExtract').mockResolvedValue({ ...waiting, waiting: 0 });
    const extract = vi.spyOn(api, 'extractPastExam').mockResolvedValue(unread);
    render(<PastExamSection courseId={2} course={null} keys={[key]} providerLabel={(name) => name} />);

    expect(await screen.findByText('추출 대기 2번째')).toBeTruthy();
    expect(screen.getByText('추출 중')).toBeTruthy();
    expect(screen.getByText(/추출 실패: 제공자 계정의 잔액/)).toBeTruthy();
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: '2021 기말 추출 취소' }));
    });
    expect(stop).toHaveBeenCalledWith(7);

    // The one never read and the one that failed, in the order of the list.
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: '추출 안 된 2개 모두 추출' }));
    });
    expect(extract.mock.calls).toEqual([
      [6, 'deepseek'],
      [9, 'deepseek'],
    ]);
  });

  it('uploads many files at once as the exams they make, filled in from their names and corrected together', async () => {
    const empty: PastOverview = { ...overview, exams: [], runs: [], questions: 0, answered: 0, correct: 0, wrong: 0 };
    vi.spyOn(api, 'pastExams').mockResolvedValue(empty);
    const base = overview.exams[1] as PastExam;
    const ids: Record<string, number> = { '[2022 Fall] OS_final': 20, '2021_midterm': 21, '2023 중간': 22 };
    const upload = vi
      .spyOn(api, 'uploadPastExam')
      .mockImplementation(async (_course, meta) => ({ ...base, id: ids[meta.name] ?? 0, name: meta.name }));
    const picture = vi.spyOn(api, 'addPastPicture').mockImplementation(async (id) => ({ ...base, id }));
    const extract = vi
      .spyOn(api, 'extractPastExam')
      .mockImplementation(async (id) => ({ ...base, id, waiting: id - 19 }));
    render(<PastExamSection courseId={2} course={null} keys={[key]} providerLabel={(name) => name} />);
    fireEvent.click(await screen.findByRole('button', { name: '기출 올리기' }));

    const files = [
      new File(['%PDF'], '[2022 Fall] OS_final.pdf', { type: 'application/pdf' }),
      new File(['x'], '2023 중간 1.jpg', { type: 'image/jpeg' }),
      new File(['x'], '2023 중간 2.jpg', { type: 'image/jpeg' }),
      new File(['x'], '2021_midterm.hwp'),
      new File(['x'], 'report.docx'),
    ];
    fireEvent.change(screen.getByLabelText('기출 파일'), { target: { files } });
    expect(screen.getByText(/올릴 수 없는 형식이라 1개를 뺐습니다\(report\.docx\)/)).toBeTruthy();
    const rows = () => within(screen.getByRole('list', { name: '올릴 기출' })).getAllByRole('listitem');
    expect(rows()).toHaveLength(3);
    const [pdf, hwp, photos] = rows();
    if (!pdf || !hwp || !photos) throw new Error('three rows');
    expect(within(pdf).getByLabelText<HTMLInputElement>('이름').value).toBe('[2022 Fall] OS_final');
    expect(within(pdf).getByLabelText<HTMLInputElement>('연도').value).toBe('2022');
    expect(within(pdf).getByLabelText<HTMLSelectElement>('학기').value).toBe('2');
    expect(within(pdf).getByLabelText<HTMLSelectElement>('시험 종류').value).toBe('final');
    expect(within(hwp).getByLabelText<HTMLSelectElement>('시험 종류').value).toBe('midterm');
    expect(within(photos).getByText('사진 2장 · 2023 중간 1.jpg 외')).toBeTruthy();
    expect(within(photos).getByLabelText<HTMLInputElement>('이름').value).toBe('2023 중간');

    // The pictures can be one exam each instead, and back.
    fireEvent.change(screen.getByLabelText('사진 묶기'), { target: { value: 'each' } });
    expect(rows()).toHaveLength(4);
    fireEvent.change(screen.getByLabelText('사진 묶기'), { target: { value: 'name' } });
    expect(rows()).toHaveLength(3);

    // Two of them were of the first semester: picked and changed at once.
    const [, second, third] = rows();
    if (!second || !third) throw new Error('rows');
    fireEvent.click(within(second).getByRole('checkbox'));
    fireEvent.click(within(third).getByRole('checkbox'));
    fireEvent.change(screen.getByLabelText('한 번에 바꿀 학기'), { target: { value: '1' } });
    fireEvent.click(screen.getByRole('button', { name: '고른 2개에 적용' }));
    expect(within(second).getByLabelText<HTMLSelectElement>('학기').value).toBe('1');
    fireEvent.change(screen.getByPlaceholderText('에타, 직접 정리 …'), { target: { value: '에타' } });

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: '기출 3개 올리고 문제 추출' }));
    });
    await waitFor(() => expect(extract).toHaveBeenCalledTimes(3));
    expect(upload).toHaveBeenCalledWith(
      2,
      { name: '[2022 Fall] OS_final', year: 2022, term: '2', kind: 'final', credit: '에타' },
      files[0],
      expect.anything(),
    );
    expect(upload).toHaveBeenCalledWith(
      2,
      { name: '2021_midterm', year: 2021, term: '1', kind: 'midterm', credit: '에타' },
      files[3],
      expect.anything(),
    );
    expect(upload).toHaveBeenCalledWith(
      2,
      { name: '2023 중간', year: 2023, term: '1', kind: 'midterm', credit: '에타' },
      files[1],
      expect.anything(),
    );
    expect(picture).toHaveBeenCalledWith(22, files[2], expect.anything());
    expect(extract.mock.calls.map(([id, provider]) => `${id} ${provider}`).sort()).toEqual([
      '20 deepseek',
      '21 deepseek',
      '22 deepseek',
    ]);

    // Each file's way, after the dialog: in, then waiting its turn on the server.
    const panel = await screen.findByRole('region', { name: '올리는 기출' });
    expect(within(panel).getByText('기출 올리기 끝 · 3개')).toBeTruthy();
    expect(within(panel).getByText('추출 대기 3번째')).toBeTruthy();
    fireEvent.click(within(panel).getByRole('button', { name: '닫기' }));
    expect(screen.queryByRole('region', { name: '올리는 기출' })).toBeNull();
    expect(pastUploads.entries).toEqual([]);
  });
});
