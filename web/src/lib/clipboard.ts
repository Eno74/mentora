/**
 * Puts text on the clipboard. The Clipboard API exists only on a secure origin (https or localhost); a study server
 * opened over plain http on the LAN falls back to copying a hidden text box. Rejects when neither copies.
 */
export async function copyText(text: string): Promise<void> {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const box = document.createElement('textarea');
  box.value = text;
  box.setAttribute('readonly', '');
  box.style.position = 'fixed';
  box.style.opacity = '0';
  document.body.append(box);
  const focused = document.activeElement;
  box.select();
  try {
    if (!document.execCommand('copy')) throw new Error('copy refused');
  } finally {
    box.remove();
    if (focused instanceof HTMLElement) focused.focus();
  }
}
