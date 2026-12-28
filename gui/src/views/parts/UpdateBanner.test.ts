import { beforeEach, describe, expect, it } from 'vitest';
import { vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../../test/fakeIpc';
import { setIpc } from '../../lib/ipc';
import { setLanguage } from '../../lib/i18n/index.svelte';
import { connection } from '../../lib/stores/connection.svelte';
import { _resetUpdateForTests, watchUpdates } from '../../lib/stores/update.svelte';
import type { UpdateView } from '../../lib/gen/model';
import DaemonBanner from './DaemonBanner.svelte';
import UpdateBanner from './UpdateBanner.svelte';

const available: UpdateView = { enabled: true, current: 'v1.0.0', latest: 'v2.0.0', available: true, checked_at: '2026-12-28T10:00:00Z' };

let fake: FakeIpc;
beforeEach(async () => {
  setLanguage('en', '');
  _resetUpdateForTests();
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 4;
  await watchUpdates();
});

describe('UpdateBanner', () => {
  it('shows nothing without a newer version', () => {
    const { rerender } = render(UpdateBanner, { info: null });
    expect(screen.queryByRole('status')).toBeNull();
    void rerender({ info: { ...available, available: false } });
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('names who updates a managed installation instead of a button', () => {
    render(UpdateBanner, { info: { ...available, managed: 'scripts/hub/setup.sh' } });
    expect(screen.getByTestId('update-available')).toHaveTextContent('This installation is updated with scripts/hub/setup.sh.');
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('runs once, shows each step and offers the new window at the end, never by itself', async () => {
    render(UpdateBanner, { info: available });
    const button = screen.getByTestId('update-now');
    await fireEvent.click(button);
    await fireEvent.click(button);
    expect(fake.updateRuns).toBe(1);
    for (const [step, text] of [['download', 'Downloading…'], ['wait', 'Waiting for the new version to answer…'], ['a-new-step', 'Looking for the latest version…']]) {
      fake.update(step!);
      await settle();
      expect(screen.getByTestId('update-running')).toHaveTextContent(text!);
    }
    fake.update('done', '', { from: 'v1.0.0', to: 'v2.0.0', daemon: 'restarted' });
    await settle();
    expect(screen.getByTestId('update-done')).toHaveTextContent('blackup v2.0.0 is installed');
    expect(screen.queryByTestId('update-available')).toBeNull();
    expect(fake.windowRestarts).toBe(0);
    await fireEvent.click(screen.getByTestId('restart-window'));
    expect(fake.windowRestarts).toBe(1);
  });

  it('shows why it failed, that the old version is back, and lets try again', async () => {
    render(UpdateBanner, { info: available });
    await fireEvent.click(screen.getByTestId('update-now'));
    fake.update('failed', 'v2.0.0 does not run: <b>why</b>', { from: 'v1.0.0', to: 'v2.0.0', daemon: 'rolled_back' });
    await settle();
    const failed = screen.getByTestId('update-failed');
    expect(failed).toHaveTextContent('Version v1.0.0 is back and running.');
    expect(failed).toHaveTextContent('<b>why</b>');
    expect(screen.getByTestId('update-now')).toHaveTextContent('Try again');
  });

  it('shows a failed start', async () => {
    fake.updateError = { kind: 'internal', message: 'no program', code: null };
    render(UpdateBanner, { info: available });
    await fireEvent.click(screen.getByTestId('update-now'));
    await settle();
    expect(screen.getByTestId('update-failed')).toHaveTextContent('no program');
    expect(screen.getByTestId('update-failed')).not.toHaveTextContent('is back');
  });

  it('finds the restarted daemon again at once and shows no error until then', async () => {
    vi.useFakeTimers();
    try {
      render(DaemonBanner);
      const watch = vi.spyOn(fake, 'watch');
      connection.state = 'down';
      fake.update('done', '', { to: 'v2.0.0', daemon: 'restarted' });
      expect(watch).toHaveBeenCalledTimes(1);
      connection.state = 'down';
      await vi.advanceTimersByTimeAsync(14_000);
      expect(screen.queryByTestId('daemon-down')).toBeNull();
      await vi.advanceTimersByTimeAsync(2_000); // it really is gone
      expect(screen.getByTestId('daemon-down')).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it('later news replace an old result', async () => {
    const { rerender } = render(UpdateBanner, { info: available });
    fake.update('done', '', { to: 'v2.0.0', daemon: 'restarted' });
    await rerender({ info: { ...available, current: 'v2.0.0', latest: 'v3.0.0' } });
    expect(screen.queryByTestId('update-done')).toBeNull();
    expect(screen.getByTestId('update-now')).toHaveTextContent('Update now');
    fake.update('failed', 'x');
    await settle();
    expect(screen.getByTestId('update-failed')).toBeTruthy();
    await rerender({ info: { ...available, current: 'v3.0.0', latest: 'v3.0.0', available: false } }); // done another way
    expect(screen.queryByTestId('update-failed')).toBeNull();
  });

  it('says so when the files are new but the daemon is not', async () => {
    render(UpdateBanner, { info: available });
    fake.update('done', '', { from: 'v2.0.0', to: 'v2.0.0' });
    await settle();
    expect(screen.getByTestId('update-old-daemon')).toHaveTextContent('still runs v1.0.0');
  });

  it('another running update is no failure', async () => {
    render(UpdateBanner, { info: available });
    fake.update('failed', 'another update is already running', { code: 'running' });
    await settle();
    expect(screen.queryByTestId('update-failed')).toBeNull();
    expect(screen.getByTestId('update-other')).toBeTruthy();
    expect(screen.getByTestId('update-now')).toHaveTextContent('Update now');
  });

  it('the restart of the daemon is no connection error, a daemon that stays away is', async () => {
    render(DaemonBanner);
    fake.update('restart');
    connection.state = 'down';
    connection.reason = 'closed';
    await settle();
    expect(screen.queryByTestId('daemon-down')).toBeNull();
    fake.update('failed', 'x');
    await settle();
    expect(screen.getByTestId('daemon-down')).toBeTruthy();
  });
});
