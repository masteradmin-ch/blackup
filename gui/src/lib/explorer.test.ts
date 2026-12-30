import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeIpc } from '../test/fakeIpc';
import { Explorer } from './explorer.svelte';
import type { BrowseRequest, BrowseView, ListInfo, PathHistoryRequest, PathHistoryView, PoolState, StatesRequest } from './gen/model';
import { setIpc, type IpcError } from './ipc';
import { _resetDismissedForTests } from './poolRestore.svelte';
import { connection } from './stores/connection.svelte';

const PAGE = 5;
const state = (n: number): PoolState => ({ id: `backup:${n}`, time: `2026-12-${10 + n}T10:00:00Z` });
const list: ListInfo = { origin: 'hub', reachable: true, incomplete: false, as_of: '2026-12-13T10:00:00Z' };
const stateGone: IpcError = { kind: 'not_found', message: 'raw', code: 'state-gone' };
const folderMissing: IpcError = { kind: 'conflict', message: 'raw', code: 'pool_folder_missing' };

let fake: FakeIpc;
let ex: Explorer;
let states: PoolState[];
let info: ListInfo;
let names: Record<string, string[]>; // by folder
let versions: string[]; // of the open path
let asked: string[]; // the questions in their order
/** Questions whose text begins with this wait for release(). */
let hold: string;
let held: (() => void)[];

async function gate(q: string): Promise<void> {
  asked.push(q);
  if (hold && q.startsWith(hold)) await new Promise<void>((res) => held.push(res));
}
const release = async () => {
  hold = '';
  held.splice(0).forEach((f) => f());
  await later(0);
};
const later = (ms: number) => vi.advanceTimersByTimeAsync(ms);
const shown = () => ex.rows.map((r) => r.name).join('');
const visibility = (value: DocumentVisibilityState) => vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(value);

function browse(b: BrowseRequest): BrowseView {
  if (b.at && !states.some((s) => s.id === b.at)) throw stateGone;
  const all = (names[b.dir] ?? []).filter((n) => !b.search || n.includes(b.search));
  const from = b.offset ?? 0;
  const entries = all.slice(from, from + PAGE).map((name) => ({ name, path: b.dir ? `${b.dir}/${name}` : name, kind: 'file', size: 1, files: 0, status: 'here' }));
  return { dir: b.dir, at: b.at ?? '', entries, total: all.length, more: all.length > from + PAGE, bytes: all.length, files: all.length };
}
function history(h: PathHistoryRequest): PathHistoryView {
  const from = h.offset ?? 0;
  const entries = versions.slice(from, from + PAGE).map((id) => ({ id, kind: 'dir', source: 'backup', time: '2026-12-10T10:00:00Z', size: 1, files: 1, current: false, reachable: true }));
  return { path: h.path, kind: 'dir', there: true, entries, more: versions.length > from + PAGE };
}

beforeEach(() => {
  vi.useFakeTimers();
  _resetDismissedForTests();
  connection.state = 'up';
  hold = '';
  held = [];
  asked = [];
  states = [state(3), state(2), state(1)];
  info = list;
  names = { '': ['a', 'b'], sub: ['c'] };
  versions = ['v1', 'v2'];
  fake = new FakeIpc();
  setIpc(fake);
  fake.on('POST', '/v1/explorer/states', async (b: StatesRequest) => {
    await gate(b.refresh ? 'refresh' : 'states');
    return { pool: 'docs', pool_id: 'p1', states, list: info };
  });
  fake.on('POST', '/v1/explorer/browse', async (b: BrowseRequest) => {
    await gate(`browse ${b.dir}@${b.at ?? ''}?${b.search ?? ''}${b.deleted ? '' : ' without deleted'}${b.offset ? ` +${b.offset}` : ''}`);
    return browse(b);
  });
  fake.on('POST', '/v1/explorer/history', async (h: PathHistoryRequest) => {
    await gate(`history ${h.path}${h.offset ? ` +${h.offset}` : ''}`);
    return history(h);
  });
  fake.on('GET', '/v1/restore/job', async () => {
    await gate('job');
    return { id: '', pool: 'docs', state: '', request: { pool: 'docs', paths: [] }, files: 0 };
  });
});
afterEach(() => {
  ex.destroy();
  vi.useRealTimers();
});
const opened = async (path?: string) => {
  ex = new Explorer('p1', path);
  await later(0);
  asked = [];
};

describe('opening', () => {
  it('shows what is known, then asks the hub, then reads again', async () => {
    hold = 'refresh';
    ex = new Explorer('p1');
    expect([ex.loading, ex.asked]).toEqual([true, false]);
    await later(0);
    expect(asked.sort()).toEqual(['browse @?', 'job', 'refresh', 'states']);
    expect([shown(), ex.loading, ex.refreshing, ex.asked]).toEqual(['ab', false, true, false]);
    expect([ex.pool, ex.states.length, ex.list, ex.total]).toEqual(['docs', 3, list, 2]);
    asked = [];
    names[''] = ['a', 'b', 'n'];
    await release();
    expect(asked).toEqual(['browse @?']);
    expect([shown(), ex.refreshing, ex.asked]).toEqual(['abn', false, true]);
  });

  it('then once a minute, counted from the last answer', async () => {
    await opened();
    await later(59_000);
    expect(asked).toEqual([]);
    hold = 'refresh';
    await later(1000);
    await later(90_000);
    expect(asked).toEqual(['refresh']); // never two at a time
    await release();
    asked = [];
    await later(59_000);
    expect(asked).toEqual([]);
    await later(1000);
    expect(asked).toEqual(['refresh', 'browse @?']);
  });

  it('at a file: its folder with its history', async () => {
    ex = new Explorer('p1', 'sub/c');
    await later(0);
    expect([ex.dir, ex.open, shown()]).toEqual(['sub', 'sub/c', 'c']);
    expect(ex.history!.entries.map((e) => e.id)).toEqual(['v1', 'v2']);
    ex.destroy();
    ex = new Explorer('p1', 'a');
    expect([ex.dir, ex.open]).toEqual(['', 'a']);
  });
});

describe('opening at a file', () => {
  it('beyond the first page: its row is there, and stays', async () => {
    names.sub = [...'abcdefghijklmnop'];
    ex = new Explorer('p1', 'sub/h');
    await later(0);
    expect([shown(), ex.more, ex.pathMissing]).toEqual(['abcdefghi', true, false]);
    await ex.refresh();
    expect([shown(), ex.open]).toEqual(['abcdefghi', 'sub/h']);
  });

  it('that only the hub knows of is never called missing', async () => {
    names.sub = [...'abcdefgh'];
    hold = 'refresh';
    ex = new Explorer('p1', 'sub/x');
    await later(0);
    expect([ex.loading, ex.asked, ex.pathMissing]).toEqual([false, false, false]);
    names.sub = [...'abcdefghx'];
    await release();
    expect([shown(), ex.pathMissing]).toEqual(['abcdefghx', false]);
  });

  it('is not called missing before the rows are read again after the hub', async () => {
    hold = 'refresh';
    ex = new Explorer('p1', 'sub/x');
    await later(0);
    const [go] = held.splice(0);
    hold = 'browse';
    go!();
    await later(0);
    expect([ex.asked, held.length, ex.pathMissing]).toEqual([true, 1, false]);
    await release();
    expect(ex.pathMissing).toBe(true);
    ex.goDir('');
    expect(ex.pathMissing).toBe(false);
  });

  it('that is missing in a large folder: read in full until the hub was asked, then only the first page', async () => {
    names.sub = [...'abcdefghijklmnop'];
    await opened('sub/x');
    expect([shown(), ex.more, ex.total, ex.pathMissing]).toEqual(['abcde', true, 16, true]);
    await later(120_000);
    expect(asked.filter((q) => q.startsWith('browse'))).toEqual(['browse sub@?', 'browse sub@?']);
    expect([shown(), ex.pathMissing]).toEqual(['abcde', true]);
    await ex.loadMore();
    expect(shown()).toBe('abcdefghi');
  });

  it('that comes with the list of a hub that could not be reached at first', async () => {
    names.sub = [...'abcdefgh'];
    info = { origin: 'none', reachable: false, incomplete: false, problem: 'unreachable' };
    await opened('sub/x');
    expect(ex.pathMissing).toBe(true);
    info = list;
    names.sub = [...'abcdefghx'];
    await later(60_000);
    expect([shown(), ex.pathMissing]).toEqual(['abcdefghx', false]);
  });

  it('a new list is searched to the end once', async () => {
    names.sub = [...'abcdefghijklmnop'];
    await opened('sub/x');
    const browses = () => asked.splice(0).filter((q) => q.startsWith('browse')).length;
    await later(60_000);
    expect(browses()).toBe(1);
    info = { ...list, as_of: '2026-12-14T10:00:00Z' };
    await later(60_000);
    expect(browses()).toBe(4);
    expect([shown(), ex.more, ex.pathMissing]).toEqual(['abcde', true, true]);
    await later(60_000);
    expect(browses()).toBe(1);
  });

  it('that comes on a later page of a list that is otherwise the same', async () => {
    names.sub = [...'abcdefghijklmnop'];
    await opened('sub/x');
    expect(ex.pathMissing).toBe(true);
    names.sub = [...'abcdefghijklmnopx']; // made just now on this device
    await later(60_000);
    expect([ex.rows.at(-1)!.name, ex.pathMissing]).toEqual(['x', false]);
  });

  it('that shows up by itself is no longer missing', async () => {
    await opened('sub/x');
    names.sub = ['c', 'x'];
    await ex.refresh();
    expect(ex.pathMissing).toBe(false);
  });

  it('a deleted one is not missing while deleted ones are hidden', async () => {
    names.sub = ['c', 'x'];
    await opened('sub/x');
    names.sub = ['c'];
    ex.showDeleted = false;
    await ex.refresh();
    expect([shown(), ex.pathMissing]).toEqual(['c', false]);
  });

  it('missing before the hub was asked: showing more keeps what it brought', async () => {
    names.sub = [...'abcdefghijklmnop'];
    hold = 'refresh';
    ex = new Explorer('p1', 'sub/x');
    await later(0);
    expect([shown(), ex.more]).toEqual(['abcde', true]);
    asked = [];
    await ex.loadMore();
    expect([shown(), asked]).toEqual(['abcdefghi', ['browse sub@? +4']]);
    await release();
    expect([shown(), ex.more, ex.pathMissing]).toEqual(['abcdefghi', true, true]);
  });

  it('an error says nothing about the path; after it the path is still missing', async () => {
    await opened('sub/x');
    const good = fake.routes.get('POST /v1/explorer/browse')!;
    expect(ex.pathMissing).toBe(true);
    fake.fail('POST', '/v1/explorer/browse', folderMissing);
    await ex.refresh();
    expect([ex.error!.code, ex.pathMissing]).toEqual(['pool_folder_missing', false]);
    fake.on('POST', '/v1/explorer/browse', good);
    await ex.refresh();
    expect([ex.error, shown(), ex.pathMissing]).toEqual([null, 'c', true]);
  });

  it('named in the other Unicode form', async () => {
    const [nfc, nfd] = ['\u00e4', 'a\u0308'];
    names[nfc] = [...'abcdef', nfc];
    const wasBrowse = fake.routes.get('POST /v1/explorer/browse')!;
    const wasHistory = fake.routes.get('POST /v1/explorer/history')!;
    fake.on('POST', '/v1/explorer/browse', (b: BrowseRequest) => wasBrowse({ ...b, dir: b.dir.normalize() }, ''));
    fake.on('POST', '/v1/explorer/history', (h: PathHistoryRequest) => wasHistory({ ...h, path: h.path.normalize() }, ''));
    ex = new Explorer('p1', `${nfd}/${nfd}`);
    await later(0);
    expect([ex.dir, ex.loading, ex.pathMissing]).toEqual([nfc, false, false]);
    expect(ex.rows.map((r) => r.path)).toContain(ex.open);
  });
});

describe('states', () => {
  it('older and newer go step by step and stop at the ends', async () => {
    await opened();
    expect([ex.canOlder, ex.canNewer, ex.current]).toEqual([true, false, null]);
    ex.newer();
    expect(ex.at).toBe('');
    ex.older();
    expect([ex.at, ex.current]).toEqual(['backup:3', state(3)]);
    ex.older();
    ex.older();
    ex.older();
    expect([ex.at, ex.canOlder, ex.canNewer]).toEqual(['backup:1', false, true]);
    ex.newer();
    expect(ex.at).toBe('backup:2');
    ex.newer();
    ex.newer();
    expect(ex.at).toBe('');
    ex.goState('backup:1');
    ex.now();
    expect(ex.at).toBe('');
  });

  it('the folder stays, also if it was not there then', async () => {
    await opened();
    ex.goDir('sub');
    await later(0);
    names = { '': ['a'] };
    ex.goState('backup:1');
    await later(0);
    expect([ex.dir, ex.rows, ex.total, ex.error, ex.loading]).toEqual(['sub', [], 0, null, false]);
  });

  it('one that no longer exists: back to now, and says so until the next step', async () => {
    await opened();
    ex.goDir('sub');
    ex.goState('backup:2');
    await later(0);
    states = [state(3)];
    asked = [];
    await later(60_000);
    expect(asked).toEqual(['refresh', 'browse sub@backup:2?', 'browse sub@?']);
    expect([ex.at, ex.dir, ex.stateGone, ex.error, shown()]).toEqual(['', 'sub', true, null, 'c']);
    await later(60_000);
    expect(ex.stateGone).toBe(true);
    ex.older();
    expect(ex.stateGone).toBe(false);
  });

  it('gone when chosen: the list of states is read again', async () => {
    await opened();
    states = [state(3)];
    ex.goState('backup:1');
    await later(0);
    expect(asked.sort()).toEqual(['browse @?', 'browse @backup:1?', 'states']);
    expect([ex.at, ex.states.length, ex.stateGone]).toEqual(['', 1, true]);
  });

  it('one that vanished is still named until now is shown', async () => {
    await opened();
    ex.goState('backup:2');
    await later(0);
    states = [state(3)];
    hold = 'browse';
    await later(60_000);
    expect([ex.states.length, ex.at, ex.current]).toEqual([1, 'backup:2', state(2)]);
    await release();
    expect([ex.at, ex.current]).toEqual(['', null]);
  });

  it('one that only a history tells of is named from there', async () => {
    versions = ['backup:9'];
    await opened('a');
    ex.goState('backup:9');
    expect(ex.current).toEqual({ id: 'backup:9', time: '2026-12-10T10:00:00Z' });
    await later(0);
  });

  it('gone while the hub is being asked: its answer is not lost', async () => {
    await opened();
    hold = 'refresh';
    void ex.refresh();
    await later(0);
    asked = [];
    ex.goState('backup:1');
    states = [state(4), state(3)];
    await later(0);
    expect([ex.stateGone, asked]).toEqual([true, ['browse @backup:1?', 'browse @?']]);
    await release();
    expect(ex.states).toEqual([state(4), state(3)]);
  });

  it('look: a folder in a state is one question and ends a search', async () => {
    await opened();
    ex.setSearch('a');
    await later(200);
    asked = [];
    ex.goState('backup:2', 'sub');
    await later(500);
    expect(asked).toEqual(['browse sub@backup:2?']);
    expect([ex.search, ex.query]).toEqual(['', '']);
  });
});

describe('late answers', () => {
  it('of an older question are dropped, whatever order they come in', async () => {
    await opened();
    hold = 'browse sub';
    ex.goDir('sub');
    expect([ex.loading, shown()]).toEqual([true, 'ab']); // still those of the folder before
    await later(0);
    ex.goDir('');
    await later(0);
    expect([ex.loading, shown()]).toEqual([false, 'ab']);
    await release();
    expect([ex.dir, shown()]).toEqual(['', 'ab']);
  });

  it('an error of an older question too', async () => {
    await opened();
    hold = 'browse @backup:1';
    ex.goState('backup:1');
    await later(0);
    states = [state(3)];
    ex.now();
    await later(0);
    await release();
    expect([ex.stateGone, ex.error, shown()]).toEqual([false, null, 'ab']);
  });

  it('a history that was closed or changed meanwhile', async () => {
    await opened();
    hold = 'history a';
    ex.toggle('a');
    expect(ex.historyLoading).toBe(true);
    await later(0);
    ex.toggle('b');
    await later(0);
    await release();
    expect(ex.history!.path).toBe('b');
    ex.toggle('b');
    expect([ex.open, ex.history, ex.historyLoading]).toEqual([null, null, false]);
  });
});

describe('search', () => {
  it('asks 200 ms after the last key, for the whole pool, with the text without blanks around', async () => {
    await opened();
    ex.goDir('sub');
    await later(0);
    asked = [];
    ex.setSearch('b');
    await later(150);
    ex.setSearch(' b ');
    await later(150);
    expect([asked, ex.search, ex.query]).toEqual([[], ' b ', '']);
    await later(50);
    expect(asked).toEqual(['browse @?b']);
    expect([shown(), ex.query, ex.dir]).toEqual(['b', 'b', 'sub']);
  });

  it('empty again: back in the folder; a hit that is a folder: there', async () => {
    await opened();
    ex.setSearch('b');
    await later(200);
    ex.setSearch('');
    await later(200);
    expect(shown()).toBe('ab');
    ex.setSearch('b');
    ex.goDir('sub');
    await later(500);
    expect([ex.search, shown()]).toEqual(['', 'c']);
  });

  it('stays in another state', async () => {
    await opened();
    ex.setSearch('b');
    await later(200);
    asked = [];
    ex.older();
    await later(0);
    expect(asked).toEqual(['browse @backup:3?b']);
  });

  it('has no second page', async () => {
    names[''] = [...'abcdefgh'].map((c) => `x${c}`);
    await opened();
    ex.setSearch('x');
    await later(200);
    expect(ex.more).toBe(true);
    asked = [];
    await ex.loadMore();
    expect(asked).toEqual([]);
  });
});

it('showDeleted asks again and keeps the open history', async () => {
  await opened();
  ex.toggle('a');
  await later(0);
  asked = [];
  ex.showDeleted = false;
  await later(0);
  expect(asked).toEqual(['browse @? without deleted']);
  expect(ex.open).toBe('a');
});

describe('refresh keeps the place', () => {
  it('folder, state, search, history and the pages', async () => {
    names.sub = [...'abcdefghijklmnop'];
    versions = [...'1234567'];
    await opened('sub/c');
    ex.goState('backup:2', 'sub');
    ex.toggle('sub/c');
    await later(0);
    await ex.loadMore();
    await ex.loadMoreHistory();
    expect([ex.rows.length, ex.history!.entries.length]).toEqual([9, 7]);
    names.sub = [...'0abcdefghijklmnop'];
    versions = [...'01234567'];
    await ex.refresh();
    expect([ex.dir, ex.at, ex.open]).toEqual(['sub', 'backup:2', 'sub/c']);
    expect([shown(), ex.more]).toEqual(['0abcdefgh', true]);
    expect(ex.history!.entries.map((e) => e.id).join('')).toBe('01234567');
  });

  it('a search, also one still being typed', async () => {
    await opened();
    ex.setSearch('b');
    await later(200);
    ex.setSearch('bx');
    await ex.refresh();
    expect([ex.search, ex.query, shown()]).toEqual(['bx', 'b', 'b']);
  });

  it('a failed one leaves the rows and tells of the error; the next good one ends it', async () => {
    await opened();
    const good = fake.routes.get('POST /v1/explorer/browse')!;
    fake.fail('POST', '/v1/explorer/browse', { kind: 'timeout', message: 'x', code: null });
    await ex.refresh();
    expect([shown(), ex.error!.kind, ex.loading]).toEqual(['ab', 'timeout', false]);
    fake.on('POST', '/v1/explorer/browse', good);
    await ex.refresh();
    expect(ex.error).toBeNull();
  });
});

describe('while the hub is slow to answer', () => {
  it('trying again reads the folder at once', async () => {
    await opened();
    const good = fake.routes.get('POST /v1/explorer/browse')!;
    fake.fail('POST', '/v1/explorer/browse', folderMissing);
    await ex.refresh();
    hold = 'refresh';
    await later(60_000);
    fake.on('POST', '/v1/explorer/browse', good);
    void ex.refresh();
    await later(0);
    expect([ex.refreshing, ex.error, shown()]).toEqual([true, null, 'ab']);
    expect(asked.filter((q) => q === 'refresh').length).toBe(2); // the one before, and this one once
    await release();
  });

  it('a search that came due while the window was hidden is asked when it shows', async () => {
    await opened();
    hold = 'refresh';
    void ex.refresh();
    await later(0);
    ex.setSearch('b');
    const seen = visibility('hidden');
    await later(1000);
    seen.mockReturnValue('visible');
    document.dispatchEvent(new Event('visibilitychange'));
    await later(0);
    expect([ex.refreshing, ex.loading, shown()]).toEqual([true, false, 'b']);
    await release();
  });
});

describe('loadMore', () => {
  it('goes on; two quick calls ask once', async () => {
    names[''] = [...'abcdefgh'];
    await opened();
    expect([shown(), ex.more, ex.total]).toEqual(['abcde', true, 8]);
    const both = [ex.loadMore(), ex.loadMore()];
    expect(ex.loadingMore).toBe(true);
    await Promise.all(both);
    expect(asked).toEqual(['browse @? +4']);
    expect([shown(), ex.more, ex.loadingMore]).toEqual(['abcdefgh', false, false]);
    await ex.loadMore();
    expect(asked.length).toBe(1);
  });

  it('the folder changed meanwhile: no row is missed or doubled', async () => {
    names[''] = [...'abcdefgh'];
    await opened();
    names[''] = [...'bcdefgh'];
    await ex.loadMore();
    expect(shown()).toBe('bcdefgh');
  });

  it('a refresh during it does not lose the page', async () => {
    names[''] = [...'abcdefgh'];
    await opened();
    hold = 'browse @? +4';
    const more = ex.loadMore();
    await later(0);
    const refresh = ex.refresh();
    await later(0);
    await release();
    await Promise.all([more, refresh]);
    expect([shown(), ex.loadingMore]).toEqual(['abcdefgh', false]);
  });

  it('one still under way does not hold up the next folder or history', async () => {
    names[''] = names.sub = [...'abcdefgh'];
    versions = [...'1234567'];
    await opened('a');
    hold = 'browse @? +4';
    void ex.loadMore();
    await later(0);
    ex.goDir('sub');
    await later(0);
    expect(ex.loadingMore).toBe(false);
    await ex.loadMore();
    expect(shown()).toBe('abcdefgh');
    await release();
    hold = 'history sub/a +4';
    ex.toggle('sub/a');
    await later(0);
    void ex.loadMoreHistory();
    await later(0);
    ex.toggle('sub/b');
    await later(0);
    expect(ex.loadingMoreHistory).toBe(false);
    await ex.loadMoreHistory();
    expect(ex.history!.entries.length).toBe(7);
    await release();
    expect([ex.dir, ex.history!.path]).toEqual(['sub', 'sub/b']);
  });

  it('that fails keeps the rows', async () => {
    names[''] = [...'abcdefgh'];
    await opened();
    fake.fail('POST', '/v1/explorer/browse', { kind: 'timeout', message: 'x', code: null });
    await ex.loadMore();
    expect([shown(), ex.more, ex.error!.kind, ex.loadingMore]).toEqual(['abcde', true, 'timeout', false]);
  });
});

describe('errors', () => {
  it('a pool folder that is not there is an error, never a list', async () => {
    await opened();
    fake.fail('POST', '/v1/explorer/browse', folderMissing);
    await ex.refresh();
    expect([ex.rows, ex.error!.code, ex.loading]).toEqual([[], 'pool_folder_missing', false]);
  });

  it('of a new question: the rows of the one before go', async () => {
    await opened();
    fake.fail('POST', '/v1/explorer/browse', { kind: 'timeout', message: 'x', code: null });
    ex.goDir('sub');
    await later(0);
    expect([ex.rows, ex.total, ex.error!.kind, ex.loading, ex.dir]).toEqual([[], 0, 'timeout', false, 'sub']);
  });

  it('of the states and of the history are their own', async () => {
    fake.fail('POST', '/v1/explorer/states', { kind: 'usage', message: 'x', code: 'too_large' });
    fake.fail('POST', '/v1/explorer/history', folderMissing);
    await opened('a');
    expect([ex.statesError!.code, ex.historyError!.code, ex.historyLoading, ex.error, shown()]).toEqual(['too_large', 'pool_folder_missing', false, null, 'ab']);
    expect(ex.asked).toBe(true);
  });
});

describe('hidden window', () => {
  it('asks nothing, neither at the start nor later, and catches up when it shows', async () => {
    const seen = visibility('hidden');
    const show = async () => {
      seen.mockReturnValue('visible');
      document.dispatchEvent(new Event('visibilitychange'));
      await later(0);
    };
    ex = new Explorer('p1');
    await later(200_000);
    expect(asked).toEqual([]);
    await show();
    expect(asked.filter((q) => q !== 'job')).toEqual(['states', 'browse @?', 'refresh', 'browse @?']);
    asked = [];
    await show(); // nothing was due
    expect(asked.filter((q) => q !== 'job')).toEqual([]);
    ex.setSearch('b');
    seen.mockReturnValue('hidden');
    await later(120_000);
    expect(asked.filter((q) => q !== 'job')).toEqual([]);
    await show();
    expect(asked.filter((q) => q !== 'job')).toEqual(['refresh', 'browse @?b']);
    expect(shown()).toBe('b');
  });

  it('hidden in the middle of the opening: the rest waits', async () => {
    hold = 'browse';
    ex = new Explorer('p1');
    await later(0);
    const seen = visibility('hidden');
    asked = [];
    await release();
    expect(asked).toEqual([]);
    seen.mockReturnValue('visible');
    document.dispatchEvent(new Event('visibilitychange'));
    await later(0);
    expect(asked).toContain('refresh');
  });
});

describe('without the daemon', () => {
  it('nothing is asked by itself, and everything again when it is back', async () => {
    await opened();
    connection.state = 'down';
    await later(180_000);
    expect(asked).toEqual([]);
    connection.state = 'up';
    await later(0);
    expect(asked).toEqual(expect.arrayContaining(['job', 'refresh', 'browse @?']));
  });
});

it('after a restore the rows and the history are read again', async () => {
  await opened('a');
  let state = 'running';
  const job = () => ({ id: 'j1', pool: 'docs', state, request: { pool: 'docs', paths: ['a'] }, files: 1 });
  fake.on('POST', '/v1/restore/start', job).on('GET', '/v1/restore/job', job);
  expect(await ex.restore.start({ pool: 'p1', paths: ['a'], version: 'v1', beside: true })).toBe(true);
  expect(ex.job!.state).toBe('running');
  expect(asked).toEqual([]);
  state = 'done';
  await later(1000);
  expect(asked.sort()).toEqual(['browse @?', 'history a']);
  expect(ex.job!.state).toBe('done');
});

it('destroyed: no timer, no question, no late answer', async () => {
  await opened();
  hold = 'browse sub';
  ex.goDir('sub');
  ex.setSearch('x');
  await later(0);
  ex.destroy();
  asked = [];
  await release();
  document.dispatchEvent(new Event('visibilitychange'));
  connection.state = 'down';
  await later(0);
  connection.state = 'up';
  await later(200_000);
  ex.goDir('');
  await ex.refresh();
  expect([asked, shown(), vi.getTimerCount()]).toEqual([[], 'ab', 0]);
});
