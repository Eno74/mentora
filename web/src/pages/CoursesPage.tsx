import { type FormEvent, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { problemText } from '../lib/messages.ts';
import type { Course, Importance, StoredKey } from '../lib/model.ts';
import { ImportancePicker } from './Importance.tsx';

export function CoursesPage() {
  const [courses, setCourses] = useState<Course[] | null>(null);
  const [keys, setKeys] = useState<StoredKey[] | null>(null);
  const [name, setName] = useState('');
  const [importance, setImportance] = useState<Importance>(3);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let current = true;
    Promise.all([api.courses(), api.keys()]).then(
      ([courseList, keyList]) => {
        if (!current) return;
        setCourses(courseList);
        setKeys(keyList);
      },
      (failure) => current && setError(problemText(failure)),
    );
    return () => {
      current = false;
    };
  }, []);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      const course = await api.createCourse(name);
      if (importance !== 3) await api.setImportance(course.id, importance);
      window.location.hash = `#/courses/${course.id}`;
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };

  return (
    <>
      <h1>과목</h1>
      {keys !== null && keys.length === 0 && (
        <p className="notice">
          요약을 만들려면 LLM API 키가 필요합니다. <a href="#/settings">설정에서 키 저장하기</a>
        </p>
      )}
      <form className="card inline-form" onSubmit={create}>
        <label className="field">
          <span>새 과목 이름</span>
          <input name="name" required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <ImportancePicker value={importance} onChange={setImportance} />
        <button type="submit" className="button button-primary" disabled={busy}>
          과목 만들기
        </button>
        <a className="button" href="#/timetable">
          에타 시간표 링크로 가져오기
        </a>
      </form>
      {error && <p className="error">{error}</p>}
      {courses === null && !error && <p className="muted">불러오는 중…</p>}
      {courses !== null && courses.length === 0 && <p className="muted">아직 과목이 없습니다.</p>}
      <ul className="list course-grid">
        {courses?.map((course) => (
          <li key={course.id}>
            <a className="row row-link" href={`#/courses/${course.id}`}>
              <span className="row-title">{course.name}</span>
              <span className="muted">자료 {course.materials}개</span>
            </a>
          </li>
        ))}
      </ul>
    </>
  );
}
