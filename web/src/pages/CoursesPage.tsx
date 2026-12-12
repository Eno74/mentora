import { type FormEvent, useEffect, useState, useSyncExternalStore } from 'react';
import { api } from '../lib/api.ts';
import { CourseTermMenu, TermSelect } from '../lib/CourseTermMenu.tsx';
import { today } from '../lib/dates.ts';
import { problemText } from '../lib/messages.ts';
import type { Config, Course, Importance, StoredKey } from '../lib/model.ts';
import {
  groupByTerm,
  loadOpenTerms,
  openGroups,
  saveOpenTerms,
  type Term,
  termLabel,
  termOf,
  termValue,
} from '../lib/semester.ts';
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
  const now = termOf(today());
  const [term, setTerm] = useState<Term | null>(now);
  /** The semester groups the student opened or shut, by termKey. */
  const [openSaved, setOpenSaved] = useState(loadOpenTerms);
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
      // The semester of today is the course's until something finds its own; another one is the student's choice.
      const course = await api.createCourse(name, importance, termValue(term) === termValue(now) ? undefined : term);
      window.location.hash = `#/courses/${course.id}`;
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };

  const groups = groupByTerm(courses ?? []);
  const open = openGroups(groups, now, openSaved);
  const toggle = (key: number, isOpen: boolean) => {
    if (open.has(key) === isOpen) return;
    const next = { ...openSaved, [key]: isOpen };
    setOpenSaved(next);
    saveOpenTerms(next);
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
        <TermSelect value={term} onChange={setTerm} />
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
      {groups.map((group) => (
        <details
          key={group.key}
          className="term-group"
          open={open.has(group.key)}
          onToggle={(e) => toggle(group.key, e.currentTarget.open)}
        >
          <summary className="term-divider">
            <span className="term-label">{termLabel(group.term)}</span>
            <span className="muted">과목 {group.courses.length}개</span>
          </summary>
          <ul className="list course-grid">
            {group.courses.map((course) => (
              <li key={course.id} className="course-tile">
                <a className="row row-link" href={`#/courses/${course.id}`}>
                  <span className="row-title">{course.name}</span>
                  <span className="muted">자료 {course.materials}개</span>
                </a>
                <CourseTermMenu
                  course={course}
                  onChanged={() => api.courses().then(setCourses, (failure) => setError(problemText(failure)))}
                />
              </li>
            ))}
          </ul>
        </details>
      ))}
    </>
  );
}
