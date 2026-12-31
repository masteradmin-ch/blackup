import type { AlarmView, PoolSummary } from './gen/model';
import type { Key } from './i18n/index.svelte';

/** Good to know only. Everything else is an alarm: only those count, so list and count agree. */
export function isHint(a: AlarmView): boolean {
  return a.severity !== 'alarm';
}

/** Where the cause of an alarm is solved, null if nowhere in this window. pools: those of this device. */
export function alarmTarget(a: AlarmView, pools: PoolSummary[]): { path: string; label: Key } | null {
  if (a.key.startsWith('backup:')) return { path: '/backup', label: 'notify.toBackup' };
  if (a.key.startsWith('pause:')) return a.on_hub ? null : { path: '/', label: 'notify.toOverview' }; // the hub is not resumed from here
  if (a.pool_id && pools.some((p) => p.id === a.pool_id)) return { path: `/pool/${encodeURIComponent(a.pool_id)}`, label: 'notify.toPool' };
  return null;
}

/** Counts as something that needs the user: hints never do, nor what is acknowledged or over. */
export function isOpen(a: AlarmView): boolean {
  return !isHint(a) && !a.acked && !a.resolved;
}
