// A box for several lines that grows with what is written in it, instead of a handle to drag.
import { type TextareaHTMLAttributes, useEffect, useLayoutEffect, useRef } from 'react';

/**
 * Sets a textarea's height to what it holds: never below its rows (`height: auto` is their height), and as tall as its
 * text otherwise. The stylesheet's max-height (`.auto-height`, 60% of the window) stops it there, and past that it
 * scrolls inside itself.
 */
export function fitHeight(box: HTMLTextAreaElement): void {
  box.style.height = 'auto';
  // scrollHeight leaves out the border; the height of a border box takes it in.
  box.style.height = `${Math.ceil(box.scrollHeight + box.offsetHeight - box.clientHeight)}px`;
}

/**
 * A textarea at least `rows` lines high that grows with its text up to 60% of the window, without a resize handle.
 * It is measured again whenever its value changes (typing, pasting, each step of a Korean syllable being composed),
 * and when its width changes (the window, a panel beside it), which changes where its lines break.
 */
export function AutoTextarea({
  value,
  className,
  ...props
}: Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, 'value'> & { value: string }) {
  const box = useRef<HTMLTextAreaElement>(null);

  // biome-ignore lint/correctness/useExhaustiveDependencies: measured again whenever the text changes
  useLayoutEffect(() => {
    if (box.current) fitHeight(box.current);
  }, [value]);

  useEffect(() => {
    const target = box.current;
    if (!target) return;
    let width = target.clientWidth;
    const refit = () => {
      if (target.clientWidth === width) return;
      width = target.clientWidth;
      fitHeight(target);
    };
    // A taller or shorter window changes the most it may take, which the stylesheet applies by itself.
    window.addEventListener('resize', refit);
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(refit);
    observer?.observe(target);
    return () => {
      window.removeEventListener('resize', refit);
      observer?.disconnect();
    };
  }, []);

  return (
    <textarea ref={box} className={className ? `${className} auto-height` : 'auto-height'} value={value} {...props} />
  );
}
