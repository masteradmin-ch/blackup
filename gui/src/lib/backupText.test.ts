import { beforeEach, describe, expect, it } from 'vitest';
import type { AlarmView, BackupStatusView } from './gen/model';
import { backupFacts, backupState } from './backupText';
import { setLanguage } from './i18n/index.svelte';

const of = (state: string, o: Partial<BackupStatusView> = {}): BackupStatusView => ({
  pool: 'docs', pool_id: 'p1', state, enabled: true, on_change: true, archives: 1, last_files: 1, dedup_bytes: 2048, partial_sync: false, shrink_hold: false, ...o,
});
const alarm = { id: 'a', key: 'backup:p1:failing' } as AlarmView;
beforeEach(() => setLanguage('en', ''));

describe('backupState', () => {
  it.each([
    ['OK', 'ok', 'Backed up'], ['PENDING', 'down', 'Waiting for the next backup'], ['RUNNING', 'syncing', 'Backing up now'],
    ['FAILING', 'down', 'Failing'], ['CONFIG ERROR', 'down', 'Configuration error'], ['SUSPICIOUS', 'down', 'Needs a look'],
    ['DISABLED', 'paused', 'Backup off'], ['NEW ONE', 'down', 'NEW ONE'], ['', 'down', 'Unknown'],
  ])('%s without an alarm', (state, dot, text) => {
    expect(backupState(true, of(state), undefined, false)).toEqual({ dot, text });
  });

  it('an open alarm makes it a problem, with the state\'s own word only if that says so too', () => {
    expect(backupState(true, of('FAILING'), alarm, false)).toEqual({ dot: 'problem', text: 'Failing' });
    for (const s of ['OK', 'PENDING', 'RUNNING']) expect(backupState(true, of(s), alarm, false)).toEqual({ dot: 'problem', text: 'Needs you' });
  });

  it('switched off or never set up is not "backed up"', () => {
    expect(backupState(false, of('OK'), undefined, false)).toEqual({ dot: 'paused', text: 'Backup off' });
    expect(backupState(false, undefined, undefined, false)).toEqual({ dot: 'paused', text: 'Backup off' });
    expect(backupState(true, undefined, undefined, false)).toEqual({ dot: 'down', text: 'Unknown' });
  });

  it('the last known state never looks current, a known alarm stays one', () => {
    expect(backupState(true, of('OK'), undefined, true)).toEqual({ dot: 'down', text: 'Last known: Backed up' });
    expect(backupState(true, of('FAILING'), alarm, true)).toEqual({ dot: 'problem', text: 'Last known: Failing' });
  });
});

it('backupFacts: no sizes before the first backup', () => {
  expect(backupFacts(of('PENDING'))).toEqual(['No backup yet']);
  expect(backupFacts(of('OK', { last_success: '2026-10-10T09:00:00Z' })).join(' · ')).toMatch(/^Last backup: Oct 10, 2026.* · 1 archive · 1 file · 2 KiB stored$/);
});
