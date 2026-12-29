import { beforeEach, describe, expect, it } from 'vitest';
import type { MemberView, PoolSummary } from './gen/model';
import { board, deviceIcon, type Cell } from './board';
import { setLanguage } from './i18n/index.svelte';

const seen = '2026-12-20T08:00:00Z';
const synced = '2026-12-19T08:00:00Z';
const member = (device: string, over: Partial<MemberView> = {}): MemberView => ({
  device, name: device, self: false, online: true, completion: 100, need_files: 0, need_bytes: 0, addresses: [], ...over,
});
const me = member('SELF', { name: 'zebra', self: true, online: false, completion: undefined });
const pool = (id: string, list: MemberView[] | undefined, over: Partial<PoolSummary> = {}): PoolSummary => ({
  id, name: id, path: `/data/${id}`, status: 'member', open: true, members: 3, online: 2, state: 'idle',
  completion: 100, members_synced: 2, other_members: 2, member_list: list, keep_versions_s: 604800, ...over,
});
const now = { stale: false, paused: false };
/** The only pool's cells: this device, then the others. */
const cells = (p: PoolSummary, opts = now) => board([p], opts).rows[0]!.cells;
const other = (over: Partial<MemberView>, opts = now): Cell => cells(pool('p', [me, member('D', over)]), opts)[1]!;
const own = (over: Partial<PoolSummary>, opts = now): Cell => cells(pool('p', [me], over), opts)[0]!;

beforeEach(() => setLanguage('en', ''));

describe('devices', () => {
  it('this device first, the others by name', () => {
    const b = board([pool('p', [member('1', { name: 'nas 10' }), member('2', { name: 'Desktop' }), me, member('3', { name: 'nas 9' })])], now);
    expect(b.devices.map((d) => [d.name, d.self])).toEqual([['zebra', true], ['Desktop', false], ['nas 9', false], ['nas 10', false]]);
  });

  it('a device in two pools is one column, two of the same name stay two', () => {
    const b = board([
      pool('p', [me, member('AAAAAAA-1', { name: 'desktop' })]),
      pool('q', [me, member('BBBBBBB-1', { name: 'desktop' }), member('AAAAAAA-1', { name: 'desktop', addresses: ['tcp://203.0.113.5:22000'] })]),
    ], now);
    expect(b.devices.map((d) => [d.device, d.shortId])).toEqual([['SELF', ''], ['AAAAAAA-1', 'AAAAAAA'], ['BBBBBBB-1', 'BBBBBBB']]);
    expect(b.devices[1]!.addresses).toEqual(['tcp://203.0.113.5:22000']); // announced in one of them
    expect(b.rows.map((r) => r.cells.map((c) => c.state))).toEqual([['ok', 'ok', 'none'], ['ok', 'ok', 'ok']]);
  });

  it('a device without a name goes by its short ID', () => {
    expect(board([pool('p', [me, member('CCCCCCC-1', { name: '' })])], now).devices[1]!.name).toBe('CCCCCCC');
  });

  it('this device has a column even before any member is known', () => {
    const b = board([pool('p', undefined, { completion: 50 }), pool('q', [])], now);
    expect(b.devices).toMatchObject([{ device: '', self: true }]);
    expect(b.rows[0]!.cells).toEqual([{ state: 'syncing', percent: 50 }]);
    expect(board([], now)).toEqual({ devices: [], rows: [] });
  });

  it('members that are not known are not "not in the pool"', () => {
    expect(board([pool('p', [me, member('D')]), pool('q', undefined)], now).rows[1]!.cells.map((c) => c.state)).toEqual(['ok', 'unknown']);
  });

  it.each([['joining', 'none'], ['leaving', 'none'], ['member', 'unknown']])('nor with an empty list (%s)', (status, self) => {
    // the daemon sends [] while joining, and when it cannot read the pool's log
    const p = pool('q', [], { status, error: status === 'member' ? 'cannot read the ledger' : undefined });
    expect(board([pool('p', [me, member('D')]), p], now).rows[1]!.cells.map((c) => c.state)).toEqual([self, 'unknown']);
  });

  it('while leaving the known members are still told apart', () => {
    const b = board([pool('p', [me, member('D'), member('E')]), pool('q', [me, member('D', { completion: undefined })], { status: 'leaving' })], now);
    expect(b.rows[1]!.cells.map((c) => c.state)).toEqual(['none', 'unknown', 'none']);
  });
});

describe('cells of other devices', () => {
  it.each<[string, Partial<MemberView>, Cell]>([
    ['up to date', {}, { state: 'ok' }],
    ['transferring, rounded down', { completion: 64.9, last_synced: synced }, { state: 'syncing', percent: 64, since: synced }],
    ['never 100 % while something is missing', { completion: 99.6 }, { state: 'syncing', percent: 99 }],
    ['nor with only files missing', { completion: 100, need_files: 2 }, { state: 'syncing', percent: 99 }],
    ['unknown', { completion: undefined, last_synced: synced }, { state: 'unknown', since: synced }],
    ['unknown, null as the daemon sends it', { completion: null as never }, { state: 'unknown' }],
    ['offline, though it had everything', { online: false, last_seen: seen }, { state: 'offline', since: seen }],
    ['offline and files missing', { online: false, completion: 80, need_files: 12, last_seen: seen }, { state: 'offline', missing: 12, since: seen }],
    ['offline and unknown', { online: false, completion: undefined }, { state: 'offline' }],
  ])('%s', (_, over, want) => expect(other(over)).toEqual(want));
});

describe('cells of this device', () => {
  it.each<[string, Partial<PoolSummary>, Cell]>([
    ['up to date', {}, { state: 'ok' }],
    ['transferring', { completion: 99.6 }, { state: 'syncing', percent: 99 }],
    ['complete but still at it', { state: 'syncing' }, { state: 'syncing', percent: 99 }],
    ['state not known', { state: 'unknown' }, { state: 'unknown' }],
    ['folder error', { error: 'folder marker missing' }, { state: 'unknown' }],
    ['joining', { status: 'joining' }, { state: 'none' }],
    ['leaving', { status: 'leaving' }, { state: 'none' }],
    ['rejected', { status: 'rejected' }, { state: 'none' }],
    ['removed', { status: 'removed' }, { state: 'none' }],
  ])('%s', (_, over, want) => expect(own(over)).toEqual(want));
});

describe('paused and stale', () => {
  const both = pool('p', [me, member('D'), member('E', { online: false, last_seen: seen }), member('F', { completion: 5 })]);
  const row = pool('q', [me]);
  it('paused: this device is paused, the others unknown', () => {
    expect(board([both, row], { stale: false, paused: true }).rows.map((r) => r.cells.map((c) => c.state)))
      .toEqual([['paused', 'unknown', 'unknown', 'unknown'], ['paused', 'none', 'none', 'none']]);
  });
  it('paused: also a pool that is being joined or left; one this device is not in stays "–"', () => {
    const own = (status: string) => board([pool('p', [me], { status })], { stale: false, paused: true }).rows[0]!.cells[0]!.state;
    expect(['joining', 'leaving', 'rejected', 'removed'].map(own)).toEqual(['paused', 'paused', 'none', 'none']);
  });
  it('after the pause, until Syncthing is back, nobody is called offline', () => {
    const p = pool('p', both.member_list!, { state: 'unknown' });
    expect(board([p], { ...now, alone: true }).rows[0]!.cells.map((c) => c.state)).toEqual(Array(4).fill('unknown'));
    // the list may still be the one from during the pause
    expect(board([pool('p', [me], { state: 'paused', completion: 0 })], now).rows[0]!.cells).toEqual([{ state: 'unknown' }]);
  });
  it('stale: all unknown, paused or not', () => {
    for (const paused of [false, true]) {
      expect(cells(both, { stale: true, paused })).toEqual(Array(4).fill({ state: 'unknown' }));
    }
  });
});

describe('deviceIcon', () => {
  it('this device by its battery, a device with fixed addresses is a server', () => {
    expect(deviceIcon(me, {}, true)).toBe('laptop');
    expect(deviceIcon(me, {}, false)).toBe('desktop');
    expect(deviceIcon(member('D'), {}, true)).toBe('desktop');
    expect(deviceIcon(member('D', { addresses: ['tcp://203.0.113.5:22000'] }), {}, true)).toBe('server');
    expect(deviceIcon(member('D', { addresses: null as never }), {}, true)).toBe('desktop');
  });
  it('what the user picked counts first', () => {
    expect(deviceIcon(me, { SELF: 'server' }, true)).toBe('server');
    expect(deviceIcon(member('constructor'), {}, true)).toBe('desktop');
  });
});
