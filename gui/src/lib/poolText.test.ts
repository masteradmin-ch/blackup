import { beforeEach, describe, expect, it } from 'vitest';
import type { PoolSummary } from './gen/model';
import { connection, summary } from './stores/connection.svelte';
import { setLanguage } from './i18n/index.svelte';
import { _resetNeedsForTests, knowAlarms } from './needs.svelte';
import { isSyncing, overallState, poolSign, poolState, poolStateText, transferText } from './poolText';

const pool = (over: Partial<PoolSummary>): PoolSummary => ({
  id: 'p1', name: 'docs', path: '/d', status: 'member', open: true, members: 2, online: 1, state: 'idle',
  completion: 100, members_synced: 1, other_members: 1, member_list: [], keep_versions_s: 604800, ...over,
});

beforeEach(() => {
  setLanguage('en', '');
  _resetNeedsForTests();
  connection.state = 'up';
  summary.value = { overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] };
});

describe('poolText', () => {
  it('uses the same syncing rule as watch.Summarize', () => {
    expect(isSyncing(pool({}))).toBe(false);
    expect(isSyncing(pool({ completion: 99.5 }))).toBe(true);
    expect(isSyncing(pool({ state: 'syncing' }))).toBe(true);
    expect(isSyncing(pool({ state: 'sync-preparing' }))).toBe(true);
    expect(isSyncing(pool({ state: 'scanning' }))).toBe(false);
    expect(isSyncing(pool({ status: 'joining', completion: 0 }))).toBe(true);
    expect(isSyncing(pool({ status: 'leaving' }))).toBe(true);
    expect(isSyncing(pool({ status: 'rejected', completion: 0 }))).toBe(false);
    expect(isSyncing(pool({ state: 'unknown', completion: 0 }))).toBe(false);
  });

  it('describes the pool state', () => {
    expect(poolStateText(pool({}))).toBe('Up to date');
    expect(poolStateText(pool({ completion: 42.42 }))).toBe('Transferring (42%)');
    // finished files are not everything yet
    expect(poolStateText(pool({ completion: 99.99 }))).toBe('Transferring (99%)');
    expect(poolStateText(pool({ completion: 100, state: 'syncing' }))).toBe('Transferring (99%)');
    expect(poolStateText(pool({ error: 'folder missing' }))).toBe('Folder error');
    expect(poolStateText(pool({ status: 'joining' }))).toBe('Joining');
  });

  it('gives dot, words and sign that agree', () => {
    const conflict = { kind: 'conflict', pool_id: 'p1', pool: 'docs', count: 1 };
    const rows: [Partial<PoolSummary>, string, string, string][] = [
      [{}, 'ok', 'Up to date', ''],
      [{ completion: 64.9 }, 'syncing', 'Transferring (64%)', '64%'],
      [{ completion: 99.99 }, 'syncing', 'Transferring (99%)', '99%'],
      [{ completion: 100, state: 'syncing' }, 'syncing', 'Transferring (99%)', '99%'],
      [{ status: 'joining', completion: 0 }, 'syncing', 'Joining', '…'],
      [{ error: 'gone' }, 'problem', 'Folder error', '!'],
      [{ status: 'rejected' }, 'problem', 'Not admitted', '!'],
      [{ state: 'unknown', completion: 0 }, 'down', 'Unknown', '?'],
      [{ status: 'removed' }, 'down', 'Removed', '–'],
    ];
    for (const [over, dot, text, sign] of rows) expect(poolState(pool(over), false), JSON.stringify(over)).toEqual({ dot, text, sign });
    expect(poolState(pool({}), true)).toEqual({ dot: 'down', text: 'Unknown', sign: '?' });
    summary.value = { ...summary.value!, problems: [conflict] };
    for (const over of [{}, { completion: 64 }, { state: 'unknown' }]) {
      expect(poolState(pool(over), false)).toEqual({ dot: 'problem', text: 'Needs you', sign: '!' });
    }
    expect(poolState(pool({ error: 'gone' }), false).text).toBe('Folder error');
    expect(poolState(pool({ id: 'p2' }), false).dot).toBe('ok');
    expect(poolState(pool({}), true).dot).toBe('down');
    expect(poolSign('paused', pool({}))).toBe('‖');
  });

  it('paused: every pool says so, and what needs the user does not vanish', () => {
    const problems = [{ kind: 'conflict', pool_id: 'p3', pool: 'offers', count: 1 }];
    summary.value = { ...summary.value!, overall: 'paused', paused: true, problems };
    const paused = { dot: 'paused', text: 'Paused', sign: '‖' };
    const attention = { dot: 'problem', text: 'Paused, needs you', sign: '!' };
    const rows: [Partial<PoolSummary>, object][] = [
      [{ state: 'paused', completion: 0 }, paused],
      [{}, paused], // the list is older than the pause
      [{ completion: 64 }, paused],
      [{ state: 'unknown' }, paused],
      [{ status: 'joining' }, paused],
      [{ status: 'leaving' }, paused],
      [{ id: 'p3' }, attention],
      [{ error: 'gone' }, attention],
      [{ status: 'rejected' }, { dot: 'problem', text: 'Not admitted', sign: '!' }],
      [{ status: 'removed' }, { dot: 'down', text: 'Removed', sign: '–' }],
    ];
    for (const [over, want] of rows) expect(poolState(pool(over), false), JSON.stringify(over)).toEqual(want);
    expect(poolState(pool({}), true)).toEqual({ dot: 'down', text: 'Unknown', sign: '?' });
  });

  it('after the pause a list from before says nothing yet: not "0%"', () => {
    summary.value = { ...summary.value!, overall: 'syncing', pause_change: 'starting' };
    const old = pool({ state: 'paused', completion: 0 });
    expect(poolState(old, false)).toEqual({ dot: 'down', text: 'Unknown', sign: '?' });
    expect(isSyncing(old)).toBe(false);
    expect(transferText([old], 'syncing')).toBe('');
    expect(transferText([old], 'ok')).toBe('The state of some pools is not known right now.');
  });

  it('an alarm of the hub counts for its pool too', () => {
    knowAlarms({ alarms: [{ id: 'h1', key: 'k', severity: 'alarm', title: 'x', text: '', raised: '2026-10-14T21:02:00Z', on_hub: true, pool_id: 'p1' }] } as never);
    expect(poolState(pool({}), false)).toEqual({ dot: 'problem', text: 'Needs you', sign: '!' });
    expect(poolState(pool({ id: 'p2' }), false).dot).toBe('ok');
  });

  it('says what this device transfers, and that the rest is up to date only if it is', () => {
    const photos = pool({ id: 'p2', name: 'photos', completion: 64.9 });
    expect(transferText([pool({}), photos], 'problem')).toBe('photos is transferring, 64% done. Everything else is up to date.');
    expect(transferText([photos], 'syncing')).toBe('photos is transferring, 64% done.');
    for (const over of [{ error: 'gone' }, { state: 'unknown' }, { status: 'rejected' }]) {
      expect(transferText([pool(over), photos], 'problem'), JSON.stringify(over)).toBe('photos is transferring, 64% done.');
    }
    expect(transferText([pool({}), photos, pool({ id: 'p3', completion: 5 })], 'syncing')).toBe('2 pools are transferring. Everything else is up to date.');
    expect(transferText([pool({ status: 'joining', completion: 0 })], 'syncing')).toBe('docs: Joining.');
    expect(transferText([pool({ status: 'joining' }), pool({ status: 'leaving' })], 'syncing')).toBe('2 pools are being joined or left.');
    expect(transferText([pool({})], 'ok')).toBe('All pools are up to date on this device.');
    expect(transferText([pool({}), pool({ state: 'unknown', completion: 0 })], 'ok')).toBe('The state of some pools is not known right now.');
    expect(transferText([pool({ error: 'gone', completion: 5 })], 'problem')).toBe('');
    expect(transferText([], 'problem')).toBe('');
    // the summary is ahead of the list
    expect(transferText([pool({})], 'syncing')).toBe('');
    expect(transferText([photos], 'ok')).toBe('');
  });

  it('maps connection and summary to the overall state', () => {
    expect(overallState()).toBe('ok');
    summary.value = { ...summary.value!, overall: 'syncing' };
    expect(overallState()).toBe('syncing');
    knowAlarms({ alarms: [{ id: 'h1', key: 'k', severity: 'alarm', title: 'x', text: '', raised: '2026-10-14T21:02:00Z', on_hub: true }] } as never);
    expect(overallState()).toBe('problem');
    summary.value = { ...summary.value!, overall: 'paused' };
    expect(overallState()).toBe('paused');
    connection.state = 'down';
    expect(overallState()).toBe('down');
    connection.state = 'connecting';
    expect(overallState()).toBe('down');
  });
});
