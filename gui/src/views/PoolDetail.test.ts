import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage } from '../lib/i18n/index.svelte';
import { connection, summary } from '../lib/stores/connection.svelte';
import { _resetNeedsForTests } from '../lib/needs.svelte';
import { _resetTopicsForTests, reloadTopics, RETRY_MS } from '../lib/stores/topics.svelte';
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
    { device: HUB, name: 'hub', self: false, online: false, never_seen: true, completion: 87.5, need_files: 12, need_bytes: 3 * 1024 * 1024, addresses: [] },
  ],
  ...over,
});

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  _resetNeedsForTests();
  summary.value = null;
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  fake.on('GET', '/v1/pools/p1/conflicts', { files: [] });
});
afterEach(() => vi.useRealTimers());

const COPY = 'notes/a.sync-conflict-20261010-101010-BBBBBBB.txt';
const conflict = (path: string, current: string) => ({
  path, current_path: current, origin: 'laptop', regular: true,
  copy: { exists: true, size: 5, mtime: '2026-10-10T10:10:10Z' }, current: { exists: true, size: 6, mtime: '2026-10-10T10:00:00Z' },
});
const twoFiles = { files: [], items: [conflict(COPY, 'notes/a.txt'), conflict(`${COPY}2`, 'notes/a.txt'), conflict('b.sync-conflict-1.txt', 'b.txt')], file_count: 2 };
const inSummary = (files: number) => ({
  overall: 'problem', pools: 1, syncing_pools: 0, conflicts: files, conflict_files: files, alarms_unacked: 0,
  problems: [{ kind: 'conflict', pool_id: 'p1', pool: 'docs', count: files, files }],
});
const tabs = () => within(screen.getByRole('tablist', { name: 'Parts of this pool' })).getAllByRole('tab');

describe('PoolDetail: head and tabs', () => {
  it('names the pool, its folder and state, and leads to the invitation', async () => {
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByRole('heading', { level: 1, name: 'docs' })).toBeInTheDocument();
    expect(screen.getByText(detail().path)).toBeInTheDocument();
    expect(screen.getByTestId('pool-state')).toHaveTextContent('Up to date · Open for new devices');
    expect(screen.getByRole('link', { name: 'Invite a device' })).toHaveAttribute('href', '#/pool/p1/invite');
  });

  it('has five tabs, with the number of files with several versions', async () => {
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(tabs().map((x) => x.textContent)).toEqual(['Devices', 'Conflicts', 'Activity', 'Earlier versions', 'Settings']);
    expect(tabs().map((x) => x.getAttribute('href'))).toEqual(
      ['#/pool/p1', '#/pool/p1/conflicts', '#/pool/p1/activity', '#/pool/p1/versions', '#/pool/p1/settings']);
    for (const [id, name] of [['pool-settings', 'Settings'], ['pool-activity', 'Activity'], ['pool-versions', 'Earlier versions']] as const) {
      expect(screen.getByTestId(id)).toBe(screen.getByRole('tab', { name }));
    }
    connection.apiLevel = 4;
    fake.on('GET', '/v1/pools/p1/conflicts', twoFiles);
    await reloadTopics(['conflicts']);
    await settle();
    expect(screen.getByRole('tab', { name: 'Conflicts (2)' })).toBeInTheDocument();
  });

  // What stands above the tabs is one line or several, and that is known only with the pool.
  it('the tabs come together with what stands above them, so that they stay where they are', async () => {
    let answer!: (v: unknown) => void;
    fake.on('GET', '/v1/pools', () => new Promise((yes) => { answer = yes; }));
    fake.on('GET', '/v1/pools/p1', () => new Promise(() => {}));
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Loading…');
    expect(screen.queryByRole('tablist')).toBeNull();
    expect(screen.getByTestId('pool-detail')).toHaveAttribute('aria-busy', 'true');
    answer([detail({ error: 'folder path missing' })]);
    await settle();
    expect(screen.getByText('Folder error: folder path missing')).toBeInTheDocument();
    expect(tabs()).toHaveLength(5);
    expect(screen.getByTestId('pool-detail')).toHaveAttribute('aria-busy', 'false');
  });

  it('the tabs are there too when the pool cannot be loaded, and stay while it is tried again', async () => {
    fake.fail('GET', '/v1/pools/p1', { kind: 'internal', message: 'hiccup', code: null });
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(tabs()).toHaveLength(5);
    connection.state = 'connecting';
    await settle();
    expect(tabs()).toHaveLength(5);
  });

  it('the number of conflicts is known before the search for them is over', async () => {
    summary.value = inSummary(2);
    fake.on('GET', '/v1/pools', [detail()]);
    fake.on('GET', '/v1/pools/p1', detail());
    fake.on('GET', '/v1/pools/p1/conflicts', () => new Promise(() => {}));
    render(PoolDetail, { props: { ref: 'p1', tab: 'conflicts' } });
    await settle();
    expect(screen.getByRole('tab', { name: 'Conflicts (2)' })).toBeInTheDocument();
    expect(screen.getByRole('tabpanel')).toHaveTextContent('Loading…');
  });

  it('the open tab names what it shows', async () => {
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1', tab: 'versions' } });
    await settle();
    expect(screen.getByRole('tab', { name: 'Earlier versions' })).toHaveAttribute('aria-selected', 'true');
    expect(within(screen.getByRole('tabpanel', { name: 'Earlier versions' })).getByTestId('explorer-old-daemon')).toBeInTheDocument();
  });

  it('a pool that needs the user says so as the sidebar does', async () => {
    summary.value = inSummary(2);
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1', tab: 'settings' } });
    await settle();
    expect(screen.getByTestId('pool-state')).toHaveTextContent('Needs you');
  });

  it('never calls the last known state the current one', async () => {
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    connection.state = 'down';
    await settle();
    expect(screen.getByTestId('pool-state')).toHaveTextContent('Unknown');
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Unknown');
    expect(screen.getByTestId(`member-${LAP}`)).not.toHaveTextContent(/Up to date|Online/);
  });

  it('devices known only from the details are not current after those failed', async () => {
    const { member_list: _, ...listed } = detail(); // a daemon before API level 5
    fake.on('GET', '/v1/pools', [listed]);
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Up to date');
    fake.fail('GET', '/v1/pools/p1', { kind: 'internal', message: 'hiccup', code: null });
    await reloadTopics(['pools']);
    await settle();
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Unknown');
    expect(screen.getByTestId('pool-state')).toHaveTextContent('Up to date');
  });

  it('while paused head and row say so, and the others are unknown', async () => {
    summary.value = { ...inSummary(0), overall: 'paused', problems: [] };
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByTestId('pool-state')).toHaveTextContent('Paused · Open for new devices');
    expect(screen.getByTestId(`member-${ME}`)).toHaveTextContent('Paused');
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Unknown');
    // after a start while paused nobody knows when the hub was seen; that is not "never"
    expect(screen.getByTestId('members').innerHTML).not.toContain('Never seen');
    expect(screen.getByTestId(`member-${LAP}`).innerHTML).toContain('Last seen');
  });

  it('until syncing is back after the pause, nobody is offline or never seen', async () => {
    summary.value = { ...inSummary(0), overall: 'syncing', problems: [], pause_change: 'starting' };
    fake.on('GET', '/v1/pools/p1', detail({ state: 'unknown', completion: 0 }));
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('Unknown');
    expect(screen.getByTestId('members').innerHTML).not.toMatch(/Offline|Never seen/);
    summary.value = { ...inSummary(0), overall: 'ok', problems: [] };
    await settle();
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('Never seen');
  });

  it('knows name and state from the list of pools while the details are still being asked for', async () => {
    fake.on('GET', '/v1/pools', [detail()]);
    fake.on('GET', '/v1/pools/p1', () => new Promise(() => {}));
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('docs');
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Up to date');
  });

  // G8
  it('does not show the ID as the name while that loads, only when it cannot be found out', async () => {
    let fail!: (e: unknown) => void;
    fake.on('GET', '/v1/pools/p1', () => new Promise((_, no) => { fail = no; }));
    render(PoolDetail, { props: { ref: 'p1', tab: 'versions' } });
    await settle();
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Loading…');
    fail({ kind: 'internal', message: 'x', code: null });
    await settle();
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('p1');
  });

  it('recovers by itself after a failed load', async () => {
    vi.useFakeTimers();
    fake.fail('GET', '/v1/pools/p1', { kind: 'internal', message: 'daemon hiccup', code: null });
    fake.fail('GET', '/v1/pools/p1/conflicts', { kind: 'internal', message: 'scan hiccup', code: null });
    const { rerender } = render(PoolDetail, { props: { ref: 'p1' } });
    await vi.advanceTimersByTimeAsync(0);
    expect(screen.getByRole('alert')).toHaveTextContent('daemon hiccup');
    await rerender({ tab: 'conflicts' });
    expect(screen.getByRole('alert')).toHaveTextContent('scan hiccup');
    expect(screen.queryByText('No conflicts.')).toBeNull();
    fake.on('GET', '/v1/pools/p1', detail());
    fake.on('GET', '/v1/pools/p1/conflicts', { files: [] });
    await vi.advanceTimersByTimeAsync(RETRY_MS);
    expect(screen.getByTestId('conflicts-empty')).toBeInTheDocument();
    await rerender({ tab: 'devices' });
    expect(screen.getByTestId(`member-${LAP}`)).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('PoolDetail: conflicts', () => {
  it('says "No conflicts" only when that is known', async () => {
    let answer!: (v: unknown) => void;
    fake.on('GET', '/v1/pools/p1', detail());
    fake.on('GET', '/v1/pools/p1/conflicts', () => new Promise((yes) => { answer = yes; }));
    render(PoolDetail, { props: { ref: 'p1', tab: 'conflicts' } });
    await settle();
    expect(screen.queryByTestId('conflicts-empty')).toBeNull();
    answer({ files: [], items: [] });
    await settle();
    expect(screen.getByTestId('conflicts-empty')).toBeInTheDocument();
  });

  it('does not say "No conflicts" without a connection', async () => {
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1', tab: 'conflicts' } });
    await settle();
    expect(screen.getByTestId('conflicts-empty')).toBeInTheDocument();
    connection.state = 'down';
    await settle();
    expect(screen.queryByTestId('conflicts-empty')).toBeNull();
    expect(screen.getByRole('tabpanel')).toHaveTextContent('Unknown');
  });

  it('keeps selection, filter and an open diff when the watch stream asks for a reload', async () => {
    connection.apiLevel = 4;
    fake.on('GET', '/v1/pools/p1', detail());
    fake.on('GET', '/v1/pools/p1/conflicts', twoFiles);
    fake.on('GET', '/v1/pools/p1/conflicts/diff', { text: true, too_large: false, lines: [{ op: '-', text: 'mine' }], item: conflict(COPY, 'notes/a.txt') });
    render(PoolDetail, { props: { ref: 'p1', tab: 'conflicts' } });
    await settle();
    await fireEvent.input(screen.getByTestId('conflicts-filter'), { target: { value: 'notes/' } });
    await fireEvent.click(screen.getByTestId('conflict-select-notes/a.txt'));
    await fireEvent.click(screen.getByTestId(`conflict-diff-toggle-${COPY}`));
    // the folder cannot be scanned for a moment
    fake.on('GET', '/v1/pools/p1', detail({ conflicts_error: 'permission denied' }));
    fake.fail('GET', '/v1/pools/p1/conflicts', { kind: 'internal', message: 'permission denied', code: null });
    await reloadTopics('all');
    await settle();
    fake.on('GET', '/v1/pools/p1', detail());
    fake.on('GET', '/v1/pools/p1/conflicts', twoFiles);
    await reloadTopics('all');
    await settle();
    expect(screen.getByTestId('conflicts-filter')).toHaveValue('notes/');
    expect(screen.getByTestId('conflict-select-notes/a.txt')).toBeChecked();
    expect(screen.getByTestId('conflict-diff')).toBeInTheDocument();
  });
});

describe('PoolDetail', () => {
  it('shows members with their sync state', async () => {
    fake.on('GET', '/v1/pools/p1', detail());
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByTestId(`member-${ME}`)).toHaveTextContent('this device');
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Up to date');
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Online');
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('Offline');
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('87.5%: 12 files (3 MiB) missing');
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('Never seen');
    expect(screen.getByTestId('pool-detail')).toHaveTextContent('/home/u/Müller');
    expect(screen.getByText('Pool ID').nextElementSibling).toHaveTextContent('p1');
  });

  it('without a time it says nothing, unless blackup knows that a device was never there', async () => {
    const [me, , hub] = detail().member_list!;
    fake.on('GET', '/v1/pools/p1', detail({ member_list: [me!, { ...hub!, never_seen: undefined }] }));
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('Offline');
    expect(screen.getByTestId('members').innerHTML).not.toMatch(/seen/i);
  });

  it('an offline device never reads as up to date, one short of everything not as 100%', async () => {
    const [me, lap, hub] = detail().member_list!;
    fake.on('GET', '/v1/pools/p1', detail({ member_list: [me!, { ...lap!, online: false }, { ...hub!, online: true, completion: 99.86, need_files: 1 }, { ...lap!, device: 'D', name: 'office', completion: 100, need_files: 2 }] }));
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Offline');
    expect(screen.getByTestId(`member-${LAP}`)).not.toHaveTextContent('Up to date');
    expect(screen.getByTestId(`member-${LAP}`)).toHaveTextContent('Last seen');
    expect(screen.getByTestId(`member-${HUB}`)).toHaveTextContent('99.8%: 1 file (3 MiB) missing');
    expect(screen.getByTestId('member-D')).toHaveTextContent('99.9%: 2 files (0 B) missing');
  });

  it('says when the devices are not known, as while joining', async () => {
    fake.on('GET', '/v1/pools/p1', detail({ status: 'joining', member_list: [] }));
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByTestId('pool-state')).toHaveTextContent('Joining');
    expect(screen.getByText('The devices of this pool are not known.')).toBeInTheDocument();
  });

  it('lists conflicts by name with an old daemon', async () => {
    fake.on('GET', '/v1/pools/p1', detail({ conflicts: 1 }));
    fake.on('GET', '/v1/pools/p1/conflicts', { files: ['a.sync-conflict-20261010-101010-BBBBBBB.txt'] });
    render(PoolDetail, { props: { ref: 'p1', tab: 'conflicts' } });
    await settle();
    expect(screen.getByText('a.sync-conflict-20261010-101010-BBBBBBB.txt')).toBeInTheDocument();
    expect(screen.getByText('Choosing a version needs blackup 0.5 or newer on this device.')).toBeInTheDocument();
  });

  it('offers to choose a version with an API level 3 daemon and reloads on the conflicts topic', async () => {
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
    render(PoolDetail, { props: { ref: 'p1', tab: 'conflicts' } });
    await settle();
    expect(screen.getByTestId('conflict-keep-a.txt')).toBeInTheDocument();
    fake.on('GET', '/v1/pools/p1/conflicts', { files: [], items: [] });
    await reloadTopics(['conflicts']);
    await settle();
    expect(screen.queryByTestId('conflict-keep-a.txt')).toBeNull();
    expect(screen.getByText('No conflicts.')).toBeInTheDocument();
  });

  it('when the last conflict is solved, the page has the focus and not nobody', async () => {
    connection.apiLevel = 5;
    const main = document.body.appendChild(document.createElement('main')); // as in the app
    main.tabIndex = -1;
    fake.on('GET', '/v1/pools/p1', detail());
    fake.on('GET', '/v1/pools/p1/conflicts', { files: [], items: [conflict(COPY, 'notes/a.txt')] });
    render(PoolDetail, { props: { ref: 'p1', tab: 'conflicts' }, target: main });
    await settle();
    const opener = screen.getByTestId('conflict-keep-notes/a.txt');
    opener.focus();
    await fireEvent.click(opener);
    fake.on('POST', '/v1/pools/p1/conflicts/resolve', { items: [{ path: COPY, current_path: 'notes/a.txt', result: 'resolved' }], resolved: 1, skipped: 0 });
    fake.on('GET', '/v1/pools/p1/conflicts', { files: [], items: [] });
    await fireEvent.click(within(screen.getByRole('dialog')).getAllByRole('button').at(-1)!);
    await settle();
    await settle();
    expect(screen.getByTestId('conflicts-empty')).toBeInTheDocument();
    expect(document.activeElement).toBe(main);
    main.remove();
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
    const { rerender } = render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByText('Folder error: folder path missing')).toBeInTheDocument();
    await rerender({ tab: 'conflicts' });
    expect(screen.getByText('Conflicts could not be counted: permission denied')).toBeInTheDocument();
    expect(screen.queryByText('No conflicts.')).toBeNull();
  });

  it('not admitted: says why and what to do, not "Folder error", and takes nobody else in', async () => {
    const refused = detail({ status: 'rejected', state: 'rejected', error: 'join not accepted yet: x', member_list: [] });
    fake.on('GET', '/v1/pools/p1', refused);
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    const page = screen.getByTestId('pool-detail');
    expect(screen.getByTestId('pool-state').textContent!.trim()).toBe('Not admitted'); // whether it is open nobody knows here
    expect(page).toHaveTextContent('The invite code may be old, or the pool is closed. Open the pool on another device; blackup keeps trying by itself. If that does not help, leave the pool here and join it again with a new code.');
    expect(page).not.toHaveTextContent(/Folder error|join not accepted/);
    const invite = screen.getByTestId('invite-link');
    expect(invite).toHaveAttribute('aria-disabled', 'true');
    expect(invite).not.toHaveAttribute('href');
    fake.on('GET', '/v1/pools/p1', { ...refused, status: 'removed', state: 'removed (provisional)', error: 'another member reports …' });
    await reloadTopics(['pools']);
    await settle();
    expect(screen.getByTestId('pool-state').textContent!.trim()).toBe('Possibly removed');
    expect(page).toHaveTextContent('Another device reports that this device was removed from the pool.');
    expect(page).not.toHaveTextContent(/Folder error|another member/);
    expect(invite).toHaveAttribute('aria-disabled', 'true');
  });

  it('not admitted for a reason of its own: that is said, not that it keeps trying', async () => {
    const standard = 'join not accepted yet: a member was reachable but none accepted this device';
    fake.on('GET', '/v1/pools/p1', detail({ status: 'rejected', state: 'rejected', error: `stored invite is unreadable: bad code; ${standard}`, member_list: [] }));
    render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    const page = screen.getByTestId('pool-detail');
    expect(page).toHaveTextContent('Reason: stored invite is unreadable: bad code. If it stays like this, leave the pool here and join it again with a new code.');
    expect(page).not.toHaveTextContent(/keeps trying|not accepted yet/);
  });

  it('while blackup is not running nothing is "loading"', async () => {
    connection.state = 'down';
    const { rerender } = render(PoolDetail, { props: { ref: 'p1' } });
    await settle();
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('p1');
    for (const tab of ['devices', 'conflicts', 'settings'] as const) {
      await rerender({ tab });
      expect(screen.getByRole('tabpanel'), tab).toHaveTextContent('Unknown');
    }
    expect(screen.queryByText('Loading…')).toBeNull();
    connection.state = 'connecting';
    await settle();
    expect(screen.getByRole('tabpanel')).toHaveTextContent('Loading…');
  });

  describe('how long earlier versions are kept, on the conflicts tab', () => {
    const DAY = 86400;
    const view = { ...twoFiles, keep_versions_s: 7 * DAY };
    const kept = () => screen.getByTestId('conflicts-retention').textContent;
    async function open(level: number, list: Detail) {
      connection.apiLevel = level;
      fake.on('GET', '/v1/pools', [list]);
      fake.on('GET', '/v1/pools/p1', detail());
      fake.on('GET', '/v1/pools/p1/conflicts', view);
      const page = render(PoolDetail, { props: { ref: 'p1', tab: 'settings' } });
      await settle();
      return page;
    }
    async function save(days: string) {
      const group = within(screen.getByRole('region', { name: 'Earlier versions on this device' }));
      await fireEvent.input(group.getByRole('spinbutton'), { target: { value: days } });
      await fireEvent.click(group.getByRole('button', { name: 'Save' }));
      await settle();
    }

    it('is the new number after a save', async () => {
      const { rerender } = await open(5, detail());
      fake.on('POST', '/v1/pools/p1/settings', { keep_versions_s: 3 * DAY });
      fake.on('GET', '/v1/pools', [detail({ keep_versions_s: 3 * DAY })]);
      await save('3');
      await rerender({ tab: 'conflicts' });
      expect(kept()).toContain('for 3 days.');
      expect(fake.count('GET', '/v1/pools/p1')).toBe(1);
    });

    it('follows a change from elsewhere', async () => {
      const { rerender } = await open(5, detail());
      await rerender({ tab: 'conflicts' });
      expect(kept()).toContain('for 7 days.');
      fake.on('GET', '/v1/pools', [detail({ keep_versions_s: 0 })]);
      await reloadTopics(['pools']);
      await settle();
      expect(kept()).toContain('is kept in .stversions.');
      expect(fake.count('GET', '/v1/pools/p1')).toBe(1);
    });

    it('is the new number after a save with an older daemon, which lists it only in the details', async () => {
      const { keep_versions_s: _, member_list: __, ...bare } = detail();
      const { rerender } = await open(4, bare as Detail);
      fake.on('POST', '/v1/pools/p1/settings', { keep_versions_s: 3 * DAY });
      fake.on('GET', '/v1/pools/p1', detail({ keep_versions_s: 3 * DAY }));
      await save('3');
      await rerender({ tab: 'conflicts' });
      expect(kept()).toContain('for 3 days.');
    });
  });

  describe('from API level 5 on, the details are asked for only when needed', () => {
    const shown = () => fake.count('GET', '/v1/pools/p1');
    async function open(tab: 'devices' | 'conflicts' | 'settings' = 'devices') {
      connection.apiLevel = 5;
      fake.on('GET', '/v1/pools', [detail()]);
      fake.on('GET', '/v1/pools/p1', detail());
      const page = render(PoolDetail, { props: { ref: 'p1', tab } });
      await settle();
      expect(shown()).toBe(1);
      return page;
    }
    async function listNow(...pools: Detail[]) {
      fake.on('GET', '/v1/pools', pools);
      await reloadTopics(['pools']);
      await settle();
    }

    it('progress and a joined or left device come from the list', async () => {
      await open();
      const [me, lap, hub] = detail().member_list!;
      await listNow(detail({ completion: 40, member_list: [me!, lap!, hub!, { ...lap!, device: 'D', name: 'office' }] }));
      expect(screen.getByTestId('pool-state')).toHaveTextContent('Transferring (40%)');
      expect(screen.getByTestId('member-D')).toHaveTextContent('office');
      await listNow(detail({ member_list: [me!, lap!] }));
      expect(screen.queryByTestId(`member-${HUB}`)).toBeNull();
      expect(shown()).toBe(1);
    });

    it('so do open or closed and the devices in the settings', async () => {
      await open('settings');
      expect(screen.getByRole('button', { name: 'Close pool' })).toBeInTheDocument();
      await listNow(detail({ open: false }));
      expect(screen.getByRole('button', { name: 'Open pool' })).toBeInTheDocument();
      expect(shown()).toBe(1);
    });

    it('a saved setting comes from the list too, a conflict is asked for', async () => {
      await open('settings');
      fake.on('POST', '/v1/pools/p1/settings', { keep_versions_s: 3 * 86400 });
      fake.on('GET', '/v1/pools', [detail({ keep_versions_s: 3 * 86400, ignores: ['*.tmp'] })]);
      const group = within(screen.getByRole('region', { name: 'Earlier versions on this device' }));
      await fireEvent.input(group.getByRole('spinbutton'), { target: { value: '3' } });
      await fireEvent.click(group.getByRole('button', { name: 'Save' }));
      await settle();
      expect(screen.getByRole('textbox')).toHaveValue('*.tmp');
      expect(shown()).toBe(1);
      await reloadTopics(['conflicts']);
      expect(shown()).toBe(2);
    });

    it('left elsewhere: the page says that the pool is not here any more', async () => {
      await open();
      fake.fail('GET', '/v1/pools/p1', { kind: 'not_found', message: 'no pool', code: null });
      await listNow();
      expect(screen.getByText('This pool does not exist on this device.')).toBeInTheDocument();
    });

    it('a pool that comes back is there with its conflicts', async () => {
      connection.apiLevel = 5;
      const gone = { kind: 'not_found', message: 'no pool', code: null } as const;
      fake.fail('GET', '/v1/pools/p1', gone);
      fake.fail('GET', '/v1/pools/p1/conflicts', gone);
      fake.on('GET', '/v1/pools', []);
      render(PoolDetail, { props: { ref: 'p1', tab: 'conflicts' } });
      await settle();
      expect(screen.getByText('This pool does not exist on this device.')).toBeInTheDocument();
      fake.on('GET', '/v1/pools/p1', detail());
      fake.on('GET', '/v1/pools/p1/conflicts', { files: [], items: [] });
      await listNow(detail());
      expect(screen.getByTestId('conflicts-empty')).toBeInTheDocument();
      expect(screen.queryByRole('alert')).toBeNull();
    });

    it('a failed count of the conflicts does not stay when it works again', async () => {
      await open('conflicts');
      fake.on('GET', '/v1/pools/p1', detail({ conflicts_error: 'permission denied' }));
      await reloadTopics(['conflicts']);
      await settle();
      expect(screen.getByText('Conflicts could not be counted: permission denied')).toBeInTheDocument();
      fake.on('GET', '/v1/pools/p1', detail());
      await listNow(detail());
      expect(screen.getByTestId('conflicts-empty')).toBeInTheDocument();
    });

    it('in a hidden window it waits until that shows again', async () => {
      await open();
      const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
      try {
        await reloadTopics(['conflicts']);
        expect(shown()).toBe(1);
        visibility.mockReturnValue('visible');
        document.dispatchEvent(new Event('visibilitychange'));
        await settle();
        expect(shown()).toBe(2);
      } finally {
        visibility.mockRestore();
      }
    });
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
