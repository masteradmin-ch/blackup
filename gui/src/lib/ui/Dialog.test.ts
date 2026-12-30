import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { text } from '../../test/snippet';
import { connection } from '../stores/connection.svelte';
import ConfirmDialog from './ConfirmDialog.svelte';

// jsdom does not move the focus on Tab, so what is proven is: where the
// browser would leave the dialog, the key is taken and the focus wraps.
describe('focus of a dialog', () => {
  let opener: HTMLButtonElement;
  let main: HTMLElement;
  beforeEach(() => {
    connection.state = 'up';
    connection.apiLevel = 5;
    main = document.createElement('main');
    main.tabIndex = -1;
    opener = document.createElement('button');
    main.append(opener);
    document.body.append(main);
    opener.focus();
  });
  afterEach(() => main.remove());

  const oncancel = vi.fn();
  const props = (open: boolean, more = {}) => ({ open, title: 'Leave?', confirmLabel: 'Leave', onconfirm: vi.fn(), oncancel, children: text('body'), ...more });
  const show = async (more = {}) => {
    const r = render(ConfirmDialog, { props: props(false) });
    await r.rerender(props(true, more));
    return { ...r, cancel: screen.getByTestId('confirm-cancel'), ok: screen.getByTestId('confirm-ok') };
  };
  /** false: the browser would not move the focus itself any more. */
  const tab = (from: Element, shiftKey = false) => fireEvent.keyDown(from, { key: 'Tab', shiftKey });

  it('careful: "Cancel" has it at first; while busy both are off but keep it, and neither answers', async () => {
    const onconfirm = vi.fn();
    oncancel.mockClear();
    const { rerender, cancel, ok } = await show({ careful: true, onconfirm });
    expect(cancel).toHaveFocus();
    ok.focus();
    await rerender(props(true, { careful: true, busy: true, onconfirm }));
    expect(ok).toHaveFocus();
    for (const b of [cancel, ok]) {
      expect(b).toHaveAttribute('aria-disabled', 'true');
      await fireEvent.click(b);
    }
    expect([onconfirm.mock.calls.length, oncancel.mock.calls.length]).toEqual([0, 0]);
  });

  it('takes Shift+Tab as WebKitGTK names it', async () => {
    const { cancel, ok } = await show();
    cancel.focus();
    expect(await fireEvent.keyDown(cancel, { key: 'Unidentified', code: 'Tab', shiftKey: true })).toBe(false);
    expect(ok).toHaveFocus();
  });

  it('wraps Tab and Shift+Tab', async () => {
    const { cancel, ok } = await show();
    ok.focus();
    expect(await tab(ok)).toBe(false);
    expect(cancel).toHaveFocus();
    expect(await tab(cancel, true)).toBe(false);
    expect(ok).toHaveFocus();
    expect(await tab(ok, true)).toBe(true); // in between the browser does it
    screen.getByRole('dialog').focus();
    expect(await tab(screen.getByRole('dialog'), true)).toBe(false);
    expect(ok).toHaveFocus();
  });

  it('takes the focus back when it got out, or its button went off', async () => {
    const { cancel, rerender } = await show();
    opener.focus();
    await tab(opener);
    expect(cancel).toHaveFocus();
    await rerender(props(true, { busy: true }));
    (document.activeElement as HTMLElement).blur();
    await tab(document.body, true);
    expect(cancel).toHaveFocus(); // the only one that can be pressed
  });

  it('closes on Escape wherever the focus is, and only while it is open', async () => {
    oncancel.mockClear();
    const { rerender } = await show();
    (document.activeElement as HTMLElement).blur();
    await fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(oncancel).toHaveBeenCalledTimes(1);
    await rerender(props(false));
    await fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(oncancel).toHaveBeenCalledTimes(1);
  });

  it('gives the focus back to the button that opened it', async () => {
    const { rerender } = await show();
    expect(screen.getByRole('dialog')).toHaveFocus();
    await rerender(props(false));
    expect(opener).toHaveFocus();
  });

  it('goes to the page when that button is gone or off', async () => {
    const { rerender } = await show();
    opener.disabled = true;
    await rerender(props(false));
    await waitFor(() => expect(main).toHaveFocus());
  });

  it('does not take the focus from where the page has put it', async () => {
    const { rerender } = await show();
    opener.remove();
    const title = document.createElement('h2');
    title.tabIndex = -1;
    main.append(title);
    await rerender(props(false));
    title.focus();
    await new Promise((r) => setTimeout(r, 20));
    expect(title).toHaveFocus();
  });
});
