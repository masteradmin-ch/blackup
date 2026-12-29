import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../../test/fakeIpc';
import type { WatchSummary } from '../../lib/gen/model';
import { setLanguage } from '../../lib/i18n/index.svelte';
import { setIpc } from '../../lib/ipc';
import { forgetWish } from '../../lib/pause';
import { connection, summary } from '../../lib/stores/connection.svelte';
import PauseButton from './PauseButton.svelte';

const sum = (over: Partial<WatchSummary> = {}): WatchSummary => ({
  overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [], ...over,
});
const paused = sum({ overall: 'paused', paused: true });
let fake: FakeIpc;
beforeEach(() => {
  forgetWish(); // a test may leave one without an answer
  fake = new FakeIpc();
  setIpc(fake);
  fake.on('POST', '/v1/pause', { paused: true }).on('POST', '/v1/resume', { paused: false });
  Object.assign(connection, { state: 'up', apiLevel: 5 });
  summary.value = sum();
});
const button = (name: string) => screen.getByRole('button', { name });
const entries = () => screen.getAllByRole('menuitem').map((e) => e.textContent);

describe('PauseButton', () => {
  it('offers three choices and says what a pause is good for', async () => {
    render(PauseButton);
    await fireEvent.click(button('Pause'));
    expect(entries()).toEqual(['For 1 hour', 'Until tomorrow morning', 'Until I resume']);
    expect(screen.getByRole('menu', { name: 'Pause' })).toHaveAccessibleDescription('Saves battery on the road. Changes are transferred afterwards.');
    await fireEvent.click(screen.getByRole('menuitem', { name: 'Until I resume' }));
    await settle();
    expect(fake.calls).toEqual([{ method: 'POST', path: '/v1/pause', body: {} }]);
  });

  it('speaks German', async () => {
    setLanguage('de', '');
    render(PauseButton);
    await fireEvent.click(button('Pausieren'));
    expect(entries()).toEqual(['Für 1 Stunde', 'Bis morgen früh', 'Bis ich fortsetze']);
    summary.value = paused;
    await settle();
    expect(button('Fortsetzen')).toBeInTheDocument();
  });

  it('becomes "Resume" when the watch says so, not when the answer comes', async () => {
    render(PauseButton);
    await fireEvent.click(button('Pause'));
    await fireEvent.click(screen.getByRole('menuitem', { name: 'For 1 hour' }));
    await settle();
    expect(button('Pause')).toBeInTheDocument();
    summary.value = paused;
    await settle();
    await fireEvent.click(button('Resume'));
    await settle();
    expect(fake.count('POST', '/v1/resume')).toBe(1);
    summary.value = sum({ overall: 'syncing', pause_change: 'starting' });
    await settle();
    expect(button('Pause')).toBeInTheDocument(); // pausing again is possible
  });

  it('is not there without a running blackup that can pause', async () => {
    connection.apiLevel = 4;
    render(PauseButton);
    expect(screen.queryByRole('button')).toBeNull();
    connection.apiLevel = 5;
    await settle();
    expect(button('Pause')).toBeInTheDocument();
    connection.state = 'down';
    await settle();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('says why it did not work, until the next try', async () => {
    summary.value = paused;
    fake.fail('POST', '/v1/resume', { kind: 'internal', message: 'disk full', code: null });
    render(PauseButton);
    await fireEvent.click(button('Resume'));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('Syncing could not be resumed: disk full');
    fake.on('POST', '/v1/resume', { paused: false });
    await fireEvent.click(button('Resume'));
    await settle();
    expect(screen.queryByRole('alert')).toBeNull();
    summary.value = sum();
    await settle();
    fake.fail('POST', '/v1/pause', { kind: 'internal', message: 'disk full', code: null });
    await fireEvent.click(button('Pause'));
    await fireEvent.click(screen.getByRole('menuitem', { name: 'For 1 hour' }));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('Syncing could not be paused: disk full');
    summary.value = paused; // from elsewhere: the message is over
    await settle();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('a double click asks once, and the focus stays while it waits', async () => {
    summary.value = paused;
    let answer!: (v: unknown) => void;
    fake.on('POST', '/v1/resume', () => new Promise((r) => { answer = r; }));
    render(PauseButton);
    button('Resume').focus();
    await fireEvent.click(button('Resume'));
    await fireEvent.click(button('Resume'));
    expect(fake.count('POST', '/v1/resume')).toBe(1);
    expect(button('Resume')).toHaveAttribute('aria-busy', 'true');
    expect(button('Resume')).toHaveFocus();
    answer({ paused: false });
    await settle();
    expect(button('Resume')).toHaveAttribute('aria-busy', 'false');
  });

  it('can be asked again when the pause has come and gone while the answer is still out', async () => {
    fake.on('POST', '/v1/pause', () => new Promise(() => {}));
    render(PauseButton);
    await fireEvent.click(button('Pause'));
    await fireEvent.click(screen.getByRole('menuitem', { name: 'For 1 hour' }));
    expect(button('Pause')).toHaveAttribute('aria-disabled', 'true');
    summary.value = paused;
    await settle();
    summary.value = sum(); // resumed on the command line
    await settle();
    expect(button('Pause')).not.toHaveAttribute('aria-disabled', 'true');
  });

  it('can be resumed while the pause is still settling, and only the last request counts', async () => {
    let fail!: (e: unknown) => void;
    let answer!: (v: unknown) => void;
    fake.on('POST', '/v1/pause', () => new Promise((_, r) => { fail = r; }));
    fake.on('POST', '/v1/resume', () => new Promise((r) => { answer = r; }));
    render(PauseButton);
    await fireEvent.click(button('Pause'));
    await fireEvent.click(screen.getByRole('menuitem', { name: 'For 1 hour' }));
    expect(button('Pause')).toHaveAttribute('aria-disabled', 'true');
    summary.value = { ...paused, pause_change: 'stopping' };
    await settle();
    expect(button('Resume')).toHaveAttribute('aria-disabled', 'false');
    await fireEvent.click(button('Resume'));
    expect(fake.calls.map((c) => c.path)).toEqual(['/v1/pause', '/v1/resume']);
    fail({ kind: 'internal', message: 'too late', code: null });
    await settle();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(button('Resume')).toHaveAttribute('aria-busy', 'true');
    answer({ paused: false });
    await settle();
    expect(button('Resume')).toHaveAttribute('aria-busy', 'false');
  });

  it('the focus goes to the button that takes its place, also from the open menu', async () => {
    render(PauseButton);
    await fireEvent.click(button('Pause'));
    expect(screen.getByRole('menuitem', { name: 'For 1 hour' })).toHaveFocus();
    summary.value = paused; // on the command line
    await settle();
    expect(screen.queryByRole('menu')).toBeNull();
    expect(button('Resume')).toHaveFocus();
    summary.value = sum(); // and the time was up
    await settle();
    expect(button('Pause')).toHaveFocus();
    button('Pause').blur();
    summary.value = paused;
    await settle();
    expect(document.body).toHaveFocus(); // never taken from elsewhere
  });
});
