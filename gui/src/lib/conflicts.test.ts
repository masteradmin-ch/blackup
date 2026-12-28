import { describe, expect, it } from 'vitest';
import { FakeIpc } from '../test/fakeIpc';
import { setIpc } from './ipc';
import type { ConflictItem, ResolveRequest } from './gen/model';
import { batches, bulkPlan, expectOf, gitClass, groupByFile, RESOLVE_BATCH, RESOLVE_BATCH_BYTES, takeOneThenKeepRest } from './conflicts';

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

  it('groups versions by file, newest first, with the first known device', () => {
    const at = (h: string) => ({ exists: true, size: 1, mtime: `2026-11-01T${h}:00:00Z` });
    const g = groupByFile([
      { ...item('b1', 'b'), git: 'index' },
      { ...item('a1', 'a'), copy: at('08') }, { ...item('a2', 'a'), copy: at('09'), in_use_by: 'desktop' },
    ]);
    expect(g.map((f) => [f.path, f.git, f.inUseBy, f.others.map((o) => o.path)])).toEqual([['b', 'index', '', ['b1']], ['a', '', 'desktop', ['a2', 'a1']]]);
  });

  it('classifies Git files by path when the daemon does not', () => {
    const cases: Record<string, string> = {
      '.git/index': 'index', 'a/.git/index': 'index', 'a/.git/HEAD': 'internal', 'a/.git/refs/index': 'internal', 'a/.git/modules/b/index': 'internal',
      'a/index': '', '.gitignore': '', 'a.git/index': '', 'a/.git': 'internal',
    };
    for (const [path, want] of Object.entries(cases)) expect(gitClass(path), path).toBe(want);
    expect(groupByFile([item('x', 'r/.git/HEAD')])[0]!.git).toBe('internal');
  });

  it('leaves internal Git files out of bulk actions, and several versions out of "use the other"', () => {
    const g = groupByFile([
      item('a1', 'a'), item('b1', 'b'), item('b2', 'b'), { ...item('i1', 'i'), git: 'index' }, { ...item('h1', 'h'), git: 'internal' },
    ]);
    const plan = (k: 'current' | 'copy') => { const p = bulkPlan(g, k); return [p.files.map((f) => f.path), p.git, p.several]; };
    expect(plan('current')).toEqual([['a', 'b', 'i'], 1, 0]);
    expect(plan('copy')).toEqual([['a', 'i'], 1, 1]);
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

describe('takeOneThenKeepRest', () => {
  const LIST = '/v1/pools/p1/conflicts';
  const URL = '/v1/pools/p1/conflicts/resolve';
  const one = () => [item('a1', 'a'), item('a2', 'a'), item('a3', 'a')];
  const newer = item('a2', 'a').copy; // the file is the chosen version now
  const setup = (after: ConflictItem[], second?: () => unknown) => {
    const fake = new FakeIpc();
    setIpc(fake);
    let n = 0;
    fake.on('GET', LIST, { files: [], items: after });
    fake.on('POST', URL, (req: ResolveRequest) => {
      if (++n === 2 && second) return second();
      return { items: req.items.map((i) => ({ path: i.path, current_path: 'a', result: 'resolved' })), resolved: req.items.length, skipped: 0 };
    });
    return () => fake.calls.filter((c) => c.path === URL).map((c) => c.body as ResolveRequest);
  };
  const run = () => takeOneThenKeepRest('p1', groupByFile(one())[0]!, 'a2');
  const rest = () => one().filter((i) => i.path !== 'a2').map((i) => ({ ...i, current: newer }));

  it('takes one, then keeps the file for the others as listed again', async () => {
    const sent = setup(rest());
    const r = await run();
    expect(sent().map((b) => [b.keep, b.items.map((i) => i.path)])).toEqual([['copy', ['a2']], ['current', ['a1', 'a3']]]);
    expect(sent()[1]!.items[0]!.expect.current).toEqual(newer);
    expect(r.every((i) => i.result === 'resolved')).toBe(true);
  });

  it('does not touch a version that came in just now, nor one edited since', async () => {
    const [a1, a3] = rest();
    const sent = setup([a1!, { ...a3!, copy: { ...a3!.copy, size: 99 } }, { ...item('a4', 'a'), current: newer }]);
    const r = await run();
    expect(sent()[1]!.items.map((i) => i.path)).toEqual(['a1']);
    expect(r.find((i) => i.path === 'a3')).toMatchObject({ result: 'skipped', reason: 'changed' });
  });

  it.each([['deleted', { exists: false, size: 0, mtime: '0001-01-01T00:00:00Z' }], ['replaced', { exists: true, size: 5, mtime: '2026-11-03T00:00:00Z' }]])(
    'puts nothing away when the file was %s right after the choice', async (_n, current) => {
      const sent = setup(rest().map((i) => ({ ...i, current })));
      const r = await run();
      expect(sent()).toHaveLength(1);
      expect(r.map((i) => [i.path, i.reason])).toEqual([['a2', undefined], ['a1', 'changed'], ['a3', 'changed']]);
    });

  it('gives the others the reason when the second step fails', async () => {
    setup(rest(), () => { throw { kind: 'internal', message: 'disk full', code: null }; });
    expect((await run()).map((i) => [i.path, i.result, i.reason])).toEqual([
      ['a2', 'resolved', undefined], ['a1', 'skipped', 'error: disk full'], ['a3', 'skipped', 'error: disk full'],
    ]);
  });

  it('stops when the chosen version was not taken', async () => {
    const fake = new FakeIpc();
    setIpc(fake);
    fake.on('POST', URL, { items: [{ path: 'a2', current_path: 'a', result: 'skipped', reason: 'changed' }], resolved: 0, skipped: 1 });
    expect(await run()).toHaveLength(1);
    expect(fake.calls).toHaveLength(1);
  });
});
