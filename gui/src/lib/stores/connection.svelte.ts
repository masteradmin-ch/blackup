import type { WatchSummary } from '../gen/model';
import type { DownReason } from '../ipc';

/** The daemon API level this GUI needs (spec §4.2). */
export const MIN_API_LEVEL = 2;

export const connection = $state({
  state: 'connecting' as 'connecting' | 'up' | 'down',
  /** Why the daemon is down ('' while not down); the banner translates it. */
  reason: '' as DownReason | '',
  boot: '',
  apiLevel: null as number | null,
  /** Daemon version from the last status answer (for the too-old notice). */
  daemonVersion: '',
});

export const summary = $state({ value: null as WatchSummary | null });

/** Actions (buttons that change something) only with a reachable, new enough daemon. */
export function canAct(): boolean {
  return connection.state === 'up' && connection.apiLevel !== null && connection.apiLevel >= MIN_API_LEVEL;
}
