import { useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { useImportanceRefresh } from '../lib/ImportanceNotice.tsx';
import { isActive, problemText } from '../lib/messages.ts';
import type { CourseHomeDetail, StoredKey } from '../lib/model.ts';

const POLL_MS = 2000;

/** A course with everything its pages show, and the student's keys; asked again every two seconds while a job runs. */
export function useCourseDetail(id: number) {
  const [course, setCourse] = useState<CourseHomeDetail | null>(null);
  const [keys, setKeys] = useState<StoredKey[]>([]);
  const [error, setError] = useState('');

  const refresh = useCallback(async () => {
    try {
      setCourse(await api.course(id));
      setError('');
    } catch (failure) {
      setError(problemText(failure));
    }
  }, [id]);

  useEffect(() => {
    void refresh();
    api.keys().then(setKeys, () => {});
  }, [refresh]);
  useImportanceRefresh(refresh);

  const active = course?.jobs.some(isActive) ?? false;
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => void refresh(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [active, refresh]);

  return { course, keys, error, setError, refresh };
}

export type CourseView = 'home' | 'progress' | 'remarks' | 'exam' | 'memory' | 'settings';

const views: [CourseView, string, string][] = [
  ['home', '홈', ''],
  ['progress', '주차별 진도', '/progress'],
  ['remarks', '녹취 모아보기', '/remarks'],
  ['exam', '시험 대비', '/exam'],
  ['memory', '메모리', '/memory'],
  ['settings', '설정', '/settings'],
];

/** The course's own small menu, under its title. */
export function CourseNav({ id, current, children }: { id: number; current: CourseView; children?: React.ReactNode }) {
  return (
    <div className="course-nav">
      <nav className="course-tabs" aria-label="과목 메뉴">
        {views.map(([view, label, path]) => (
          <a key={view} href={`#/courses/${id}${path}`} aria-current={view === current ? 'page' : undefined}>
            {label}
          </a>
        ))}
      </nav>
      {children}
    </div>
  );
}

/** The head of a course's page besides its home: where it is, its title and the course menu. */
export function CourseHeader({ id, name, title, current }: { id: number; name: string; title: string; current: CourseView }) {
  return (
    <>
      <p className="crumb">
        <a href="#/">과목</a> / <a href={`#/courses/${id}`}>{name}</a>
      </p>
      <h1>{title}</h1>
      <CourseNav id={id} current={current} />
    </>
  );
}

/** What a course page shows before the course is read, or when it cannot be. */
export function CourseLoading({ error }: { error: string }) {
  return error ? (
    <p className="error">
      {error} <a href="#/">과목 목록으로</a>
    </p>
  ) : (
    <p className="muted">불러오는 중…</p>
  );
}
