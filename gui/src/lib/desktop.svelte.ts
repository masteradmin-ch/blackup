// Tray and desktop notifications. The Rust shell owns the tray icon and the
// window (including --hidden); this module only feeds it state and texts in
// the chosen language and sends notifications through the Rust `notify` command.
import * as api from './api';
import { ipc, type GuiSettings, type GuiState, type TrayState, type TrayTexts } from './ipc';
import { t } from './i18n/index.svelte';
import { canPause, notStartedText, requestPause, requestResume } from './pause';
import { changeSettings } from './settings';
import { connection, summary } from './stores/connection.svelte';
import { alarmsStore } from './stores/alarms.svelte';
import { HUB_REFRESH_MS } from './stores/hub.svelte';
import { poolsStore } from './stores/pools.svelte';
import { reloadTopics, topicStore } from './stores/topics.svelte';
import { recheckDaemon } from './stores/watch.svelte';
import { navigate } from './router.svelte';
import { isOpen } from './alarms';
import { alarmText, alarmTitle } from './alarmText';
import { knowAlarms, knowConflicts, knowPools, knowOutdated, needs, type PoolConflicts } from './needs.svelte';
import { overallState, overallText, poolState } from './poolText';
import type { AlarmView, ConflictItem, PoolSummary, UpdateView } from './gen/model';
import { groupByFile } from './conflicts';
import { update, updateStore, watchUpdates } from './stores/update.svelte';

export const MAX_ALARM_NOTIFICATIONS = 3;
const MAX_KEYS = 1000; // gui-state.json lists (Rust caps too)

export function trayTexts(): TrayTexts {
  return {
    open: t('tray.open'), pools: t('tray.pools'), start_daemon: t('tray.startDaemon'), quit: t('tray.quit'),
    pause: t('pause.button'), pause_hour: t('pause.hour'), pause_morning: t('pause.morning'), pause_open: t('pause.open'), resume: t('pause.resume'),
  };
}

export function trayTooltip(state: TrayState): string {
  const lines = [`blackup – ${state === 'down' ? t('overall.down') : overallText(state)}`];
  if (state !== 'down') for (const n of needs.items) lines.push(n.text.replace(/\s+/g, ' ')); // a name must not add lines
  return lines.join('\n');
}

/** stale: the last known states are not current (same as in the window). */
export function trayPools(pools: PoolSummary[], stale = false): { id: string; label: string }[] {
  return pools.map((p) => ({ id: p.id, label: `${p.name} – ${poolState(p, stale).text}` }));
}

export function alarmKey(a: AlarmView): string {
  return a.on_hub ? `hub:${a.id}` : a.id;
}

/** Unacknowledged, unresolved alarms not yet notified. Hints (other severities) never count. */
export function newAlarms(alarms: AlarmView[], seen: string[]): AlarmView[] {
  return alarms.filter((a) => isOpen(a) && !seen.includes(alarmKey(a)));
}

let settings: GuiSettings | null = null;
let pushTray: () => Promise<void> = async () => {};

/** Re-sends tray state and texts (Task 99 calls it after a language change). */
export function refreshTray(): Promise<void> {
  return pushTray();
}

/** Task 99 calls it after saving settings, so the toggles take effect without a restart. */
export function applySettings(s: GuiSettings): void {
  settings = s;
}

/** Before API level 3 the file of a version is not known: each counts as its own. */
function filesOf(items: ConflictItem[]) {
  const named = items.map((i) => (i.current_path ? i : { ...i, current_path: i.path }));
  return groupByFile(named).map((f) => ({ path: f.path, copies: f.others.map((o) => o.path) }));
}

/** null: the daemon has just started and does not know the conflicts yet. */
async function loadConflicts(): Promise<PoolConflicts[] | null> {
  if (summary.value?.conflicts_pending) return null;
  const withConflicts = (summary.value?.problems ?? []).filter((p) => p.kind === 'conflict' && p.pool_id);
  return Promise.all(withConflicts.map(async (p) => ({
    poolId: p.pool_id!, pool: p.pool || p.pool_id!, files: filesOf((await api.conflicts(p.pool_id!)).items),
  })));
}

const warn = (e: unknown) => console.warn('blackup desktop:', e);

/** Used when gui.json cannot be read at all: notify about everything. */
const FALLBACK_SETTINGS: GuiSettings = { blackup_path: '', autostart: true, notify_alarms: true, notify_conflicts: true, language: 'system', theme: 'system', device_icons: {} };

export async function initDesktop(opts: { hubRefreshMs?: number } = {}): Promise<() => void> {
  // Nothing here may stop the tray, the notifications and the tray menu from
  // being wired (final review I1): a failure only logs.
  let seen: GuiState = await ipc.getState().catch((e) => { warn(e); return { notified_alarms: [], notified_conflicts: [] }; });
  settings = await ipc.getSettings().catch((e) => { warn(e); return { ...FALLBACK_SETTINGS }; });
  // Writing the settings once creates the autostart entry on the first start;
  // best effort (e.g. ~/.config/autostart not writable).
  if (settings.blackup_path) await changeSettings({}).catch(warn);

  const pools = poolsStore();
  const alarms = alarmsStore();
  const conflicts = topicStore('conflicts', loadConflicts);
  const updates = updateStore();

  function save(next: GuiState) {
    seen = next;
    ipc.setState(seen).catch(warn);
  }

  async function handleAlarms(list: AlarmView[]) {
    const fresh = newAlarms(list, seen.notified_alarms);
    if (fresh.length === 0) return;
    save({ ...seen, notified_alarms: [...seen.notified_alarms, ...fresh.map(alarmKey)].slice(-MAX_KEYS) });
    if (!settings?.notify_alarms) return;
    for (const a of fresh.slice(0, MAX_ALARM_NOTIFICATIONS)) {
      await ipc.notify(t('notify.alarm.title', { title: alarmTitle(a) }), alarmText(a)).catch(warn);
    }
    const rest = fresh.length - MAX_ALARM_NOTIFICATIONS;
    if (rest > 0) await ipc.notify(t('app.title'), t('notify.alarms.more', { count: rest })).catch(warn);
  }

  // The keys are the paths of the other versions, as in v0.5, but a file is
  // news only once: a further version of a known file is stored, not notified.
  // The stored list is the seen keys that still exist plus the new ones, so a
  // resolved file that comes back is news again and nothing drops out while it
  // exists. Beyond MAX_KEYS versions the extras cannot be stored: they
  // count as seen and are not notified (otherwise they would repeat forever).
  async function handleConflicts(list: PoolConflicts[]) {
    const stored = new Set(seen.notified_conflicts);
    const current = list.flatMap((c) => c.files.flatMap((f) => f.copies.map((p) => `${c.poolId}:${p}`)));
    const kept = current.filter((k) => stored.has(k));
    let room = MAX_KEYS - kept.length;
    const added: string[] = [];
    const news: { c: PoolConflicts; paths: string[] }[] = [];
    for (const c of list) {
      const paths: string[] = [];
      for (const f of c.files) {
        const keys = f.copies.map((p) => `${c.poolId}:${p}`);
        const fresh = keys.filter((k) => !stored.has(k)).slice(0, room);
        room -= fresh.length;
        added.push(...fresh);
        if (fresh.length > 0 && !keys.some((k) => stored.has(k))) paths.push(f.path);
      }
      if (paths.length > 0) news.push({ c, paths });
    }
    const next = [...kept, ...added];
    if (next.length !== seen.notified_conflicts.length || added.length > 0) save({ ...seen, notified_conflicts: next });
    if (!settings?.notify_conflicts) return;
    for (const { c, paths } of news) {
      await ipc.notify(t('notify.conflict.title', { pool: c.pool }), t('notify.conflict.body', { count: paths.length, path: paths[0]! })).catch(warn);
    }
  }

  /** Each new version once, also after a restart of the app. */
  async function handleUpdate(v: UpdateView) {
    if (!v.enabled || !v.available || update.running || seen.notified_update === v.latest) return;
    save({ ...seen, notified_update: v.latest });
    await ipc.notify(t('update.available', { version: v.latest }), t(v.managed ? 'notify.update.managed' : 'notify.update.body')).catch(warn);
  }

  pushTray = async () => {
    // everything reactive is read before the first await, so an $effect calling this tracks it
    const state = overallState();
    const tooltip = trayTooltip(state);
    const texts = trayTexts();
    const list = trayPools(pools.value ?? [], connection.state !== 'up' || !!pools.error);
    await ipc.setTray(state, tooltip, texts, list, canPause()).catch(warn);
  };
  const stopEffects = $effect.root(() => {
    $effect(() => { void pushTray(); });
    $effect(() => {
      const v = alarms.value;
      if (!v) return;
      knowAlarms(v);
      knowOutdated(false);
      void handleAlarms(v.alarms ?? []);
    });
    $effect(() => knowPools(pools.value ?? []));
    // after a failed load the last list may name a file that is solved by now
    $effect(() => knowConflicts(conflicts.error ? [] : conflicts.value ?? []));
    $effect(() => {
      const v = conflicts.value;
      if (v) void handleConflicts(v);
    });
    $effect(() => {
      const v = updates.value;
      if (v) void handleUpdate(v);
    });
  });

  // the window may be hidden, so a notification says what did not work
  const say = (text: string) => ipc.notify(t('app.title'), text).catch(warn);

  const offUpdate = await watchUpdates();
  const offTray = await ipc.onTray((e) => {
    if (e.kind === 'open') navigate('/');
    else if (e.kind === 'pool') navigate(`/pool/${encodeURIComponent(e.id)}`);
    else if (e.kind === 'pause') requestPause(e.choice).catch((err) => say(t('pause.failed', { error: api.toApiError(err).message })));
    else if (e.kind === 'resume') {
      requestResume().then(
        (v) => { if (v.pause_change === 'failed') void say(`${t('pause.notStarted')}. ${notStartedText(v.pause_error)}`); },
        (err) => say(t('pause.resumeFailed', { error: api.toApiError(err).message })),
      );
    } else ipc.startDaemon().catch((err) => say(t('notify.startFailed', { error: api.toApiError(err).message })));
  });

  // Hub alarms come over SSH, not through the watch stream: every 5 min, also
  // with a hidden window, so the tray alone notifies. The same tick re-checks a
  // daemon that went silent (too old, or stuck in 'connecting').
  const timer = setInterval(() => {
    if (connection.state === 'up') void reloadTopics(['alarms']);
    void recheckDaemon({ tick: true });
  }, opts.hubRefreshMs ?? HUB_REFRESH_MS);

  return () => {
    clearInterval(timer);
    pushTray = async () => {};
    offTray();
    offUpdate();
    stopEffects();
    pools.dispose();
    alarms.dispose();
    conflicts.dispose();
    updates.dispose();
  };
}
