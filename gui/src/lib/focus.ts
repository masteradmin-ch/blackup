/** What had the focus is gone: the page takes it, so that Tab goes on from there. Not if the focus is somewhere else by now. */
export function focusPage(): void {
  const at = document.activeElement;
  if (!at || at === document.body) document.querySelector<HTMLElement>('main')?.focus({ preventScroll: true });
}

/** Tab or Shift+Tab. WebKitGTK has no name for Shift+Tab: its key is "Unidentified". */
export const isTab = (e: KeyboardEvent): boolean => e.key === 'Tab' || e.code === 'Tab';
