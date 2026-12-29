import type { PoolSummary } from './gen/model';
import type { TrayState } from './ipc';
import { formatPercent, t, type Key } from './i18n/index.svelte';
import { needs } from './needs.svelte';
import { pausedText, pausePhase } from './pause';
import { maybeRemoved } from './poolReason';
import { connection, summary } from './stores/connection.svelte';

/**
 * Whether the pool's state is known. "paused" in a list from before the pause
 * ended says nothing about now; what is true during it says poolState.
 */
export function isUnknown(p: PoolSummary): boolean {
  return p.state === 'unknown' || p.state === 'paused';
}

/** Same rule as watch.Summarize in the daemon (plan "Cross-Task Interfaces"). */
export function isSyncing(p: PoolSummary): boolean {
  if (p.status === 'joining' || p.status === 'leaving') return true;
  if (p.status !== 'member' || isUnknown(p)) return false; // no evidence of syncing
  return p.completion < 100 || p.state === 'syncing' || p.state === 'sync-preparing';
}

/** Rounded down, and never 100 while something is still to do. */
export function wholePercent(completion: number): number {
  return Math.min(99, Math.floor(completion));
}

export function syncPercent(p: PoolSummary): string {
  return formatPercent(wholePercent(p.completion));
}

export function poolStateText(p: PoolSummary): string {
  if (maybeRemoved(p)) return t('pool.state.maybeRemoved');
  if (p.status !== 'member') return t(`pool.status.${p.status}` as Key);
  if (p.error) return t('pool.state.error');
  if (isUnknown(p)) return t('pool.state.unknown');
  if (isSyncing(p)) return t('pool.state.syncing', { percent: syncPercent(p) });
  return t('pool.state.synced');
}

/** The state as a short sign, so that it does not hang on the dot's colour; nothing when in sync. */
export function poolSign(dot: TrayState, p: PoolSummary): string {
  switch (dot) {
    case 'problem': return '!';
    case 'paused': return '‖';
    case 'syncing': return p.status === 'member' ? syncPercent(p) : '…'; // no percent while joining or leaving
    case 'down': return p.status === 'removed' ? '–' : '?';
    default: return '';
  }
}

export interface PoolState { dot: TrayState; text: string; sign: string }

/** What sidebar, board and tray say about a pool. stale: the state is only the last known one. */
export function poolState(p: PoolSummary, stale: boolean): PoolState {
  const as = (dot: TrayState, text: string): PoolState => ({ dot, text, sign: poolSign(dot, stale ? { ...p, status: 'member' } : p) });
  if (stale) return as('down', t('pool.state.unknown'));
  if (p.status === 'rejected') return as('problem', poolStateText(p));
  const paused = pausePhase() === 'paused' && p.status !== 'removed';
  const needed = needs.items.some((n) => n.poolId === p.id);
  if (paused) return p.error || needed ? as('problem', t('pool.state.pausedProblem')) : as('paused', t('board.paused'));
  if (p.error) return as('problem', poolStateText(p));
  if (needed) return as('problem', t('overall.problem'));
  if (p.status === 'removed' || (p.status === 'member' && isUnknown(p))) return as('down', poolStateText(p));
  return as(isSyncing(p) ? 'syncing' : 'ok', poolStateText(p));
}

/**
 * One line on what this device transfers and whether the rest is up to date;
 * '' if there is nothing certain to say. The summary may be ahead of the pool
 * list for a moment, so a line that contradicts the state is left out.
 */
export function transferText(pools: PoolSummary[], state: TrayState): string {
  const busy = pools.filter((p) => !p.error && isSyncing(p));
  if (state === 'syncing' ? busy.length === 0 : state === 'ok' && busy.length > 0) return '';
  const rest = pools.filter((p) => !busy.includes(p));
  const upToDate = rest.length > 0 && rest.every((p) => p.status === 'member' && !p.error && !isUnknown(p));
  const [one] = busy;
  if (!one) {
    if (upToDate) return t('status.allUpToDate');
    return rest.some((p) => p.status === 'member' && isUnknown(p)) ? t('status.someUnknown') : '';
  }
  const moving = busy.filter((p) => p.status === 'member');
  let line: string;
  if (moving.length > 0) line = t('status.transferring', { count: moving.length, pool: moving[0]!.name, percent: syncPercent(moving[0]!) });
  else if (busy.length === 1) line = `${one.name}: ${poolStateText(one)}.`;
  else line = t('status.joiningOrLeaving', { count: busy.length });
  return upToDate ? `${line} ${t('status.restUpToDate')}` : line;
}

/** The headline of the overview, and the tray's first line: the same words for the same state. */
export function overallText(state: Exclude<TrayState, 'down'>): string {
  switch (state) {
    case 'problem': return t('status.problem', { count: needs.items.length });
    case 'paused': return pausedText(summary.value ?? {}, new Date());
    case 'syncing': return t(pausePhase() === 'starting' ? 'pause.starting' : 'status.syncing');
    default: return t('status.ok');
  }
}

/**
 * Tray and overview state, the first that applies: down, paused, needs the user,
 * transferring, fine. "down" until the daemon answered the watch.
 * While connecting this is "down" too (accepted, P-M55).
 */
export function overallState(): TrayState {
  if (connection.state !== 'up' || !summary.value) return 'down';
  const o = summary.value.overall;
  if (o === 'paused') return 'paused';
  if (needs.items.length > 0) return 'problem';
  return o === 'syncing' ? 'syncing' : 'ok';
}
