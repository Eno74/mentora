import { type FormEvent, useEffect, useState } from 'react';
import { ApiError, api } from '../lib/api.ts';
import { problemText } from '../lib/messages.ts';
import type { Course, Timetable, TimetableCourse, TimetableMatch } from '../lib/model.ts';
import { meetingsText } from './CourseHome.tsx';
import { replanQuietly } from './CourseInfoPages.tsx';
import { type KeyedMeeting, MeetingsFields, withKey } from './SyllabusEditor.tsx';

const seasonTerms: Record<string, string> = { S: '여름학기', W: '겨울학기', 여름: '여름학기', 겨울: '겨울학기' };

/** The term of a timetable in words, such as "2026년 2학기"; '' when Everytime did not say. */
export function termText(year: number, semester: string): string {
  let term = semester;
  if (/^\d+$/.test(semester)) term = `${semester}학기`;
  else if (seasonTerms[semester]) term = seasonTerms[semester];
  return [year > 0 ? `${year}년` : '', term].filter(Boolean).join(' ');
}

/** Where a subject goes: SKIP leaves it out, NEW makes a course, a positive number updates that course. */
export const SKIP = -1;
export const NEW = 0;

export interface Choice {
  /** The page's own key of the row while it is edited. */
  _k: number;
  target: number;
  name: string;
  code: string;
  professor: string;
  meetings: KeyedMeeting[];
  match: TimetableMatch | null;
}

/** Each subject as the confirm screen starts it: a course with the same number is updated, any other is new. */
export function initialChoices(timetable: Timetable): Choice[] {
  return timetable.subjects.map((s) =>
    withKey({
      target: s.match ? s.match.id : NEW,
      name: s.name,
      code: s.code,
      professor: s.professor,
      meetings: s.meetings.map(withKey),
      match: s.match,
    }),
  );
}

/** The courses two or more subjects would update; saving is refused while there is one. */
export function sharedTargets(choices: Choice[]): Set<number> {
  const seen = new Set<number>();
  const shared = new Set<number>();
  for (const c of choices) {
    if (c.target <= 0) continue;
    if (seen.has(c.target)) shared.add(c.target);
    seen.add(c.target);
  }
  return shared;
}

/** What the server is sent: the subjects not left out. */
export function chosenCourses(choices: Choice[]): TimetableCourse[] {
  return choices
    .filter((c) => c.target !== SKIP)
    .map((c) => ({
      course_id: c.target,
      name: c.name,
      code: c.code,
      professor: c.professor,
      meetings: c.meetings.map(({ _k, ...m }) => m),
    }));
}

// The answers after which the picture upload is the way left.
const captureCodes: Record<string, true> = {
  timetable_not_found: true,
  timetable_private: true,
  timetable_unavailable: true,
  timetable_empty: true,
};

/**
 * Courses from an Everytime timetable link. The timetable is read without a model, shown on a confirm screen
 * where every value can be corrected, and nothing is stored before the student saves. A subject whose course
 * number matches a course the student has is offered as an update of that course.
 */
export function TimetableImportPage() {
  const [link, setLink] = useState('');
  const [courses, setCourses] = useState<Course[]>([]);
  const [timetable, setTimetable] = useState<Timetable | null>(null);
  const [choices, setChoices] = useState<Choice[]>([]);
  const [reading, setReading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [capture, setCapture] = useState(false);

  useEffect(() => {
    api.courses().then(setCourses, (failure) => setError(problemText(failure)));
  }, []);

  const read = async (event: FormEvent) => {
    event.preventDefault();
    setReading(true);
    setError('');
    setCapture(false);
    try {
      const got = await api.everytimeTimetable(link);
      setTimetable(got);
      setChoices(initialChoices(got));
    } catch (failure) {
      setTimetable(null);
      setError(problemText(failure));
      setCapture(failure instanceof ApiError && captureCodes[failure.code] === true);
    } finally {
      setReading(false);
    }
  };

  const shared = sharedTargets(choices);
  const chosen = chosenCourses(choices);
  const setChoice = (i: number, patch: Partial<Choice>) =>
    setChoices((current) => current.map((c, j) => (j === i ? { ...c, ...patch } : c)));

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setSaving(true);
    setError('');
    try {
      await api.applyTimetable(chosen, timetable?.year ?? 0, timetable?.semester ?? '');
      await replanQuietly();
      window.location.hash = '#/';
    } catch (failure) {
      setError(problemText(failure));
      setSaving(false);
    }
  };

  return (
    <>
      <p className="crumb">
        <a href="#/">과목</a> · 과목 등록
      </p>
      <h1>에타 시간표 가져오기</h1>
      <form className="card inline-form" onSubmit={read}>
        <label className="field">
          <span>에브리타임 시간표 공유 링크</span>
          <input
            required
            inputMode="url"
            maxLength={300}
            placeholder="https://everytime.kr/@..."
            value={link}
            onChange={(e) => setLink(e.target.value)}
          />
        </label>
        <button type="submit" className="button button-primary" disabled={reading || saving}>
          {reading ? '가져오는 중…' : '시간표 가져오기'}
        </button>
      </form>
      <p className="muted">
        전체 공개인 시간표만 가져올 수 있습니다. 링크와 시간표 주인의 이름은 저장하지 않고, 아래에서 저장한 과목 정보만
        남습니다.
      </p>
      {error && <p className="error">{error}</p>}
      {capture && (
        <p className="notice">
          링크로 안 되면 시간표 캡처를 올리세요. 과목을 만든 뒤 과목 화면의 &lsquo;강의계획서·시간표 가져오기&rsquo;에
          캡처를 올리면 내 API 키로 그 과목의 수업 시간을 읽습니다. <a href="#/">과목 목록으로</a>
        </p>
      )}

      {timetable && (
        <form onSubmit={save}>
          <p className="muted">
            {termText(timetable.year, timetable.semester) || '학기 정보 없음'} 시간표 · 과목 {timetable.subjects.length}
            개. 아래 값은 아직 저장되지 않았습니다. 틀린 곳을 고친 뒤 저장하세요.
          </p>
          {choices.map((c, i) => (
            <section className="card" key={c._k}>
              <h2>{timetable.subjects[i]?.name}</h2>
              <p className="muted">
                {[c.code || '학수번호 없음', c.professor].filter(Boolean).join(' · ')}
                {c.meetings.length === 0 && ' · 수업 시간 없음'}
              </p>
              <label className="field">
                <span>저장할 곳</span>
                <select value={c.target} onChange={(e) => setChoice(i, { target: Number(e.target.value) })}>
                  <option value={SKIP}>가져오지 않기</option>
                  <option value={NEW}>새 과목으로 만들기</option>
                  {courses.map((course) => (
                    <option key={course.id} value={course.id}>
                      {course.name} 갱신{course.id === c.match?.id ? ' (같은 학수번호)' : ''}
                    </option>
                  ))}
                </select>
              </label>
              {c.target > 0 && shared.has(c.target) && (
                <p className="error">다른 시간표 과목도 이 과목을 갱신합니다. 한 과목에는 하나만 고르세요.</p>
              )}
              {c.target > 0 && c.target === c.match?.id && (
                <>
                  <p className="notice">
                    같은 학수번호의 과목 &lsquo;{c.match.name}&rsquo;이 있습니다. 저장하면 이 과목의 수업 시간·교수·
                    학수번호가 아래 값으로 바뀌고, 개요·일정·자료는 그대로 남습니다.
                  </p>
                  <div className="compare">
                    <div>
                      <h3>지금 수업 시간</h3>
                      <p>{meetingsText(c.match.meetings) || '없음'}</p>
                    </div>
                    <div>
                      <h3>시간표의 수업 시간</h3>
                      <p>{meetingsText(c.meetings) || '없음'}</p>
                    </div>
                  </div>
                </>
              )}
              {c.target > 0 && c.target !== c.match?.id && (
                <p className="notice">
                  저장하면 이 과목의 수업 시간·교수·학수번호가 아래 값으로 바뀌고, 이름과 나머지 정보는 그대로 남습니다.
                </p>
              )}
              {c.target !== SKIP && (
                <>
                  <div className="inline-form">
                    {c.target === NEW && (
                      <label className="field">
                        <span>과목 이름</span>
                        <input
                          required
                          maxLength={100}
                          value={c.name}
                          onChange={(e) => setChoice(i, { name: e.target.value })}
                        />
                      </label>
                    )}
                    <label className="field">
                      <span>학수번호</span>
                      <input maxLength={40} value={c.code} onChange={(e) => setChoice(i, { code: e.target.value })} />
                    </label>
                    <label className="field">
                      <span>교수</span>
                      <input
                        maxLength={60}
                        value={c.professor}
                        onChange={(e) => setChoice(i, { professor: e.target.value })}
                      />
                    </label>
                  </div>
                  <h3>수업 시간</h3>
                  <MeetingsFields meetings={c.meetings} onChange={(meetings) => setChoice(i, { meetings })} />
                </>
              )}
            </section>
          ))}
          <div className="actions">
            <button
              type="submit"
              className="button button-primary"
              disabled={reading || saving || chosen.length === 0 || shared.size > 0}
            >
              {saving ? '저장하는 중…' : `과목 ${chosen.length}개 저장`}
            </button>
          </div>
        </form>
      )}
    </>
  );
}
