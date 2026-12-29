import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, RETRY_MS } from '../lib/stores/topics.svelte';
import Invite from './Invite.svelte';

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  fake.on('GET', '/v1/pools/p1', { id: 'p1', name: 'docs', member_list: [] });
  fake.on('GET', '/v1/pools/p1/invite', { code: 'BLK1-SECRETCODE' });
});
afterEach(() => vi.useRealTimers());

describe('Invite', () => {
  it('shows the code and copies it; the clipboard is cleared after 60 s', async () => {
    render(Invite, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByRole('heading')).toHaveTextContent('Invite to docs');
    expect(screen.getByTestId('invite-code')).toHaveValue('BLK1-SECRETCODE');
    vi.useFakeTimers();
    await fireEvent.click(screen.getByTestId('invite-copy'));
    await vi.advanceTimersByTimeAsync(0);
    expect(fake.clipboard).toBe('BLK1-SECRETCODE');
    expect(screen.getByTestId('invite-copied')).toHaveTextContent('cleared in 60 seconds');
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fake.clipboard).toBe('');
  });

  it('shows an error and no "copied" hint when the clipboard write is rejected', async () => {
    vi.spyOn(fake, 'writeClipboard').mockRejectedValue({ kind: 'internal', message: 'clipboard unavailable', code: null });
    render(Invite, { props: { ref: 'p1' } });
    await settle();
    await fireEvent.click(screen.getByTestId('invite-copy'));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('clipboard unavailable');
    expect(screen.queryByTestId('invite-copied')).toBeNull();
    expect(screen.getByTestId('invite-code')).toHaveValue('BLK1-SECRETCODE');
  });

  it('removes the "cleared in 60 seconds" hint once the clipboard was cleared', async () => {
    render(Invite, { props: { ref: 'p1' } });
    await settle();
    vi.useFakeTimers();
    await fireEvent.click(screen.getByTestId('invite-copy'));
    await vi.advanceTimersByTimeAsync(0);
    expect(screen.getByTestId('invite-copied')).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(screen.queryByTestId('invite-copied')).toBeNull();
  });

  it('shows a closed pool error from the daemon', async () => {
    fake.fail('GET', '/v1/pools/p1/invite', { kind: 'conflict', message: 'pool docs is closed', code: null });
    render(Invite, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('pool docs is closed');
  });

  it('leads back to the pool and shows the code as soon as it can be had', async () => {
    vi.useFakeTimers();
    fake.fail('GET', '/v1/pools/p1/invite', { kind: 'conflict', message: 'pool docs is closed', code: null });
    render(Invite, { props: { ref: 'p1' } });
    await vi.advanceTimersByTimeAsync(0);
    expect(screen.getByRole('link', { name: 'Back' })).toHaveAttribute('href', '#/pool/p1');
    fake.on('GET', '/v1/pools/p1/invite', { code: 'BLK1-SECRETCODE' });
    await vi.advanceTimersByTimeAsync(RETRY_MS);
    expect(screen.getByTestId('invite-code')).toHaveValue('BLK1-SECRETCODE');
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
