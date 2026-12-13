// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, api } from '../lib/api.ts';
import { loadChatDraft } from '../lib/chatDraft.ts';
import type {
  CourseHomeDetail,
  PastAttempt,
  PastOverview,
  PastQuestion,
  PastSitting,
  PastSolveQuestion,
  StoredKey,
} from '../lib/model.ts';
import { PastExamSection } from './PastExams.tsx';
import { PastRunPage } from './PastSolvePage.tsx';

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
    const answer = vi
      .spyOn(api, 'answerPast')
      .mockResolvedValue({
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

  it('lets the student mark an essay themselves when there is no key', async () => {
    const essay = question({ kind: 'essay', body: '문맥 교환을 설명하시오.', choices: [], instant: false });
    vi.spyOn(api, 'keys').mockResolvedValue([]);
    vi.spyOn(api, 'pastRun').mockResolvedValue(sitting([essay]));
    vi.spyOn(api, 'pastQuestion').mockResolvedValue(revealed(essay, { answer: '상태를 저장하고 불러온다.' }));
    const answer = vi.spyOn(api, 'answerPast').mockResolvedValue({
      attempt: attempt({ answer: '저장', result: 'partial', score: 50, graded_by: 'self' }),
      question: revealed(essay, { answer: '상태를 저장하고 불러온다.' }),
    });
    render(<PastRunPage id={2} runId={3} providers={providers} />);
    fireEvent.change(await screen.findByRole('textbox', { name: '답' }), { target: { value: '저장' } });
    fireEvent.click(screen.getByRole('button', { name: '정답 보기' }));
    await screen.findByText('상태를 저장하고 불러온다.');
    fireEvent.click(screen.getByRole('button', { name: '부분 정답' }));
    await screen.findByText('직접 채점');
    expect(answer).toHaveBeenCalledWith(1, { run_id: 3, answer: '저장', provider: undefined, self: 'partial' });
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
        questions: 12,
        answered: 8,
        correct: 6,
        wrong: 2,
        job: { id: 1, status: 'done', questions: 12, input_tokens: 5000, output_tokens: 3000 },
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

  it('lists the sets with their record, starts a sitting, and has a set without questions read', async () => {
    vi.spyOn(api, 'pastExams').mockResolvedValue(overview);
    const start = vi.spyOn(api, 'startPastRun').mockResolvedValue({ ...overview.runs[0], id: 9 } as PastSitting['run']);
    const extract = vi
      .spyOn(api, 'extractPastExam')
      .mockResolvedValue(overview.exams[1] as PastOverview['exams'][number]);
    render(<PastExamSection courseId={2} keys={[key]} providerLabel={(name) => name} />);

    expect(await screen.findByText('세트 2개 · 문항 12개')).toBeTruthy();
    expect(screen.getByText('정답률 75% (6/8)')).toBeTruthy();
    expect(screen.getByText('출처 에타')).toBeTruthy();
    expect(screen.getByText('붙여넣기')).toBeTruthy();
    expect(screen.getByRole('link', { name: '틀린 문제 2개 모아보기' }).getAttribute('href')).toBe(
      '#/courses/2/past-wrong',
    );
    expect(screen.getByText(/3문항 중 3문항 풂 · 정답 2개 · 부분 정답 1개/)).toBeTruthy();

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: '문제 추출' }));
    });
    expect(extract).toHaveBeenCalledWith(6, 'deepseek');

    // Starting a sitting leaves for it.
    fireEvent.click(screen.getByRole('button', { name: '풀기' }));
    await waitFor(() => expect(window.location.hash).toBe('#/courses/2/solve/9'));
    expect(start).toHaveBeenCalledWith(2, { mode: 'set', exam_id: 5 });
  });

  it('asks for a key before a set can be read', async () => {
    vi.spyOn(api, 'pastExams').mockResolvedValue(overview);
    render(<PastExamSection courseId={2} keys={[]} providerLabel={(name) => name} />);
    expect(await screen.findByRole('link', { name: '설정에서 키 저장하기' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '문제 추출' })).toBeNull();
  });
});
