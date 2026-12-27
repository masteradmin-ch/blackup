import { describe, expect, it } from 'vitest';
import type { ConflictItem } from './gen/model';
import { ambiguousCount, batches, expectOf, groupSizes, RESOLVE_BATCH, RESOLVE_BATCH_BYTES } from './conflicts';

const item = (path: string, current: string): ConflictItem => ({
  path, current_path: current, origin: 'laptop', regular: true,
  copy: { exists: true, size: 1, mtime: '2026-11-01T10:00:00.123456789+01:00' },
  current: { exists: true, size: 2, mtime: '2026-11-01T09:00:00Z' },
});

describe('conflict helpers', () => {
  it('builds the expectation from both sides exactly as listed', () => {
    const i = item('a.sync-conflict-1.txt', 'a.txt');
    expect(expectOf(i)).toEqual({
      path: 'a.sync-conflict-1.txt',
      expect: {
        copy: { exists: true, size: 1, mtime: '2026-11-01T10:00:00.123456789+01:00' },
        current: { exists: true, size: 2, mtime: '2026-11-01T09:00:00Z' },
      },
    });
  });

  it('counts copies per current file', () => {
    const g = groupSizes([item('a1', 'a'), item('a2', 'a'), item('b1', 'b')]);
    expect(g.get('a')).toBe(2);
    expect(g.get('b')).toBe(1);
  });

  it('counts selected copies that share their current with another selected copy', () => {
    expect(ambiguousCount([item('a1', 'a'), item('a2', 'a'), item('a3', 'a'), item('b1', 'b')])).toBe(3);
    expect(ambiguousCount([item('a1', 'a'), item('b1', 'b')])).toBe(0);
    expect(ambiguousCount([])).toBe(0);
  });

  it('splits into batches of at most the limit without splitting a group', () => {
    expect(RESOLVE_BATCH).toBe(1000);
    const items = [item('a1', 'a'), item('b1', 'b'), item('a2', 'a'), item('c1', 'c'), item('c2', 'c')];
    const out = batches(items, 3);
    expect(out.map((b) => b.map((i) => i.path))).toEqual([['a1', 'a2', 'b1'], ['c1', 'c2']]);
    expect(batches([], 3)).toEqual([]);
  });

  it('cuts a group only when it alone exceeds the limit', () => {
    const items = ['1', '2', '3', '4', '5'].map((n) => item(`a${n}`, 'a'));
    expect(batches(items, 2).map((b) => b.length)).toEqual([2, 2, 1]);
  });

  it('splits by bytes, counting UTF-8 length and a comma per item', () => {
    expect(RESOLVE_BATCH_BYTES).toBe(900 * 1024);
    const items = ['a', 'b', 'c'].map((n) => item(`${n}.sync-conflict-1.txt`, `${n}.txt`));
    const cost = new TextEncoder().encode(JSON.stringify(expectOf(items[0]!))).length + 1;
    expect(batches(items, 1000, cost * 2).map((b) => b.length)).toEqual([2, 1]);
    expect(batches(items, 1000, cost * 2 - 1).map((b) => b.length)).toEqual([1, 1, 1]);
    expect(batches(items, 1000, cost * 3).map((b) => b.length)).toEqual([3]);
    // multi-byte names count by encoded length, not by characters
    const wide = [item('\u00e4\u00e4\u00e4.sync-conflict-1.txt', 'x'), item('\u00e4\u00e4\u00e4.sync-conflict-2.txt', 'y')];
    const wJson = JSON.stringify(expectOf(wide[0]!));
    const wCost = new TextEncoder().encode(wJson).length + 1;
    const cCost = wJson.length + 1;
    expect(wCost - cCost).toBe(3);
    // cap between the two totals: bytes need two batches, characters would fit in one
    expect(batches(wide, 1000, 2 * wCost - 3).map((b) => b.length)).toEqual([1, 1]);
  });

  it('keeps a group in one byte batch and cuts one that exceeds the cap alone', () => {
    const grp = ['1', '2', '3'].map((n) => item(`a${n}.sync-conflict-1.txt`, 'a.txt'));
    const other = item('b.sync-conflict-1.txt', 'b.txt');
    const cost = new TextEncoder().encode(JSON.stringify(expectOf(grp[0]!))).length + 1;
    expect(batches([other, ...grp], 1000, cost * 4).map((b) => b.map((i) => i.path))).toEqual([
      [other.path, ...grp.map((i) => i.path)],
    ]);
    // the group moves to a new batch as a whole
    expect(batches([other, ...grp], 1000, cost * 3).map((b) => b.length)).toEqual([1, 3]);
    // a group over the cap on its own is cut
    expect(batches(grp, 1000, cost * 2).map((b) => b.length)).toEqual([2, 1]);
  });
});
