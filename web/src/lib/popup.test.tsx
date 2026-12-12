// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useLayoutEffect, useState } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { Menu } from './Menu.tsx';
import { DISCARD_QUESTION, Dialog } from './popup.tsx';

beforeAll(() => {
  // jsdom draws no modal dialogs; showing one only opens it.
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    this.open = true;
  };
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** A page with a button that opens a dialog. `hide`: the button is hidden while the dialog is open. */
function Page({ dirty = false, menu = false, hide = false }: { dirty?: boolean; menu?: boolean; hide?: boolean }) {
  const [open, setOpen] = useState(false);
  // A browser takes the focus from a button that gets hidden; jsdom does not.
  useLayoutEffect(() => {
    if (hide && open && document.activeElement instanceof HTMLElement) document.activeElement.blur();
  }, [hide, open]);
  return (
    <>
      <button type="button" hidden={hide && open} onClick={() => setOpen(true)}>
        열기
      </button>
      {open && (
        <Dialog title="창" className="test-dialog" dirty={dirty} onClose={() => setOpen(false)}>
          <input aria-label="이름" />
          {menu && <Menu label="안쪽 메뉴" items={[{ label: '하나', onSelect: () => {} }]} />}
        </Dialog>
      )}
    </>
  );
}

/** Opens the page's dialog from its button, which has the focus, and lays the dialog's box at 100–300. */
function openDialog(props: { dirty?: boolean; menu?: boolean; hide?: boolean } = {}) {
  render(<Page {...props} />);
  const opener = screen.getByRole('button', { name: '열기' });
  opener.focus();
  fireEvent.click(opener);
  const dialog = document.querySelector('dialog') as HTMLDialogElement;
  vi.spyOn(dialog, 'getBoundingClientRect').mockReturnValue({
    left: 100,
    top: 100,
    right: 300,
    bottom: 300,
    width: 200,
    height: 200,
    x: 100,
    y: 100,
    toJSON: () => ({}),
  });
  screen.getByLabelText('이름').focus();
  return { opener, dialog };
}

const backdrop = { clientX: 20, clientY: 20 };
const inBox = { clientX: 150, clientY: 150 };

/** A press on the dialog's backdrop: a modal dialog takes it itself, outside its box. */
function pressBackdrop(dialog: HTMLDialogElement) {
  fireEvent.pointerDown(dialog, backdrop);
  fireEvent.click(dialog, backdrop);
}

const isOpen = () => document.querySelector('dialog') !== null;

describe('Dialog', () => {
  it('has a × named 닫기 that closes it and gives the focus back to the button that opened it', () => {
    const { opener } = openDialog();
    const close = screen.getByRole('button', { name: '닫기' });
    close.focus();
    fireEvent.click(close);
    expect(isOpen()).toBe(false);
    expect(document.activeElement).toBe(opener);
  });

  it('gives the focus back to its button also when the button was hidden while it was open', () => {
    const { opener } = openDialog({ hide: true });
    fireEvent.keyDown(screen.getByLabelText('이름'), { key: 'Escape' });
    expect(isOpen()).toBe(false);
    expect(document.activeElement).toBe(opener);
  });

  it('closes on a press on the backdrop', () => {
    const { dialog } = openDialog();
    pressBackdrop(dialog);
    expect(isOpen()).toBe(false);
  });

  it('stays open for a press inside it, also on its own padding', () => {
    const { dialog } = openDialog();
    fireEvent.pointerDown(screen.getByLabelText('이름'), inBox);
    fireEvent.click(screen.getByLabelText('이름'), inBox);
    fireEvent.pointerDown(dialog, inBox);
    fireEvent.click(dialog, inBox);
    expect(isOpen()).toBe(true);
  });

  it('closes on Esc and gives the focus back to the button that opened it', () => {
    const { opener } = openDialog();
    fireEvent.keyDown(screen.getByLabelText('이름'), { key: 'Escape' });
    expect(isOpen()).toBe(false);
    expect(document.activeElement).toBe(opener);
  });

  it('stays open when a drag starts inside and is let go on the backdrop', () => {
    const { dialog } = openDialog();
    // The browser sends the click to the element both ends share: the dialog, at the point let go.
    fireEvent.pointerDown(screen.getByLabelText('이름'), inBox);
    fireEvent.click(dialog, backdrop);
    expect(isOpen()).toBe(true);
    // The next press on the backdrop closes it.
    pressBackdrop(dialog);
    expect(isOpen()).toBe(false);
  });

  it('with something typed in, asks before a press outside or Esc closes it', () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    const { dialog } = openDialog({ dirty: true });
    pressBackdrop(dialog);
    fireEvent.keyDown(screen.getByLabelText('이름'), { key: 'Escape' });
    expect(confirm).toHaveBeenCalledTimes(2);
    expect(confirm).toHaveBeenCalledWith(DISCARD_QUESTION);
    expect(isOpen()).toBe(true);

    confirm.mockReturnValue(true);
    pressBackdrop(dialog);
    expect(isOpen()).toBe(false);
  });

  it('with something typed in, closes from the × without asking', () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    openDialog({ dirty: true });
    fireEvent.click(screen.getByRole('button', { name: '닫기' }));
    expect(confirm).not.toHaveBeenCalled();
    expect(isOpen()).toBe(false);
  });

  it('closes only the menu open inside it on Esc', () => {
    openDialog({ menu: true });
    const button = screen.getByRole('button', { name: '안쪽 메뉴' });
    button.focus();
    fireEvent.click(button);
    fireEvent.keyDown(screen.getByRole('menuitem', { name: '하나' }), { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(isOpen()).toBe(true);
    expect(document.activeElement).toBe(button);
  });
});

describe('Menu', () => {
  function openMenu() {
    render(
      <>
        <p>바깥</p>
        <Menu label="자료 메뉴" items={[{ label: '삭제', onSelect: () => {}, danger: true }]} />
      </>,
    );
    const button = screen.getByRole('button', { name: '자료 메뉴' });
    button.focus();
    fireEvent.click(button);
    return button;
  }

  it('closes on a press outside it', () => {
    openMenu();
    fireEvent.pointerDown(screen.getByText('바깥'));
    fireEvent.click(screen.getByText('바깥'));
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('closes on Esc and gives the focus back to its ⋯ button', () => {
    const button = openMenu();
    const item = screen.getByRole('menuitem', { name: '삭제' });
    item.focus();
    fireEvent.keyDown(item, { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it('stays open when a drag starts on it and is let go outside', () => {
    openMenu();
    fireEvent.pointerDown(screen.getByRole('menuitem', { name: '삭제' }));
    fireEvent.click(document.body);
    expect(screen.getByRole('menu')).toBeTruthy();
  });
});
