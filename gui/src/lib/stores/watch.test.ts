import { beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeIpc, settle } from '../../test/fakeIpc';
import { setIpc } from '../ipc';
import type { WatchEvent } from '../gen/model';
import { canAct, connection, summary } from './connection.svelte';
import { _resetTopicsForTests, topicStore } from './topics.svelte';
import { DAEMON_STARTING } from '../api';
import { requestPause } from '../pause';
import { _resetWatchForTests, onWatchMsg, recheckDaemon, startWatch } from './watch.svelte';

const sum = { overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] };
const ev = (boot: string, rev: number, topics: string[]): WatchEvent => ({ boot, rev, topics, summary: { ...sum } });

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  _resetWatchForTests();
  fake = new FakeIpc();
  fake.on('GET', '/v1/status', { api_level: 2, pools: [] });
  setIpc(fake);
});

describe('watch', () => {
  it('starts as connecting and goes up on the first event', async () => {
    await startWatch();
    expect(connection.state).toBe('connecting');
    fake.emit({ type: 'event', event: ev('b1', 1, ['status', 'pools', 'conflicts', 'alarms', 'backup']) });
    await settle();
    expect(connection.state).toBe('up');
    expect(connection.boot).toBe('b1');
    expect(connection.apiLevel).toBe(2);
    expect(summary.value?.overall).toBe('ok');
    expect(canAct()).toBe(true);
  });

  it('reloads only the stores whose topic changed', async () => {
    const pools = vi.fn().mockResolvedValue([]);
    const alarms = vi.fn().mockResolvedValue([]);
    topicStore('pools', pools);
    topicStore('alarms', alarms);
    await onWatchMsg({ type: 'event', event: ev('b1', 1, ['status', 'pools', 'conflicts', 'alarms', 'backup']) });
    await settle();
    pools.mockClear();
    alarms.mockClear();
    await onWatchMsg({ type: 'event', event: ev('b1', 2, ['pools']) });
    expect(pools).toHaveBeenCalledTimes(1);
    expect(alarms).not.toHaveBeenCalled();
  });

  it('reloads everything and re-reads the status on a new boot', async () => {
    const alarms = vi.fn().mockResolvedValue([]);
    topicStore('alarms', alarms);
    await onWatchMsg({ type: 'event', event: ev('b1', 5, ['status']) });
    await settle();
    alarms.mockClear();
    const statusCalls = fake.count('GET', '/v1/status');
    await onWatchMsg({ type: 'event', event: ev('b2', 1, ['pools']) });
    expect(alarms).toHaveBeenCalledTimes(1);
    expect(fake.count('GET', '/v1/status')).toBe(statusCalls + 1);
    expect(connection.boot).toBe('b2');
  });

  it('a wish of before is sent again once the pause has changed, also while its answer is out', async () => {
    fake.on('POST', '/v1/pause', () => new Promise(() => {}));
    const paused = (yes: boolean): WatchEvent => ({ ...ev('b1', yes ? 2 : 3, []), summary: { ...sum, overall: yes ? 'paused' : 'ok', paused: yes } });
    await onWatchMsg({ type: 'event', event: ev('b1', 1, []) });
    void requestPause('open');
    await onWatchMsg({ type: 'event', event: ev('b1', 1, ['pools']) }); // says nothing about the pause
    void requestPause('open');
    expect(fake.count('POST', '/v1/pause')).toBe(1);
    await onWatchMsg({ type: 'event', event: paused(true) });
    await onWatchMsg({ type: 'event', event: paused(false) }); // resumed on the command line
    void requestPause('open');
    expect(fake.count('POST', '/v1/pause')).toBe(2);
  });

  it('a second event during the first status check does not swallow the full reload', async () => {
    const [pools, alarms] = [vi.fn().mockResolvedValue([]), vi.fn().mockResolvedValue([])];
    topicStore('pools', pools);
    topicStore('alarms', alarms);
    let release!: () => void;
    fake.on('GET', '/v1/status', () => new Promise((r) => { release = () => r({ api_level: 2, pools: [] }); }));
    const first = onWatchMsg({ type: 'event', event: ev('b1', 1, ['status']) });
    await settle();
    fake.on('GET', '/v1/status', { api_level: 2, pools: [] });
    await onWatchMsg({ type: 'event', event: ev('b1', 2, ['conflicts']) });
    release();
    await first;
    expect(pools).toHaveBeenCalledTimes(1);
    expect(alarms).toHaveBeenCalledTimes(1);
    // done: later events reload only their own topics again
    await onWatchMsg({ type: 'event', event: ev('b1', 3, ['pools']) });
    expect(pools).toHaveBeenCalledTimes(2);
    expect(alarms).toHaveBeenCalledTimes(1);
  });

  it('nor do the topics of an event get lost that waits for the level', async () => {
    fake.fail('GET', '/v1/status', { kind: 'timeout', message: 'slow', code: null });
    await onWatchMsg({ type: 'event', event: ev('b1', 1, ['status']) });
    const [pools, alarms] = [vi.fn().mockResolvedValue([]), vi.fn().mockResolvedValue([])];
    topicStore('pools', pools);
    topicStore('alarms', alarms);
    await settle();
    pools.mockClear();
    alarms.mockClear();
    fake.on('GET', '/v1/status', { api_level: 2, pools: [] });
    await Promise.all([
      onWatchMsg({ type: 'event', event: ev('b1', 2, ['pools']) }), onWatchMsg({ type: 'event', event: ev('b1', 3, ['alarms']) }),
    ]);
    expect(pools).toHaveBeenCalledTimes(1);
    expect(alarms).toHaveBeenCalledTimes(1);
  });

  it('a too-old daemon is asked for everything once it is up', async () => {
    const pools = vi.fn().mockResolvedValue([]);
    topicStore('pools', pools);
    fake.on('GET', '/v1/status', { pools: [] });
    await onWatchMsg({ type: 'down', code: 'error', reason: 'not_found: 404' });
    expect(pools).toHaveBeenCalledTimes(1);
    await onWatchMsg({ type: 'down', code: 'error', reason: 'not_found: 404' });
    expect(pools).toHaveBeenCalledTimes(1);
  });

  it('also when it was still starting', async () => {
    const pools = vi.fn().mockResolvedValue([]);
    topicStore('pools', pools);
    await onWatchMsg({ type: 'down', code: 'error', reason: DAEMON_STARTING });
    fake.on('GET', '/v1/status', { pools: [] });
    await recheckDaemon();
    expect(connection.state).toBe('up');
    expect(pools).toHaveBeenCalledTimes(1);
  });

  it('shows down and stays down while reconnect attempts run', async () => {
    fake.fail('GET', '/v1/status', { kind: 'unreachable', message: 'no socket', code: null });
    await onWatchMsg({ type: 'down', code: 'unreachable', reason: 'connection refused' });
    expect(connection.state).toBe('down');
    expect(connection.reason).toBe('unreachable'); // G5: a code the banner translates, not the shell's English text
    await onWatchMsg({ type: 'connecting' });
    expect(connection.state).toBe('down');
    expect(canAct()).toBe(false);
  });

  it('a reachable daemon without watch is reported as too old, not down', async () => {
    fake.on('GET', '/v1/status', { pools: [] }); // pre-Phase-4 daemon: no api_level
    await onWatchMsg({ type: 'down', code: 'error', reason: 'not_found: 404' });
    expect(connection.state).toBe('up');
    expect(connection.apiLevel).toBe(1);
    expect(canAct()).toBe(false);
  });

  it('a reachable current daemon whose stream dropped stays down until the next event', async () => {
    await onWatchMsg({ type: 'down', code: 'closed', reason: 'stream ended' });
    expect(connection.state).toBe('down');
  });

  it('a daemon that is still starting is connecting, not down', async () => {
    await onWatchMsg({ type: 'down', code: 'error', reason: `internal: ${DAEMON_STARTING}` });
    expect(connection.state).toBe('connecting');
    expect(connection.reason).toBe('');
  });

  it('a status call answered "starting" keeps connecting', async () => {
    fake.fail('GET', '/v1/status', { kind: 'internal', message: DAEMON_STARTING, code: null });
    await onWatchMsg({ type: 'down', code: 'error', reason: 'unavailable' });
    expect(connection.state).toBe('connecting');
  });

  it('retries the status on the next event while the api level is unknown', async () => {
    fake.fail('GET', '/v1/status', { kind: 'unreachable', message: 'no socket', code: null });
    await onWatchMsg({ type: 'event', event: ev('b1', 1, ['status']) });
    expect(connection.apiLevel).toBeNull();
    expect(canAct()).toBe(false);
    fake.on('GET', '/v1/status', { api_level: 2, version: '0.4.0', pools: [] });
    await onWatchMsg({ type: 'event', event: ev('b1', 2, ['pools']) });
    expect(connection.apiLevel).toBe(2);
    expect(connection.daemonVersion).toBe('0.4.0');
  });

  it('a too-old daemon that stops later turns down on the re-check', async () => {
    fake.on('GET', '/v1/status', { version: 'blackup v0.3.0', pools: [] });
    await onWatchMsg({ type: 'down', code: 'error', reason: 'not_found: 404' });
    expect(connection.state).toBe('up');
    expect(connection.daemonVersion).toBe('v0.3.0');
    await recheckDaemon();
    expect(connection.state).toBe('up');
    fake.fail('GET', '/v1/status', { kind: 'unreachable', message: 'no socket', code: null });
    await recheckDaemon();
    expect(connection.state).toBe('down');
    expect(connection.reason).toBe('unreachable');
  });

  it('the re-check leaves a current daemon alone', async () => {
    await onWatchMsg({ type: 'event', event: ev('b1', 1, ['status']) });
    fake.fail('GET', '/v1/status', { kind: 'unreachable', message: 'x', code: null });
    await recheckDaemon();
    expect(connection.state).toBe('up');
  });

  it('a daemon that exits while starting turns down on the re-check', async () => {
    await onWatchMsg({ type: 'down', code: 'error', reason: `internal: ${DAEMON_STARTING}` });
    expect(connection.state).toBe('connecting');
    fake.fail('GET', '/v1/status', { kind: 'unreachable', message: 'no socket', code: null });
    await recheckDaemon();
    expect(connection.state).toBe('down');
    expect(connection.reason).toBe('unreachable');
  });

  it('a failed re-check maps the error kind to a down code', async () => {
    for (const [kind, code] of [['unreachable', 'unreachable'], ['timeout', 'no_answer'], ['internal', 'error']] as const) {
      _resetWatchForTests();
      fake.on('GET', '/v1/status', { version: '0.3.0', pools: [] });
      await onWatchMsg({ type: 'down', code: 'error', reason: 'not_found: 404' });
      fake.fail('GET', '/v1/status', { kind, message: 'English detail', code: null });
      await recheckDaemon();
      expect(connection.state, kind).toBe('down');
      expect(connection.reason, kind).toBe(code);
    }
  });

  it('re-checks a starting daemon by timer', async () => {
    vi.useFakeTimers();
    try {
      await onWatchMsg({ type: 'down', code: 'error', reason: DAEMON_STARTING });
      fake.fail('GET', '/v1/status', { kind: 'unreachable', message: 'gone', code: null });
      await vi.advanceTimersByTimeAsync(3100);
      expect(connection.state).toBe('down');
    } finally {
      vi.useRealTimers();
    }
  });

  it('a stale down handler never moves an up connection back', async () => {
    let release!: () => void;
    fake.on('GET', '/v1/status', () => new Promise((r) => { release = () => r({ api_level: 2, pools: [] }); }));
    const slow = onWatchMsg({ type: 'down', code: 'closed', reason: 'stream ended' });
    await settle();
    fake.on('GET', '/v1/status', { api_level: 2, pools: [] });
    await onWatchMsg({ type: 'event', event: ev('b1', 1, ['status']) });
    expect(connection.state).toBe('up');
    release();
    await slow;
    expect(connection.state).toBe('up');
  });

  it('does not show down before the status check answers', async () => {
    let release!: () => void;
    fake.on('GET', '/v1/status', () => new Promise((r) => { release = () => r({ pools: [] }); }));
    const p = onWatchMsg({ type: 'down', code: 'error', reason: 'not_found: 404' });
    await settle();
    expect(connection.state).not.toBe('down');
    release();
    await p;
    expect(connection.state).toBe('up');
    expect(connection.apiLevel).toBe(1);
  });

  it('re-reads the level on an event while the daemon was too old', async () => {
    fake.on('GET', '/v1/status', { pools: [] });
    await onWatchMsg({ type: 'down', code: 'error', reason: 'not_found: 404' });
    expect(connection.apiLevel).toBe(1);
    fake.on('GET', '/v1/status', { api_level: 2, pools: [] });
    await onWatchMsg({ type: 'event', event: ev('b1', 1, ['status']) });
    await onWatchMsg({ type: 'event', event: ev('b1', 2, ['pools']) });
    expect(connection.apiLevel).toBe(2);
    expect(canAct()).toBe(true);
  });

  it('a connecting message does not cancel a pending down', async () => {
    let fail!: () => void;
    fake.on('GET', '/v1/status', () => new Promise((_, rej) => { fail = () => rej({ kind: 'unreachable', message: 'no socket', code: null }); }));
    const p = onWatchMsg({ type: 'down', code: 'unreachable', reason: 'connection refused' });
    await settle();
    await onWatchMsg({ type: 'connecting' });
    fail();
    await p;
    expect(connection.state).toBe('down');
    expect(connection.reason).toBe('unreachable');
  });

  it('stops polling a starting daemon once status answers with a sufficient level', async () => {
    await onWatchMsg({ type: 'down', code: 'error', reason: DAEMON_STARTING });
    await recheckDaemon();
    const n = fake.count('GET', '/v1/status');
    await recheckDaemon();
    expect(fake.count('GET', '/v1/status')).toBe(n);
    expect(connection.state).toBe('connecting');
  });
});
