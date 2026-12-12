// The importance changes of the whole page: one batcher, the picked values pages show before they are saved, and the
// notice of a plan made again with its undo, at the bottom of the window.
import { useEffect, useSyncExternalStore } from 'react';
import { api } from './api.ts';
import { nowMinutes, today } from './dates.ts';
import { ImportanceChanges, type ImportanceState } from './importanceChanges.ts';
import { problemText } from './messages.ts';
import type { Importance } from './model.ts';

export const importanceChanges = new ImportanceChanges(
  (courses, keepalive) => api.setImportance(courses, today(), nowMinutes(), keepalive),
  () => api.undoImportance(),
  problemText,
);

if (typeof window !== 'undefined') window.addEventListener('pagehide', () => void importanceChanges.flush(true));

export function useImportanceState(): ImportanceState {
  return useSyncExternalStore(importanceChanges.subscribe, importanceChanges.snapshot);
}

/** The course's importance as the student sees it: picked and not yet saved, else saved. */
export function usePickedImportance(courseId: number, saved: Importance): Importance {
  return useImportanceState().pending.get(courseId) ?? saved;
}

/** Has refresh run once an importance change (or its undo) reached the server. */
export function useImportanceRefresh(refresh: () => unknown): void {
  useEffect(() => importanceChanges.onChange(refresh), [refresh]);
}

/** "중요도를 바꿔서 계획을 다시 짰어요 · 운영체제 160→320분 · 되돌리기". */
export function ImportanceNotice() {
  const { notice, busy } = useImportanceState();
  if (!notice) return null;
  return (
    <div className="undo-toasts" role="status">
      <div className="undo-toast">
        {notice.kind === 'replanned' && (
          <>
            <span>
              중요도를 바꿔서 계획을 다시 짰어요
              {notice.courses.length === 0
                ? ' (과목별 시간은 그대로)'
                : notice.courses.map((c) => ` · ${c.name} ${c.before}→${c.after}분`).join('')}
            </span>
            <a className="button button-quiet" href="#/planner">
              계획 보기
            </a>
            <button
              type="button"
              className="button button-quiet"
              disabled={busy}
              onClick={() => void importanceChanges.undo()}
            >
              되돌리기
            </button>
          </>
        )}
        {notice.kind === 'undone' && <span>중요도와 계획을 바꾸기 전으로 되돌렸어요</span>}
        {notice.kind === 'failed' && (
          <>
            <span>
              {notice.undo ? '되돌리지 못했어요' : '중요도를 바꾸지 못했어요'}: {notice.message}
            </span>
            <button type="button" className="button button-quiet" onClick={() => importanceChanges.dismiss()}>
              닫기
            </button>
          </>
        )}
      </div>
    </div>
  );
}
