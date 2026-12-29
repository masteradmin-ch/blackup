import { beforeEach, describe, expect, it } from 'vitest';
import type { AlarmView, PoolSummary } from './gen/model';
import { formatDate, setLanguage } from './i18n/index.svelte';
import { alarmTarget, alarmText, alarmTitle, isHint, isOpen } from './alarms';

// G13: the start of an alarm's problem comes as a field and is shown in local time.
describe('alarmText', () => {
  beforeEach(() => setLanguage('en', ''));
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

it('alarmTitle: a readable text for an alarm without a title, never its key', () => {
  const a: AlarmView = { id: 'a1', key: 'quota:future', severity: 'alarm', title: 'Quota reached', text: '', raised: '2026-10-14T21:02:00Z' };
  expect(alarmTitle(a)).toBe('Quota reached');
  expect(alarmTitle({ ...a, title: ' ' })).toBe('Something needs you');
});

it('alarmTarget: to where the cause is solved, and nowhere rather than to a dead end', () => {
  const a: AlarmView = { id: 'a1', key: 'k', severity: 'alarm', title: 'x', text: '', raised: '2026-10-14T21:02:00Z' };
  const pools = [{ id: 'p/1' }] as PoolSummary[];
  const to = (over: Partial<AlarmView>) => alarmTarget({ ...a, ...over }, pools);
  expect(to({ key: 'backup:p/1:failing', pool_id: 'p/1' })).toEqual({ path: '/backup', label: 'notify.toBackup' });
  expect(to({ key: 'backup:hub', on_hub: true })).toEqual({ path: '/backup', label: 'notify.toBackup' });
  expect(to({ key: 'pause:syncthing' })).toEqual({ path: '/', label: 'notify.toOverview' });
  expect(to({ key: 'pause:syncthing', on_hub: true })).toBeNull(); // from here it cannot be resumed
  expect(to({ key: 'folder:x', pool_id: 'p/1' })).toEqual({ path: '/pool/p%2F1', label: 'notify.toPool' });
  expect(to({ key: 'folder:x', pool_id: 'p/1', on_hub: true })).toEqual({ path: '/pool/p%2F1', label: 'notify.toPool' });
  expect(to({ key: 'folder:x', pool_id: 'only-on-the-hub', on_hub: true })).toBeNull();
  expect(to({ key: 'disk:low' })).toBeNull();
});

it('isHint: all that is not an alarm, so that nothing is listed as an alarm and not counted', () => {
  const a: AlarmView = { id: 'a1', key: 'k', severity: 'alarm', title: 'x', text: '', raised: '2026-10-14T21:02:00Z' };
  expect([a, { ...a, severity: 'hint' }, { ...a, severity: 'notice' }].map(isHint)).toEqual([false, true, true]);
});

it('isOpen: neither hints nor what is acknowledged or over', () => {
  const a: AlarmView = { id: 'a1', key: 'k', severity: 'alarm', title: 'x', text: '', raised: '2026-10-14T21:02:00Z' };
  expect(isOpen(a)).toBe(true);
  for (const over of [{ severity: 'hint' }, { acked: a.raised }, { resolved: a.raised }]) expect(isOpen({ ...a, ...over })).toBe(false);
});
