import { useCallback, useEffect, useState } from 'react';
import { api } from '../lib/api.ts';
import { dateTime, lmsProblemText, lmsReasonText, problemText } from '../lib/messages.ts';
import type { LmsRun, LmsRunLine, LmsStatus } from '../lib/model.ts';

/** How often the log is read while a run is under way. */
const POLL_MS = 2000;

const runKinds: Record<string, string> = { scan: '과목 불러오기', sync: '동기화', learn: '읽는 방법 배우기' };

const syllabusOutcomes: Record<string, string> = {
  queued: '강의계획서를 받아 AI로 읽기 시작했습니다. 끝나면 과목 화면에서 확인하고 저장하세요.',
  same: '강의계획서: 지난번과 같아 다시 읽지 않았습니다.',
  no_key: '강의계획서를 찾았지만 AI 키가 없어 읽지 않았습니다. 키를 넣으면 다음 동기화에 읽습니다.',
  busy: '강의계획서: 대기 중인 작업이 많아 다음 동기화에 읽습니다.',
};

/** A step of a run in a sentence. */
export function lmsStepText(line: LmsRunLine): string {
  const n = line.n ?? 0;
  switch (line.step) {
    case 'courses':
      return `과목 ${n}개를 차례로 읽습니다.`;
    case 'course':
      return '시작';
    case 'classroom':
      return '강의실에 들어가 과목을 확인했습니다.';
    case 'board_posts':
      return `자료실 게시글 ${n}개`;
    case 'opened':
      return `새 글·자료 ${n}개를 열어 첨부를 확인했습니다.`;
    case 'open_failed':
      return `글 ${n}개는 열지 못해 다음 동기화에 다시 봅니다.`;
    case 'week_items':
      return `주차 목록 항목 ${n}개`;
    case 'notices':
      return `공지 ${n}개`;
    case 'files_found':
      return `새로 찾은 첨부 ${n}개`;
    case 'files_taken':
      return `첨부 ${n}개를 받아 과목에 넣었습니다.`;
    case 'files_duplicate':
      return `이미 있는 파일 ${n}개는 건너뛰었습니다.`;
    case 'files_link':
      return `${n}개는 받지 않고 링크로만 둡니다: ${lmsReasonText(line.detail)}`;
    case 'files_waiting':
      return `${n}개는 한 번에 받는 개수를 넘어 다음 동기화에 받습니다.`;
    case 'deadlines_found':
      return `마감(과제·시험·퀴즈) ${n}개 확인`;
    case 'deadlines_new':
      return n > 0
        ? `새 마감 ${n}개: 위의 마감 목록에서 플래너에 넣을지 고르세요.`
        : '새 마감 없음 (지난 마감은 넣지 않습니다)';
    case 'videos':
      return `온라인 강의 ${n}개 (제목만 읽고 열지 않습니다)`;
    case 'syllabus':
      return syllabusOutcomes[line.detail ?? ''] ?? `강의계획서를 읽기 시작하지 못했습니다: ${lmsProblemText(line.detail)}`;
    case 'notice_exams':
      if (line.detail === 'rules') {
        return n > 0
          ? `공지에서 시험·일정 ${n}개를 낱말·날짜 규칙으로 읽었습니다(AI 키가 없어 추정). 과목 화면에서 확인하세요.`
          : '시험 공지를 낱말·날짜 규칙으로 읽었지만 새로 바뀐 일정은 없습니다.';
      }
      return n > 0
        ? `공지에서 시험·일정 ${n}개를 AI로 읽었습니다. 과목 화면에서 확인하고 반영하세요.`
        : '시험 공지를 AI로 읽었지만 새로 바뀐 일정은 없습니다.';
    case 'notice_exams_failed':
      return `시험 공지를 AI로 읽지 못해 다음 동기화에 다시 읽습니다: ${lmsProblemText(line.detail)}`;
    case 'course_failed':
      return `이 과목은 읽지 못하고 건너뛰었습니다: ${lmsProblemText(line.detail)}`;
    case 'relogin':
      return '학교 세션이 끝나 저장한 계정으로 다시 로그인했습니다.';
  }
  return line.step;
}

/** The lines of a run, course by course in the order read; lines of the run itself stand alone. */
function groups(run: LmsRun): { key: string; course: string; lines: LmsRunLine[] }[] {
  const out: { key: string; course: string; lines: LmsRunLine[] }[] = [];
  for (const line of run.lines) {
    const course = line.course ?? '';
    const last = out[out.length - 1];
    if (last && last.course === course && course !== '' && line.step !== 'course') {
      last.lines.push(line);
      continue;
    }
    out.push({ key: `${out.length}:${course}`, course, lines: line.step === 'course' ? [] : [line] });
  }
  return out;
}

/** A key of a line among the lines of its group: a step comes once per group, but for a reason it is given. */
const lineKey = (line: LmsRunLine) => `${line.step}:${line.detail ?? ''}:${line.at}`;

function runSummary(run: LmsRun): string {
  const when = `${dateTime(run.started_at)}${run.ended_at ? ` ~ ${new Date(run.ended_at).toLocaleTimeString('ko-KR', { timeStyle: 'short' })}` : ''}`;
  const outcome = !run.ended_at
    ? '진행 중'
    : run.problem === 'canceled'
      ? '취소됨'
      : run.problem
        ? `문제: ${lmsProblemText(run.problem)}`
        : '끝남';
  return `${runKinds[run.kind] ?? run.kind} · ${when} · ${outcome}`;
}

/**
 * The log of the last runs of the LMS's read: what each did, course by course, read again every few seconds while
 * one runs. It holds no address, page text or secret, only steps and counts.
 */
export function LmsSyncLog({ busy }: { busy: LmsStatus['busy'] }) {
  const [runs, setRuns] = useState<LmsRun[] | null>(null);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    try {
      setRuns((await api.lmsRuns()).runs);
      setError('');
    } catch (failure) {
      setError(problemText(failure));
    }
  }, []);

  // Read when shown, when a run starts or ends, and every few seconds while one runs.
  const open = busy !== '' || (runs ?? []).some((r) => r.ended_at === 0);
  useEffect(() => {
    void load();
    if (!open) return;
    const timer = window.setInterval(() => void load(), POLL_MS);
    return () => window.clearInterval(timer);
  }, [open, load]);

  return (
    <details className="lms-log" open={busy !== '' || undefined}>
      <summary>
        <h3>동기화 기록</h3>
      </summary>
      {error && <p className="error">{error}</p>}
      {runs !== null && runs.length === 0 && <p className="muted">아직 기록이 없습니다.</p>}
      {(runs ?? []).map((run, i) => (
        <details key={run.id} open={i === 0 || undefined}>
          <summary>{runSummary(run)}</summary>
          {groups(run).map((g) =>
            g.course ? (
              <div key={g.key}>
                <p className="row-title">{g.course}</p>
                <ul className="muted">
                  {g.lines.map((line) => (
                    <li key={lineKey(line)} className={line.step === 'course_failed' ? 'error' : undefined}>
                      {lmsStepText(line)}
                    </li>
                  ))}
                  {g.lines.length === 0 && !run.ended_at && <li>읽는 중…</li>}
                </ul>
              </div>
            ) : (
              <ul key={g.key} className="muted">
                {g.lines.map((line) => (
                  <li key={lineKey(line)}>{lmsStepText(line)}</li>
                ))}
              </ul>
            ),
          )}
        </details>
      ))}
    </details>
  );
}
