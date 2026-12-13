import type { ReactNode } from 'react';
import type { View } from './lecture.ts';
import { Glyph } from './shell.tsx';

/**
 * The tools of a lecture, in the head line of the side on screen (the PDF's when both are), in one order on both
 * sides: the views, side by side, the page, the side's size (the PDF's zoom, the note's text size), the PDF's region
 * selection or the note's edit button, and asking about the page. The note has no region selection: its edit button
 * stands in a slot as wide as the region button, so that every other control is where it is on the PDF and switching
 * the sides moves nothing.
 */
export function LectureTools({
  side,
  view,
  isPdf,
  original,
  split,
  page,
  pages,
  size,
  regionMode,
  edit,
  onSwitch,
  onSplit,
  onPage,
  onRegion,
  onAsk,
  second = '정리 노트',
}: {
  /** The side whose head line they are in. */
  side: View;
  /** The side open as a tab (the one that leads side by side). */
  view: View;
  /** The material is a PDF (an HWP document or a presentation shown as its text has no region to cut out). */
  isPdf: boolean;
  /** The name of the original side. */
  original: string;
  /** Side by side, where there is room for it: whether it is wanted. */
  split: boolean | null;
  page: number;
  pages: number;
  /** The side's size control. */
  size: ReactNode;
  regionMode: boolean;
  /** The note's edit button, on the note's side. */
  edit: ReactNode;
  onSwitch: (to: View) => void;
  onSplit: (on: boolean) => void;
  onPage: (page: number) => void;
  onRegion: () => void;
  /** Asking about the page; none where the page is not what is asked about. */
  onAsk?: () => void;
  /** The name of the side beside the original: the note, or a past exam's questions. */
  second?: string;
}) {
  const regionLabel = regionMode ? '영역 선택 끄기' : '영역 선택';
  return (
    <div className="lecture-tools">
      <div className="lecture-tabs" role="tablist" aria-label="보기">
        <button
          type="button"
          role="tab"
          className="button button-quiet"
          data-tool="tab-pdf"
          aria-selected={view === 'pdf'}
          onClick={() => onSwitch('pdf')}
        >
          {isPdf ? (
            <>
              원문<span className="tab-more"> PDF</span>
            </>
          ) : (
            original
          )}
        </button>
        <button
          type="button"
          role="tab"
          className="button button-quiet"
          data-tool="tab-note"
          aria-selected={view === 'note'}
          onClick={() => onSwitch('note')}
        >
          {second}
        </button>
      </div>
      {split !== null && (
        <label className="check switch lecture-split" title="나란히 보기">
          <input type="checkbox" data-tool="split" checked={split} onChange={(e) => onSplit(e.target.checked)} />
          <span className="tool-label">나란히 보기</span>
        </label>
      )}
      {pages > 1 && (
        <fieldset className="lecture-pager" aria-label="쪽 이동">
          <button
            type="button"
            className="button button-quiet"
            data-tool="prev"
            aria-label="이전 쪽"
            disabled={page <= 1}
            onClick={() => onPage(page - 1)}
          >
            ‹
          </button>
          <span>
            {page} / {pages}쪽
          </span>
          <button
            type="button"
            className="button button-quiet"
            data-tool="next"
            aria-label="다음 쪽"
            disabled={page >= pages}
            onClick={() => onPage(page + 1)}
          >
            ›
          </button>
        </fieldset>
      )}
      {size}
      {side === 'pdf' && isPdf && (
        <button
          type="button"
          className="button button-quiet"
          data-tool="region"
          aria-pressed={regionMode}
          title={regionLabel}
          onClick={onRegion}
        >
          <Glyph name="region" size={16} />
          <span className="tool-label">{regionLabel}</span>
        </button>
      )}
      {side === 'note' &&
        (isPdf ? (
          <span className="tool-slot">
            <span className="button button-quiet tool-slot-ghost" aria-hidden="true">
              <Glyph name="region" size={16} />
              <span className="tool-label">영역 선택</span>
            </span>
            {edit}
          </span>
        ) : (
          edit
        ))}
      {onAsk && (
        <button
          type="button"
          className="button button-quiet lecture-ask"
          data-tool="ask"
          title={`${page}쪽 질문`}
          onClick={onAsk}
        >
          <Glyph name="question" size={16} />
          <span className="tool-label">{page}쪽 질문</span>
        </button>
      )}
    </div>
  );
}

/** The note's edit button (its versions, the model writing it): an icon in the head line. */
export function NoteEditButton({ onOpen }: { onOpen: () => void }) {
  return (
    <button
      type="button"
      className="button button-quiet note-edit"
      data-tool="edit"
      aria-label="노트 수정 (판·제공자)"
      title="노트 수정 (판·제공자)"
      aria-haspopup="dialog"
      onClick={onOpen}
    >
      <Glyph name="pencil" size={16} />
    </button>
  );
}
