import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from './ipc';
import { formatDate, setLanguage, t } from './i18n/index.svelte';
import { connection, summary } from './stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from './stores/topics.svelte';
import { _resetWatchForTests, onWatchMsg } from './stores/watch.svelte';
import { _resetNeedsForTests, needs } from './needs.svelte';
import type { AlarmView, NotifyStatusView, PoolSummary, WatchSummary } from './gen/model';
import { applySettings, initDesktop, newAlarms, refreshTray, trayPools, trayTooltip } from './desktop.svelte';

const pool = (id: string, name: string, over: Partial<PoolSummary> = {}): PoolSummary => ({
  id, name, path: '/d', status: 'member', open: true, members: 2, online: 1, state: 'idle', completion: 100,
  members_synced: 1, other_members: 1, member_list: [], keep_versions_s: 604800, ...over,
});
const alarm = (id: string, over: Partial<AlarmView> = {}): AlarmView => ({
  id, key: `k-${id}`, severity: 'alarm', title: 'Backup of docs failing', text: 'borg: connection closed', raised: '2026-10-10T08:00:00Z', ...over,
});
const notifyView = (alarms: AlarmView[]): NotifyStatusView =>
  ({ channels: [], alarms, alarm_after_s: 21600, disk_min_free_pct: 10, remind_s: 0, stale: [] }) as unknown as NotifyStatusView;
const okSum: WatchSummary = { overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] };
const conflictSum = (count: number): WatchSummary => ({
  ...okSum, overall: 'problem', conflicts: count, problems: [{ kind: 'conflict', pool_id: 'p1', pool: 'docs', count }],
});

let fake: FakeIpc;
let stop: () => void = () => {};
beforeEach(() => {
  _resetTopicsForTests();
  _resetWatchForTests();
  _resetNeedsForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  summary.value = { ...okSum };
  fake.on('GET', '/v1/pools', [pool('p1', 'docs')]);
  fake.on('GET', '/v1/notify/status', notifyView([]));
});
afterEach(() => {
  stop();
  vi.useRealTimers();
  delete (document as unknown as Record<string, unknown>).visibilityState; // drop the per-test override
  _resetWatchForTests();
});

describe('tray', () => {
  it('pushes state, tooltip, translated texts and pool labels', async () => {
    stop = await initDesktop();
    await settle();
    const last = fake.trays.at(-1)!;
    expect(last.state).toBe('ok');
    expect(last.tooltip).toBe('blackup – Everything is fine');
    expect(last.texts).toEqual({ open: 'Open blackup', pools: 'Pools', start_daemon: 'Start blackup', quit: 'Quit',
      pause: 'Pause', pause_hour: 'For 1 hour', pause_morning: 'Until tomorrow morning', pause_open: 'Until I resume', resume: 'Resume' });
    expect(last.pools).toEqual([{ id: 'p1', label: 'docs – Up to date' }]);
  });

  it('follows the connection and the summary', async () => {
    stop = await initDesktop();
    await settle();
    summary.value = conflictSum(1);
    await settle();
    expect(fake.trays.at(-1)!.state).toBe('problem');
    expect(fake.trays.at(-1)!.tooltip).toBe('blackup – One thing needs you\n1 file in docs has several versions');
    connection.state = 'down';
    await settle();
    expect(fake.trays.at(-1)!.state).toBe('down');
  });

  // G3: the window shows "Unknown" while the daemon is down; the tray menu must not claim "Up to date"
  it('shows pool states as unknown while the daemon is not up', async () => {
    stop = await initDesktop();
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – Up to date' }]);
    connection.state = 'down';
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – Unknown' }]);
    connection.state = 'connecting';
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – Unknown' }]);
    connection.state = 'up';
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – Up to date' }]);
  });

  it('shows pool states as unknown when the list could not be loaded again', async () => {
    stop = await initDesktop();
    await settle();
    fake.fail('GET', '/v1/pools', { kind: 'internal', message: 'busy', code: null });
    await reloadTopics(['pools']);
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – Unknown' }]);
  });

  it('an alarm of the hub turns tray and badge within one refresh, and back once it is acknowledged', async () => {
    vi.useFakeTimers();
    stop = await initDesktop({ hubRefreshMs: 300_000 });
    await vi.advanceTimersByTimeAsync(0);
    expect(fake.trays.at(-1)!.state).toBe('ok');
    const hub = alarm('h1', { on_hub: true, pool_id: 'p1' });
    fake.on('GET', '/v1/notify/status', notifyView([hub]));
    await vi.advanceTimersByTimeAsync(300_000);
    expect(fake.trays.at(-1)).toMatchObject({
      state: 'problem', tooltip: 'blackup – One thing needs you\nOn the hub: Backup of docs failing', pools: [{ id: 'p1', label: 'docs – Needs you' }],
    });
    expect(needs.unacked).toBe(1);
    fake.on('GET', '/v1/notify/status', notifyView([{ ...hub, acked: '2026-10-10T09:00:00Z' }]));
    await vi.advanceTimersByTimeAsync(300_000);
    expect(fake.trays.at(-1)).toMatchObject({ state: 'ok', tooltip: 'blackup – Everything is fine' });
    expect(needs.unacked).toBe(0);
  });

  it('says "not running" even with known alarms of the hub', async () => {
    fake.on('GET', '/v1/notify/status', notifyView([alarm('h1', { on_hub: true })]));
    stop = await initDesktop();
    await settle();
    expect(fake.trays.at(-1)!.state).toBe('problem');
    connection.state = 'down';
    await settle();
    expect(fake.trays.at(-1)).toMatchObject({ state: 'down', tooltip: 'blackup – Not running' });
  });

  it('forgets the alarms of a hub that was changed elsewhere, at the next refresh', async () => {
    vi.useFakeTimers();
    fake.on('GET', '/v1/remote', { configured: true, target: 'one' });
    fake.on('GET', '/v1/notify/status', notifyView([alarm('h1', { on_hub: true })]));
    stop = await initDesktop({ hubRefreshMs: 300_000 });
    await vi.advanceTimersByTimeAsync(0);
    expect(fake.trays.at(-1)!.state).toBe('problem');
    fake.on('GET', '/v1/notify/status', { ...notifyView([]), hub_error: 'refused' });
    await vi.advanceTimersByTimeAsync(300_000);
    expect(fake.trays.at(-1)!.state).toBe('problem');
    fake.on('GET', '/v1/remote', { configured: true, target: 'two' });
    await vi.advanceTimersByTimeAsync(300_000);
    expect(fake.trays.at(-1)!.state).toBe('ok');
  });

  it('takes the hub\'s alarms too when its address cannot be read, for the hub known so far', async () => {
    vi.useFakeTimers();
    fake.on('GET', '/v1/remote', { configured: true, target: 'one' });
    stop = await initDesktop({ hubRefreshMs: 300_000 });
    await vi.advanceTimersByTimeAsync(0);
    fake.fail('GET', '/v1/remote', { kind: 'internal', message: 'busy', code: null });
    fake.on('GET', '/v1/notify/status', notifyView([alarm('h1', { on_hub: true })]));
    await vi.advanceTimersByTimeAsync(300_000);
    expect(needs.items.map((n) => n.text)).toEqual(['On the hub: Backup of docs failing']);
  });

  it('knows when the hub has not answered yet: until its answer or an error', async () => {
    fake.on('GET', '/v1/remote', { configured: true, target: 'one' });
    let answer!: (v: unknown) => void;
    let fail!: (e: unknown) => void;
    fake.on('GET', '/v1/notify/status', () => new Promise((ok, no) => { answer = ok; fail = no; }));
    stop = await initDesktop();
    await settle();
    expect(needs.askingHub).toBe(true);
    answer({ ...notifyView([]), hub_error: 'no route' });
    await settle();
    expect(needs.askingHub).toBe(false);
    void reloadTopics(['alarms']); // only the first one counts
    await settle();
    expect(needs.askingHub).toBe(false);
    fake.on('GET', '/v1/remote', { configured: true, target: 'two' });
    void reloadTopics(['alarms']);
    await settle();
    expect(needs.askingHub).toBe(true);
    fail({ kind: 'internal', message: 'busy', code: null });
    await settle();
    expect(needs.askingHub).toBe(false);
  });

  describe('the title of an own alarm', () => {
    let answer!: (v: unknown) => void;
    const event = (topics: string[]) => onWatchMsg({ type: 'event', event: { boot: 'b', rev: 2, topics, summary: summary.value! } } as never);
    beforeEach(async () => {
      vi.useFakeTimers();
      connection.boot = 'b';
      fake.on('GET', '/v1/notify/status', notifyView([alarm('a1', { pool_id: 'p1' })]));
      summary.value = { ...okSum, overall: 'problem', alarms_unacked: 1, problems: [{ kind: 'alarm', pool_id: 'p1', pool: 'docs', count: 1 }] };
      stop = await initDesktop({ hubRefreshMs: 300_000 });
      await vi.advanceTimersByTimeAsync(0);
      expect(needs.items[0]!.text).toBe('Backup of docs failing');
      fake.on('GET', '/v1/notify/status', () => new Promise((ok) => { answer = ok; }));
    });

    it('stays during the periodic refresh, also when that fails', async () => {
      const n = fake.count('GET', '/v1/notify/status');
      await vi.advanceTimersByTimeAsync(300_000);
      expect(fake.count('GET', '/v1/notify/status')).toBe(n + 1);
      expect(needs.items[0]!.text).toBe('Backup of docs failing');
      fake.fail('GET', '/v1/notify/status', { kind: 'internal', message: 'busy', code: null });
      await vi.advanceTimersByTimeAsync(300_000);
      expect(needs.items[0]!.text).toBe('Backup of docs failing');
    });

    it('gives way to the number after an alarms event, until the new list is there', async () => {
      void event(['pools']);
      await vi.advanceTimersByTimeAsync(0);
      expect(needs.items[0]!.text).toBe('Backup of docs failing');
      void event(['alarms']);
      await vi.advanceTimersByTimeAsync(0);
      expect(needs.items[0]!.text).toBe('docs: 1 open alarm');
      answer(notifyView([alarm('a2', { pool_id: 'p1', title: 'Another one' })]));
      await vi.advanceTimersByTimeAsync(0);
      expect(needs.items[0]!.text).toBe('Another one');
    });

    it('does so at once, even if the status has to be asked first', async () => {
      fake.on('GET', '/v1/status', () => new Promise(() => {}));
      connection.boot = 'before'; // a new start of blackup
      void event(['status']);
      await vi.advanceTimersByTimeAsync(0);
      expect(needs.items[0]!.text).toBe('docs: 1 open alarm');
    });
  });

  it('names the one file with two versions, and no longer when the list cannot be loaded', async () => {
    const side = { exists: true, size: 1, mtime: '2026-11-01T10:00:00Z' };
    fake.on('GET', '/v1/pools/p1/conflicts', { items: [{ path: 'a.sync-conflict-1.txt', current_path: 'x/a\nb.txt', origin: '', regular: true, copy: side, current: side }] });
    summary.value = conflictSum(1);
    stop = await initDesktop();
    await settle();
    expect(fake.trays.at(-1)!.tooltip.split('\n')).toEqual(['blackup – One thing needs you', 'a b.txt has two versions']);
    fake.fail('GET', '/v1/pools/p1/conflicts', { kind: 'internal', message: 'busy', code: null });
    await reloadTopics(['conflicts']);
    await settle();
    expect(fake.trays.at(-1)!.tooltip).toContain('1 file in docs has several versions');
  });

  it('paused: says until when, the pools too, and keeps what needs the user', async () => {
    connection.apiLevel = 5;
    stop = await initDesktop();
    await settle();
    expect(fake.trays.at(-1)!.canPause).toBe(true);
    summary.value = { ...conflictSum(1), overall: 'paused', paused: true };
    await settle();
    const last = fake.trays.at(-1)!;
    expect([last.state, last.canPause]).toEqual(['paused', true]);
    expect(last.tooltip).toBe('blackup – Paused until you resume\n1 file in docs has several versions');
    expect(last.pools).toEqual([{ id: 'p1', label: 'docs – Paused, needs you' }]);
    const until = new Date();
    until.setHours(23, 59, 0, 0);
    summary.value = { ...okSum, overall: 'paused', paused: true, paused_until: until.toISOString() };
    await settle();
    expect(fake.trays.at(-1)!.tooltip).toMatch(/^blackup – Paused until 11:59\sPM$/);
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – Paused' }]);
    summary.value = { ...okSum, overall: 'syncing', pause_change: 'starting' };
    await settle();
    expect(fake.trays.at(-1)!.tooltip).toBe('blackup – Starting again');
    summary.value = { ...okSum, overall: 'problem', pause_change: 'failed', problems: [{ kind: 'syncthing' }] };
    await settle();
    expect(fake.trays.at(-1)!.tooltip).toBe('blackup – One thing needs you\nSyncing did not start again after the pause');
  });

  it('an older blackup, or none, cannot pause', async () => {
    connection.apiLevel = 4;
    stop = await initDesktop();
    await settle();
    expect(fake.trays.at(-1)!.canPause).toBe(false);
    connection.apiLevel = 5;
    await settle();
    expect(fake.trays.at(-1)!.canPause).toBe(true);
    connection.state = 'down';
    await settle();
    expect(fake.trays.at(-1)!.canPause).toBe(false);
  });

  it('re-sends texts when the language changes', async () => {
    stop = await initDesktop();
    await settle();
    setLanguage('de', '');
    await settle();
    expect(fake.trays.at(-1)!.texts.quit).toBe('Beenden');
  });

  it('pure helpers', () => {
    expect(trayTooltip('down')).toBe('blackup – Not running');
    expect(trayPools([pool('p2', 'music', { completion: 50 })])).toEqual([{ id: 'p2', label: 'music – Transferring (50%)' }]);
    expect(trayPools([pool('p2', 'music', { state: 'unknown', completion: 0 })])).toEqual([{ id: 'p2', label: 'music – Unknown' }]);
    expect(trayPools([pool('p2', 'music', { completion: 50 })], true)).toEqual([{ id: 'p2', label: 'music – Unknown' }]);
  });
});

describe('notifications', () => {
  it('notifies a new unacknowledged alarm once, also across restarts', async () => {
    fake.on('GET', '/v1/notify/status', notifyView([alarm('a1'), alarm('a2', { acked: '2026-10-10T09:00:00Z' })]));
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toEqual([{ title: 'blackup: Backup of docs failing', body: 'borg: connection closed' }]);
    expect(fake.state.notified_alarms).toEqual(['a1']);
    await reloadTopics(['alarms']);
    await settle();
    expect(fake.notified).toHaveLength(1);
    stop();
    stop = await initDesktop(); // restart: state comes from gui-state.json
    await settle();
    expect(fake.notified).toHaveLength(1);
  });

  it('names the start of the problem in local time (G13)', async () => {
    fake.on('GET', '/v1/notify/status', notifyView([alarm('a1', { since: '2026-10-14T15:01:09Z' })]));
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toEqual([{ title: 'blackup: Backup of docs failing', body: `Problem since ${formatDate('2026-10-14T15:01:09Z')}: borg: connection closed` }]);
  });

  it('keys hub alarms separately from local ones and skips resolved ones', () => {
    const hub = alarm('a1', { on_hub: true });
    expect(newAlarms([hub], ['a1'])).toEqual([hub]);
    expect(newAlarms([hub], ['hub:a1'])).toEqual([]);
    expect(newAlarms([alarm('a3', { resolved: '2026-10-10T10:00:00Z' })], [])).toEqual([]);
  });

  it('never notifies hints', async () => {
    const hint = alarm('h1', { severity: 'hint' });
    expect(newAlarms([hint], [])).toEqual([]);
    fake.on('GET', '/v1/notify/status', notifyView([hint]));
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toHaveLength(0);
  });

  it('caps a burst at three alarms plus one summary', async () => {
    fake.on('GET', '/v1/notify/status', notifyView(['a', 'b', 'c', 'd', 'e'].map((id) => alarm(id))));
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toHaveLength(4);
    expect(fake.notified[3]!.title).toBe('blackup');
    expect(fake.notified[3]!.body).toBe('2 more alarms need you');
    expect(fake.state.notified_alarms).toHaveLength(5);
  });

  it('notifies new conflict copies per pool, once', async () => {
    summary.value = conflictSum(2);
    fake.on('GET', '/v1/pools/p1/conflicts', { files: ['a.sync-conflict-1.txt', 'b.sync-conflict-2.txt'] });
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toEqual([{ title: 'blackup: conflict in docs', body: '2 files were changed on two devices at the same time, e.g. a.sync-conflict-1.txt. Choose which versions to use.' }]);
    expect(fake.state.notified_conflicts).toEqual(['p1:a.sync-conflict-1.txt', 'p1:b.sync-conflict-2.txt']);
    await reloadTopics(['conflicts']);
    await settle();
    expect(fake.notified).toHaveLength(1);
  });

  it('does not notify known conflict copies again after a restart', async () => {
    summary.value = conflictSum(1);
    fake.on('GET', '/v1/pools/p1/conflicts', { files: ['a.sync-conflict-1.txt'] });
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toHaveLength(1);
    stop();
    _resetTopicsForTests();
    stop = await initDesktop(); // the persisted state is read back
    await settle();
    expect(fake.notified).toHaveLength(1);
  });

  it('forgets resolved conflict copies, so a returning one is news again', async () => {
    summary.value = conflictSum(1);
    fake.on('GET', '/v1/pools/p1/conflicts', { files: ['a.sync-conflict-1.txt'] });
    stop = await initDesktop();
    await settle();
    summary.value = { ...okSum };
    await reloadTopics(['conflicts']);
    await settle();
    expect(fake.state.notified_conflicts).toEqual([]);
    summary.value = conflictSum(1);
    await reloadTopics(['conflicts']);
    await settle();
    expect(fake.notified).toHaveLength(2);
  });

  it('keeps known conflicts while a restarted daemon has not looked yet', async () => {
    fake.state = { notified_alarms: [], notified_conflicts: ['p1:a.sync-conflict-1.txt'] };
    fake.on('GET', '/v1/pools/p1/conflicts', { files: ['a.sync-conflict-1.txt'] });
    summary.value = { ...okSum, conflicts_pending: true };
    stop = await initDesktop();
    await settle();
    expect(fake.state.notified_conflicts).toEqual(['p1:a.sync-conflict-1.txt']);
    summary.value = conflictSum(1);
    await reloadTopics(['conflicts']);
    await settle();
    expect(fake.notified).toHaveLength(0);
    summary.value = { ...okSum };
    await reloadTopics(['conflicts']);
    await settle();
    expect(fake.state.notified_conflicts).toEqual([]);
  });

  it('notifies per file, and not again for a further version or one known from v0.5', async () => {
    const item = (path: string, current_path: string) => ({
      path, current_path, origin: '', regular: true,
      copy: { exists: true, size: 1, mtime: '2026-11-01T10:00:00Z' }, current: { exists: true, size: 1, mtime: '2026-11-01T10:00:00Z' },
    });
    const a = [item('a.sync-conflict-1.txt', 'a.txt'), item('a.sync-conflict-2.txt', 'a.txt')];
    const b = [item('b.sync-conflict-1.txt', 'b.txt'), item('b.sync-conflict-2.txt', 'b.txt')];
    fake.state = { notified_alarms: [], notified_conflicts: ['p1:a.sync-conflict-1.txt'] };
    summary.value = conflictSum(4);
    fake.on('GET', '/v1/pools/p1/conflicts', { files: [], items: [...a, ...b] });
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toEqual([{ title: 'blackup: conflict in docs', body: 'b.txt was changed on two devices at the same time. Choose which version to use.' }]);
    expect([...fake.state.notified_conflicts].sort()).toEqual([...a, ...b].map((i) => `p1:${i.path}`).sort());
    fake.on('GET', '/v1/pools/p1/conflicts', { files: [], items: [...a, ...b, item('b.sync-conflict-3.txt', 'b.txt')] });
    await reloadTopics(['conflicts']);
    await settle();
    expect(fake.notified).toHaveLength(1);
    expect(fake.state.notified_conflicts).toContain('p1:b.sync-conflict-3.txt');
  });

  it('notifies each new version once, also after a restart of the app', async () => {
    connection.apiLevel = 4;
    const info = { enabled: true, current: 'v1.0.0', latest: 'v2.0.0', available: true };
    summary.value = { ...okSum };
    fake.on('GET', '/v1/update', info);
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toEqual([{ title: 'Version v2.0.0 is available', body: 'Open blackup to install it.' }]);
    stop();
    _resetTopicsForTests();
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toHaveLength(1);
    fake.on('GET', '/v1/update', { ...info, latest: 'v2.1.0' });
    await reloadTopics(['status']);
    await settle();
    expect(fake.notified).toHaveLength(2);
    fake.on('GET', '/v1/update', { ...info, latest: 'v2.2.0', enabled: false });
    await reloadTopics(['status']);
    await settle();
    expect(fake.notified).toHaveLength(2);
  });

  it('does not ask an old daemon about updates', async () => {
    connection.apiLevel = 3;
    summary.value = { ...okSum };
    stop = await initDesktop();
    await settle();
    expect(fake.count('GET', '/v1/update')).toBe(0);
  });

  it('notifies once with more than 1000 conflict copies, also after reloads', async () => {
    const files = Array.from({ length: 1001 }, (_, i) => `f${i}.sync-conflict-1.txt`);
    summary.value = conflictSum(files.length);
    fake.on('GET', '/v1/pools/p1/conflicts', { files });
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toHaveLength(1);
    expect(fake.notified[0]!.body).toMatch(/^1,000 files were changed on two devices/);
    expect(fake.state.notified_conflicts).toHaveLength(1000);
    await reloadTopics(['conflicts']);
    await settle();
    await reloadTopics(['conflicts']);
    await settle();
    expect(fake.notified).toHaveLength(1);
    expect(fake.state.notified_conflicts).toHaveLength(1000);
  });

  it('respects the notification toggles but still records what it saw', async () => {
    fake.settings.notify_alarms = false;
    fake.on('GET', '/v1/notify/status', notifyView([alarm('a1')]));
    stop = await initDesktop();
    await settle();
    expect(fake.notified).toHaveLength(0);
    expect(fake.state.notified_alarms).toEqual(['a1']);
    applySettings({ ...fake.settings, notify_alarms: true });
    fake.on('GET', '/v1/notify/status', notifyView([alarm('a1'), alarm('a9')]));
    await reloadTopics(['alarms']);
    await settle();
    expect(fake.notified.map((n) => n.body)).toEqual(['borg: connection closed']);
  });

  it('caps the remembered alarm keys at 1000', async () => {
    fake.state.notified_alarms = Array.from({ length: 1000 }, (_, i) => `old${i}`);
    fake.on('GET', '/v1/notify/status', notifyView([alarm('new')]));
    stop = await initDesktop();
    await settle();
    expect(fake.state.notified_alarms).toHaveLength(1000);
    expect(fake.state.notified_alarms.at(-1)).toBe('new');
    expect(fake.state.notified_alarms[0]).toBe('old1');
  });
});

describe('startup and tray events', () => {
  it('writes the settings once so the autostart entry exists after the first start', async () => {
    stop = await initDesktop();
    expect(fake.settingsWrites).toHaveLength(1);
  });

  // Final review I1: a failing settings write (or state read) at start must
  // not leave the tray, the notifications and the tray menu unwired.
  it('a failing setSettings or getState at start still wires tray, notifications and menu', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    fake.setSettings = async () => { throw { kind: 'usage', message: 'cannot write the autostart entry', code: null }; };
    fake.getState = async () => { throw { kind: 'internal', message: 'broken', code: null }; };
    fake.on('GET', '/v1/notify/status', notifyView([alarm('a1')]));
    stop = await initDesktop();
    await settle();
    expect(fake.trays.at(-1)!.state).toBe('ok');
    expect(fake.notified).toEqual([{ title: 'blackup: Backup of docs failing', body: 'borg: connection closed' }]);
    fake.tray({ kind: 'pool', id: 'p1' });
    expect(location.hash).toBe('#/pool/p1');
    expect(warn).toHaveBeenCalled();
    warn.mockRestore();
  });

  it('routes tray clicks', async () => {
    stop = await initDesktop();
    fake.tray({ kind: 'pool', id: 'Müller' });
    expect(location.hash).toBe('#/pool/Mu%CC%88ller');
    fake.tray({ kind: 'open' });
    expect(location.hash).toBe('#/');
  });

  it('starts the daemon from the tray and reports a failure as notification', async () => {
    fake.startError = { kind: 'internal', message: 'no such file', code: null };
    stop = await initDesktop();
    fake.tray({ kind: 'start-daemon' });
    await settle();
    expect(fake.startCalls).toBe(1);
    expect(fake.notified.at(-1)).toEqual({ title: 'blackup', body: 'blackup could not be started: no such file' });
  });

  it('pauses and resumes from the tray', async () => {
    fake.on('POST', '/v1/pause', { paused: true }).on('POST', '/v1/resume', { paused: false });
    stop = await initDesktop();
    await settle();
    fake.calls = [];
    fake.tray({ kind: 'pause', choice: 'open' });
    fake.tray({ kind: 'pause', choice: 'open' });
    await settle();
    fake.tray({ kind: 'pause', choice: 'hour' });
    await settle();
    fake.tray({ kind: 'resume' });
    await settle();
    expect(fake.calls.map((c) => [c.path, c.body])).toEqual([
      ['/v1/pause', {}], ['/v1/pause', { until: expect.any(String) }], ['/v1/resume', undefined],
    ]);
    expect(fake.notified).toEqual([]);
  });

  it('says so when pausing or resuming from the tray did not work: nobody sees the window', async () => {
    fake.fail('POST', '/v1/pause', { kind: 'internal', message: 'disk full', code: null });
    fake.fail('POST', '/v1/resume', { kind: 'internal', message: 'disk full', code: null });
    stop = await initDesktop();
    fake.tray({ kind: 'pause', choice: 'morning' });
    await settle();
    fake.tray({ kind: 'resume' });
    await settle();
    fake.on('POST', '/v1/resume', { paused: false, pause_change: 'failed', pause_error: 'exit status 1' });
    fake.tray({ kind: 'resume' });
    await settle();
    fake.on('POST', '/v1/resume', { paused: false, pause_change: 'failed' });
    fake.tray({ kind: 'resume' });
    await settle();
    fake.on('POST', '/v1/resume', { paused: false, pause_change: 'starting' }); // takes longer: no news
    fake.tray({ kind: 'resume' });
    await settle();
    expect(fake.notified).toEqual([
      { title: 'blackup', body: 'Syncing could not be paused: disk full' },
      { title: 'blackup', body: 'Syncing could not be resumed: disk full' },
      { title: 'blackup', body: 'Syncing did not start again after the pause. blackup keeps trying. If it stays like this, restart the device. Reason: exit status 1' },
      { title: 'blackup', body: 'Syncing did not start again after the pause. blackup keeps trying. If it stays like this, restart the device.' },
    ]);
  });

  it('refreshes alarms (incl. hub alarms) every 5 min, also while the window is hidden', async () => {
    // tray-only users must get desktop notifications for hub alarms too
    vi.useFakeTimers();
    stop = await initDesktop({ hubRefreshMs: 300_000 });
    await vi.advanceTimersByTimeAsync(0);
    const before = fake.count('GET', '/v1/notify/status');
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true });
    await vi.advanceTimersByTimeAsync(300_000);
    expect(fake.count('GET', '/v1/notify/status')).toBe(before + 1);
    connection.state = 'down';
    await vi.advanceTimersByTimeAsync(300_000);
    expect(fake.count('GET', '/v1/notify/status')).toBe(before + 1); // not while the daemon is down
  });

  it('the tick turns a GUI stuck in connecting into down when the daemon died', async () => {
    vi.useFakeTimers();
    connection.state = 'connecting'; // starting timer already stopped
    fake.fail('GET', '/v1/status', { kind: 'unreachable', message: 'no socket', code: null });
    stop = await initDesktop({ hubRefreshMs: 300_000 });
    await vi.advanceTimersByTimeAsync(300_000);
    expect(connection.state).toBe('down');
    expect(connection.reason).toBe('unreachable');
  });

  it('the tick leaves a connecting GUI alone while the daemon is still starting', async () => {
    vi.useFakeTimers();
    connection.state = 'connecting';
    fake.fail('GET', '/v1/status', { kind: 'starting', message: 'starting', code: null });
    stop = await initDesktop({ hubRefreshMs: 300_000 });
    await vi.advanceTimersByTimeAsync(300_000);
    expect(connection.state).toBe('connecting');
  });

  it('refreshTray re-sends the tray once, in the current language', async () => {
    stop = await initDesktop();
    await settle();
    const n = fake.trays.length;
    await refreshTray();
    expect(fake.trays).toHaveLength(n + 1);
    expect(fake.trays.at(-1)?.texts.quit).toBe(t('tray.quit'));
  });
});
