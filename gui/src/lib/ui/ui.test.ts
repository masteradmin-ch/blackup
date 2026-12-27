import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { text } from '../../test/snippet';
import Button from './Button.svelte';
import Field from './Field.svelte';
import Banner from './Banner.svelte';
import StatusDot from './StatusDot.svelte';
import List from './List.svelte';
import Dialog from './Dialog.svelte';
import ConfirmDialog from './ConfirmDialog.svelte';
import { connection } from '../stores/connection.svelte';

beforeEach(() => {
  connection.state = 'up';
  connection.apiLevel = 2;
});

describe('ui', () => {
  it('Button fires and is disabled while busy', async () => {
    const onclick = vi.fn();
    const { rerender } = render(Button, { props: { onclick, testid: 'b', children: text('Go') } });
    await fireEvent.click(screen.getByTestId('b'));
    expect(onclick).toHaveBeenCalledTimes(1);
    await rerender({ onclick, testid: 'b', busy: true, children: text('Go') });
    expect(screen.getByTestId('b')).toBeDisabled();
    expect(screen.getByTestId('b')).toHaveAttribute('aria-busy', 'true');
  });

  it('Field links label, shows the error as alert and marks the input invalid', () => {
    render(Field, { props: { id: 'name', label: 'Name', value: 'x', error: 'Required', testid: 'f' } });
    const input = screen.getByLabelText('Name');
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent('Required');
  });

  it('Field shows the hint without an error', () => {
    render(Field, { props: { id: 'p', label: 'Path', hint: 'optional' } });
    expect(screen.getByText('optional')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('Banner renders title and body', () => {
    render(Banner, { props: { kind: 'error', title: 'Down', testid: 'bn', children: text('details') } });
    expect(screen.getByTestId('bn')).toHaveTextContent('Down');
    expect(screen.getByTestId('bn')).toHaveTextContent('details');
    expect(screen.getByTestId('bn')).toHaveAttribute('role', 'alert');
  });

  it('StatusDot carries an accessible label', () => {
    render(StatusDot, { props: { state: 'problem', label: 'Needs attention' } });
    expect(screen.getByLabelText('Needs attention')).toHaveClass('problem');
  });

  it('List shows the empty text', () => {
    render(List, { props: { items: [], empty: 'Nothing', row: text('never') } });
    expect(screen.getByText('Nothing')).toBeInTheDocument();
  });

  it('Dialog closes on Escape', async () => {
    const onclose = vi.fn();
    render(Dialog, { props: { open: true, title: 'Sure?', onclose, children: text('body') } });
    await fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(onclose).toHaveBeenCalled();
  });

  it('ConfirmDialog confirms, cancels and cancels on Escape', async () => {
    const onconfirm = vi.fn();
    const oncancel = vi.fn();
    render(ConfirmDialog, {
      props: { open: true, title: 'Leave pool?', confirmLabel: 'Leave', danger: true, onconfirm, oncancel, children: text('body') },
    });
    await fireEvent.click(screen.getByRole('button', { name: 'Leave' }));
    expect(onconfirm).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: 'Leave' })).toHaveClass('danger');
    await fireEvent.click(screen.getByTestId('confirm-cancel'));
    await fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(oncancel).toHaveBeenCalledTimes(2);
  });

  it('ConfirmDialog cannot confirm while the daemon is down', async () => {
    const onconfirm = vi.fn();
    connection.state = 'down';
    try {
      render(ConfirmDialog, {
        props: { open: true, title: 'Leave pool?', confirmLabel: 'Leave', onconfirm, oncancel: vi.fn(), children: text('body') },
      });
      expect(screen.getByTestId('confirm-ok')).toBeDisabled();
      await fireEvent.click(screen.getByTestId('confirm-ok'));
      expect(onconfirm).not.toHaveBeenCalled();
      expect(screen.getByTestId('confirm-cancel')).not.toBeDisabled();
    } finally {
      connection.state = 'up';
    }
  });

  it('ConfirmDialog renders nothing while closed', () => {
    render(ConfirmDialog, {
      props: { open: false, title: 'x', confirmLabel: 'OK', onconfirm: vi.fn(), oncancel: vi.fn(), children: text('body') },
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('Dialog takes focus on open and uses unique title ids', () => {
    render(Dialog, { props: { open: true, title: 'A', onclose: vi.fn(), children: text('x') } });
    render(Dialog, { props: { open: true, title: 'B', onclose: vi.fn(), children: text('y') } });
    const dialogs = screen.getAllByRole('dialog');
    expect(dialogs[1]).toHaveFocus();
    expect(dialogs[0]?.getAttribute('aria-labelledby')).not.toBe(dialogs[1]?.getAttribute('aria-labelledby'));
  });
});
