// Pure helpers for the conflict list (spec §7): expectations, groups of
// copies that share a current file, and request batches.
import type { ConflictItem, ResolveItem } from './gen/model';

/** Most items per resolve request (the daemon's request body limit). */
export const RESOLVE_BATCH = 1000;

/** The resolve item for a listed copy: both sides exactly as listed (mtime string unchanged). */
export function expectOf(i: ConflictItem): ResolveItem {
  return {
    path: i.path,
    expect: {
      copy: { exists: i.copy.exists, size: i.copy.size, mtime: i.copy.mtime },
      current: { exists: i.current.exists, size: i.current.size, mtime: i.current.mtime },
    },
  };
}

/** Number of copies per current file. */
export function groupSizes(items: ConflictItem[]): Map<string, number> {
  const m = new Map<string, number>();
  for (const i of items) m.set(i.current_path, (m.get(i.current_path) ?? 0) + 1);
  return m;
}

/** Copies that "take copies" skips as ambiguous: their current is shared by another selected copy. */
export function ambiguousCount(selected: ConflictItem[]): number {
  let n = 0;
  for (const size of groupSizes(selected).values()) if (size > 1) n += size;
  return n;
}

/** Most encoded bytes per resolve request (the daemon's body limit is 1 MiB; the rest is headroom). */
export const RESOLVE_BATCH_BYTES = 900 * 1024;

const encoder = new TextEncoder();

/** Bytes one item adds to a request: its JSON as UTF-8 plus the comma; the ~30 byte envelope is not counted. */
function costOf(i: ConflictItem): number {
  return encoder.encode(JSON.stringify(expectOf(i))).length + 1;
}

/**
 * Splits the items into requests of at most `size` items and `maxBytes`
 * encoded bytes. Copies of the same current file stay in one request (the
 * daemon detects ambiguity per request); only a group bigger than a limit on
 * its own is cut.
 */
export function batches(items: ConflictItem[], size: number, maxBytes: number = RESOLVE_BATCH_BYTES): ConflictItem[][] {
  const groups = new Map<string, { item: ConflictItem; cost: number }[]>();
  for (const i of items) {
    const e = { item: i, cost: costOf(i) };
    const g = groups.get(i.current_path);
    if (g) g.push(e);
    else groups.set(i.current_path, [e]);
  }
  const out: ConflictItem[][] = [];
  let cur: ConflictItem[] = [];
  let bytes = 0;
  const flush = () => {
    out.push(cur);
    cur = [];
    bytes = 0;
  };
  for (const g of groups.values()) {
    const gBytes = g.reduce((n, e) => n + e.cost, 0);
    if (cur.length > 0 && (cur.length + g.length > size || bytes + gBytes > maxBytes)) flush();
    for (const e of g) {
      if (cur.length > 0 && (cur.length === size || bytes + e.cost > maxBytes)) flush();
      cur.push(e.item);
      bytes += e.cost;
    }
  }
  if (cur.length > 0) out.push(cur);
  return out;
}
