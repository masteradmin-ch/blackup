import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage } from '../lib/i18n/index.svelte';
import { trayPools, trayTooltip } from '../lib/desktop.svelte';
import { overallState, poolState } from '../lib/poolText';
import { connection, summary } from '../lib/stores/connection.svelte';
import { poolsStore } from '../lib/stores/pools.svelte';
import { _resetTopicsForTests, reloadTopics } from '../lib/stores/topics.svelte';
import { _resetNeedsForTests, knowAlarms, knowHub } from '../lib/needs.svelte';
import { _resetUpdateForTests, update } from '../lib/stores/update.svelte';
import type { MemberView, PoolSummary, WatchProblem, WatchSummary } from '../lib/gen/model';
import Overview from './Overview.svelte';

const nfd = 'Müller Ärzte'; // "Müller Ärzte" in NFD, as macOS-made folders carry it
const long = 'é'.repeat(127) + 'a'; // 255 bytes in UTF-8
const pool = (id: string, name: string, over: Partial<PoolSummary> = {}): PoolSummary => ({
  id, name, path: `/data/${name}`, status: 'member', open: true, members: 3, online: 2, state: 'idle',
  completion: 100, members_synced: 2, other_members: 2, member_list: [], keep_versions_s: 604800, ...over,
});

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  _resetNeedsForTests();
  _resetUpdateForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  connection.reason = '';
  summary.value = { overall: 'ok', pools: 2, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] };
});

describe('Overview', () => {
  // G2 / final review M1: no stale green rows or problems while the daemon is down
  it('knows no state and hides the problems while the daemon is down', async () => {
    fake.on('GET', '/v1/pools', [pool('p1', 'docs')]);
    summary.value = {
      overall: 'problem', pools: 1, syncing_pools: 0, conflicts: 2, conflict_files: 2, alarms_unacked: 0,
      problems: [{ kind: 'conflict', pool_id: 'p1', pool: 'docs', count: 2 }],
    };
    render(Overview);
    await settle();
    expect(screen.getByTestId('pool-row-docs')).toHaveTextContent('Up to date');
    connection.state = 'down';
    await settle();
    const row = screen.getByTestId('pool-row-docs');
    expect(row).not.toHaveTextContent('Up to date');
    expect(row).toHaveTextContent('Unknown');
    expect(row.querySelector('.dot')).toHaveClass('down');
    expect(screen.queryByTestId('problems')).toBeNull();
    expect(screen.getByTestId('stale')).toHaveTextContent('The state of the pools is unknown while blackup is not running.');
    connection.state = 'up';
    await settle();
    expect(screen.getByTestId('pool-row-docs')).toHaveTextContent('Up to date');
    expect(screen.getByTestId('problems')).toBeInTheDocument();
    expect(screen.queryByTestId('stale')).toBeNull();
  });

  it('asks again when it is opened, but once on the first load', async () => {
    fake.on('GET', '/v1/pools', [pool('p1', 'docs')]);
    const sidebar = poolsStore(); // lives as long as the app
    const first = render(Overview);
    await settle();
    expect(fake.count('GET', '/v1/pools')).toBe(1);
    first.unmount();
    fake.on('GET', '/v1/pools', [pool('p1', 'docs'), pool('p2', 'music')]);
    const second = render(Overview);
    await settle();
    expect(fake.count('GET', '/v1/pools')).toBe(2);
    expect(screen.getByTestId('pool-row-music')).toBeInTheDocument();
    second.unmount();
    connection.state = 'down';
    render(Overview);
    await settle();
    expect(fake.count('GET', '/v1/pools')).toBe(2);
    sidebar.dispose();
  });

  it('shows no state as current when the list could not be loaded', async () => {
    fake.on('GET', '/v1/pools', [pool('p1', 'docs')]);
    render(Overview);
    await settle();
    fake.fail('GET', '/v1/pools', { kind: 'internal', message: 'busy', code: null });
    await reloadTopics('all');
    await settle();
    expect(screen.getByTestId('pool-row-docs')).toHaveTextContent('Unknown');
    expect(screen.getByRole('alert')).toHaveTextContent('busy');
    expect(screen.queryByTestId('stale')).toBeNull(); // blackup runs
  });

  describe('the board', () => {
    const member = (device: string, over: Partial<MemberView> = {}): MemberView => ({
      device, name: device, self: false, online: true, completion: 100, need_files: 0, need_bytes: 0, addresses: [], ...over,
    });
    const me = member('laptop', { self: true });
    const cells = (name: string) => within(screen.getByTestId(`pool-row-${name}`)).getAllByRole('cell').map((c) => c.textContent!.trim());

    it('shows pools and devices from one request', async () => {
      connection.apiLevel = 5;
      fake.on('GET', '/v1/pools', [pool('p1', 'docs', { member_list: [member('desktop'), me] }), pool('p2', 'music', { completion: 50, member_list: [me] })]);
      render(Overview);
      await settle();
      expect(cells('docs')).toEqual(['Up to date', 'Up to date']);
      expect(cells('music')).toEqual(['50%', '–']);
      expect(fake.calls.filter((c) => c.path.startsWith('/v1/pools'))).toHaveLength(1);
      summary.value = { ...summary.value!, overall: 'paused' };
      await settle();
      expect(cells('docs')).toEqual(['Paused', 'Unknown']);
    });

    it('an older blackup is asked for each pool, again with the pools topic', async () => {
      connection.apiLevel = 4;
      const [docs, music] = [pool('p1', 'docs', { member_list: undefined }), pool('p2', 'music', { member_list: undefined })];
      fake.on('GET', '/v1/pools', [docs, music]);
      fake.on('GET', '/v1/pools/p1', { ...docs, member_list: [me, member('desktop', { completion: 40 })] });
      fake.fail('GET', '/v1/pools/p2', { kind: 'internal', message: 'busy', code: null });
      render(Overview);
      await settle();
      expect(cells('docs')).toEqual(['Up to date', '40%']);
      expect(cells('music')).toEqual(['Up to date', 'Unknown']); // not asked successfully is not "not in the pool"
      expect(['p1', 'p2'].map((id) => fake.count('GET', `/v1/pools/${id}`))).toEqual([1, 1]);
      fake.on('GET', '/v1/pools/p1', { ...docs, member_list: [me, member('desktop')] });
      fake.on('GET', '/v1/pools/p2', { ...music, member_list: [me] });
      await reloadTopics(['pools']);
      await settle();
      expect(cells('docs')).toEqual(['Up to date', 'Up to date']);
      expect(cells('music')).toEqual(['Up to date', '–']);
      expect(['p1', 'p2'].map((id) => fake.count('GET', `/v1/pools/${id}`))).toEqual([2, 2]);
    });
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

describe('status box', () => {
  const sum = (over: Partial<WatchSummary> = {}): WatchSummary => ({
    overall: 'ok', pools: 2, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [], ...over,
  });
  const conflict: WatchProblem = { kind: 'conflict', pool_id: 'p1', pool: 'docs', count: 2, files: 2 };
  const refused: WatchProblem = { kind: 'rejected', pool_id: 'p2', pool: 'music' };
  async function show(value: WatchSummary | null, pools = [pool('p1', 'docs'), pool('p2', 'music')]) {
    summary.value = value;
    fake.on('GET', '/v1/pools', pools);
    render(Overview);
    await settle();
  }
  const head = () => screen.getByRole('heading', { level: 1 }).textContent;

  it('all fine', async () => {
    await show(sum());
    expect(head()).toBe('Everything is fine');
    expect(screen.getByTestId('overall')).toHaveTextContent('All pools are up to date on this device.');
    expect(screen.queryByTestId('problems')).toBeNull();
  });

  it('all fine so far, while the hub has not answered', async () => {
    knowHub('hub');
    await show(sum());
    expect(head()).toBe('Everything is fine');
    expect(screen.getByTestId('overall')).toHaveTextContent('Asking the hub…');
    knowAlarms({ alarms: [], asked: 'hub' } as never);
    await settle();
    expect(screen.getByTestId('overall')).toHaveTextContent('All pools are up to date on this device.');
  });

  it('transferring', async () => {
    await show(sum({ overall: 'syncing', syncing_pools: 1 }), [pool('p1', 'docs'), pool('p2', 'music', { completion: 64.9 })]);
    expect(head()).toBe('Transferring');
    expect(screen.getByTestId('overall')).toHaveTextContent('music is transferring, 64% done. Everything else is up to date.');
  });

  it('needs the user: the sentence counts the list, each entry leads to its place', async () => {
    await show(sum({ overall: 'problem', problems: [conflict] }));
    expect(head()).toBe('One thing needs you');
    summary.value = sum({ overall: 'problem', problems: [conflict, refused] });
    knowAlarms({ alarms: [{ id: 'h1', key: 'k', severity: 'alarm', title: '<b>x</b>', text: 'why', raised: '2026-10-14T21:02:00Z', on_hub: true, pool_id: 'p1' }] } as never);
    await settle();
    expect(head()).toBe('3 things need you');
    const rows = within(screen.getByRole('list', { name: 'What needs you' })).getAllByRole('listitem');
    expect(rows.map((r) => r.querySelector('strong')!.textContent)).toEqual([
      '2 files in docs have several versions', 'This device was not admitted to music', 'On the hub: <b>x</b>',
    ]);
    expect(rows.map((r) => within(r).getByRole('link')).map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['Choose', '#/pool/p1/conflicts'], ['View', '#/pool/p2'], ['View', '#/notifications'],
    ]);
    expect(within(rows[2]!).getByRole('link')).toHaveAccessibleDescription('On the hub: <b>x</b> why');
  });

  it('paused: says so and keeps the list', async () => {
    await show(sum({ overall: 'paused', problems: [conflict] }));
    expect(head()).toBe('Paused until you resume');
    expect(screen.getByTestId('overall')).toHaveTextContent('Changes stay on this device and are transferred afterwards.');
    expect(screen.getByTestId('problems')).toHaveTextContent('2 files in docs have several versions');
  });

  it('paused with an end, stopping, starting again: each in plain words', async () => {
    const until = new Date();
    until.setHours(23, 59, 0, 0);
    await show(sum({ overall: 'paused', paused: true, paused_until: until.toISOString(), pause_change: 'stopping' }));
    const box = () => screen.getByTestId('overall').textContent!.replace(/\s+/g, ' ').trim();
    expect(box()).toBe('Paused until 11:59 PM Transfers are still being stopped.');
    summary.value = sum({ overall: 'syncing', pause_change: 'starting' });
    await settle();
    expect(box()).toBe('Starting again What changed during the pause is transferred next.');
    summary.value = sum({ overall: 'problem', pause_change: 'starting', problems: [conflict] });
    await settle();
    expect(box()).toBe('One thing needs you Syncing is starting again after the pause.');
  });

  it('Syncthing did not start again: why, what to do, and a try right now', async () => {
    fake.on('POST', '/v1/resume', { paused: false, pause_change: 'failed' });
    await show(sum({ overall: 'problem', pause_change: 'failed', pause_error: 'exit status 1', problems: [{ kind: 'syncthing' }] }));
    expect(head()).toBe('One thing needs you');
    const row = within(screen.getByTestId('problems')).getByRole('listitem');
    expect(row).toHaveTextContent('Syncing did not start again after the pause blackup keeps trying.');
    expect(screen.getByTestId('overall')).toHaveTextContent('Nothing is synced for now.');
    expect(row).toHaveTextContent('Reason: exit status 1');
    const again = within(row).getByRole('button', { name: 'Try again' });
    await fireEvent.click(again);
    await settle();
    expect(fake.count('POST', '/v1/resume')).toBe(1);
    expect(within(row).getByRole('status')).toHaveTextContent('blackup tries again now. This can take a minute.');
    fake.fail('POST', '/v1/resume', { kind: 'internal', message: 'disk full', code: null });
    await fireEvent.click(again);
    await settle();
    expect(within(row).getByRole('alert')).toHaveTextContent('disk full');
    expect(within(row).queryByRole('status')).toBeNull();
  });

  it('"tries again now" goes with a new reason, or after a minute', async () => {
    const failed = (reason: string) => sum({ overall: 'problem', pause_change: 'failed', pause_error: reason, problems: [{ kind: 'syncthing' }] });
    fake.on('POST', '/v1/resume', { paused: false, pause_change: 'failed' });
    await show(failed('exit status 1'));
    const tried = () => within(screen.getByTestId('problems')).queryByRole('status');
    const again = async () => {
      await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
      await settle();
    };
    await again();
    summary.value = failed('exit status 1'); // the same news again
    await settle();
    expect(tried()).not.toBeNull();
    summary.value = failed('exit status 2');
    await settle();
    expect(tried()).toBeNull();

    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
      await vi.advanceTimersByTimeAsync(1000);
      expect(tried()).not.toBeNull();
      await vi.advanceTimersByTimeAsync(60_000);
      expect(tried()).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('not running: the reason and the button, no list', async () => {
    connection.state = 'down';
    connection.reason = 'unreachable';
    await show(sum({ overall: 'problem', problems: [conflict] }));
    const box = screen.getByTestId('daemon-down');
    expect(head()).toBe('blackup is not running');
    expect(box).toHaveTextContent('Reason: No running blackup was found.');
    expect(screen.queryByTestId('problems')).toBeNull();
    await fireEvent.click(within(box).getByRole('button', { name: 'Start blackup' }));
    await settle();
    expect(fake.startCalls).toBe(1);
    expect(box).toHaveTextContent('blackup is being started.');
    setLanguage('de', '');
    await settle();
    expect(head()).toBe('blackup läuft nicht');
    expect(screen.getByRole('button', { name: 'blackup starten' })).toBeInTheDocument();
  });

  it('neither connecting nor an update nor too old a version is "not running"', async () => {
    connection.state = 'connecting';
    await show(null);
    expect(screen.getByTestId('daemon-connecting')).toHaveTextContent('Connecting to blackup…');
    connection.state = 'down';
    update.settling = true;
    await settle();
    expect(head()).toBe('Connecting to blackup…');
    expect(screen.queryByTestId('start-daemon')).toBeNull();
    update.settling = false;
    connection.state = 'up';
    connection.apiLevel = 1;
    connection.daemonVersion = '0.3.0';
    await settle();
    expect(screen.getByTestId('daemon-too-old')).toHaveTextContent('blackup 0.3.0 is too old for this window');
  });

  it('says the same as the tray, in both languages', async () => {
    const list = [pool('p1', 'docs')];
    const states: [Partial<WatchSummary>, string, string][] = [
      [{ overall: 'ok' }, 'Everything is fine', 'Alles in Ordnung'],
      [{ overall: 'syncing' }, 'Transferring', 'Überträgt'],
      [{ overall: 'syncing', pause_change: 'starting' }, 'Starting again', 'Läuft wieder an'],
      [{ overall: 'problem', problems: [conflict] }, 'One thing needs you', 'Eine Sache braucht dich'],
      [{ overall: 'paused', paused: true }, 'Paused until you resume', 'Pausiert, bis du fortsetzt'],
    ];
    await show(sum({}), list);
    for (const [over, en, de] of states) {
      summary.value = sum(over);
      for (const [lang, words] of [['en', en], ['de', de]] as const) {
        setLanguage(lang, '');
        await settle();
        expect(head()).toBe(words);
        expect(trayTooltip(overallState()).split('\n')[0]).toBe(`blackup – ${words}`);
        // and each pool in the tray's menu as in the sidebar and on its page
        expect(trayPools(list)[0]!.label).toBe(`docs – ${poolState(list[0]!, false).text}`);
      }
    }
  });

  it('without pools it offers both ways to one', async () => {
    await show(sum({ pools: 0 }), []);
    expect(screen.getByTestId('overall')).toHaveTextContent('No pools yet. Create one or join with a code.');
    const ways = () => ['overview-create', 'overview-join'].map((id) => screen.getByTestId(id).getAttribute('href'));
    expect(ways()).toEqual(['#/create', '#/join']);
    summary.value = sum({ pools: 0, overall: 'problem', alarms_unacked: 1, problems: [{ kind: 'alarm', count: 1 }] });
    await settle();
    expect(head()).toBe('One thing needs you');
    expect(screen.getByTestId('no-pools')).toHaveTextContent('No pools yet. Create one or join with a code.');
    expect(ways()).toEqual(['#/create', '#/join']);
  });

  it('a notice about an update stays above', async () => {
    connection.apiLevel = 4;
    fake.on('GET', '/v1/update', { enabled: true, current: 'v1.0.0', latest: 'v2.0.0', available: true });
    await show(sum());
    const notice = screen.getByTestId('update-available');
    expect(notice.compareDocumentPosition(screen.getByTestId('status-box')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
