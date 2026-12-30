import * as api from '../api';
import { ipc, type DownReason, type WatchMsg } from '../ipc';
import { knowOutdated } from '../needs.svelte';
import { forgetWish, pausePhase } from '../pause';
import { connection, MIN_API_LEVEL, summary } from './connection.svelte';
import { reloadTopics } from './topics.svelte';

/** Re-reads the status; returns the level, or the error (apiLevel then stays as it was). */
async function refreshStatus(): Promise<{ level: number } | api.ApiError> {
  try {
    const st = await api.status();
    connection.apiLevel = st.api_level ?? 1; // daemons before Phase 4 have no api_level
    connection.daemonVersion = (st.version ?? '').replace(/^blackup /, ''); // the status says "blackup v0.7.0", the texts name blackup themselves
    return { level: connection.apiLevel };
  } catch (e) {
    return api.toApiError(e);
  }
}

const STARTING_RECHECK_MS = 3000;
let startingTimer: ReturnType<typeof setInterval> | null = null;
// Bumped per down/event message (connecting must not invalidate a pending down): continuations of older messages are discarded.
let generation = 0;

/** What the events so far asked to reload. An event that is overtaken while it waits leaves its share to the newer one. */
let due: Set<string> | 'all' = new Set();

/** Called as soon as it is due, not only when the reload starts: the status may have to be asked in between. */
function markAlarms(): void {
  if (due === 'all' || due.has('alarms')) knowOutdated(true);
}

function reloadDue(): Promise<void> {
  markAlarms(); // again: an older request may have been answered meanwhile
  const topics = due === 'all' ? due : [...due];
  due = new Set();
  return reloadTopics(topics);
}

function levelTooOld(): boolean {
  return connection.apiLevel !== null && connection.apiLevel < MIN_API_LEVEL;
}

/** A too-old daemon sends no events, so everything is asked for when it is found. */
async function setUpTooOld(): Promise<void> {
  stopStartingTimer();
  connection.state = 'up';
  connection.reason = '';
  due = 'all';
  await reloadDue();
}

function stopStartingTimer(): void {
  if (startingTimer !== null) clearInterval(startingTimer);
  startingTimer = null;
}

/** The daemon is coming up. It may exit meanwhile without any further watch message, so re-check. */
function setStarting(): void {
  connection.state = 'connecting';
  connection.reason = '';
  startingTimer ??= setInterval(() => void recheckDaemon(), STARTING_RECHECK_MS);
}

/** The down code for a failed status call (its message is English text from the shell or daemon). */
function downReasonOf(e: api.ApiError): DownReason {
  if (e.kind === 'unreachable') return 'unreachable';
  if (e.kind === 'timeout') return 'no_answer';
  return 'error';
}

function setDown(reason: DownReason): void {
  stopStartingTimer();
  connection.state = 'down';
  connection.reason = reason;
}

/** Handles one message of the Rust watch relay (exported for tests). */
export async function onWatchMsg(m: WatchMsg): Promise<void> {
  let mine = generation;
  switch (m.type) {
    case 'connecting':
      // keep showing "down" during reconnect attempts; no flicker
      if (connection.state !== 'down') connection.state = 'connecting';
      return;
    case 'down': {
      mine = ++generation;
      // The starting gate answers 503: the daemon is coming up, not down.
      if (m.reason.includes(api.DAEMON_STARTING)) {
        setStarting();
        return;
      }
      // Decide only after the status check, so "not running" never flashes.
      // An old daemon has no /v1/watch: it answers status, so say "too old".
      const known = connection.state === 'up' && levelTooOld();
      const r = await refreshStatus();
      if (mine !== generation) return;
      if (r instanceof api.ApiError) {
        if (r.kind === 'starting') setStarting();
        else setDown(m.code);
      } else if (r.level < MIN_API_LEVEL) {
        if (!known) await setUpTooOld();
      } else {
        setDown(m.code);
      }
      return;
    }
    case 'event': {
      mine = ++generation;
      const ev = m.event;
      const wasUp = connection.state === 'up';
      stopStartingTimer();
      const phase = pausePhase();
      summary.value = ev.summary;
      if (pausePhase() !== phase) forgetWish();
      connection.state = 'up';
      connection.reason = '';
      if (!wasUp || ev.boot !== connection.boot) {
        connection.boot = ev.boot;
        due = 'all';
      } else if (due !== 'all') {
        for (const topic of ev.topics) due.add(topic);
      }
      markAlarms();
      // the level is also re-read while unknown or too low: a new daemon may have replaced an old one
      if (due === 'all' || connection.apiLevel === null || levelTooOld()) await refreshStatus();
      if (mine !== generation) return;
      await reloadDue();
    }
  }
}

/**
 * Daemons that send no more watch messages need a re-check: a too-old daemon
 * shown as "up" (the 5-min alarm tick calls this) and a daemon that was still
 * starting (a timer calls this; the tick also covers a GUI left in
 * 'connecting' after the timer stopped). If status now fails for another reason than
 * "starting", show "down".
 */
export async function recheckDaemon(opts: { tick?: boolean } = {}): Promise<void> {
  const tooOld = connection.state === 'up' && levelTooOld();
  // The 5-min tick also checks 'connecting' without a timer: the starting timer stopped, the daemon may have died since.
  const stuck = opts.tick === true && connection.state === 'connecting';
  if (!tooOld && startingTimer === null && !stuck) return;
  const seen = generation;
  const r = await refreshStatus();
  if (seen !== generation) return;
  if (r instanceof api.ApiError) {
    if (r.kind !== 'starting') setDown(downReasonOf(r));
  } else if (connection.state === 'connecting') {
    // status answers: the watch reconnects by itself, so stop polling
    stopStartingTimer();
    if (r.level < MIN_API_LEVEL) await setUpTooOld();
  }
}

export async function startWatch(): Promise<void> {
  await ipc.watch((m) => void onWatchMsg(m));
}

export function _resetWatchForTests(): void {
  stopStartingTimer();
  generation = 0;
  due = new Set();
  connection.state = 'connecting';
  connection.reason = '';
  connection.boot = '';
  connection.apiLevel = null;
  connection.daemonVersion = '';
  summary.value = null;
}
