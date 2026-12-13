// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NoteZoom, PdfZoom } from './PdfZoom.tsx';

afterEach(cleanup);

describe('PdfZoom', () => {
  it('shows the fitted scale and steps from it', () => {
    const onZoom = vi.fn();
    render(<PdfZoom zoom={null} fit={0.62} onZoom={onZoom} />);
    expect(screen.getByRole('button', { name: '배율 62% (폭 맞춤)' }).textContent).toBe('62%');
    fireEvent.click(screen.getByRole('button', { name: '확대' }));
    fireEvent.click(screen.getByRole('button', { name: '축소' }));
    expect(onZoom.mock.calls).toEqual([[0.75], [0.5]]);
  });

  it('lists the fit and the steps, the one shown checked, and picks one', () => {
    const onZoom = vi.fn();
    render(<PdfZoom zoom={2} fit={0.62} onZoom={onZoom} />);
    fireEvent.click(screen.getByRole('button', { name: '배율 200%' }));
    const items = screen.getAllByRole('menuitemradio');
    expect(items.map((item) => item.textContent)).toEqual([
      '폭 맞춤',
      '50%',
      '75%',
      '100%',
      '125%',
      '150%',
      '200%',
      '250%',
      '300%',
    ]);
    expect(items.filter((item) => item.getAttribute('aria-checked') === 'true').map((i) => i.textContent)).toEqual([
      '200%',
    ]);
    fireEvent.click(screen.getByRole('menuitemradio', { name: '폭 맞춤' }));
    expect(onZoom).toHaveBeenCalledWith(null);
  });

  it('cannot zoom out of a page already narrower than the least step, nor in past the largest', () => {
    const { rerender } = render(<PdfZoom zoom={null} fit={0.36} onZoom={() => {}} />);
    expect(screen.getByRole('button', { name: '축소' })).toHaveProperty('disabled', true);
    expect(screen.getByRole('button', { name: '확대' })).toHaveProperty('disabled', false);
    rerender(<PdfZoom zoom={3} fit={0.36} onZoom={() => {}} />);
    expect(screen.getByRole('button', { name: '확대' })).toHaveProperty('disabled', true);
  });
});

describe('NoteZoom', () => {
  it('shows the text size and steps it, or picks one from the list', () => {
    const onScale = vi.fn();
    render(<NoteZoom scale={1} onScale={onScale} />);
    expect(screen.getByRole('button', { name: '글자 크기 100%' }).textContent).toBe('100%');
    fireEvent.click(screen.getByRole('button', { name: '글자 크게' }));
    fireEvent.click(screen.getByRole('button', { name: '글자 작게' }));
    fireEvent.click(screen.getByRole('button', { name: '글자 크기 100%' }));
    expect(screen.getAllByRole('menuitemradio').map((item) => item.textContent)).toEqual([
      '80%',
      '90%',
      '100%',
      '110%',
      '125%',
      '150%',
      '175%',
      '200%',
    ]);
    fireEvent.click(screen.getByRole('menuitemradio', { name: '150%' }));
    expect(onScale.mock.calls).toEqual([[1.1], [0.9], [1.5]]);
  });

  it('cannot go past the smallest or the largest size', () => {
    const { rerender } = render(<NoteZoom scale={0.8} onScale={() => {}} />);
    expect(screen.getByRole('button', { name: '글자 작게' })).toHaveProperty('disabled', true);
    rerender(<NoteZoom scale={2} onScale={() => {}} />);
    expect(screen.getByRole('button', { name: '글자 크게' })).toHaveProperty('disabled', true);
    expect(screen.getByRole('button', { name: '글자 작게' })).toHaveProperty('disabled', false);
  });
});
