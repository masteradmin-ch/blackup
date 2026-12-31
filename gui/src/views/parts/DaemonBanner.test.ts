import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../../test/fakeIpc';
import { DOWN_REASONS, setIpc, type DownReason } from '../../lib/ipc';
import { setLanguage, t } from '../../lib/i18n/index.svelte';
import { en } from '../../lib/i18n/en';
import { de } from '../../lib/i18n/de';
import { connection } from '../../lib/stores/connection.svelte';
import DaemonBanner from './DaemonBanner.svelte';

let fake: FakeIpc;
beforeEach(() => {
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  connection.reason = '';
  connection.daemonVersion = '';
});

describe('DaemonBanner', () => {
  it('shows nothing when connected and new enough', () => {
    render(DaemonBanner);
    expect(screen.queryByTestId('daemon-down')).toBeNull();
    expect(screen.queryByTestId('daemon-too-old')).toBeNull();
  });

  it('shows connecting before the first event', () => {
    connection.state = 'connecting';
    render(DaemonBanner);
    expect(screen.getByTestId('daemon-connecting')).toBeInTheDocument();
  });

  it('shows down with reason and starts the daemon', async () => {
    connection.state = 'down';
    connection.reason = 'unreachable';
    render(DaemonBanner);
    await settle();
    expect(screen.getByTestId('daemon-down')).toHaveTextContent(`Reason: ${t('banner.down.reason.unreachable')}`);
    expect(screen.getByLabelText('Program')).toHaveValue('/home/u/.local/bin/blackup');
    await fireEvent.click(screen.getByTestId('start-daemon'));
    await settle();
    expect(fake.startCalls).toBe(1);
    expect(screen.getByTestId('daemon-down')).toHaveTextContent('blackup is being started. This can take a moment.');
  });

  // G5: the reason is a code translated in the UI, never English text from the shell
  it('translates every down reason', async () => {
    for (const code of DOWN_REASONS) {
      expect(Object.keys(en), code).toContain(`banner.down.reason.${code}`);
      expect(Object.keys(de), code).toContain(`banner.down.reason.${code}`);
    }
    setLanguage('de', '');
    connection.state = 'down';
    connection.reason = 'closed';
    render(DaemonBanner);
    await settle();
    expect(screen.getByTestId('daemon-down')).toHaveTextContent('Grund: blackup hat die Verbindung beendet.');
  });

  it('shows the generic error text for a code it does not know', async () => {
    connection.state = 'down';
    connection.reason = 'from_a_newer_shell' as DownReason;
    render(DaemonBanner);
    await settle();
    expect(screen.getByTestId('daemon-down')).toHaveTextContent(`Reason: ${t('banner.down.reason.error')}`);
    expect(screen.getByTestId('daemon-down')).not.toHaveTextContent('banner.down.reason');
  });

  it('shows the start error', async () => {
    connection.state = 'down';
    fake.startError = { kind: 'internal', message: 'blackup not found at /x', code: null };
    render(DaemonBanner);
    await fireEvent.click(screen.getByTestId('start-daemon'));
    await settle();
    expect(screen.getByTestId('daemon-down')).toHaveTextContent('blackup not found at /x');
  });

  it('saves a changed program path', async () => {
    connection.state = 'down';
    render(DaemonBanner);
    await settle();
    const input = screen.getByLabelText('Program');
    await fireEvent.input(input, { target: { value: '/opt/blackup' } });
    await fireEvent.click(screen.getByTestId('save-path'));
    await settle();
    expect(fake.settings.blackup_path).toBe('/opt/blackup');
  });

  it('reports a too old daemon with both versions', async () => {
    connection.apiLevel = 1;
    connection.daemonVersion = '0.3.0';
    render(DaemonBanner);
    await settle();
    expect(screen.getByTestId('daemon-too-old')).toHaveTextContent(
      'blackup 0.3.0 is too old for this window 0.4.0-test. Please update it.',
    );
    expect(screen.getByRole('link', { name: 'Go to Updates' })).toHaveAttribute('href', '#/updates');
  });

  it('shows an error when saving the program path fails', async () => {
    connection.state = 'down';
    render(DaemonBanner);
    await settle();
    fake.setSettings = async () => { throw { kind: 'internal', message: 'disk full', code: null }; };
    await fireEvent.click(screen.getByTestId('save-path'));
    await settle();
    expect(screen.getByTestId('daemon-down')).toHaveTextContent('disk full');
  });
});
