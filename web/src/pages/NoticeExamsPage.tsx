import { useState } from 'react';
import { api } from '../lib/api.ts';
import { nowMinutes, today } from '../lib/dates.ts';
import { problemText } from '../lib/messages.ts';
import type { CourseEvent, EventKind, NoticeApplied, NoticeExam } from '../lib/model.ts';
import {
  changedFields,
  defaultTaken,
  fieldText,
  mergeNotice,
  NOTICE_FIELDS,
  NOTICE_WHY,
  type NoticeField,
  noticeSourceText,
} from '../lib/noticeExams.ts';
import { CourseHeader, CourseLoading, useCourseDetail } from './CourseFrame.tsx';
import { EVENT_KINDS } from './SyllabusEditor.tsx';

/** The link to the notice the values came from: its title and the day it was posted. */
export function NoticeSource({ title, url, posted }: { title: string; url: string; posted: string }) {
  const text = noticeSourceText(title, posted);
  return url ? (
    <a href={url} target="_blank" rel="noreferrer">
      공지: {text}
    </a>
  ) : (
    <span>공지: {text}</span>
  );
}

/** "적용했어요 · 계획을 다시 짰어요 · 운영체제 160→200분". */
function appliedText(title: string, out: NoticeApplied): string {
  const replan = out.replan.replanned
    ? ` · 계획을 다시 짰어요${out.replan.courses.map((c) => ` · ${c.name} ${c.before}→${c.after}분`).join('')}`
    : '';
  return `${title}에 공지를 반영했어요${replan}`;
}

/**
 * The confirm screen of what the LMS's notices announce, as the syllabus's is: for each, the values that differ from
 * the course's event side by side, which of them to take (the notice's when it is the newer and the event was not
 * edited by hand), and every value can be corrected. Nothing reaches the course before the student applies it; a
 * saved plan is then made again at once.
 */
export function CourseNoticesPage({ id }: { id: number }) {
  const { course, error, refresh } = useCourseDetail(id);
  const [done, setDone] = useState('');
  if (!course) return <CourseLoading error={error} />;

  return (
    <>
      <CourseHeader id={id} name={course.name} title="공지에서 읽은 시험" current="exam" />
      <p className="muted">
        학교 LMS 공지에서 읽은 시험·발표 정보입니다. 아직 과목에 들어가지 않았습니다. 가져올 값을 고르고 고친 뒤
        적용하세요. 성적·점수 공지는 일정으로 넣지 않습니다.
      </p>
      {done && (
        <p className="notice">
          {done} <a href="#/planner">계획 보기</a>
        </p>
      )}
      {course.notice_exams.length === 0 && (
        <p className="muted">
          확인할 공지가 없습니다. <a href={`#/courses/${id}/exam`}>시험 대비로</a>
        </p>
      )}
      {course.notice_exams.map((n) => (
        <NoticeExamCard
          key={n.id}
          notice={n}
          event={course.events.find((e) => e.id === n.event_id)}
          onDone={async (message) => {
            setDone(message);
            await refresh();
          }}
        />
      ))}
    </>
  );
}

function NoticeExamCard({
  notice,
  event,
  onDone,
}: {
  notice: NoticeExam;
  event: CourseEvent | undefined;
  onDone: (message: string) => Promise<void>;
}) {
  const [draft, setDraft] = useState(notice);
  const [taken, setTaken] = useState<ReadonlySet<NoticeField>>(() => defaultTaken(notice, event));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  // The rows are the fields the notice as read gives, so a corrected value does not make its row go away.
  const fields = changedFields(notice, event);
  const set = (patch: Partial<NoticeExam>) => setDraft((current) => ({ ...current, ...patch }));
  const toggle = (field: NoticeField) =>
    setTaken((current) => {
      const next = new Set(current);
      if (!next.delete(field)) next.add(field);
      return next;
    });

  const act = async (work: () => Promise<string>) => {
    setBusy(true);
    setError('');
    try {
      await onDone(await work());
    } catch (failure) {
      setError(problemText(failure));
      setBusy(false);
    }
  };
  const apply = () =>
    act(async () => {
      const out = await api.applyNoticeExam(notice.id, mergeNotice(draft, event, taken), today(), nowMinutes());
      return appliedText(out.event.title, out);
    });
  const dismiss = () =>
    act(async () => {
      await api.dismissNoticeExam(notice.id);
      return `${notice.title}: 공지를 반영하지 않고 지금 일정을 그대로 둡니다.`;
    });

  const editor = (field: NoticeField) => {
    switch (field) {
      case 'date':
        return (
          <>
            <label className="field">
              <span>공지 날짜</span>
              <input type="date" value={draft.date} onChange={(e) => set({ date: e.target.value })} />
            </label>
            <label className="field">
              <span>공지 시각</span>
              <input type="time" value={draft.time} onChange={(e) => set({ time: e.target.value })} />
            </label>
          </>
        );
      case 'scope':
        return (
          <>
            <label className="field">
              <span>범위 시작 주</span>
              <input
                type="number"
                min={0}
                max={30}
                value={draft.scope_from || ''}
                onChange={(e) => set({ scope_from: Number(e.target.value) })}
              />
            </label>
            <label className="field">
              <span>범위 끝 주</span>
              <input
                type="number"
                min={0}
                max={30}
                value={draft.scope_to || ''}
                onChange={(e) => set({ scope_to: Number(e.target.value) })}
              />
            </label>
            <label className="field">
              <span>범위(장·쪽)</span>
              <input value={draft.scope_text} onChange={(e) => set({ scope_text: e.target.value })} />
            </label>
          </>
        );
      case 'weight':
        return (
          <label className="field">
            <span>공지 비중(%)</span>
            <input
              type="number"
              min={0}
              max={100}
              value={draft.weight || ''}
              onChange={(e) => set({ weight: Number(e.target.value) })}
            />
          </label>
        );
      case 'place':
        return (
          <label className="field">
            <span>공지 장소</span>
            <input value={draft.place} onChange={(e) => set({ place: e.target.value })} />
          </label>
        );
      case 'format':
        return (
          <label className="field">
            <span>공지 방식</span>
            <input value={draft.format} onChange={(e) => set({ format: e.target.value })} />
          </label>
        );
    }
  };

  return (
    <section className="card">
      <h2>
        {EVENT_KINDS[notice.kind]} · {event?.title ?? draft.title}{' '}
        <span className="badge badge-extra">{event ? '공지로 바뀜' : '새 일정'}</span>
        {notice.estimated && <span className="badge badge-explain">추정</span>}
      </h2>
      <p>
        <NoticeSource title={notice.notice_title} url={notice.notice_url} posted={notice.posted} />
      </p>
      <p className="muted">
        {NOTICE_WHY[notice.why]}
        {notice.estimated && ' AI 키가 없어 낱말·날짜 규칙으로 읽은 추정입니다. 공지 원문과 맞춰 보세요.'}
      </p>
      {error && <p className="error">{error}</p>}
      {!event && (
        <div className="inline-form">
          <label className="field">
            <span>종류</span>
            <select value={draft.kind} onChange={(e) => set({ kind: e.target.value as EventKind })}>
              {Object.entries(EVENT_KINDS).map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span>이름</span>
            <input required value={draft.title} onChange={(e) => set({ title: e.target.value })} />
          </label>
        </div>
      )}
      <ul className="list">
        {fields.map((field) => (
          <li className="edit-row" key={field}>
            <label className="check">
              <input type="checkbox" checked={taken.has(field)} onChange={() => toggle(field)} />
              <span className="row-title">
                {NOTICE_FIELDS[field]} 공지 값으로
                {event && <span className="muted"> · 지금: {fieldText(event, field) || '없음'}</span>}
              </span>
            </label>
            <div className="inline-form">{editor(field)}</div>
          </li>
        ))}
      </ul>
      <div className="actions">
        <button
          type="button"
          className="button button-primary"
          disabled={busy || (event !== undefined && taken.size === 0)}
          onClick={() => void apply()}
        >
          {event ? '고른 값 적용' : '일정에 넣기'}
        </button>
        <button type="button" className="button" disabled={busy} onClick={() => void dismiss()}>
          무시
        </button>
      </div>
    </section>
  );
}
