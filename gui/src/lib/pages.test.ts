import { describe, expect, it } from 'vitest';
import { readPages } from './pages';

/** A list on the other side, in pages of 3; change: what happens to it before the nth question. */
function source(rows: string[], change: Record<number, () => string[]> = {}) {
  const asked: number[] = [];
  let now = rows;
  return {
    asked,
    ask: async (offset: number) => {
      now = change[asked.length]?.() ?? now;
      asked.push(offset);
      return { rows: now.slice(offset, offset + 3), more: now.length > offset + 3 };
    },
  };
}
const read = (s: ReturnType<typeof source>, want: number, have?: string[]) =>
  readPages({ ask: s.ask, items: (v) => v.rows, key: (r) => r, want, have });

describe('readPages', () => {
  it('reads until there are enough, each page from the last row known', async () => {
    const s = source([...'abcdefg']);
    expect((await read(s, 1)).items.join('')).toBe('abc');
    const r = await read(s, 4, ['a', 'b', 'c']);
    expect(r.items.join('')).toBe('abcde');
    expect(r.last.more).toBe(true);
    expect((await read(s, 100)).items.join('')).toBe('abcdefg');
    expect(s.asked).toEqual([0, 2, 0, 2, 4]);
  });
  it('an empty list is read once', async () => {
    const s = source([]);
    expect((await read(s, 5)).items).toEqual([]);
    expect(s.asked).toEqual([0]);
  });
  it('starts again if a row was removed or added before the page, so that none is missed or doubled', async () => {
    const removed = source([...'abcdefg'], { 0: () => [...'bcdefg'] });
    expect((await read(removed, 4, [...'abc'])).items.join('')).toBe('bcdef');
    const added = source([...'abcdefg'], { 0: () => [...'0abcdefg'] });
    expect((await read(added, 4, [...'abc'])).items.join('')).toBe('0abcd');
    const between = source([...'abcdefg'], { 0: () => [...'abzcdefg'] });
    expect((await read(between, 4, [...'abc'])).items.join('')).toBe('abzcd');
    const gone = source([...'abcdefg'], { 0: () => [] });
    expect((await read(gone, 4, [...'abc'])).items).toEqual([]);
  });
  it('a list that never holds still ends, without a row twice', async () => {
    let n = 0;
    const s = source([], Object.fromEntries(Array.from({ length: 50 }, (_, i) => [i, () => [`new${n++}`, ...'abcdefg']])));
    const { items } = await read(s, 7, ['x', 'y', 'z']);
    expect(new Set(items).size).toBe(items.length);
    expect(s.asked.length).toBeLessThan(20);
  });
});
