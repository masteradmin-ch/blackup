// The update started from this window. It outlives the views, so that leaving
// a page neither loses its progress nor its result.
import * as api from '../api';
import { ipc, type UpdateStep } from '../ipc';
import { connection } from './connection.svelte';
import { sharedTopicStore } from './topics.svelte';
import { startWatch } from './watch.svelte';
import type { UpdateView } from '../gen/model';

/** Daemons before this API level know nothing about updates. */
export const UPDATE_API_LEVEL = 4;

export const update = $state({
  running: false,
  /** It is over, but this window has not found the restarted daemon again yet. */
  settling: false,
  step: '',
  /** The last step ("done" or "failed") of the last update, until the next one. */
  result: null as UpdateStep | null,
});

/** What the daemon knows about new versions; null if it is too old to know. */
export function updateStore() {
  return sharedTopicStore<UpdateView | null>('status', async () => {
    if (connection.apiLevel !== null && connection.apiLevel < UPDATE_API_LEVEL) return null;
    return api.updateInfo();
  });
}

/** How long a daemon that answered the update may stay unseen here. */
const SETTLE_MS = 15_000;
let settleTimer: ReturnType<typeof setTimeout> | undefined;

function settle(on: boolean) {
  clearTimeout(settleTimer);
  update.settling = on;
  if (!on) return;
  settleTimer = setTimeout(() => (update.settling = false), SETTLE_MS);
  void startWatch().catch(() => {}); // now, not after the next pause between two attempts
}

/** The result as far as it still says something: later news replace it. */
export function currentResult(info: UpdateView | null): UpdateStep | null {
  const r = update.result;
  if (!r || !info) return r;
  if (r.step === 'done') return r.daemon && info.available && info.latest !== r.to ? null : r;
  return info.available ? r : null;
}

function onStep(s: UpdateStep) {
  if (s.step === 'done' || s.step === 'failed') {
    update.running = false;
    update.result = s;
    settle(s.daemon === 'restarted' || s.daemon === 'rolled_back');
  } else {
    update.running = true;
    update.step = s.step;
  }
}

/** Listens to the update's progress; once, at the start of the app. */
export function watchUpdates(): Promise<() => void> {
  return ipc.onUpdate(onStep);
}

export async function runUpdate(): Promise<void> {
  if (update.running) return;
  update.running = true;
  update.step = '';
  update.result = null;
  try {
    await ipc.runUpdate();
  } catch (e) {
    onStep({ step: 'failed', text: api.toApiError(e).message });
  }
}

export function _resetUpdateForTests(): void {
  settle(false);
  update.running = false;
  update.step = '';
  update.result = null;
}
