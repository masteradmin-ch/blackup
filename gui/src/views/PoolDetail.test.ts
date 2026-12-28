import { beforeEach, describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from '../lib/stores/topics.svelte';
import type { PoolDetail as Detail } from '../lib/gen/model';
import PoolDetail from './PoolDetail.svelte';

const ME = 'AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA';
const LAP = 'BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB';
const HUB = 'CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC';
const detail = (over: Partial<Detail> = {}): Detail => ({
  id: 'p1', name: 'docs', path: '/home/u/Müller', status: 'member', open: true, members: 3, online: 1,
  state: 'idle', completion: 100, members_synced: 1, other_members: 2, ignores: [], conflicts: 0, conflict_files: 0, keep_versions_s: 604800,
  member_list: [
    { device: ME, name: 'desktop', self: true, online: true, need_files: 0, need_bytes: 0, addresses: [] },
    { device: LAP, name: 'laptop', self: false, online: true, last_seen: '2026-10-10T08:00:00Z', completion: 100, need_files: 0, need_bytes: 0, addresses: [], last_synced: '2026-10-10T08:00:00Z' },
    { device: HUB, name: 'hub', self: false, online: false, completion: 87.5, need_files: 12, need_bytes: 3 * 1024 * 1024, addresses: [] },
  ],
  ...over,
});

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  fake.on('GET', '/v1/pools/p1/conflicts', { files: [] });
});

describe('PoolDetail', () => {
  it('shows members with their sync state', async () => {
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByTestId(`member-${ME}`)).toHaveTextContent('this device');
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Up to date');
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('online');
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('87.5%: 12 files (3 MiB) missing');
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('Never seen');
    expect(screen.getByTestId('pool-detail')).toHaveTextContent('/home/u/Müller');
  });

  it('lists conflict copies when there are any', async () => {
    fake.on('GET', '/v1/pools/p1', detail({ conflicts: 1 }));
    fake.on('GET', '/v1/pools/p1/conflicts', { files: ['a.sync-conflict-20261010-101010-BBBBBBB.txt'] });
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByText('a.sync-conflict-20261010-101010-BBBBBBB.txt')).toBeInTheDocument();
    expect(screen.getByText('Resolving needs blackup 0.5 or newer on this device.')).toBeInTheDocument();
  });

  it('offers resolve controls with an API level 3 daemon and reloads on the conflicts topic', async () => {
    connection.apiLevel = 3;
    const copy = 'a.sync-conflict-20261010-101010-BBBBBBB.txt';
    fake.on('GET', '/v1/pools/p1', detail({ conflicts: 1 }));
    fake.on('GET', '/v1/pools/p1/conflicts', {
      files: [copy],
      items: [{
        path: copy, current_path: 'a.txt', origin: 'laptop', regular: true,
        copy: { exists: true, size: 5, mtime: '2026-10-10T10:10:10Z' }, current: { exists: true, size: 6, mtime: '2026-10-10T10:00:00Z' },
      }],
    });
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByRole('checkbox', { name: copy })).toBeInTheDocument();
    fake.on('GET', '/v1/pools/p1/conflicts', { files: [], items: [] });
    await reloadTopics(['conflicts']);
    await settle();
    expect(screen.queryByRole('checkbox', { name: copy })).toBeNull();
    expect(screen.getByText('No conflict copies.')).toBeInTheDocument();
  });

  it('shows a not-found message for an unknown pool', async () => {
    fake.fail('GET', '/v1/pools/zz', { kind: 'not_found', message: 'no pool "zz"', code: null });
    fake.on('GET', '/v1/pools/zz/conflicts', { files: [] });
    render(PoolDetail, { props: { ref: 'zz' } });
    await settle();
    expect(screen.getByText('This pool does not exist on this device.')).toBeInTheDocument();
  });

  it('shows the folder error and the conflicts scan error', async () => {
    fake.on('GET', '/v1/pools/p1', detail({ error: 'folder path missing', conflicts_error: 'permission denied' }));
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByText('Folder error: folder path missing')).toBeInTheDocument();
    expect(screen.getByText('Conflict copies could not be counted: permission denied')).toBeInTheDocument();
  });

  it('disables the invite action while the daemon is down', async () => {
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    connection.state = 'down';
    await settle();
    expect(screen.getByTestId('invite-link')).toHaveAttribute('aria-disabled', 'true');
  });
});
