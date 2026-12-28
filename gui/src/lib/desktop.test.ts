import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from './ipc';
import { formatDate, setLanguage, t } from './i18n/index.svelte';
import { connection, summary } from './stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from './stores/topics.svelte';
import { _resetWatchForTests } from './stores/watch.svelte';
import type { AlarmView, NotifyStatusView, PoolSummary, WatchSummary } from './gen/model';
import { applySettings, initDesktop, newAlarms, refreshTray, trayPools, trayTooltip } from './desktop.svelte';

const pool = (id: string, name: string, over: Partial<PoolSummary> = {}): PoolSummary => ({
  id, name, path: '/d', status: 'member', open: true, members: 2, online: 1, state: 'idle', completion: 100,
  members_synced: 1, other_members: 1, ...over,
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
    expect(last.tooltip).toBe('blackup – Everything in sync');
    expect(last.texts).toEqual({ open: 'Open blackup', pools: 'Pools', start_daemon: 'Start daemon', quit: 'Quit' });
    expect(last.pools).toEqual([{ id: 'p1', label: 'docs – In sync' }]);
  });

  it('follows the connection and the summary', async () => {
    stop = await initDesktop();
    await settle();
    summary.value = conflictSum(1);
    await settle();
    expect(fake.trays.at(-1)!.state).toBe('problem');
    expect(fake.trays.at(-1)!.tooltip).toBe('blackup – Needs attention\ndocs: 1 file was changed on two devices');
    connection.state = 'down';
    await settle();
    expect(fake.trays.at(-1)!.state).toBe('down');
  });

  // G3: the window shows "Unknown" while the daemon is down; the tray menu must not claim "In sync"
  it('shows pool states as unknown while the daemon is not up', async () => {
    stop = await initDesktop();
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – In sync' }]);
    connection.state = 'down';
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – Unknown' }]);
    connection.state = 'connecting';
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – Unknown' }]);
    connection.state = 'up';
    await settle();
    expect(fake.trays.at(-1)!.pools).toEqual([{ id: 'p1', label: 'docs – In sync' }]);
  });

  it('re-sends texts when the language changes', async () => {
    stop = await initDesktop();
    await settle();
    setLanguage('de', '');
    await settle();
    expect(fake.trays.at(-1)!.texts.quit).toBe('Beenden');
  });

  it('pure helpers', () => {
    expect(trayTooltip('down')).toBe('blackup – Daemon not running');
    expect(trayPools([pool('p2', 'music', { completion: 50 })])).toEqual([{ id: 'p2', label: 'music – Syncing (50%)' }]);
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
    expect(fake.notified[3]!.body).toBe('2 more alarms need attention');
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
    expect(fake.notified.at(-1)).toEqual({ title: 'blackup', body: 'The daemon could not be started: no such file' });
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
