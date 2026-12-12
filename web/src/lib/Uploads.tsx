// The drop zone, the window-wide drop and the list of files being sent. Every drop goes to the inbox (uploads.ts),
// where the student confirms each file's kind, course and week before it is applied.
import { type DragEvent, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { api } from './api.ts';
import { problemText } from './messages.ts';
import type { Config } from './model.ts';
import {
  carriesFiles,
  droppedFiles,
  ignored,
  retryable,
  type UploadEntry,
  type UploadState,
  UploadQueue,
} from './uploads.ts';

/** The one queue of the page: an upload goes on while the student moves to another page. */
export const uploads = new UploadQueue(api.uploadInbox);

export function useUploads(): readonly UploadEntry[] {
  return useSyncExternalStore(uploads.subscribe, uploads.snapshot);
}

/** What one drop of the inbox takes, in one line. */
export function uploadRules(config: Config): string {
  return `PDF·한글·PPTX(최대 ${config.upload_mb}MB, ${config.pdf_pages}쪽)·텍스트·녹취(txt·srt·vtt, 최대 ${config.transcript_mb}MB)·시간표 캡처, 한 번에 ${config.inbox_files}개까지. 녹음 파일은 글로 바꾼 파일로 올려 주세요.`;
}

const accept =
  '.pdf,.hwp,.hwpx,.pptx,.txt,.md,.srt,.vtt,.png,.jpg,.jpeg,.webp,application/pdf,text/plain,text/vtt,image/png,image/jpeg,image/webp';

/**
 * A box files and folders are dropped on, with buttons to pick several files or a folder. courseId: the course the
 * files are dropped on, taken as the student's choice; 0 leaves the course to sorting.
 */
export function UploadZone({ config, courseId = 0 }: { config: Config; courseId?: number }) {
  const [over, setOver] = useState(false);
  const folder = useRef<HTMLInputElement>(null);

  useEffect(() => {
    // Not a React attribute: a folder picker is asked for on the element itself.
    folder.current?.setAttribute('webkitdirectory', '');
  }, []);

  const drop = async (event: DragEvent) => {
    if (!carriesFiles(event.dataTransfer)) return;
    // Handled here: the window-wide drop leaves it alone.
    event.preventDefault();
    setOver(false);
    uploads.add(await droppedFiles(event.dataTransfer), courseId, config);
  };

  const pick = (list: FileList | null, inFolder: boolean) => {
    const files = Array.from(list ?? []).filter((f) => !inFolder || !ignored(f.name));
    uploads.add(files, courseId, config);
  };

  return (
    <section
      aria-label="파일 올리기"
      className={over ? 'upload-zone upload-zone-over' : 'upload-zone'}
      onDragOver={(event) => {
        if (!carriesFiles(event.dataTransfer)) return;
        event.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={drop}
    >
      <p className="upload-zone-title">강의자료·녹취·강의계획서를 구분 없이 여기에 끌어 놓으세요</p>
      <p className="muted upload-zone-help">
        {courseId ? '이 과목에 넣을 파일로 올립니다. ' : '과목과 주차는 알아서 나눠 두고, '}
        적용하기 전까지는 어느 과목에도 들어가지 않습니다. {uploadRules(config)}
      </p>
      <div className="actions">
        <label className="button button-primary">
          파일 고르기
          <input
            type="file"
            className="upload-input"
            multiple
            accept={accept}
            onChange={(event) => {
              pick(event.target.files, false);
              event.target.value = '';
            }}
          />
        </label>
        <label className="button">
          폴더 고르기
          <input
            ref={folder}
            type="file"
            className="upload-input"
            multiple
            onChange={(event) => {
              pick(event.target.files, true);
              event.target.value = '';
            }}
          />
        </label>
      </div>
    </section>
  );
}

/**
 * Files dropped anywhere in the window go to the inbox; a veil says so while they are dragged over. A drop a zone of
 * the page took (UploadZone, a dialog's own box) is left to it.
 */
export function DropOverlay({ config, courseId }: { config: Config; courseId: number }) {
  const [shown, setShown] = useState(false);

  useEffect(() => {
    // dragenter and dragleave fire for every element crossed; the veil is up while more were entered than left.
    let depth = 0;
    const enter = (event: globalThis.DragEvent) => {
      if (!carriesFiles(event.dataTransfer)) return;
      depth++;
      // A modal dialog has its own drop box above the veil.
      setShown(document.querySelector('dialog:modal') === null);
    };
    const leave = (event: globalThis.DragEvent) => {
      if (!carriesFiles(event.dataTransfer)) return;
      depth = Math.max(0, depth - 1);
      if (depth === 0) setShown(false);
    };
    const over = (event: globalThis.DragEvent) => {
      // Without this the browser opens a dropped file in place of the app.
      if (carriesFiles(event.dataTransfer)) event.preventDefault();
    };
    const drop = (event: globalThis.DragEvent) => {
      depth = 0;
      setShown(false);
      if (event.defaultPrevented || !event.dataTransfer || !carriesFiles(event.dataTransfer)) return;
      event.preventDefault();
      const data = event.dataTransfer;
      void droppedFiles(data).then((files) => uploads.add(files, courseId, config));
    };
    window.addEventListener('dragenter', enter);
    window.addEventListener('dragleave', leave);
    window.addEventListener('dragover', over);
    window.addEventListener('drop', drop);
    return () => {
      window.removeEventListener('dragenter', enter);
      window.removeEventListener('dragleave', leave);
      window.removeEventListener('dragover', over);
      window.removeEventListener('drop', drop);
    };
  }, [config, courseId]);

  if (!shown) return null;
  return (
    <div className="drop-veil" aria-hidden="true">
      <div className="drop-veil-box">
        <p className="drop-veil-title">놓으면 올립니다</p>
        <p>
          {courseId ? '이 과목의 파일로 올립니다.' : '과목·주차는 알아서 나눠 둡니다.'} 확인하고 적용하기 전까지는 어느
          과목에도 들어가지 않습니다.
        </p>
      </div>
    </div>
  );
}

const stateText: Record<UploadState, string> = {
  waiting: '기다리는 중',
  uploading: '올리는 중',
  reading: '읽는 중',
  done: '완료',
  skipped: '건너뜀',
  failed: '실패',
};

const stateBadge: Record<UploadState, string> = {
  waiting: 'badge-queued',
  uploading: 'badge-running',
  reading: 'badge-running',
  done: 'badge-done',
  skipped: 'badge-queued',
  failed: 'badge-failed',
};

/** The files being sent and how each went, at the window's corner on every page. */
export function UploadPanel({ onInbox }: { onInbox: boolean }) {
  const entries = useUploads();
  const [folded, setFolded] = useState(false);
  if (entries.length === 0) return null;
  const busy = entries.filter((e) => e.state === 'waiting' || e.state === 'uploading' || e.state === 'reading').length;
  const arrived = entries.filter((e) => e.state === 'done').length;
  return (
    <section className="upload-panel" aria-label="올리는 파일">
      <div className="upload-panel-head">
        <strong>{busy > 0 ? `파일 올리는 중 · ${entries.length - busy}/${entries.length}` : '올리기 끝'}</strong>
        <span className="actions">
          {arrived > 0 && !onInbox && (
            <a className="button button-primary" href="#/inbox">
              정리 확인
            </a>
          )}
          <button type="button" className="button button-quiet" onClick={() => setFolded(!folded)}>
            {folded ? '펼치기' : '접기'}
          </button>
          {busy === 0 && (
            <button type="button" className="button button-quiet" onClick={() => uploads.clearFinished()}>
              닫기
            </button>
          )}
        </span>
      </div>
      {!folded && (
        <ul className="upload-list">
          {entries.map((entry) => (
            <li key={entry.key} className="upload-item">
              <span className={`badge ${stateBadge[entry.state]}`}>{stateText[entry.state]}</span>
              <span className="upload-name" title={entry.file.name}>
                {entry.file.name}
              </span>
              {entry.problem && <span className="upload-problem">{problemText(entry.problem)}</span>}
              {retryable(entry) && (
                <button type="button" className="button button-quiet" onClick={() => uploads.retry(entry.key)}>
                  다시 시도
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
