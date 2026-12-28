import { beforeEach, describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage } from '../lib/i18n/index.svelte';
import { connection, summary } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests } from '../lib/stores/topics.svelte';
import type { PoolSummary } from '../lib/gen/model';
import Overview from './Overview.svelte';

const nfd = 'Müller Ärzte'; // "Müller Ärzte" in NFD, as macOS-made folders carry it
const long = 'é'.repeat(127) + 'a'; // 255 bytes in UTF-8
const pool = (id: string, name: string, over: Partial<PoolSummary> = {}): PoolSummary => ({
  id, name, path: `/data/${name}`, status: 'member', open: true, members: 3, online: 2, state: 'idle',
  completion: 100, members_synced: 2, other_members: 2, ...over,
});

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  summary.value = { overall: 'ok', pools: 2, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] };
});

describe('Overview', () => {
  // G2 / final review M1: no stale green rows or problems while the daemon is down
  it('greys out pool rows and hides the problems while the daemon is down', async () => {
    fake.on('GET', '/v1/pools', [pool('p1', 'docs')]);
    summary.value = {
      overall: 'problem', pools: 1, syncing_pools: 0, conflicts: 2, conflict_files: 2, alarms_unacked: 0,
      problems: [{ kind: 'conflict', pool_id: 'p1', pool: 'docs', count: 2 }],
    };
    render(Overview);
    await settle();
    expect(screen.getByTestId('pool-row-docs')).toHaveTextContent('In sync');
    connection.state = 'down';
    await settle();
    const row = screen.getByTestId('pool-row-docs');
    expect(row).not.toHaveTextContent('In sync');
    expect(row).toHaveTextContent('Unknown');
    expect(row.querySelector('.dot')).toHaveClass('down');
    expect(screen.queryByTestId('problems')).toBeNull();
    expect(screen.getByTestId('stale')).toHaveTextContent('State unknown while the daemon is down');
    connection.state = 'up';
    await settle();
    expect(screen.getByTestId('pool-row-docs')).toHaveTextContent('In sync');
    expect(screen.getByTestId('problems')).toBeInTheDocument();
    expect(screen.queryByTestId('stale')).toBeNull();
  });

  it('lists pools with state and members', async () => {
    fake.on('GET', '/v1/pools', [pool('p1', 'docs'), pool('p2', 'music', { completion: 50 })]);
    render(Overview);
    await settle();
    expect(screen.getByTestId('overall')).toHaveTextContent('Everything in sync');
    expect(screen.getByTestId('pool-row-docs')).toHaveTextContent('In sync');
    expect(screen.getByTestId('pool-row-music')).toHaveTextContent('Syncing (50%)');
    expect(screen.getByTestId('pool-members-docs')).toHaveTextContent('3 members');
    expect(screen.getByTestId('pool-row-docs').querySelector('a')).toHaveAttribute('href', '#/pool/p1');
  });

  it('shows the empty text without pools', async () => {
    fake.on('GET', '/v1/pools', []);
    render(Overview);
    await settle();
    expect(screen.getByText(/No pools yet/)).toBeInTheDocument();
  });

  it('lists problems from the watch summary', async () => {
    fake.on('GET', '/v1/pools', [pool('p1', 'docs')]);
    summary.value = {
      overall: 'problem', pools: 1, syncing_pools: 0, conflicts: 2, conflict_files: 2, alarms_unacked: 0,
      problems: [{ kind: 'conflict', pool_id: 'p1', pool: 'docs', count: 2 }],
    };
    render(Overview);
    await settle();
    expect(screen.getByTestId('overall')).toHaveTextContent('Needs attention');
    expect(screen.getByTestId('problems')).toHaveTextContent('docs: 2 files were changed on two devices');
  });

  it('renders NFD umlauts and 255-byte names unchanged (Review Focus 5)', async () => {
    fake.on('GET', '/v1/pools', [pool('p1', nfd), pool('p2', long)]);
    render(Overview);
    await settle();
    const a = screen.getByTestId(`pool-row-${nfd}`);
    expect(a.textContent).toContain(nfd);
    expect(a.textContent).not.toContain(nfd.normalize('NFC'));
    expect(a.querySelector('a[title]')).toHaveAttribute('title', nfd);
    const b = screen.getByTestId(`pool-row-${long}`);
    expect(b.textContent).toContain(long);
    expect(new TextEncoder().encode(long).length).toBe(255);
  });
});
