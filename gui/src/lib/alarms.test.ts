import { expect, it } from 'vitest';
import type { AlarmView, PoolSummary } from './gen/model';
import { alarmTarget, isHint, isOpen } from './alarms';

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
