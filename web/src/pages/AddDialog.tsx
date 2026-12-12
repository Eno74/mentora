import { type DragEvent, useState } from 'react';
import { api } from '../lib/api.ts';
import { today } from '../lib/dates.ts';
import { dateTime, failureText, isActive, modelText, problemText, statusText } from '../lib/messages.ts';
import { type Config, type CourseHomeDetail, type Job, paged, type StoredKey } from '../lib/model.ts';
import { Dialog } from '../lib/popup.tsx';
import { Glyph } from '../lib/shell.tsx';
import { UploadZone } from '../lib/Uploads.tsx';
import { fileTime } from '../lib/uploads.ts';
import {
  PdfPicker,
  TRANSCRIPT_FILES,
  TranscriptGuessLine,
  transcriptTooLarge,
  useTranscriptGuess,
} from './Transcripts.tsx';

export type AddTab = 'many' | 'material' | 'transcript' | 'syllabus' | 'everytime';

const tabs: [AddTab, string][] = [
  ['many', '여러 파일'],
  ['material', '강의자료'],
  ['transcript', '녹취'],
  ['syllabus', '강의계획서'],
  ['everytime', '에타 시간표'],
];

/** A box a file is dropped on or picked through. */
function DropZone({ accept, file, onFile }: { accept: string; file: File | null; onFile: (file: File) => void }) {
  const [over, setOver] = useState(false);
  const drop = (event: DragEvent) => {
    event.preventDefault();
    setOver(false);
    const dropped = event.dataTransfer.files[0];
    if (dropped) onFile(dropped);
  };
  return (
    <label
      className={over ? 'drop drop-over' : 'drop'}
      onDragOver={(event) => {
        event.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={drop}
    >
      <Glyph name="upload" size={22} />
      <span className="drop-title">{file ? file.name : '파일을 끌어 놓거나 눌러서 고르기'}</span>
      <input
        type="file"
        className="drop-input"
        accept={accept}
        onChange={(event) => {
          const picked = event.target.files?.[0];
          if (picked) onFile(picked);
          event.target.value = '';
        }}
      />
    </label>
  );
}

/** The provider choice for a run with the student's key. */
function ProviderSelect({
  keys,
  value,
  providerLabel,
  onChange,
}: {
  keys: StoredKey[];
  value: string;
  providerLabel: (name: string) => string;
  onChange: (name: string) => void;
}) {
  return (
    <label className="field">
      <span>제공자</span>
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {keys.map((key) => (
          <option key={key.provider} value={key.provider}>
            {providerLabel(key.provider)} · {modelText(key.model)}
          </option>
        ))}
      </select>
    </label>
  );
}

/** The syllabus reads of the course: their state, and what to do next with each. */
export function SyllabusJobs({
  course,
  jobs,
  providerLabel,
  onRetry,
}: {
  course: CourseHomeDetail;
  jobs: Job[];
  providerLabel: (name: string) => string;
  onRetry: (job: Job) => void;
}) {
  return (
    <ul className="list">
      {jobs.map((job) => (
        <li key={job.id} className="row">
          <span>
            <span className={`badge badge-${job.status}`}>{statusText(job.status)}</span>{' '}
            <span className="row-title">{job.result?.title || '강의계획서 읽기'}</span>
            <span className="muted">
              {providerLabel(job.provider)} · {dateTime(job.created_at)}
            </span>
            {job.status === 'failed' && <span className="error">{failureText(job)}</span>}
          </span>
          {job.status === 'done' && (
            <a className="button" href={`#/courses/${course.id}/import/${job.id}`}>
              확인하고 저장
            </a>
          )}
          {job.status === 'failed' && job.import_id && (
            <button type="button" className="button" onClick={() => onRetry(job)}>
              다시 시도
            </button>
          )}
          {isActive(job) && <span className="muted">읽는 중…</span>}
        </li>
      ))}
    </ul>
  );
}

/**
 * Everything added to a course, behind one button: a lecture PDF or text, a class transcript paired with a PDF, a
 * syllabus or timetable picture read with the student's key, or an Everytime timetable link.
 */
export function AddDialog({
  course,
  keys,
  config,
  providerLabel,
  tab: initial,
  refresh,
  onClose,
}: {
  course: CourseHomeDetail;
  keys: StoredKey[];
  config: Config;
  providerLabel: (name: string) => string;
  tab: AddTab;
  refresh: () => Promise<void>;
  onClose: () => void;
}) {
  const [tab, setTab] = useState(initial);
  const [file, setFileState] = useState<File | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [done, setDone] = useState('');
  const pdfs = course.material_list.filter(paged);
  const guess = useTranscriptGuess(course.id, course.weeks, pdfs);
  const [provider, setProvider] = useState('');
  const chosen = provider || keys[0]?.provider || '';
  // A transcript chosen has its week guessed, which picks the PDFs of that week.
  const setFile = (next: File | null) => {
    setFileState(next);
    guess.setFile(tab === 'transcript' ? next : null);
  };
  const syllabusJobs = course.jobs.filter((j) => j.kind === 'syllabus');

  const choose = (next: AddTab) => {
    setTab(next);
    setFile(null);
    setError('');
    setDone('');
  };

  const run = async (work: () => Promise<string>) => {
    setBusy(true);
    setError('');
    setDone('');
    try {
      setDone(await work());
      setFile(null);
      await refresh();
    } catch (failure) {
      setError(problemText(failure));
    } finally {
      setBusy(false);
    }
  };

  const submit = (event: React.FormEvent) => {
    event.preventDefault();
    if (!file) return;
    if (tab === 'material') {
      void run(async () => `"${(await api.uploadMaterial(course.id, file)).name}"을(를) 올렸습니다.`);
    } else if (tab === 'transcript') {
      const tooLarge = transcriptTooLarge(file, config);
      if (tooLarge) {
        setDone('');
        setError(tooLarge);
        return;
      }
      void run(
        async () =>
          `"${(await api.uploadTranscript(guess.selected, file, fileTime(file.lastModified), guess.auto, guess.week)).name}"을(를) 올렸습니다.`,
      );
    } else if (tab === 'syllabus') {
      void run(async () => {
        const upload = await api.uploadImport(course.id, file);
        await api.startExtract(course.id, upload.id, chosen, today());
        return '읽기 시작했습니다. 끝나면 확인하고 저장하세요.';
      });
    }
  };

  const retry = (job: Job) =>
    void run(async () => {
      await api.startExtract(course.id, job.import_id ?? 0, job.provider, today());
      return '다시 읽기 시작했습니다.';
    });

  const upload = (accept: string, label: string, disabled = false) => (
    <form className="add-form" onSubmit={submit}>
      <DropZone accept={accept} file={file} onFile={setFile} />
      {tab === 'transcript' && (
        <>
          <TranscriptGuessLine state={guess} weeks={course.weeks} provider={chosen} providerLabel={providerLabel} />
          <PdfPicker pdfs={pdfs} selected={guess.selected} max={config.transcript_materials} onChange={guess.pick} />
        </>
      )}
      <div className="actions add-actions">
        {tab === 'syllabus' && (
          <ProviderSelect keys={keys} value={chosen} providerLabel={providerLabel} onChange={setProvider} />
        )}
        <button
          type="submit"
          className="button button-primary"
          disabled={busy || !file || disabled || (tab === 'transcript' && guess.selected.length === 0)}
        >
          {busy ? '올리는 중…' : label}
        </button>
      </div>
    </form>
  );

  return (
    <Dialog title="추가" className="add-dialog" dirty={file !== null} onClose={onClose}>
      <div className="segmented add-tabs" role="tablist">
        {tabs.map(([value, label]) => (
          <button
            key={value}
            type="button"
            role="tab"
            aria-selected={tab === value}
            className={tab === value ? 'add-tab add-tab-current' : 'add-tab'}
            onClick={() => choose(value)}
          >
            {label}
          </button>
        ))}
      </div>

      {tab === 'many' && (
        <>
          <UploadZone config={config} courseId={course.id} />
          <p className="muted help">
            종류(강의자료·녹취·강의계획서)와 주차를 알아서 나눠 둡니다. <a href="#/inbox">올린 파일</a>에서 확인하고
            적용하면 이 과목에 들어갑니다.
          </p>
        </>
      )}
      {tab === 'material' && (
        <>
          <p className="muted help">
            PDF·한글·PPTX(최대 {config.upload_mb}MB, {config.pdf_pages}쪽)·텍스트·Markdown. 스캔한 PDF는 글자가 없어
            받지 않습니다.
          </p>
          {upload('.pdf,.hwp,.hwpx,.pptx,.txt,.md,application/pdf,text/plain', '올리기')}
        </>
      )}
      {tab === 'transcript' && (
        <>
          <p className="muted help">
            txt·srt·vtt(최대 {config.transcript_mb}MB, 10시간 넘는 수업도 됩니다). 글과 순서로 쪽에 붙이고, 애매한
            문단만 버튼을 눌러 AI로 정리합니다.
          </p>
          {pdfs.length === 0 ? (
            <p className="notice">녹취는 PDF 강의자료와 짝지어 올립니다. 먼저 PDF를 올리세요.</p>
          ) : (
            upload(TRANSCRIPT_FILES, '올리기')
          )}
        </>
      )}
      {tab === 'syllabus' && (
        <>
          <p className="muted help">
            PDF·한글·PPTX·텍스트·시간표 캡처. 내 API 키로 읽고, 확인 화면에서 고친 뒤에 저장됩니다.
          </p>
          {keys.length === 0 ? (
            <p className="notice">
              저장된 API 키가 없습니다. <a href="#/settings">설정에서 키 저장하기</a>
            </p>
          ) : (
            upload(
              '.pdf,.hwp,.hwpx,.pptx,.txt,.md,.png,.jpg,.jpeg,.webp,application/pdf,text/plain,image/png,image/jpeg,image/webp',
              '올리고 읽기 시작',
            )
          )}
          {syllabusJobs.length > 0 && (
            <SyllabusJobs course={course} jobs={syllabusJobs} providerLabel={providerLabel} onRetry={retry} />
          )}
        </>
      )}
      {tab === 'everytime' && (
        <>
          <p className="muted help">
            에브리타임 시간표의 공유 링크로 수업 시간·교수·학수번호를 가져옵니다. API 키는 필요 없습니다.
          </p>
          <a className="button button-primary" href="#/timetable">
            에타 시간표 링크로 가져오기
          </a>
        </>
      )}
      {done && <p className="notice">{done}</p>}
      {error && <p className="error">{error}</p>}
    </Dialog>
  );
}
