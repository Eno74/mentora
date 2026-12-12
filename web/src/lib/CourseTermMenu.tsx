// Choosing a course's semester: the select of the new-course form and the course settings, and the ⋯ menu of a course
// on the course list.
import { type FormEvent, useState } from 'react';
import { api } from './api.ts';
import { today } from './dates.ts';
import { problemText } from './messages.ts';
import type { Course } from './model.ts';
import { Dialog } from './popup.tsx';
import {
  courseTerm,
  parseTermValue,
  TERM_BY_TEXT,
  type Term,
  termChoices,
  termLabel,
  termOf,
  termValue,
} from './semester.ts';

/** A <select> of the semesters around today's, and none. */
export function TermSelect({ value, onChange }: { value: Term | null; onChange: (term: Term | null) => void }) {
  return (
    <label className="field">
      <span>학기</span>
      <select value={termValue(value)} onChange={(e) => onChange(parseTermValue(e.target.value))}>
        {termChoices(termOf(today()), value).map((t) => (
          <option key={termValue(t)} value={termValue(t)}>
            {termLabel(t)}
          </option>
        ))}
        <option value="">학기 없음</option>
      </select>
    </label>
  );
}

/** The semester of the course settings: what it is, what set it, and the select to change it. */
export function CourseTermSettings({ course, onChanged }: { course: Course; onChanged: () => Promise<void> }) {
  const saved = courseTerm(course);
  const [term, setTerm] = useState(saved);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      await api.setCourseTerm(course.id, term);
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <form className="inline-form" onSubmit={save}>
        <TermSelect value={term} onChange={setTerm} />
        <button
          type="submit"
          className="button button-primary"
          disabled={busy || (termValue(term) === termValue(saved) && course.term_by === 'user')}
        >
          저장
        </button>
      </form>
      <p className="muted help">
        지금 {termLabel(saved)} · {TERM_BY_TEXT[course.term_by]}. 과목 목록이 학기별로 묶입니다. 직접 정한 학기는 에타
        시간표·학교 LMS·강의계획서가 바꾸지 않습니다.
      </p>
      {error && <p className="error">{error}</p>}
    </>
  );
}

type Panel = 'menu' | 'term';

/** The ⋯ of a course on the course list: change its semester, or open its settings. */
export function CourseTermMenu({ course, onChanged }: { course: Course; onChanged: () => Promise<void> }) {
  const saved = courseTerm(course);
  const [panel, setPanel] = useState<Panel | null>(null);
  const [term, setTerm] = useState(saved);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const open = () => {
    setTerm(saved);
    setError('');
    setPanel('menu');
  };

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      await api.setCourseTerm(course.id, term);
      setPanel(null);
      await onChanged();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <button
        type="button"
        className="button button-quiet item-menu course-menu"
        aria-label={`${course.name} 메뉴`}
        aria-haspopup="dialog"
        onClick={open}
      >
        ⋯
      </button>
      {panel !== null && (
        <Dialog
          title={course.name}
          className="material-menu"
          dirty={panel === 'term' && termValue(term) !== termValue(saved)}
          onClose={() => setPanel(null)}
        >
          {panel === 'menu' ? (
            <ul className="material-menu-items">
              <li>
                <button type="button" className="menu-item" onClick={() => setPanel('term')}>
                  학기 바꾸기
                </button>
              </li>
              <li>
                <a className="menu-item" href={`#/courses/${course.id}/settings`}>
                  과목 설정
                </a>
              </li>
            </ul>
          ) : (
            <form className="material-menu-form" onSubmit={save}>
              <TermSelect value={term} onChange={setTerm} />
              <p className="muted">직접 정한 학기는 에타 시간표·학교 LMS·강의계획서가 바꾸지 않습니다.</p>
              <div className="actions">
                <button type="submit" className="button button-primary" disabled={busy}>
                  저장
                </button>
                <button type="button" className="button button-quiet" onClick={() => setPanel('menu')}>
                  뒤로
                </button>
              </div>
            </form>
          )}
          {error && <p className="error">{error}</p>}
        </Dialog>
      )}
    </>
  );
}
