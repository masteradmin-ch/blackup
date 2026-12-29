// The overview's table: pools are rows, devices are columns.
import type { MemberView, PoolSummary } from './gen/model';
import type { DeviceIcon, TrayState } from './ipc';
import { currentLanguage } from './i18n/index.svelte';
import { isSyncing, isUnknown, wholePercent } from './poolText';

export interface BoardDevice {
  /** '' for this device while no pool has told its ID. */
  device: string;
  /** Untrusted; '' only together with device. */
  name: string;
  self: boolean;
  /** Announced in any of the pools. */
  addresses: string[];
  /** Tells it apart from another device of the same name, else ''. */
  shortId: string;
}

export interface Cell {
  state: 'ok' | 'syncing' | 'offline' | 'unknown' | 'paused' | 'none';
  percent?: number;
  /** Files an offline device is known to lack. */
  missing?: number;
  /** offline: when it was last seen; syncing and unknown: when it last had everything. */
  since?: string;
}

/** The colour of a cell. */
export const DOT: Record<Cell['state'], TrayState> = { ok: 'ok', syncing: 'syncing', paused: 'paused', offline: 'down', unknown: 'down', none: 'down' };

/** One cell per device, in the order of the devices. */
export interface BoardRow { pool: PoolSummary; cells: Cell[] }
/** alone: no longer paused, but Syncthing is not back, so the others cannot be heard yet. */
export interface BoardOptions { stale: boolean; paused: boolean; alone?: boolean }

const shortId = (device: string) => device.slice(0, 7); // the first block, as in the CLI

/** This device in a pool. */
export function ownCell(p: PoolSummary, o: BoardOptions): Cell {
  if (o.stale) return { state: 'unknown' };
  if (p.status === 'rejected' || p.status === 'removed') return { state: 'none' };
  if (o.paused) return { state: 'paused' };
  if (p.status !== 'member') return { state: 'none' };
  if (p.error || isUnknown(p)) return { state: 'unknown' };
  return isSyncing(p) ? { state: 'syncing', percent: wholePercent(p.completion) } : { state: 'ok' };
}

/** Another device in a pool. */
export function memberCell(m: MemberView, o: BoardOptions): Cell {
  if (o.stale || o.paused || o.alone) return { state: 'unknown' }; // no connection that could tell
  const at = (since?: string) => (since ? { since } : {});
  if (!m.online) return { state: 'offline', ...(m.need_files > 0 ? { missing: m.need_files } : {}), ...at(m.last_seen) };
  if (m.completion === undefined || m.completion === null) return { state: 'unknown', ...at(m.last_synced) };
  if (m.completion >= 100 && m.need_files === 0) return { state: 'ok' };
  return { state: 'syncing', percent: wholePercent(m.completion), ...at(m.last_synced) };
}

function cell(p: PoolSummary, d: BoardDevice, o: BoardOptions): Cell {
  if (d.self) return ownCell(p, o);
  // not loaded, or not known to blackup either (joining, unreadable log): that is not "not a member"
  if (!p.member_list?.length) return { state: 'unknown' };
  const m = p.member_list.find((x) => x.device === d.device);
  return m ? memberCell(m, o) : { state: 'none' };
}

function devicesOf(pools: PoolSummary[]): BoardDevice[] {
  const byId = new Map<string, BoardDevice>();
  for (const m of pools.flatMap((p) => p.member_list ?? [])) {
    const known = byId.get(m.device);
    if (known) known.addresses = [...new Set([...known.addresses, ...(m.addresses ?? [])])];
    else byId.set(m.device, { device: m.device, name: m.name || shortId(m.device), self: m.self, addresses: m.addresses ?? [], shortId: '' });
  }
  const all = [...byId.values()];
  const self = all.find((d) => d.self) ?? { device: '', name: '', self: true, addresses: [], shortId: '' };
  const order = new Intl.Collator(currentLanguage(), { numeric: true });
  const others = all.filter((d) => !d.self).sort((a, b) => order.compare(a.name, b.name) || (a.device < b.device ? -1 : 1));
  const devices = [self, ...others];
  const count = new Map<string, number>();
  // two spellings of an umlaut look the same too
  for (const d of devices) count.set(d.name.normalize(), (count.get(d.name.normalize()) ?? 0) + 1);
  for (const d of devices) if (count.get(d.name.normalize())! > 1) d.shortId = shortId(d.device);
  return devices;
}

export function board(pools: PoolSummary[], opts: BoardOptions): { devices: BoardDevice[]; rows: BoardRow[] } {
  if (pools.length === 0) return { devices: [], rows: [] };
  const devices = devicesOf(pools);
  return { devices, rows: pools.map((pool) => ({ pool, cells: devices.map((d) => cell(pool, d, opts)) })) };
}

/** chosen: what the user picked, by device ID. */
export function deviceIcon(m: Pick<MemberView, 'device' | 'self' | 'addresses'>, chosen: Record<string, DeviceIcon>, hasBattery: boolean): DeviceIcon {
  if (Object.hasOwn(chosen, m.device)) return chosen[m.device]!;
  if (m.self) return hasBattery ? 'laptop' : 'desktop';
  return m.addresses?.length ? 'server' : 'desktop';
}
