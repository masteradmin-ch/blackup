// The pause of this device: what the watch says about it, in words, and the
// two requests. The window follows the watch only: a pause can also begin and
// end on the command line, by its own end, or while the device was asleep.
import * as api from './api';
import type { PauseView } from './gen/model';
import { currentLanguage, t } from './i18n/index.svelte';
import { connection, summary } from './stores/connection.svelte';

export type PauseChoice = 'hour' | 'morning' | 'open';

/** From this API level on blackup can pause. */
const PAUSE_LEVEL = 5;
const MORNING = 6; // o'clock

/** Whether pausing can be offered at all. */
export function canPause(): boolean {
  return connection.state === 'up' && (connection.apiLevel ?? 0) >= PAUSE_LEVEL;
}

/**
 * paused: also while Syncthing is still stopping. starting, failed: no longer
 * paused, but Syncthing is not back, so nothing syncs and nobody is heard.
 */
export type PausePhase = '' | 'paused' | 'starting' | 'failed';

/** As last told; without a connection it is only the last known one. */
export function pausePhase(): PausePhase {
  const s = summary.value;
  if (s?.paused || s?.overall === 'paused') return 'paused';
  const change = s?.pause_change;
  return change === 'starting' || change === 'failed' ? change : '';
}

/** When a pause that begins now ends; null: not by itself. */
export function pauseEnd(choice: PauseChoice, now: Date): Date | null {
  if (choice === 'open') return null;
  if (choice === 'hour') return new Date(now.getTime() + 3600_000);
  const end = new Date(now);
  end.setHours(MORNING, 0, 0, 0);
  if (end <= now) end.setDate(end.getDate() + 1); // by the calendar: that day may have 23 or 25 hours
  return end;
}

/** "Paused until 18:00", with the day when that is not today: a date and not "tomorrow", which would be wrong after midnight. */
export function pausedText(view: Partial<PauseView>, now: Date): string {
  if (!view.paused_until) return t('pause.untilResumed');
  const end = new Date(view.paused_until);
  const format = (o: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat(currentLanguage(), o).format(end);
  const time = format({ timeStyle: 'short' });
  if (end.toDateString() === now.toDateString()) return t('pause.until', { when: time });
  const year = end.getFullYear() === now.getFullYear() ? undefined : 'numeric';
  return t('pause.until', { when: `${format({ weekday: 'short', day: 'numeric', month: 'short', year })}, ${time}` });
}

/** What the user can do about it, and why it is so. */
export function notStartedText(reason: string | undefined): string {
  return reason ? `${t('pause.notStartedHint')} ${t('banner.down.reason', { reason })}` : t('pause.notStartedHint');
}

let last: { wish: string; answer: Promise<PauseView> } | null = null;

/**
 * The same wish again while it is on its way, by a double click or in window and
 * tray, is one request. Only the last wish: after another one it is sent again.
 */
function once(wish: string, send: () => Promise<PauseView>): Promise<PauseView> {
  if (last?.wish === wish) return last.answer;
  const mine = { wish, answer: send().finally(() => { if (last === mine) last = null; }) };
  last = mine;
  return mine.answer;
}

/** The watch tells of another phase: the same wish now is a new one, also while the old answer is still out. */
export function forgetWish(): void {
  last = null;
}

export const requestPause = (choice: PauseChoice): Promise<PauseView> => once(choice, () => api.pause(pauseEnd(choice, new Date())));
export const requestResume = (): Promise<PauseView> => once('resume', api.resume);
