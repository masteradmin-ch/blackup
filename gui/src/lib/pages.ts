interface Reading<T, V> {
  ask(offset: number): Promise<V>;
  items(page: V): T[];
  /** Tells the rows apart. */
  key(item: T): string;
  /** How many rows are wanted at least, if there are so many. */
  want: number;
  /** Reads on until this row is there. */
  until?(item: T): boolean;
  /** The rows read before, to go on from there. */
  have?: T[];
}

const TRIES = 3;

/**
 * Reads a list in pages while it may change on the other side. Each page begins with the last row
 * known: if it is no longer in its place, a row before it came or went, and going on would miss one
 * or have one twice, so it is read from the start. No row comes twice, however the list changes.
 */
export async function readPages<T, V extends { more: boolean }>(o: Reading<T, V>): Promise<{ items: T[]; last: V }> {
  let have = o.have ?? [];
  for (let left = TRIES; ; left--) {
    const read = await pass(o, have, left === 1);
    if (read) return read;
    have = [];
  }
}

/** null: the list has changed; with anyway it goes on with what there is. */
async function pass<T, V extends { more: boolean }>(o: Reading<T, V>, have: T[], anyway: boolean): Promise<{ items: T[]; last: V } | null> {
  const items = [...have];
  const known = new Set(items.map(o.key));
  let there = !o.until || items.some(o.until);
  for (;;) {
    const before = items.at(-1);
    const last = await o.ask(Math.max(0, items.length - 1));
    const page = o.items(last);
    const fresh = page.filter((i) => !known.has(o.key(i)));
    if (before !== undefined && !anyway) {
      const first = page[0];
      if (first === undefined || o.key(first) !== o.key(before) || fresh.length !== page.length - 1) return null;
    }
    for (const i of fresh) known.add(o.key(i));
    items.push(...fresh);
    there ||= fresh.some(o.until!);
    if (!last.more || (there && items.length >= o.want) || fresh.length === 0) return { items, last };
  }
}
