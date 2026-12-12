import { useId } from 'react';
import { importanceChanges, usePickedImportance } from '../lib/ImportanceNotice.tsx';
import type { Importance } from '../lib/model.ts';

/**
 * What a course's importance (1 to 5) asks of the planner: minutes per unit of an exam's scope and how many days
 * before the exam the units start. internal/study/schedule.go (efforts) plans with the same numbers.
 */
export const IMPORTANCE: Record<Importance, { label: string; unit: number; days: number }> = {
  1: { label: '낮음', unit: 45, days: 7 },
  2: { label: '조금 낮음', unit: 50, days: 10 },
  3: { label: '보통', unit: 60, days: 14 },
  4: { label: '높음', unit: 75, days: 18 },
  5: { label: '아주 높음', unit: 90, days: 21 },
};

const LEVELS: Importance[] = [1, 2, 3, 4, 5];

/** "보통 · 단원당 60분, 시험 14일 전부터". */
export function importanceText(importance: Importance): string {
  const level = IMPORTANCE[importance];
  return `${level.label} · 단원당 ${level.unit}분, 시험 ${level.days}일 전부터`;
}

/**
 * The picker of a saved course: a pick is saved a moment after the last click, and a plan the student has is made
 * again at once (see lib/importanceChanges.ts). `saved` is the importance the page loaded.
 */
export function CourseImportancePicker({
  courseId,
  saved,
  legend,
}: {
  courseId: number;
  saved: Importance;
  legend?: string;
}) {
  const value = usePickedImportance(courseId, saved);
  return <ImportancePicker legend={legend} value={value} onChange={(n) => importanceChanges.set(courseId, n)} />;
}

/** Five dots to rate a course from 1 to 5, with what the rating asks of the planner. */
export function ImportancePicker({
  value,
  onChange,
  legend = '중요도',
  disabled = false,
}: {
  value: Importance;
  onChange: (importance: Importance) => void;
  legend?: string;
  disabled?: boolean;
}) {
  const name = useId();
  return (
    <fieldset className="importance" disabled={disabled}>
      <legend>{legend}</legend>
      <span className="importance-dots">
        {LEVELS.map((n) => (
          <label key={n} title={`${n} · ${importanceText(n)}`}>
            <input type="radio" name={name} value={n} checked={value === n} onChange={() => onChange(n)} />
            <span className={n <= value ? 'importance-dot importance-dot-on' : 'importance-dot'} aria-hidden="true" />
            <span className="visually-hidden">
              {n} {IMPORTANCE[n].label}
            </span>
          </label>
        ))}
      </span>
      <span className="importance-text">
        {value} · {importanceText(value)}
      </span>
    </fieldset>
  );
}
