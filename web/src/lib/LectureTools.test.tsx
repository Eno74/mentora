// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { View } from './lecture.ts';
import { LectureTools, NoteEditButton } from './LectureTools.tsx';
import { NoteZoom, PdfZoom } from './PdfZoom.tsx';

afterEach(cleanup);

function tools(side: View, isPdf = true, onOpen = () => {}) {
  return render(
    <LectureTools
      side={side}
      view={side}
      isPdf={isPdf}
      original={isPdf ? '원문 PDF' : '원문'}
      split={false}
      page={3}
      pages={8}
      size={
        side === 'pdf' ? <PdfZoom zoom={1.25} fit={0.9} onZoom={() => {}} /> : <NoteZoom scale={1} onScale={() => {}} />
      }
      regionMode={false}
      edit={side === 'note' && <NoteEditButton onOpen={onOpen} />}
      onSwitch={() => {}}
      onSplit={() => {}}
      onPage={() => {}}
      onRegion={() => {}}
      onAsk={() => {}}
    />,
  );
}

/** The controls of the head line in order, each by its tool name; the slot of the note's edit button as "slot". */
function order(container: HTMLElement): string[] {
  return [...container.querySelectorAll<HTMLElement>('[data-tool], .tool-slot')]
    .filter((el) => !el.parentElement?.closest('.tool-slot'))
    .map((el) => (el.classList.contains('tool-slot') ? 'slot' : (el.dataset.tool ?? '')));
}

describe('LectureTools', () => {
  it('has the same controls in the same order on the note as on the PDF, the edit button where region selection is', () => {
    const pdf = order(tools('pdf').container);
    cleanup();
    const note = order(tools('note').container);
    expect(pdf).toEqual(['tab-pdf', 'tab-note', 'split', 'prev', 'next', 'zoom-out', 'zoom-in', 'region', 'ask']);
    expect(note).toEqual(pdf.map((tool) => (tool === 'region' ? 'slot' : tool)));
  });

  it('keeps the place of region selection on the note with a hidden copy of it, and the edit button there', () => {
    const onOpen = vi.fn();
    const { container } = tools('note', true, onOpen);
    expect(screen.queryByRole('button', { name: '영역 선택' })).toBeNull();
    const slot = container.querySelector('.tool-slot');
    const ghost = slot?.querySelector('[aria-hidden="true"]');
    expect(ghost?.textContent).toBe('영역 선택');
    fireEvent.click(screen.getByRole('button', { name: '노트 수정 (판·제공자)' }));
    expect(onOpen).toHaveBeenCalledOnce();
    expect(slot?.contains(screen.getByRole('button', { name: '노트 수정 (판·제공자)' }))).toBe(true);
  });

  it('keeps no place for region selection where the original has none (an HWP document shown as its text)', () => {
    const { container } = tools('note', false);
    expect(container.querySelector('.tool-slot')).toBeNull();
    expect(order(container).slice(-2)).toEqual(['edit', 'ask']);
  });
});
