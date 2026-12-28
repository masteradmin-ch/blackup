import { beforeEach, describe, expect, it } from 'vitest';
import type { AlarmView, PoolSummary } from './gen/model';
import { connection, summary } from './stores/connection.svelte';
import { formatDate, setLanguage } from './i18n/index.svelte';
import { alarmText, isSyncing, overallState, poolStateText, problemText } from './poolText';

const pool = (over: Partial<PoolSummary>): PoolSummary => ({
  id: 'p1', name: 'docs', path: '/d', status: 'member', open: true, members: 2, online: 1, state: 'idle',
  completion: 100, members_synced: 1, other_members: 1, ...over,
});

beforeEach(() => {
  setLanguage('en', '');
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
    expect(poolStateText(pool({}))).toBe('In sync');
    expect(poolStateText(pool({ completion: 42.42 }))).toBe('Syncing (42.4%)');
    expect(poolStateText(pool({ error: 'folder missing' }))).toBe('Folder error');
    expect(poolStateText(pool({ status: 'joining' }))).toBe('Joining');
  });

  it('describes problems with pool names and plural', () => {
    expect(problemText({ kind: 'conflict', pool: 'docs', pool_id: 'p1', count: 3, files: 2 })).toBe('docs: 2 files were changed on two devices');
    expect(problemText({ kind: 'conflict', pool: 'docs', pool_id: 'p1', count: 2 })).toBe('docs: 2 files were changed on two devices');
    expect(problemText({ kind: 'alarm', pool: 'docs', pool_id: 'p1', count: 1 })).toBe('docs: 1 unacknowledged alarm');
    expect(problemText({ kind: 'alarm', count: 3 })).toBe('This device: 3 unacknowledged alarms');
    expect(problemText({ kind: 'rejected', pool_id: 'p9' })).toBe('p9: this device was not admitted');
    expect(problemText({ kind: 'folder_error', pool: 'docs' })).toBe('docs: folder error');
  });

  it('maps connection and summary to the overall state', () => {
    expect(overallState()).toBe('ok');
    summary.value = { ...summary.value!, overall: 'problem' };
    expect(overallState()).toBe('problem');
    connection.state = 'down';
    expect(overallState()).toBe('down');
    connection.state = 'connecting';
    expect(overallState()).toBe('down');
  });
});

// G13: the start of an alarm's problem comes as a field and is shown in local time.
describe('alarmText', () => {
  const since = '2026-10-14T15:01:09Z';
  const a = (over: Partial<AlarmView>): AlarmView => ({
    id: 'a1', key: 'backup:p1:failing', severity: 'alarm', title: 'Backup of docs is failing', text: 'borg: connection closed',
    raised: '2026-10-14T21:02:00Z', ...over,
  });

  it('puts the start before the text, formatted for the reader', () => {
    expect(alarmText(a({ since }))).toBe(`Problem since ${formatDate(since)}: borg: connection closed`);
    expect(alarmText(a({ since, text: '' }))).toBe(`Problem since ${formatDate(since)}`);
    setLanguage('de', '');
    expect(alarmText(a({ since }))).toBe(`Problem seit ${formatDate(since)}: borg: connection closed`);
  });

  it('says when a device was last seen for the "not seen" hint, without its age text', () => {
    const hint = a({ key: 'stale:LAP', severity: 'hint', title: 'lap has not been seen for over 14 days', text: 'last seen 15 days ago', since });
    expect(alarmText(hint)).toBe(`Last seen ${formatDate(since)}`);
    setLanguage('de', '');
    expect(alarmText(hint)).toBe(`Zuletzt gesehen ${formatDate(since)}`);
    // an older hub sends no start: its text stands
    expect(alarmText({ ...hint, since: undefined, text: 'last seen 2026-10-05T12:00:00Z' })).toBe('last seen 2026-10-05T12:00:00Z');
  });

  it('keeps the text of an alarm without a start (older daemons, other checkers)', () => {
    expect(alarmText(a({}))).toBe('borg: connection closed');
    expect(alarmText(a({ text: 'since 2026-10-14T15:01:09Z: borg: connection closed' }))).toBe('since 2026-10-14T15:01:09Z: borg: connection closed');
  });
});
