// The words of the explorer for earlier versions. Times are in the local time of this device.
import { CodeDiskFull, CodeHubUnreachable, CodeInsidePool, CodeNoPermission, CodePoolFolderMissing, CodeRestoreRunning, CodeStateGone, CodeTargetExists, CodeTooLarge, StatusDeleted, StatusMissing, type BrowseEntry, type PathHistoryEntry, type PoolState, type RestoreSummary } from './gen/model';
import type { ApiError } from './api';
import { currentLanguage, hasKey, t } from './i18n/index.svelte';

const MINUTE = 60_000;
const DAY = 86_400_000;

/** Whether the clock shows this time a second time on this day, because summer time ends. */
function isDoubled(at: Date): boolean {
  const offset = (ms: number) => new Date(ms).getTimezoneOffset();
  const [before, after] = [offset(at.getTime() - DAY / 4), offset(at.getTime() + DAY / 4)];
  const shift = (after - before) * MINUTE; // above 0 where the clock is put back
  if (shift <= 0) return false;
  const other = at.getTime() + (at.getTimezoneOffset() === before ? shift : -shift);
  return offset(other) !== at.getTimezoneOffset();
}

/** Making a formatter takes far longer than using it, and a long list needs hundreds. */
const formatters = new Map<string, Intl.DateTimeFormat>();
function format(at: Date, options: Intl.DateTimeFormatOptions): string {
  const key = JSON.stringify([currentLanguage(), new Date().getTimezoneOffset(), options]);
  let f = formatters.get(key);
  if (!f) formatters.set(key, (f = new Intl.DateTimeFormat(currentLanguage(), options)));
  return f.format(at);
}

/** null: not known. The daemon writes such a time as year 1. */
function known(time: string | undefined): Date | null {
  const at = new Date(time ?? '');
  return at.getUTCFullYear() > 1 ? at : null;
}

const relative = new Map<string, Intl.RelativeTimeFormat>();
function relativeDay(days: number): string {
  const language = currentLanguage();
  let f = relative.get(language);
  if (!f) relative.set(language, (f = new Intl.RelativeTimeFormat(language, { numeric: 'auto' })));
  return f.format(days, 'day');
}

function clockOptions(at: Date, seconds: boolean): Intl.DateTimeFormatOptions {
  return {
    hour: currentLanguage() === 'en' ? 'numeric' : '2-digit', minute: '2-digit',
    ...(seconds && { second: '2-digit' }), ...(isDoubled(at) && { timeZoneName: 'shortOffset' }),
  };
}

function clock(at: Date, seconds: boolean): string {
  return format(at, clockOptions(at, seconds));
}

/** "today", "Dec 20" or "Dec 20, 2025". */
function day(at: Date): string {
  const now = new Date();
  const number = (d: Date) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / DAY; // days can have 23 or 25 hours
  const ago = number(now) - number(at);
  if (ago === 0 || ago === 1) return relativeDay(-ago);
  return format(at, { day: 'numeric', month: 'short', ...(at.getFullYear() !== now.getFullYear() && { year: 'numeric' }) });
}

/** "today, 1:45 PM" for within a sentence; start: at its beginning, or alone. */
export function dayTime(time: string | undefined, o: { start?: boolean; seconds?: boolean } = {}): string {
  const at = known(time);
  const text = at ? `${day(at)}, ${clock(at, !!o.seconds)}` : t('explorer.timeUnknown');
  return o.start ? text.charAt(0).toLocaleUpperCase(currentLanguage()) + text.slice(1) : text;
}

/** "Monday, December 28, 2026 at 6:45 PM", for within a sentence. For a state longStateText is more exact. */
export function longTime(time: string | undefined, seconds = false): string {
  const at = known(time);
  if (!at) return t('explorer.timeUnknown');
  return format(at, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric', ...clockOptions(at, seconds) });
}

function sharesMinute(s: PoolState, all: PoolState[]): boolean {
  const minute = (x: PoolState) => Math.floor(Date.parse(x.time) / MINUTE);
  return all.some((x) => x.id !== s.id && minute(x) === minute(s));
}

/** The time of day of a state, exact enough to tell it from all others. */
export function clockText(s: PoolState, all: PoolState[]): string {
  const at = known(s.time);
  return at ? clock(at, sharesMinute(s, all)) : t('explorer.timeUnknown');
}

/** The same with the day. */
export function stateText(s: PoolState, all: PoolState[]): string {
  return dayTime(s.time, { start: true, seconds: sharesMinute(s, all) });
}

/** The same as longTime. */
export function longStateText(s: PoolState, all: PoolState[]): string {
  return longTime(s.time, sharesMinute(s, all));
}

/** Leaves room within a file name's 255 bytes for a number after it. */
const MAX_NAME = 250;

/** `<name>_2026-12-20_10-41`, for a copy of the whole pool; the daemon names copies of files and folders itself. */
export function stampedName(name: string, time: string): string {
  const at = new Date(time);
  const two = (n: number) => String(n).padStart(2, '0');
  const stamp = `_${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())}_${two(at.getHours())}-${two(at.getMinutes())}`;
  const chars = [...name.replaceAll('/', '_')];
  while (new TextEncoder().encode(chars.join('')).length + stamp.length > MAX_NAME) chars.pop();
  return chars.join('') + stamp;
}

/** What a row says about itself beside its name, '' if it is simply there. */
export function statusText(e: BrowseEntry): string {
  if (e.status === StatusMissing) return t('explorer.missing');
  if (e.status !== StatusDeleted) return '';
  if (known(e.deleted_at)) return t('explorer.deletedAt', { when: dayTime(e.deleted_at) });
  if (known(e.deleted_before)) return t('explorer.deletedBefore', { when: dayTime(e.deleted_before) });
  return t('explorer.deleted');
}

/** Where a version is. */
export function sourceText(e: PathHistoryEntry): string {
  const key = `explorer.source.${e.source}`;
  return hasKey(key) ? t(key) : e.source; // from a newer blackup
}

/** Why what the hub has cannot be had now, '' if it can. asked: the hub was asked once; before that it is not known. */
export function farText(reachable: boolean, asked: boolean): string {
  return reachable ? '' : t(asked ? 'explorer.restore.far' : 'explorer.restore.farAsking');
}

/** What a list without rows says. Not for one that is loading or has an error. */
export function emptyText(q: { dir: string; at: string; query: string; showDeleted: boolean }): string {
  if (q.query) return t(q.showDeleted ? 'explorer.empty.search' : 'explorer.empty.searchHere');
  if (q.at) return t(q.dir ? 'explorer.empty.pastDir' : 'explorer.empty.pastPool');
  return t(q.dir ? 'explorer.empty.dir' : 'explorer.empty.pool');
}

/** The words for an error the explorer knows; null: ErrorText has them. */
export function codeText(e: Pick<ApiError, 'code'>): string | null {
  switch (e.code) {
    case CodeStateGone: return t('explorer.error.stateGone');
    case CodePoolFolderMissing: return t('explorer.error.folderMissing');
    case CodeHubUnreachable: return t('explorer.error.hub');
    case CodeRestoreRunning: return t('explorer.error.restoreRunning');
    case CodeTooLarge: return t('explorer.error.tooLarge');
    case CodeDiskFull: return t('explorer.error.diskFull');
    case CodeNoPermission: return t('explorer.error.noPermission');
    case CodeInsidePool: return t('explorer.error.insidePool');
    case CodeTargetExists: return t('explorer.error.targetExists');
    default: return null;
  }
}

/** How many skipped entries the list of a result leaves out. */
export function skippedMore(s: RestoreSummary): number {
  return Math.max(0, (s.skipped_total ?? 0) - s.skipped.length);
}
