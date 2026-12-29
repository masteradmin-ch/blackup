import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { FakeIpc } from '../test/fakeIpc';
import type { WatchSummary } from './gen/model';
import { setLanguage } from './i18n/index.svelte';
import { setIpc } from './ipc';
import { canPause, pausedText, pauseEnd, pausePhase, requestPause, requestResume } from './pause';
import { connection, summary } from './stores/connection.svelte';

const sum = (over: Partial<WatchSummary> = {}): WatchSummary => ({
  overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [], ...over,
});
const zone = process.env.TZ;
let fake: FakeIpc;
beforeEach(() => {
  process.env.TZ = 'Europe/Zurich';
  fake = new FakeIpc();
  setIpc(fake);
});
afterEach(() => {
  if (zone === undefined) delete process.env.TZ;
  else process.env.TZ = zone;
  summary.value = null;
  connection.state = 'connecting';
  connection.apiLevel = null;
});

describe('pauseEnd', () => {
  const at = (s: string) => new Date(s);
  it('one hour, or no end', () => {
    expect(pauseEnd('hour', at('2026-12-29T23:30:00'))).toEqual(at('2026-12-30T00:30:00'));
    expect(pauseEnd('open', at('2026-12-29T23:30:00'))).toBeNull();
  });
  it.each([
    ['05:59 is before this morning', '2026-12-29T05:59:00', '2026-12-29T06:00:00'],
    ['06:00 is tomorrow', '2026-12-29T06:00:00', '2026-12-30T06:00:00'],
    ['evening', '2026-12-31T22:00:00', '2027-01-01T06:00:00'],
    ['the night the clock goes forward', '2027-03-27T22:00:00', '2027-03-28T06:00:00'],
    ['the night the clock goes back', '2026-10-24T22:00:00', '2026-10-25T06:00:00'],
    ['in the hour that comes twice', '2026-10-25T02:30:00', '2026-10-25T06:00:00'],
  ])('the next 06:00: %s', (_, now, want) => {
    const end = pauseEnd('morning', at(now))!;
    expect(end).toEqual(at(want));
    expect([end.getHours(), end.getMinutes()]).toEqual([6, 0]);
  });
  it('that is 7 or 9 hours away when the clock changes', () => {
    const hours = (now: string) => (pauseEnd('morning', at(now))!.getTime() - at(now).getTime()) / 3600_000;
    expect([hours('2027-03-27T22:00:00'), hours('2026-10-24T22:00:00')]).toEqual([7, 9]);
  });
});

describe('pausedText', () => {
  const now = new Date('2026-12-29T17:00:00+01:00');
  const until = (s?: string) => ({ paused: true, paused_until: s });
  const plain = (s: string) => s.replace(/\s/g, ' '); // some locales use narrow spaces
  it('says the time, and the day when it is not today', () => {
    expect(plain(pausedText(until('2026-12-29T18:00:00+01:00'), now))).toBe('Paused until 6:00 PM');
    expect(plain(pausedText(until('2026-12-30T06:00:00+01:00'), now))).toBe('Paused until Wed, Dec 30, 6:00 AM');
    expect(plain(pausedText(until('2027-12-29T06:00:00+01:00'), now))).toBe('Paused until Wed, Dec 29, 2027, 6:00 AM');
    expect(pausedText(until(), now)).toBe('Paused until you resume');
  });
  it('in German', () => {
    setLanguage('de', '');
    expect(plain(pausedText(until('2026-12-29T18:00:00+01:00'), now))).toBe('Pausiert bis 18:00');
    expect(plain(pausedText(until('2026-12-30T06:00:00+01:00'), now))).toBe('Pausiert bis Mi., 30. Dez., 06:00');
    expect(pausedText(until(), now)).toBe('Pausiert, bis du fortsetzt');
  });
  it('a day later in the reader\'s time zone, not in UTC', () => {
    // 23:30 UTC on the 29th is already the 30th here
    expect(plain(pausedText(until('2026-12-29T23:30:00Z'), now))).toBe('Paused until Wed, Dec 30, 12:30 AM');
  });
});

describe('pausePhase', () => {
  it.each<[Partial<WatchSummary>, string]>([
    [{}, ''],
    [{ paused: false }, ''],
    [{ overall: 'paused', paused: true }, 'paused'],
    [{ overall: 'paused', paused: true, pause_change: 'stopping' }, 'paused'],
    [{ overall: 'syncing', pause_change: 'starting' }, 'starting'],
    [{ overall: 'problem', pause_change: 'failed', pause_error: 'x' }, 'failed'],
    [{ pause_change: 'from-a-newer-one' }, ''],
  ])('%j is "%s"', (over, want) => {
    summary.value = sum(over);
    expect(pausePhase()).toBe(want);
  });
  it('nothing is known before the first summary', () => expect(pausePhase()).toBe(''));
});

it('only a running blackup of level 5 can pause', () => {
  const can = (state: typeof connection.state, level: number | null) => {
    Object.assign(connection, { state, apiLevel: level });
    return canPause();
  };
  expect([can('up', 5), can('up', 6), can('up', 4), can('up', null), can('down', 5), can('connecting', 5)]).toEqual([true, true, false, false, false, false]);
});

describe('requests', () => {
  it('send the end, or none', async () => {
    fake.on('POST', '/v1/pause', { paused: true }).on('POST', '/v1/resume', { paused: false });
    const before = Date.now();
    await requestPause('hour');
    await requestPause('open');
    await requestResume();
    const [hour, open, resume] = fake.calls;
    const end = new Date((hour!.body as { until: string }).until).getTime();
    expect(end - before - 3600_000).toBeGreaterThanOrEqual(0);
    expect(end - before - 3600_000).toBeLessThan(5000);
    expect([open!.body, resume!.path]).toEqual([{}, '/v1/resume']);
  });

  it('the same wish twice at once is one request, another one is sent at once', async () => {
    const answers: (() => void)[] = [];
    const wait = () => new Promise((r) => { answers.push(() => r({ paused: true })); });
    fake.on('POST', '/v1/pause', wait).on('POST', '/v1/resume', wait);
    const all = [requestPause('open'), requestPause('open'), requestResume(), requestResume(), requestPause('hour')];
    expect(fake.calls.map((c) => c.path)).toEqual(['/v1/pause', '/v1/resume', '/v1/pause']);
    answers.forEach((a) => a());
    await Promise.all(all);
    void requestPause('open');
    expect(fake.calls).toHaveLength(4); // over, so it may be asked again
    answers.forEach((a) => a());
  });

  it('the last wish counts: back to an earlier one that is still on its way is sent again', async () => {
    const answers: (() => void)[] = [];
    const wait = () => new Promise((r) => { answers.push(() => r({ paused: true })); });
    fake.on('POST', '/v1/pause', wait).on('POST', '/v1/resume', wait);
    const paths = () => fake.calls.splice(0).map((c) => c.path);
    const first = [requestResume(), requestPause('open'), requestResume()];
    expect(paths()).toEqual(['/v1/resume', '/v1/pause', '/v1/resume']);
    answers.splice(0).forEach((a) => a());
    await Promise.all(first);

    const old = requestPause('hour');
    const rest = [requestResume(), requestPause('hour')];
    expect(paths()).toEqual(['/v1/pause', '/v1/resume', '/v1/pause']);
    answers.shift()!(); // the first one is over, the last one is not
    await old;
    rest.push(requestPause('hour'));
    expect(paths()).toEqual([]);
    answers.splice(0).forEach((a) => a());
    await Promise.all(rest);
  });

  it('after a failure it can be asked again', async () => {
    fake.fail('POST', '/v1/resume', { kind: 'internal', message: 'disk full', code: null });
    await expect(requestResume()).rejects.toMatchObject({ message: 'disk full' });
    await expect(requestResume()).rejects.toMatchObject({ message: 'disk full' });
    expect(fake.count('POST', '/v1/resume')).toBe(2);
  });
});
