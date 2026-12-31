// The words of a message in the language of the window, found by its code. Without a code (daemons
// before API level 7), with one this window does not know, or if something it needs is missing, they
// are the daemon's, in English. So are the details of a problem, such as what borg said.
import { AlarmCodes, type AlarmCode, type AlarmView } from './gen/model';
import { currentLanguage, formatDate, formatDuration, hasKey, t } from './i18n/index.svelte';
import { shownName } from './shownName';

const HALF_YEAR = 183 * 86_400_000;

function codeOf(a: AlarmView): AlarmCode | null {
  return a.code && Object.hasOwn(AlarmCodes, a.code) ? (a.code as AlarmCode) : null;
}

/** '' if the code's title cannot be said with these arguments. */
function ownTitle(a: AlarmView): string {
  const code = codeOf(a);
  const { pool = '', device = '', duration } = a.args ?? {};
  switch (code) {
    case null:
      return '';
    case 'disk-low':
      if (a.on_hub) return t('alarm.disk-low.hub'); // so the hub words it for its clients
    // falls through
    case 'paused-long':
    case 'pause-stuck': // the device may have no name
      return device ? t(`alarm.${code}`, { device: shownName(device) }) : t(`alarm.${code}.noName`);
    case 'device-stale':
      return device && Number(duration) > 0 ? t('alarm.device-stale', { device: shownName(device), duration: formatDuration(Number(duration), 'long') }) : '';
    case 'notify-config':
    case 'alarm-log':
    case 'alarm-log-read':
    case 'backup-config':
      return t(`alarm.${code}`);
    default:
      return pool ? t(`alarm.${code}`, { pool: shownName(pool) }) : '';
  }
}

/** The key is never shown. */
export function alarmTitle(a: AlarmView): string {
  return ownTitle(a) || a.title.trim() || t('notify.untitled');
}

/** "January 7", with the year only where it could be another one than expected. */
function longDay(at: Date): string {
  const far = Math.abs(at.getTime() - Date.now()) > HALF_YEAR;
  return new Intl.DateTimeFormat(currentLanguage(), { day: 'numeric', month: 'long', ...(far && { year: 'numeric' }) }).format(at);
}

/** Of a message about ignored files that were kept: where they are and until when. */
function keptSet(a: AlarmView): { folder: string; until: Date } | null {
  if (codeOf(a) !== 'ignored-kept') return null;
  const folder = a.args?.folder ?? '';
  const until = new Date(a.args?.until ?? '');
  return folder && !Number.isNaN(until.getTime()) ? { folder, until } : null;
}

/**
 * The folder with the files that were kept, on the hub if the message is the hub's; '' for any other
 * message and once it is over. It is exact, to be opened: it is shown with shownName. alarmText does not repeat it.
 */
export function alarmFolder(a: AlarmView): string {
  return a.resolved ? '' : keptSet(a)?.folder ?? '';
}

function keptText(a: AlarmView, until: Date): string {
  const path = shownName(a.args?.path ?? '');
  const more = Number(a.args?.more);
  const what = !path ? t('alarm.ignored-kept.none')
    : more > 0 ? t('alarm.ignored-kept.more', { path, count: more })
    : t('alarm.ignored-kept.single', { path });
  if (a.resolved) return what; // they may be gone by now, or still be there
  return `${what} ${t(a.on_hub ? 'alarm.ignored-kept.onHub' : 'alarm.ignored-kept.here', { when: longDay(until) })}`;
}

/**
 * An alarm's text with the start of its problem, if the daemon names it, in the reader's time (G13).
 * For the "not seen" hint (key stale:<device>) the start is when the device was last seen; its text
 * then only repeats that as an age for older readers, so it is left out.
 */
export function alarmText(a: AlarmView): string {
  const kept = keptSet(a);
  if (kept) return keptText(a, kept.until);
  const code = codeOf(a);
  const text = code === 'paused-long' || code === 'pause-stuck' ? t(a.on_hub ? `alarm.${code}.textHub` : `alarm.${code}.text`) : a.text;
  if (!a.since) return text;
  const when = formatDate(a.since);
  if (a.key.startsWith('stale:')) return t('notify.lastSeen', { when });
  if (a.key === 'pause:device') return t('notify.pausedSince', { when, text }).trim();
  return text ? t('notify.problemSinceText', { when, text }) : t('notify.problemSince', { when });
}

/** Where a channel sends to. code: why it has no target yet (NotifyStatusView.target_codes). */
export function targetText(target: string, code: string | undefined): string {
  const key = `notify.target.${code}`;
  // the daemon names the server first: "https://ntfy.sh (no topic yet)"
  return hasKey(key) ? t(key, { server: target.split(' (')[0]! }).trim() : target;
}
