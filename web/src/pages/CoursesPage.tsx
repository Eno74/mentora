import { type FormEvent, useEffect, useState, useSyncExternalStore } from 'react';
import { api } from '../lib/api.ts';
import { problemText } from '../lib/messages.ts';
import type { Config, Course, Importance, StoredKey } from '../lib/model.ts';
import { UploadZone, uploads } from '../lib/Uploads.tsx';
import { ImportancePicker } from './Importance.tsx';

export function CoursesPage({ config }: { config: Config }) {
  const [courses, setCourses] = useState<Course[] | null>(null);
  const [keys, setKeys] = useState<StoredKey[] | null>(null);
  /** Dropped files waiting to be applied. */
  const [waiting, setWaiting] = useState(0);
  const arrived = useSyncExternalStore(uploads.subscribe, () => uploads.arrived);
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

  useEffect(() => {
    void arrived;
    let current = true;
    api.inbox().then(
      (inbox) => current && setWaiting(inbox.items.length),
      () => {},
    );
    return () => {
      current = false;
    };
  }, [arrived]);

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
      <UploadZone config={config} />
      {waiting > 0 && (
        <p className="notice">
          올린 파일 {waiting}개가 정리를 기다립니다. <a href="#/inbox">정리 확인하고 과목에 넣기</a>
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
        <a className="button" href="#/organize">
          전체 자동 정리
        </a>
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
