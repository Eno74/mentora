import { type ReactNode, useRef, useState } from 'react';
import { useDismiss } from './popup.tsx';

export interface MenuItem {
  label: string;
  onSelect: () => void;
  /** Destroys something (지우기, 연결 해제). */
  danger?: boolean;
  /** One of a choice: whether it is the one chosen. */
  checked?: boolean;
}

/**
 * A button (⋯ unless `trigger` is given) that opens a short list of actions; a press outside or Escape closes it.
 * `className` goes on the box, for where the list opens.
 */
export function Menu({
  label,
  items,
  trigger = '⋯',
  className,
}: {
  label: string;
  items: MenuItem[];
  trigger?: ReactNode;
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  const list = useRef<HTMLDivElement>(null);
  useDismiss(list, open, () => setOpen(false));

  return (
    <div className={className ? `menu ${className}` : 'menu'}>
      <button
        type="button"
        className="button button-quiet menu-button"
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {trigger}
      </button>
      {open && (
        <div className="menu-list" role="menu" ref={list}>
          {items.map((item) => {
            const className = item.danger ? 'button button-quiet menu-danger' : 'button button-quiet';
            const onClick = () => {
              setOpen(false);
              item.onSelect();
            };
            return item.checked === undefined ? (
              <button key={item.label} type="button" role="menuitem" className={className} onClick={onClick}>
                {item.label}
              </button>
            ) : (
              <button
                key={item.label}
                type="button"
                role="menuitemradio"
                aria-checked={item.checked}
                className={className}
                onClick={onClick}
              >
                {item.label}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
