// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from './api.ts';
import type { Config, CourseHomeDetail, Material, PastExam } from './model.ts';
import { mixText, PredictDialog, predictCounts } from './PastPredict.tsx';

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    this.open = true;
  };
});

beforeEach(() => {
  localStorage.clear();
  vi.restoreAllMocks();
  vi.spyOn(api, 'keys').mockResolvedValue([
    { provider: 'deepseek', model: 'deepseek-flash', last4: 'abcd', updated_at: 0, checked_at: 0, images: false },
  ]);
  vi.spyOn(api, 'config').mockResolvedValue({
    providers: [{ name: 'deepseek', label: 'DeepSeek' }],
  } as unknown as Config);
});

afterEach(cleanup);

const material = (id: number, name: string, category: Material['category'] = 'lecture') =>
  ({ id, name, category, kind: 'pdf', pages: 3 }) as Material;

const course = {
  id: 4,
  name: '운영체제',
  material_list: [
    material(1, '1주차 소개.pdf'),
    material(2, '2주차 프로세스.pdf'),
    material(3, '2주차 스레드.pdf'),
    material(4, '3주차 스케줄링.pdf'),
    material(6, '2주차 녹취.m4a', 'transcript'),
    material(7, '보충 자료.pdf'),
  ],
  weeks: [
    { week: 1, date: '', topic: '소개', question: '', material_ids: [1] },
    { week: 2, date: '', topic: '프로세스', question: '', material_ids: [2, 3, 6] },
    { week: 3, date: '', topic: '스케줄링', question: '', material_ids: [4] },
  ],
  events: [
    { id: 9, kind: 'exam', title: '중간고사', date: '2999-04-20', scope_from: 2, scope_to: 3 },
    { id: 8, kind: 'assignment', title: '과제', date: '2999-04-01', scope_from: 0, scope_to: 0 },
  ],
} as unknown as CourseHomeDetail;

describe('the mix of a set', () => {
  it('shares the questions by the weights as the server does: the largest remainders, then the order of the kinds', () => {
    expect(predictCounts(10, { choice: 4, ox: 2, short: 2, essay: 2 })).toEqual({
      choice: 4,
      ox: 2,
      short: 2,
      essay: 2,
      code: 0,
    });
    expect(predictCounts(5, { choice: 1, essay: 1 })).toEqual({ choice: 3, ox: 0, short: 0, essay: 2, code: 0 });
    expect(predictCounts(7, { choice: 3, ox: 3, code: 1 })).toEqual({ choice: 3, ox: 3, short: 0, essay: 0, code: 1 });
    expect(predictCounts(3, {})).toEqual({ choice: 0, ox: 0, short: 0, essay: 0, code: 0 });
    expect(mixText({ choice: 4, ox: 0, essay: 2 })).toBe('객관식 4 · 서술 2');
  });
});

describe('PredictDialog', () => {
  it('starts with the scope of the coming exam and asks for the set as picked', async () => {
    const started = { id: 31, origin: 'generated', name: '중간 · 2~3주' } as PastExam;
    const predict = vi.spyOn(api, 'predictPastExam').mockResolvedValue(started);
    const onStarted = vi.fn();
    render(<PredictDialog course={course} pastQuestions={12} onClose={() => {}} onStarted={onStarted} />);

    // The midterm's weeks 2 and 3, its kind, and the past exams' mix.
    const week = (name: RegExp) => screen.getByRole<HTMLInputElement>('checkbox', { name });
    expect(week(/^2주 · 프로세스/).checked).toBe(true);
    expect(week(/^3주 · 스케줄링/).checked).toBe(true);
    expect(week(/^1주 · 소개/).checked).toBe(false);
    expect(screen.queryByRole('checkbox', { name: '2주차 녹취.m4a' })).toBeNull();
    expect(screen.getByText('범위 자료 3개')).toBeTruthy();
    expect(screen.getByRole('button', { name: '기출 유형 비율대로' }).getAttribute('aria-pressed')).toBe('true');

    // One material out of week 2 leaves the other picked by itself; a material of no week is added.
    fireEvent.click(screen.getByRole('checkbox', { name: '2주차 스레드.pdf' }));
    fireEvent.click(screen.getByRole('checkbox', { name: '보충 자료.pdf' }));
    expect(screen.getByText('범위 자료 3개')).toBeTruthy();
    // A mix of its own, 15 questions, hard.
    fireEvent.change(screen.getByRole('combobox', { name: '문항 수' }), { target: { value: '15' } });
    fireEvent.click(screen.getByRole('button', { name: '직접 정하기' }));
    fireEvent.change(screen.getByRole('spinbutton', { name: '코드' }), { target: { value: '2' } });
    expect(screen.getByText('15문항: 객관식 5 · OX 3 · 단답·빈칸 3 · 서술 2 · 코드 2')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '어렵게' }));
    fireEvent.click(screen.getByRole('checkbox', { name: /약한 개념 비중 올리기/ }));
    await waitFor(() =>
      expect(screen.getByRole<HTMLButtonElement>('button', { name: '15문항 만들기' }).disabled).toBe(false),
    );
    fireEvent.click(screen.getByRole('button', { name: '15문항 만들기' }));

    await waitFor(() => expect(onStarted).toHaveBeenCalledWith(started));
    expect(predict).toHaveBeenCalledWith(4, {
      provider: 'deepseek',
      kind: 'midterm',
      weeks: [3],
      material_ids: [2, 7],
      count: 15,
      mix: { choice: 4, ox: 2, short: 2, essay: 2, code: 2 },
      difficulty: 'hard',
      weak: true,
    });
  });

  it('cannot follow the past exams of a course that has none, nor make a set without a scope', async () => {
    render(<PredictDialog course={course} pastQuestions={0} onClose={() => {}} onStarted={() => {}} />);
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '기출 유형 비율대로' }).disabled).toBe(true);
    expect(screen.getByRole('button', { name: '직접 정하기' }).getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(screen.getByRole('checkbox', { name: /^2주 · 프로세스/ }));
    fireEvent.click(screen.getByRole('checkbox', { name: /^3주 · 스케줄링/ }));
    expect(screen.getByText('범위 자료 0개')).toBeTruthy();
    await waitFor(() => expect(api.keys).toHaveBeenCalled());
    expect(screen.getByRole<HTMLButtonElement>('button', { name: '10문항 만들기' }).disabled).toBe(true);
  });
});
