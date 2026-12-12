import { useRef, useState } from 'react';
import { useDismiss } from './popup.tsx';

export interface MenuItem {
  label: string;
  onSelect: () => void;
  /** Destroys something (지우기, 연결 해제). */
  danger?: boolean;
}

/** A ⋯ button that opens a short list of actions; a press outside or Escape closes it. */
export function Menu({ label, items }: { label: string; items: MenuItem[] }) {
  const [open, setOpen] = useState(false);
  const list = useRef<HTMLDivElement>(null);
  useDismiss(list, open, () => setOpen(false));

  return (
    <div className="menu">
      <button
        type="button"
        className="button button-quiet menu-button"
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        ⋯
      </button>
      {open && (
        <div className="menu-list" role="menu" ref={list}>
          {items.map((item) => (
            <button
              key={item.label}
              type="button"
              role="menuitem"
              className={item.danger ? 'button button-quiet menu-danger' : 'button button-quiet'}
              onClick={() => {
                setOpen(false);
                item.onSelect();
              }}
            >
              {item.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
