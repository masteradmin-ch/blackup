import type { AlarmView, PoolSummary } from './gen/model';
import { formatDate, t, type Key } from './i18n/index.svelte';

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

/** The daemon's title; the key is never shown. */
export function alarmTitle(a: AlarmView): string {
  return a.title.trim() || t('notify.untitled');
}

/** Counts as something that needs the user: hints never do, nor what is acknowledged or over. */
export function isOpen(a: AlarmView): boolean {
  return !isHint(a) && !a.acked && !a.resolved;
}

/**
 * An alarm's text with the start of its problem, if the daemon names it, in the reader's time (G13).
 * For the "not seen" hint (key stale:<device>) the start is when the device was last seen; its text
 * then only repeats that as an age for older readers, so it is left out.
 */
export function alarmText(a: AlarmView): string {
  if (!a.since) return a.text;
  const when = formatDate(a.since);
  if (a.key.startsWith('stale:')) return t('notify.lastSeen', { when });
  if (a.key === 'pause:device') return t('notify.pausedSince', { when, text: a.text }).trim();
  return a.text ? t('notify.problemSinceText', { when, text: a.text }) : t('notify.problemSince', { when });
}
