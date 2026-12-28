// Helpers for the conflict list: files with their versions, what the bulk
// actions may touch, request batches, and choosing one of several versions.
import * as api from './api';
import type { ConflictItem, ConflictSide, ResolveItem, ResolveItemResult } from './gen/model';
import { formatDate } from './i18n/index.svelte';

/** One file with the versions that compete for its name (conflictFile in internal/cli). */
export interface ConflictFileGroup {
  path: string;
  current: ConflictSide;
  /** The device that made the version in use, '' if unknown. */
  inUseBy: string;
  /** '' | 'index' | 'internal' */
  git: string;
  /** Newest first. */
  others: ConflictItem[];
}

/** conflict.GitClass, for a daemon before API level 4, which does not send it. */
export function gitClass(path: string): string {
  const parts = path.split('/');
  const at = parts.indexOf('.git');
  if (at < 0) return '';
  return at === parts.length - 2 && parts[at + 1] === 'index' ? 'index' : 'internal';
}

/** The time of every version, by path; with seconds where two would read the same. */
export function versionTimes(f: ConflictFileGroup): Map<string, string> {
  const all = f.others.map((o) => formatDate(o.copy.mtime));
  if (f.current.exists) all.push(formatDate(f.current.mtime));
  const seconds = new Set(all).size < all.length;
  return new Map(f.others.map((o) => [o.path, formatDate(o.copy.mtime, seconds)]));
}

/** One entry per file, in the order of its first version in the list. */
export function groupByFile(items: ConflictItem[]): ConflictFileGroup[] {
  const groups = new Map<string, ConflictFileGroup>();
  for (const i of items) {
    let g = groups.get(i.current_path);
    if (!g) {
      g = { path: i.current_path, current: i.current, inUseBy: '', git: i.git ?? gitClass(i.current_path), others: [] };
      groups.set(i.current_path, g);
    }
    g.inUseBy ||= i.in_use_by ?? '';
    g.others.push(i);
  }
  for (const g of groups.values()) g.others.sort((a, b) => Date.parse(b.copy.mtime) - Date.parse(a.copy.mtime));
  return [...groups.values()];
}

const sameSide = (a: ConflictSide, b: ConflictSide) => a.exists === b.exists && a.size === b.size && a.mtime === b.mtime;

export type Keep = 'current' | 'copy';

/**
 * What a bulk action does with these files: Git's internal files are decided
 * one by one only, and "use the other version" needs exactly one other.
 */
export function bulkPlan(files: ConflictFileGroup[], keep: Keep): { files: ConflictFileGroup[]; git: number; several: number } {
  const noGit = files.filter((f) => f.git !== 'internal');
  const ok = keep === 'copy' ? noGit.filter((f) => f.others.length === 1) : noGit;
  return { files: ok, git: files.length - noGit.length, several: noGit.length - ok.length };
}

/**
 * Puts one of a file's versions in use, then puts the others away. The list
 * is read again in between, since the file in use is another one then; a
 * version that is not in `group` (it came in just now) or was edited since is
 * not touched, and none is if the file is no longer the chosen version. If the
 * second step fails, the others stay and get its reason.
 */
export async function takeOneThenKeepRest(ref: string, group: ConflictFileGroup, path: string): Promise<ResolveItemResult[]> {
  const chosen = group.others.find((o) => o.path === path);
  if (!chosen) return [];
  const first = (await api.resolveConflicts(ref, { keep: 'copy', items: [expectOf(chosen)] })).items;
  const rest = new Map(group.others.filter((o) => o !== chosen).map((o) => [o.path, o]));
  if (rest.size === 0 || first[0]?.result !== 'resolved') return first;
  const done = [...first];
  try {
    const left: ConflictItem[] = [];
    for (const i of (await api.conflicts(ref)).items) {
      const seen = rest.get(i.path);
      if (!seen || i.current_path !== group.path) continue;
      if (sameSide(i.copy, seen.copy) && sameSide(i.current, chosen.copy)) left.push(i);
      else done.push({ path: i.path, current_path: group.path, result: 'skipped', reason: 'changed' });
    }
    for (const batch of batches(left, RESOLVE_BATCH)) {
      done.push(...(await api.resolveConflicts(ref, { keep: 'current', items: batch.map(expectOf) })).items);
    }
  } catch (e) {
    const known = new Set(done.map((r) => r.path));
    for (const p of rest.keys()) {
      if (!known.has(p)) done.push({ path: p, current_path: group.path, result: 'skipped', reason: `error: ${api.toApiError(e).message}` });
    }
  }
  return done;
}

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
