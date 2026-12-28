import type { AlarmView, PoolSummary, WatchProblem } from './gen/model';
import type { TrayState } from './ipc';
import { formatDate, formatPercent, t, type Key } from './i18n/index.svelte';
import { connection, summary } from './stores/connection.svelte';

/** Same rule as watch.Summarize in the daemon (plan "Cross-Task Interfaces"). */
export function isSyncing(p: PoolSummary): boolean {
  if (p.status === 'joining' || p.status === 'leaving') return true;
  if (p.status !== 'member' || p.state === 'unknown') return false; // unknown: status query failed, no evidence of syncing
  return p.completion < 100 || p.state === 'syncing' || p.state === 'sync-preparing';
}

export function poolStateText(p: PoolSummary): string {
  if (p.status !== 'member') return t(`pool.status.${p.status}` as Key);
  if (p.error) return t('pool.state.error');
  if (isSyncing(p)) return t('pool.state.syncing', { percent: formatPercent(p.completion) });
  return t('pool.state.synced');
}

export function problemText(p: WatchProblem): string {
  const pool = p.pool || p.pool_id || '';
  const count = p.count ?? 0;
  switch (p.kind) {
    case 'alarm':
      return pool ? t('problem.alarm', { pool, count }) : t('problem.alarmDevice', { count });
    case 'conflict':
      return t('problem.conflict', { pool, count: p.files || count }); // before API level 4 only the versions are counted
    case 'folder_error':
      return t('problem.folder_error', { pool });
    case 'rejected':
      return t('problem.rejected', { pool });
    default:
      return `${pool}: ${p.kind}`;
  }
}

/**
 * Tray and overview state: "down" until the daemon answered the watch.
 * While connecting this is "down" too (accepted, P-M55).
 */
export function overallState(): TrayState {
  if (connection.state !== 'up' || !summary.value) return 'down';
  const o = summary.value.overall;
  return o === 'problem' || o === 'syncing' ? o : 'ok';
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
  return a.text ? t('notify.problemSinceText', { when, text: a.text }) : t('notify.problemSince', { when });
}
