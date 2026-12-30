import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { BrowseEntry, PathHistoryEntry, RestoreSummary } from './gen/model';
import { ApiError, toApiError } from './api';
import { clockText, codeText, dayTime, emptyText, longStateText, longTime, skippedMore, sourceText, stampedName, stateText, statusText } from './explorerText';
import { setLanguage } from './i18n/index.svelte';

const zone = process.env.TZ;
beforeEach(() => {
  process.env.TZ = 'Europe/Zurich';
  vi.useFakeTimers({ toFake: ['Date'], now: new Date('2026-12-29T13:10:00Z') });
});
afterEach(() => {
  vi.useRealTimers();
  if (zone === undefined) delete process.env.TZ;
  else process.env.TZ = zone;
});
/** Intl puts narrow spaces before AM and PM. */
const plain = (s: string) => s.replace(/\s/g, ' ');

describe('times', () => {
  it('today, yesterday, a day, a day of another year, in local time', () => {
    expect(plain(dayTime('2026-12-28T23:30:00Z'))).toBe('today, 12:30 AM');
    expect(plain(dayTime('2026-12-28T17:20:00Z'))).toBe('yesterday, 6:20 PM');
    expect(plain(dayTime('2026-12-20T09:41:00Z'))).toBe('Dec 20, 10:41 AM');
    expect(plain(dayTime('2025-12-20T09:41:00Z'))).toBe('Dec 20, 2025, 10:41 AM');
    expect(plain(dayTime('2026-12-29T12:00:00Z', { start: true }))).toBe('Today, 1:00 PM');
    setLanguage('de', '');
    expect(dayTime('2026-12-28T17:20:00Z')).toBe('gestern, 18:20');
    expect(dayTime('2026-12-28T17:20:00Z', { start: true })).toBe('Gestern, 18:20');
    expect(dayTime('2026-12-20T09:41:00Z')).toBe('20. Dez., 10:41');
  });
  it('yesterday is the day before, also when that day had 25 hours', () => {
    vi.setSystemTime(new Date('2026-10-26T00:30:00+01:00'));
    expect(plain(dayTime('2026-10-25T00:10:00+02:00'))).toBe('yesterday, 12:10 AM');
  });
  it('long, for a sentence', () => {
    expect(plain(longTime('2026-12-28T17:45:00Z'))).toBe('Monday, December 28, 2026 at 6:45 PM');
    setLanguage('de', '');
    expect(longTime('2026-12-28T17:45:00Z')).toBe('Montag, 28. Dezember 2026 um 18:45');
  });
  it('long, exact enough to tell states apart', () => {
    const minute = ['2026-12-20T09:41:05Z', '2026-12-20T09:41:40Z'].map((time, i) => ({ id: `${i}`, time }));
    expect(minute.map((s) => plain(longStateText(s, minute)))).toEqual(['Sunday, December 20, 2026 at 10:41:05 AM', 'Sunday, December 20, 2026 at 10:41:40 AM']);
    expect(plain(longStateText(minute[0]!, []))).toBe('Sunday, December 20, 2026 at 10:41 AM');
    setLanguage('de', '');
    const doubled = ['2026-10-25T00:30:00Z', '2026-10-25T01:30:00Z'].map((time, i) => ({ id: `${i}`, time }));
    expect(doubled.map((s) => longStateText(s, doubled))).toEqual(['Sonntag, 25. Oktober 2026 um 02:30 GMT+2', 'Sonntag, 25. Oktober 2026 um 02:30 GMT+1']);
  });
  it.each([undefined, '0001-01-01T00:00:00Z', ''])('one that is not known: %s', (time) => {
    expect([dayTime(time), dayTime(time, { start: true }), longTime(time)]).toEqual(['time unknown', 'Time unknown', 'time unknown']);
    expect(clockText({ id: 'a', time: time! }, [])).toBe('time unknown');
    setLanguage('de', '');
    expect(dayTime(time)).toBe('Zeit unbekannt');
  });
  it('follow the language at once', () => {
    dayTime('2026-12-28T17:20:00Z');
    setLanguage('de', '');
    expect(dayTime('2026-12-28T17:20:00Z')).toBe('gestern, 18:20');
  });
  it('make each formatter once', () => {
    const made = vi.spyOn(Intl, 'DateTimeFormat');
    for (let i = 10; i < 60; i++) dayTime(`2024-12-20T09:${i}:00Z`);
    expect(made.mock.calls.length).toBeLessThanOrEqual(2);
  });
  it('two states in one minute show seconds, others do not', () => {
    const all = ['2026-12-20T09:41:05Z', '2026-12-20T09:41:40Z', '2026-12-20T09:42:00Z'].map((time, i) => ({ id: `${i}`, time }));
    expect(all.map((s) => plain(clockText(s, all)))).toEqual(['10:41:05 AM', '10:41:40 AM', '10:42 AM']);
    expect(plain(stateText(all[0]!, all))).toBe('Dec 20, 10:41:05 AM');
  });
  it('the doubled hour shows its offset, the hours beside it do not', () => {
    setLanguage('de', '');
    const all = ['2026-10-24T23:30:00Z', '2026-10-25T00:30:00Z', '2026-10-25T01:30:00Z', '2026-10-25T02:30:00Z'].map((time, i) => ({ id: `${i}`, time }));
    expect(all.map((s) => clockText(s, all))).toEqual(['01:30', '02:30 GMT+2', '02:30 GMT+1', '03:30']);
    expect(clockText({ id: 'x', time: '2026-03-29T01:30:00Z' }, [])).toBe('03:30'); // the skipped hour doubles nothing
  });
});

it('stampedName: the local time at the end', () => {
  expect(stampedName('Dokumente', '2026-12-20T09:41:59Z')).toBe('Dokumente_2026-12-20_10-41');
  expect(stampedName('a/b', '2026-12-31T23:05:00Z')).toBe('a_b_2027-01-01_00-05');
  const long = stampedName('ä'.repeat(200), '2026-12-20T09:41:00Z');
  expect(new TextEncoder().encode(long).length).toBeLessThanOrEqual(250); // room for _2, _3
  expect(long).toMatch(/^ä+_2026-12-20_10-41$/);
});

describe('statusText', () => {
  const row = (o: Partial<BrowseEntry>): BrowseEntry => ({ name: 'a', path: 'a', kind: 'file', size: 1, files: 0, status: 'deleted', ...o });
  it.each([
    [{ status: 'here' }, ''],
    [{ deleted_at: '2026-12-28T17:20:00Z' }, 'Deleted yesterday, 6:20 PM'],
    [{ deleted_at: '0001-01-01T00:00:00Z' }, 'Deleted'],
    [{ deleted_before: '2026-12-20T09:41:00Z' }, 'Deleted before Dec 20, 10:41 AM'],
    [{}, 'Deleted'],
    [{ status: 'missing' }, 'Not on this device yet'],
    [{ status: 'from-a-newer-blackup' }, ''],
  ])('%j', (o, text) => expect(plain(statusText(row(o)))).toBe(text));
});

it('sourceText says where a version is', () => {
  const of = (source: string) => sourceText({ source } as PathHistoryEntry);
  expect(['current', 'local', 'hub', 'backup', 'moon'].map(of)).toEqual(['now', 'on this device', 'on the hub', 'in the backup', 'moon']);
});

describe('emptyText', () => {
  const q = { dir: 'a', at: 'backup:1', query: '', showDeleted: true };
  it('in a past state the folder may not have been there', () => {
    expect(emptyText(q)).toBe('This folder was empty at that time, or not there.');
    expect(emptyText({ ...q, dir: '' })).toBe('The pool was empty at that time.');
  });
  it('now, and for a search', () => {
    expect(emptyText({ ...q, at: '' })).toBe('This folder is empty, or no longer there.');
    expect(emptyText({ ...q, at: '', dir: '' })).toBe('The pool is empty.');
    expect(emptyText({ ...q, query: 'x' })).toBe('Nothing found. The search looks at the names of files and folders in the whole pool, deleted ones too.');
    expect(emptyText({ ...q, query: 'x', showDeleted: false })).toBe('Nothing found. The search looks at the names of files and folders in the whole pool, but not at deleted ones.');
  });
});

it('codeText: the errors the explorer has its own words for', () => {
  const of = (code?: string) => codeText(new ApiError('conflict', 'raw words', code));
  expect(of('state-gone')).toBe('This state no longer exists.');
  expect(of('pool_folder_missing')).toMatch(/^The folder of this pool is not there\. /);
  expect(of('hub_unreachable')).toMatch(/^The hub cannot be reached\. /);
  expect(of('too_large')).toMatch(/too large/);
  expect(of('no_permission')).toBe('blackup is not allowed to write where the copy should go.');
  expect(of('paused')).toBeNull(); // ErrorText has words and a button for it
  expect(of()).toBeNull();
});

it('a restore refused because one runs has its own words in both languages', () => {
  const e = toApiError({ kind: 'conflict', message: 'raw words', code: 'restore_running' });
  expect(codeText(e)).toBe('A restore is already running in this pool. Wait until it has finished, or cancel it.');
  setLanguage('de', '');
  expect(codeText(e)).toMatch(/^In diesem Pool läuft schon eine Wiederherstellung\. /);
  expect(codeText(toApiError({ kind: 'conflict', message: 'a restore of this pool is already running', code: null }))).toBeNull(); // the code says it, not the words
});

it('skippedMore: how many of the skipped are not in the list', () => {
  const s = (skipped: string[], skipped_total?: number) => skippedMore({ skipped, skipped_total } as RestoreSummary);
  expect([s([]), s(['a']), s(['a'], 5)]).toEqual([0, 0, 4]);
});
