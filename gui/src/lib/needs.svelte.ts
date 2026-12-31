// What needs the user: the problems of the watch summary plus the hub's open
// alarms, which only the notify call knows. Overview, sidebar and tray read
// it; initDesktop passes on what it loads.
import { isOpen } from './alarms';
import { alarmText, alarmTitle } from './alarmText';
import { untrack } from 'svelte';
import type { AlarmsView } from './stores/alarms.svelte';
import type { AlarmView, PoolSummary, WatchProblem } from './gen/model';
import { t } from './i18n/index.svelte';
import { notStartedText } from './pause';
import { maybeRemoved, poolReason } from './poolReason';
import { summary } from './stores/connection.svelte';

export type NeedKind = 'rejected' | 'folder_error' | 'conflict' | 'alarm' | 'syncthing';

/** Names, file names and the hub's texts in it are untrusted. */
export interface Need {
  key: string;
  kind: NeedKind;
  text: string;
  /** A second line, '' if there is nothing more to say. */
  hint: string;
  button: string;
  /** The page where it is solved, for href(); '': the button only tries again to start syncing. */
  href: string;
  /** '' if it is about a whole device. */
  poolId: string;
}

/** A pool's files with their other versions (paths). */
export interface PoolConflicts { poolId: string; pool: string; files: { path: string; copies: string[] }[] }

let own = $state.raw<AlarmView[]>([]);
let outdated = $state(false);
/** The hub's alarms, acknowledged ones and hints too. */
let hubAll = $state.raw<AlarmView[]>([]);
/** They are only the last known ones: the hub could not be asked. */
let hubKept = $state(false);
/** The hub this device asks, '' without one; undefined: not known yet. */
let hubTarget = $state<string>();
let hubDone = $state(false);
const hub = $derived(hubAll.filter(isOpen));
let conflicts = $state.raw<PoolConflicts[]>([]);
let pools = $state.raw<PoolSummary[]>([]);

/** The same answer may come more than once. While the hub cannot be asked, its alarms known so far stay. */
export function knowAlarms(v: AlarmsView): void {
  const all = v.alarms ?? [];
  own = all.filter((a) => !a.on_hub && isOpen(a));
  if (v.asked !== knownHub()) return; // says nothing about the hub asked now
  hubDone = true;
  const fromHub = all.filter((a) => a.on_hub);
  hubKept = !!v.hub_error && fromHub.length === 0;
  if (!hubKept) hubAll = fromHub;
}

/** The hub known so far, see hubTarget. */
export function knownHub(): string | undefined {
  return untrack(() => hubTarget);
}

/** Alarms of another hub are forgotten: the new one may refuse, and then they would pass for its own. */
export function knowHub(target: string): void {
  if (target === hubTarget) return;
  hubTarget = target;
  hubAll = [];
  hubKept = false;
  hubDone = false;
}

/** With an error counts too: there is nothing more to wait for. */
export function hubAnswered(): void {
  hubDone = true;
}

/** The alarms changed and their new list is not here yet: a title in the old one may belong to an alarm that is over. */
export function knowOutdated(yes: boolean): void {
  outdated = yes;
}

export function knowConflicts(list: PoolConflicts[]): void {
  conflicts = list;
}

export function knowPools(list: PoolSummary[]): void {
  pools = list;
}

/** The file's name, if the pool has exactly one with several versions and it is loaded. */
function onlyFile(poolId: string, count: number): { name: string; versions: number } | null {
  const files = conflicts.find((c) => c.poolId === poolId)?.files ?? [];
  const f = files[0];
  if (count !== 1 || !f || files.length !== 1) return null;
  if (f.path === f.copies[0]) return null; // before API level 3 only the other version's path is known
  return { name: f.path.split('/').pop()!, versions: f.copies.length + 1 };
}

function conflictText(poolId: string, pool: string, count: number): { text: string; hint: string } {
  const f = onlyFile(poolId, count);
  if (!f) return { text: t('needs.conflict', { pool, count }), hint: t('needs.conflict.hint') };
  return {
    text: f.versions === 2 ? t('needs.conflict.file', { file: f.name }) : t('needs.conflict.fileMany', { file: f.name, count: f.versions }),
    hint: t('needs.conflict.fileHint', { pool }),
  };
}

/** One alarm says what it is about, several are counted. alarms: those known, maybe not all of count. */
function alarmsText(alarms: AlarmView[], count: number, pool: string, onHub: boolean): { text: string; hint: string } {
  const [a] = alarms;
  if (a?.title && count === 1 && alarms.length === 1) {
    return { text: onHub ? t('needs.alarm.titleHub', { title: alarmTitle(a) }) : alarmTitle(a), hint: alarmText(a) };
  }
  const hint = alarms.length === count ? alarms.map(alarmTitle).join(', ') : '';
  if (onHub) return { text: pool ? t('needs.alarm.poolHub', { pool, count }) : t('needs.alarm.hub', { count }), hint };
  return { text: pool ? t('needs.alarm.pool', { pool, count }) : t('needs.alarm.device', { count }), hint };
}

/** This device's open alarms that the daemon counts as a problem: the one about a failed start has its own entry. */
function listed(poolId: string): AlarmView[] {
  const failed = summary.value?.pause_change === 'failed';
  return own.filter((a) => (a.pool_id ?? '') === poolId && !(failed && a.key === 'pause:syncthing'));
}

function ofProblem(p: WatchProblem): Need {
  const poolId = p.pool_id ?? '';
  const pool = p.pool || poolId;
  const count = p.count ?? 0;
  const page = poolId ? `/pool/${encodeURIComponent(poolId)}` : '/';
  const need = { key: `${p.kind}:${poolId}`, kind: p.kind as NeedKind, poolId, button: t('needs.view'), href: page };
  switch (p.kind) {
    case 'conflict': // before API level 4 only the versions are counted
      return { ...need, ...conflictText(poolId, pool, p.files || count), button: t('needs.choose'), href: `${page}/conflicts` };
    case 'alarm':
      return { ...need, ...alarmsText(outdated ? [] : listed(poolId), count, pool, false), href: '/notifications' };
    case 'folder_error': {
      const known = pools.find((x) => x.id === poolId);
      if (!known || known.status === 'member') return { ...need, text: t('needs.folder_error', { pool }), hint: known?.error ?? '' };
      // blackup calls every error of a pool so, also where this device is not in it
      return { ...need, text: t(maybeRemoved(known) ? 'needs.removed' : 'needs.other', { pool }), hint: poolReason(known) };
    }
    case 'rejected': {
      const known = pools.find((x) => x.id === poolId);
      return { ...need, text: t('needs.rejected', { pool }), hint: known?.status === 'rejected' ? poolReason(known) : t('pool.reason.rejected') };
    }
    case 'syncthing':
      return { ...need, text: t('pause.notStarted'), hint: notStartedText(summary.value?.pause_error), button: t('common.retry'), href: '' };
    default: // from a newer daemon
      return { ...need, text: pool ? `${pool}: ${p.kind}` : t('notify.untitled'), hint: '' };
  }
}

function ofHub(): Need[] {
  return [...new Set(hub.map((a) => a.pool_id ?? ''))].map((poolId) => {
    const alarms = hub.filter((a) => (a.pool_id ?? '') === poolId);
    const pool = pools.find((p) => p.id === poolId)?.name || poolId;
    const { text, hint } = alarmsText(alarms, alarms.length, pool, true);
    return {
      key: `hub:alarm:${poolId}`, kind: 'alarm', poolId, button: t('needs.view'), href: '/notifications',
      text, hint: hubKept ? `${t('needs.hubKept')} ${hint}` : hint,
    };
  });
}

const items = $derived([...(summary.value?.problems ?? []).map(ofProblem), ...ofHub()]);

export const needs = {
  /** One entry per pool and kind; an alarm of the hub is its own entry. */
  get items(): Need[] { return items; },
  /** Open alarms of this device and the hub, for the badge. */
  get unacked(): number { return (summary.value?.alarms_unacked ?? 0) + hub.length; },
  /** All of the hub's unresolved alarms; hubKept: as last known, since it cannot be asked. */
  get hubAlarms(): AlarmView[] { return hubAll.filter((a) => !a.resolved); },
  get hubKept(): boolean { return hubKept && hubAll.length > 0; },
  /** Open alarms about backups, so that the page about them calls the same ones a problem. */
  get backupAlarms(): AlarmView[] { return [...own, ...hub].filter((a) => a.key.startsWith('backup:')); },
  /** There is a hub, and neither its first answer nor an error has come. */
  get askingHub(): boolean { return !!hubTarget && !hubDone; },
};

export function _resetNeedsForTests(): void {
  own = [];
  outdated = false;
  hubAll = [];
  hubKept = false;
  hubTarget = undefined;
  hubDone = false;
  conflicts = [];
  pools = [];
}
