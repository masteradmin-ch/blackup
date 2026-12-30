// History, copy, reset and the restore that runs, through the whole tab.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { setLanguage } from '../../../lib/i18n/index.svelte';
import { _resetDismissedForTests } from '../../../lib/poolRestore.svelte';
import { _resetLeftForTests } from '../../../lib/restoreFlow.svelte';
import { connection } from '../../../lib/stores/connection.svelte';
import { dir, entry, ExplorerApi, job, preview, state, summary, version } from '../../../test/explorerApi';
import Versions from '../../Versions.svelte';

const at = (d: number, h: number, m: number, s = 0) => new Date(2026, 11, d, h, m, s).toISOString();
const [newest, older] = [state(at(28, 18, 45)), state(at(24, 17, 20))];
let api: ExplorerApi;
const later = (ms = 0) => vi.advanceTimersByTimeAsync(ms);

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(2026, 11, 29, 14, 10) });
  _resetDismissedForTests();
  _resetLeftForTests();
  connection.state = 'up';
  connection.apiLevel = 6;
  api = new ExplorerApi();
  api.states = [newest, older];
  api.rows = {
    '': [
      dir('Bills', 4), dir('Trip', 3, { status: 'deleted' }), entry('budget.ods', { size: 48 * 1024 }),
      entry('list.txt', { status: 'deleted' }),
    ],
    Bills: [entry('Bills/overview.ods')],
  };
  api.history = [
    version('current', at(29, 13, 20), { size: 48 * 1024 }),
    version('local:budget~1.ods', at(28, 17, 2), { size: 46 * 1024 }),
    version(older.id, at(20, 10, 41), { size: 41 * 1024 }),
  ];
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});
async function show(props: { path?: string } = {}) {
  const r = render(Versions, { props: { id: 'p1', ...props } });
  await later();
  return r;
}
const click = async (el: Element) => {
  await fireEvent.click(el);
  await later();
};
/** As with the keyboard: the button has the focus. */
const press = async (el: HTMLElement) => {
  el.focus();
  await click(el);
};
const row = (name: string) => screen.getAllByTestId('file-row').find((r) => within(r).getByTestId('file-name').textContent!.trim() === name)!;
const openHistory = async (name: string) => {
  await click(within(row(name)).getByTestId('file-history'));
  return screen.getByTestId('history');
};
const entries = () => screen.getAllByTestId('history-entry');
const button = (name: string, i = 0) => screen.getAllByRole('button', { name })[i]!;
const dialog = () => screen.queryByRole('dialog');
const isOff = (b: HTMLElement) => b.getAttribute('aria-disabled') === 'true' && !b.hasAttribute('disabled');
const place = () => screen.getByTestId('explorer-restore');

describe('the history of a file', () => {
  it('has each version with time, size and place; the present one has no buttons', async () => {
    await show();
    await openHistory('budget.ods');
    expect(entries().map((e) => e.textContent!.replace(/\s+/g, ' ').trim())).toEqual([
      expect.stringMatching(/^Now, changed today, 1:20\sPM 48 KiB$/),
      expect.stringMatching(/^Yesterday, 5:02\sPM 46 KiB, on this device Copy next to it Reset Save elsewhere…$/),
      expect.stringMatching(/^Dec 20, 10:41\sAM 41 KiB, in the backup Copy next to it Reset Save elsewhere…$/),
    ]);
    // the same button in every row: what belongs to it is its description
    expect(button('Reset', 1)).toHaveAccessibleDescription(/^Dec 20, 10:41\sAM$/);
  });

  it('two versions of one minute can be told apart', async () => {
    api.history = [version('local:a', at(20, 10, 41, 5)), version('local:b', at(20, 10, 41, 9)), version('local:c', at(20, 10, 42))];
    await show();
    await openHistory('budget.ods');
    expect(entries().map((e) => e.querySelector('strong')!.textContent)).toEqual([
      expect.stringMatching(/10:41:05/), expect.stringMatching(/10:41:09/), expect.stringMatching(/10:42\s/),
    ]);
  });

  it('names the other version from a conflict; that comes back under its own name', async () => {
    api.history.push(version('local:c~1', at(19, 8, 0), { name: 'budget.sync-conflict-1.ods' }));
    api.preview = preview({ back: 1 });
    await show();
    await openHistory('budget.ods');
    expect(screen.getAllByTestId('version-copy-name')).toHaveLength(1);
    expect(entries()[3]).toHaveTextContent('other version “budget.sync-conflict-1.ods”');
    await click(within(entries()[3]!).getByRole('button', { name: 'Bring back' }));
    expect(dialog()).toHaveTextContent('Bring back “budget.sync-conflict-1.ods”?');
    expect(dialog()).toHaveTextContent('“budget.ods” itself stays as it is.');
    expect(api.previewed.at(-1)).toMatchObject({ paths: ['budget.ods'], version: 'local:c~1', in_place: true });
    await click(screen.getByTestId('confirm-ok'));
    api.job = { ...api.job, name: 'budget.sync-conflict-1.ods' };
    cleanup(); // the tab is opened again
    await show();
    expect(place()).toHaveTextContent('Restoring “budget.sync-conflict-1.ods”');
    api.end({ summary: summary({ files: 1 }) });
    await later(1000);
    expect(place()).toHaveTextContent('“budget.sync-conflict-1.ods” is back');
  });

  it('what is on the hub only is off while that cannot be reached, with the reason beside it', async () => {
    api.list = { ...api.list, reachable: false, problem: 'unreachable' };
    api.history[2]!.reachable = false;
    await show();
    await openHistory('budget.ods');
    const far = within(entries()[2]!);
    for (const b of far.getAllByRole('button')) expect(isOff(b)).toBe(true);
    expect(far.getByTestId('history-far')).toHaveTextContent('Not possible right now: the hub cannot be reached.');
    expect(far.getByRole('button', { name: 'Reset' })).toHaveAccessibleDescription(/the hub cannot be reached/);
    await click(far.getByRole('button', { name: 'Reset' }));
    expect(api.previewed).toEqual([]);
    expect(isOff(button('Reset'))).toBe(false); // this device has it
  });

  it('says it when nothing earlier is known', async () => {
    api.history = [version('current', at(29, 13, 20))];
    await show();
    expect(await openHistory('budget.ods')).toHaveTextContent('No earlier versions are known.');
  });

  it('nothing can be started while the daemon is down', async () => {
    await show();
    await openHistory('budget.ods');
    connection.state = 'down';
    await later();
    for (const name of ['Copy next to it', 'Reset', 'Save elsewhere…']) expect(isOff(button(name))).toBe(true);
  });
});

describe('a long history of a file', () => {
  const past = Array.from({ length: 45 }, (_, i) => version(`backup:${i}`, at(28, 1, 59 - i)));
  /** As the daemon does it, 20 at a time. there: undefined for one that does not tell yet. */
  const pages = (all: typeof past, there?: boolean) => api.fake.on('POST', '/v1/explorer/history', (b: { offset?: number }) => {
    const from = b.offset ?? 0;
    return { path: 'budget.ods', kind: 'file', there, entries: all.slice(from, from + 20), more: from + 20 < all.length };
  });

  it('comes in pages, and what is open stays so when the lists are read again', async () => {
    pages(past, true);
    await show();
    await openHistory('budget.ods');
    expect(entries()).toHaveLength(20);
    await press(screen.getByTestId('history-more'));
    expect(entries()).toHaveLength(39); // each page begins with the last row known
    expect(entries()[20]).toContainElement(document.activeElement as HTMLElement);
    const asked = api.fake.count('POST', '/v1/explorer/history');
    pages([version('backup:new', at(28, 2, 30)), ...past], true);
    await later(61_000);
    expect(api.fake.count('POST', '/v1/explorer/history')).toBeGreaterThan(asked);
    expect(entries()).toHaveLength(39);
    expect(entries()[0]).toHaveTextContent(/2:30\sAM/);
    await click(screen.getByTestId('history-more'));
    expect(entries()).toHaveLength(46);
    expect(screen.queryByTestId('history-more')).toBeNull();
  });

  it('the file is there, although its present version is on a later page: "Reset", not "Bring back"', async () => {
    pages([...past, version('current', at(1, 0, 0))], true);
    await show();
    await openHistory('budget.ods');
    expect(screen.queryByRole('button', { name: 'Bring back' })).toBeNull();
    expect(screen.getAllByRole('button', { name: 'Reset' })).toHaveLength(20);
  });

  it('the file is gone', async () => {
    pages(past, false);
    await show();
    await openHistory('budget.ods');
    expect(screen.getAllByRole('button', { name: 'Bring back' })).toHaveLength(20);
  });
});

describe('the history of a folder', () => {
  beforeEach(() => {
    api.history = [version(newest.id, newest.time, { files: 4, size: 3 * 1024 ** 2 }), version(older.id, older.time, { files: 1, size: 1024 })];
  });

  it('has the states with number and size of the files, and "Look" opens it there', async () => {
    await show();
    await openHistory('Bills');
    expect(entries()[0]).toHaveTextContent(/Yesterday, 6:45\sPM.*4 files, 3 MiB.*Look.*Copy next to it.*Reset/);
    expect(entries()[1]).toHaveTextContent('1 file, 1 KiB');
    await click(button('Look', 1));
    expect(api.browsed.at(-1)).toMatchObject({ dir: 'Bills', at: older.id });
    expect(screen.getByTestId('explorer-past')).toHaveTextContent('December 24');
  });

  it('"Look" needs no hub', async () => {
    api.list = { ...api.list, reachable: false, problem: 'unreachable' };
    for (const h of api.history) h.reachable = false;
    await show();
    await openHistory('Bills');
    expect(isOff(button('Look'))).toBe(false);
    expect(isOff(button('Copy next to it'))).toBe(true);
  });

  it('a deleted one is brought back; without states it says where to look', async () => {
    await show();
    await openHistory('Trip');
    expect(screen.getAllByRole('button', { name: 'Bring back' })).toHaveLength(2);
    expect(screen.queryByRole('button', { name: 'Reset' })).toBeNull();
    api.history = [];
    await openHistory('Bills');
    expect(screen.getByTestId('history')).toHaveTextContent('No earlier state of this folder is known. Open it: its files have their own history.');
  });

  it('"Show more" brings the next ones, and the focus goes to the first of them', async () => {
    const all = Array.from({ length: 30 }, (_, i) => version(`backup:${i}`, at(28, 0, 59 - i), { files: 1 }));
    api.fake.on('POST', '/v1/explorer/history', (b: { offset?: number }) => {
      const from = b.offset ?? 0;
      return { path: 'Bills', kind: 'dir', entries: all.slice(from, from + 20), more: from + 20 < all.length };
    });
    await show();
    await openHistory('Bills');
    expect(entries()).toHaveLength(20);
    await press(screen.getByTestId('history-more'));
    expect(entries()).toHaveLength(30);
    expect(screen.queryByTestId('history-more')).toBeNull();
    expect(entries()[20]).toContainElement(document.activeElement as HTMLElement);
  });
});

describe('a reset', () => {
  const openQuestion = async () => {
    await show();
    await openHistory('budget.ods');
    await press(button('Reset'));
  };
  beforeEach(() => { api.preview = preview({ changed: 1 }); });

  it('asks first, with what will happen; "Cancel" has the focus and starts nothing', async () => {
    await openQuestion();
    expect(api.previewed).toEqual([{ pool: 'p1', paths: ['budget.ods'], version: 'local:budget~1.ods', in_place: true }]);
    expect(dialog()).toHaveTextContent('Reset “budget.ods”?');
    expect(dialog()).toHaveTextContent(/The file gets its content of Monday, December 28, 2026 at 5:02\sPM again\./);
    expect(dialog()).toHaveAccessibleDescription(/The file gets its content .* all devices/);
    const cancel = screen.getByTestId('confirm-cancel');
    expect(cancel).toHaveFocus();
    await click(cancel);
    expect(dialog()).toBeNull();
    expect(button('Reset')).toHaveFocus();
    expect(api.started).toEqual([]);
  });

  it('confirmed it runs, then says what was done; the lists are read again', async () => {
    await openQuestion();
    await press(screen.getByTestId('confirm-ok'));
    expect(dialog()).toBeNull();
    expect(api.started).toEqual(api.previewed);
    expect(place()).toHaveTextContent('Restoring “budget.ods”');
    const n = api.browsed.length;
    api.end({ summary: summary({ files: 1, replaced: 1 }) });
    await later(1000);
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent('“budget.ods” is reset');
    expect(api.browsed.length).toBeGreaterThan(n);
    await press(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByTestId('restore-outcome')).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
  });

  it('two clicks on "Reset" and two on the answer start one job', async () => {
    await show();
    await openHistory('budget.ods');
    api.hold = 'preview';
    const reset = button('Reset');
    reset.focus();
    await click(reset);
    await click(reset);
    await click(button('Copy next to it'));
    expect(isOff(reset)).toBe(true);
    expect(reset).toHaveFocus();
    api.release();
    await later();
    expect(api.previewed).toHaveLength(1);
    api.hold = 'start';
    const ok = screen.getByTestId('confirm-ok');
    await click(ok);
    await click(ok);
    expect(dialog()).not.toBeNull(); // until the daemon has answered, so that a second click hits nothing else
    await click(screen.getByTestId('confirm-cancel'));
    await fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(dialog()).not.toBeNull(); // it would look as if nothing had been started
    api.release();
    await later();
    expect(dialog()).toBeNull();
    expect(api.started).toHaveLength(1);
  });

  it('a click with the pointer right after the question came up does not answer it; later, or with the keyboard, it does', async () => {
    for (const [wait, detail, starts] of [[0, 1, 0], [499, 1, 0], [499, 2, 0], [500, 1, 1], [0, 0, 1]] as const) {
      cleanup();
      api.started = [];
      api.job = job({ id: '', state: '' });
      api.hold = 'preview';
      await openQuestion();
      await later(2000); // however long the daemon took, it counts from when the question is there
      api.release();
      await later();
      await later(wait);
      await fireEvent.click(screen.getByTestId('confirm-ok'), { detail });
      await later();
      expect([wait, detail, api.started.length]).toEqual([wait, detail, starts]);
    }
  });

  it('while one runs no other can be started, and the reason is told', async () => {
    api.job = job({ files: 3 });
    await show();
    await openHistory('budget.ods');
    for (const name of ['Copy next to it', 'Reset', 'Save elsewhere…']) {
      expect(isOff(button(name))).toBe(true);
      await click(button(name));
    }
    expect(button('Reset')).toHaveAccessibleDescription(/Restoring “budget\.ods”/);
    expect(api.previewed).toEqual([]);
    expect(place()).toHaveTextContent('3 files written so far.');
  });

  it('one that was started elsewhere while the question was open: told, not started', async () => {
    await openQuestion();
    api.startError = { kind: 'conflict', message: 'raw', code: 'restore_running' };
    api.job = job({ id: 'other', request: { pool: 'p1', paths: ['x'], in_place: true } });
    await click(screen.getByTestId('confirm-ok'));
    expect(dialog()).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent('A restore is already running in this pool. Wait until it has finished, or cancel it.');
    expect(place()).toHaveTextContent('Restoring “x”');
    api.end({ summary: summary({ files: 1 }), finished: at(29, 14, 10) });
    await later(1000);
    expect(screen.queryByRole('alert')).toBeNull(); // no "already running" beside the result
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent('“x” is back');
  });

  it('refused because of one that cannot be seen here: says where that comes from', async () => {
    await openQuestion();
    api.startError = { kind: 'conflict', message: 'raw', code: 'restore_running' };
    await click(screen.getByTestId('confirm-ok'));
    expect(screen.getByRole('alert')).toHaveTextContent(/^A restore is already running in this pool\. It was started elsewhere, for example in a terminal\. Try again when it has finished\.$/);
  });

  it('refused entries are counted, and named on demand', async () => {
    api.preview = preview({ changed: 1, refused: 52, reasons: ['a\u202Eb: symlink points outside the restore'], refused_entries: [{ path: 'a\u202Eb', code: 'link_outside', text: 'symlink points outside the restore' }] });
    await openQuestion();
    expect(dialog()).toHaveTextContent('52 entries cannot be restored.');
    const details = dialog()!.querySelector('details')!;
    expect(details.open).toBe(false);
    expect(details).toHaveTextContent('Which and why');
    expect(details).toHaveTextContent('“a<U+202E>b”: The link leads out of the pool, or it names a full path.');
    expect(details).toHaveTextContent('and 51 more');
  });

  it('nothing to do: says so, without a question', async () => {
    api.preview = preview({ unchanged: 1 });
    await openQuestion();
    expect(dialog()).toBeNull();
    expect(screen.getByTestId('restore-message')).toHaveTextContent('The file is already as it was then. There is nothing to reset.');
    expect(button('Reset')).toHaveFocus();
    await press(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByTestId('restore-message')).toBeNull();
  });

  it('nothing possible: says why', async () => {
    api.preview = preview({ refused: 1, reasons: ['budget.ods: a folder with this name exists'] });
    await openQuestion();
    expect(dialog()).toBeNull();
    expect(screen.getByTestId('restore-message')).toHaveTextContent(/Nothing here can be restored\. .*a folder with this name exists/s);
  });

  it('too little space is said before anything starts', async () => {
    api.preview = preview({ changed: 1, bytes: 5 * 1024 ** 3, free_bytes: 1024 ** 3, fits: false });
    await openQuestion();
    expect(dialog()).toBeNull();
    expect(screen.getByTestId('restore-message')).toHaveTextContent('There is not enough free space for this. It needs 5 GiB and some room to spare, 1 GiB are free.');
    expect(api.started).toEqual([]);
  });

  it('a hub that went away meanwhile is told, not asked about', async () => {
    api.preview = preview({ changed: 1, reachable: false });
    await openQuestion();
    expect(dialog()).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent('The hub cannot be reached.');
  });

  it.each([
    ['conflict', 'state-gone', 'This state no longer exists.', true],
    ['conflict', 'pool_folder_missing', 'The folder of this pool is not there.', false],
    ['not_found', null, 'This version is no longer there.', true],
    ['internal', null, 'raw words', false],
  ])('a preview refused with %s %s is told, without a question', async (kind, code, words, again) => {
    api.previewError = { kind, code, message: 'raw words' };
    await show();
    await later(1000);
    await openHistory('budget.ods');
    const n = api.fake.count('POST', '/v1/explorer/states');
    await press(button('Reset'));
    expect(dialog()).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent(words);
    expect(api.fake.count('POST', '/v1/explorer/states') > n).toBe(again); // the list was old
    expect(isOff(button('Reset'))).toBe(false); // it can be tried again
  });

  it('a start refused because the state is gone: says so and reads the lists again', async () => {
    await openQuestion();
    api.startError = { kind: 'not_found', code: 'state-gone', message: 'raw' };
    const n = api.fake.count('POST', '/v1/explorer/states');
    await click(screen.getByTestId('confirm-ok'));
    expect(dialog()).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent('This state no longer exists.');
    expect(api.fake.count('POST', '/v1/explorer/states')).toBeGreaterThan(n);
  });

  it('no question comes up for something the person has left', async () => {
    await show();
    await openHistory('budget.ods');
    api.hold = 'preview';
    await click(button('Reset'));
    await openHistory('list.txt');
    expect(isOff(button('Reset'))).toBe(false);
    api.release();
    await later();
    expect(dialog()).toBeNull();
  });

  it('the focus goes to the row if the button is gone when the question closes', async () => {
    await openQuestion();
    api.history = [api.history[0]!];
    await later(61_000);
    await click(screen.getByTestId('confirm-cancel'));
    await later(50);
    expect(row('budget.ods')).toContainElement(document.activeElement as HTMLElement);
  });

  it('a version that is gone from the present state is brought back', async () => {
    api.history.shift();
    api.preview = preview({ back: 1 });
    await show();
    await openHistory('list.txt');
    await click(button('Bring back'));
    expect(dialog()).toHaveTextContent('Bring back “list.txt”?');
    expect(screen.getByTestId('confirm-ok')).toHaveTextContent('Bring back');
  });
});

describe('a copy', () => {
  beforeEach(() => { api.preview = preview({ back: 1, name: 'budget_2026-12-20_10-41.ods' }); });

  it('next to it starts at once, and the message has its full name', async () => {
    await show();
    await openHistory('budget.ods');
    await click(button('Copy next to it', 1));
    expect(dialog()).toBeNull();
    expect(api.started).toEqual([{ pool: 'p1', paths: ['budget.ods'], version: older.id, beside: true }]);
    api.end({ summary: summary({ target: '/home/u/docs/budget_2026-12-20_10-41.ods', files: 1 }) });
    await later(1000);
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent('The copy is next to the original: “budget_2026-12-20_10-41.ods”');
  });

  it('from 1 GB on a question comes first, with the size and that every device gets it', async () => {
    api.preview = { ...api.preview, bytes: 999_999_999 };
    await show();
    await openHistory('budget.ods');
    await click(button('Copy next to it'));
    expect(api.started).toHaveLength(1);
    api.end({});
    await later(1000);
    api.preview = { ...api.preview, bytes: 1_000_000_000 };
    await click(button('Copy next to it'));
    expect(api.started).toHaveLength(1);
    expect(dialog()).toHaveTextContent('The copy has 953.7 MiB and goes to every device in the pool.');
    await click(screen.getByTestId('confirm-ok'));
    expect(api.started).toHaveLength(2);
  });

  it('of which nothing would be left: says so', async () => {
    api.preview = preview({ refused: 1, reasons: ['x: y'] });
    await show();
    await openHistory('budget.ods');
    await click(button('Copy next to it'));
    expect(screen.getByTestId('restore-message')).toHaveTextContent('There is nothing to copy.');
    expect(api.started).toEqual([]);
  });

  it('elsewhere goes to the folder that was chosen; without one nothing happens', async () => {
    await show();
    await openHistory('budget.ods');
    api.fake.folder = null;
    await click(button('Save elsewhere…'));
    expect([api.previewed, api.started]).toEqual([[], []]);
    api.fake.folder = '/home/u/elsewhere';
    await click(button('Save elsewhere…'));
    // into a new folder: the one that was chosen need not be empty
    expect(api.started).toEqual([{ pool: 'p1', paths: ['budget.ods'], version: 'local:budget~1.ods', to: '/home/u/elsewhere/budget.ods_2026-12-28_17-02', new_folder: true }]);
    api.end({ summary: summary({ target: '/home/u/elsewhere/budget.ods_2026-12-28_17-02', files: 1 }) });
    await later(1000);
    api.fake.folder = null; // the result stays if no other folder is chosen
    await click(button('Save elsewhere…'));
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent('The copy is in the folder “/home/u/elsewhere/budget.ods_2026-12-28_17-02”');
  });

  it.each([
    ['this one', '/home/u/docs/sub', 0], ['another one', '/home/u/photos/2026', 0], ['the folder of another one', '/home/u/photos', 0],
    ['found by the daemon, through a link', '/home/u/link', 1], ['its name only begins like that of a pool', '/home/u/photos2', 1],
  ])('elsewhere, but inside a pool, %s: says so', async (_, folder, asked) => {
    api.otherPools = ['', '/home/u/photos'];
    api.previewError = { kind: 'usage', message: 'raw words', code: 'inside_pool' };
    api.fake.folder = folder;
    await show();
    await openHistory('budget.ods');
    await click(button('Save elsewhere…'));
    expect(screen.getByTestId('restore-message')).toHaveTextContent('This folder is part of a pool. Choose another one: what is saved in a pool goes to all its devices.');
    expect(screen.getByTestId('restore-message')).not.toHaveTextContent('raw');
    expect([api.previewed.length, api.started.length]).toEqual([asked, 0]);
  });

  it('elsewhere, refused for another reason: says that one', async () => {
    api.previewError = { kind: 'usage', message: 'target is not empty', code: null };
    api.fake.folder = '/home/u/elsewhere';
    await show();
    await openHistory('budget.ods');
    await click(button('Save elsewhere…'));
    expect(screen.getByTestId('restore-message')).toHaveTextContent('target is not empty');
    expect(screen.getByTestId('restore-message')).not.toHaveTextContent('part of a pool');
    expect(api.started).toEqual([]);
  });

  it('elsewhere, in a folder that became part of a pool after the look at it: refused at the start, and nothing else is said', async () => {
    api.startError = { kind: 'usage', message: 'raw words', code: 'inside_pool' };
    api.fake.folder = '/home/u/elsewhere';
    await show();
    await openHistory('budget.ods');
    await click(button('Save elsewhere…'));
    expect(screen.getByRole('alert')).toHaveTextContent(/^This folder is part of a pool\. Choose another one: what is saved in a pool goes to all its devices\.$/);
  });

  it('elsewhere, where the name was taken in the meantime: says so', async () => {
    api.startError = { kind: 'conflict', message: 'raw words', code: 'target_exists' };
    api.fake.folder = '/home/u/elsewhere';
    await show();
    await openHistory('budget.ods');
    await click(button('Save elsewhere…'));
    expect(screen.getByRole('alert')).toHaveTextContent(/^Something with the name of the copy is there already\. Try again\.$/);
  });

  it('elsewhere, where blackup may not write: says so', async () => {
    api.fake.folder = '/home/u/elsewhere';
    await show();
    await openHistory('budget.ods');
    await click(button('Save elsewhere…'));
    api.end({ state: 'failed', error: 'mkdir /home/u/elsewhere/x: permission denied', error_code: 'no_permission' });
    await later(1000);
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent('Reason: blackup is not allowed to write where the copy should go.');
    expect(screen.getByTestId('restore-outcome')).not.toHaveTextContent('mkdir');
  });

  // [the kind the path has now, that of the version, whether the words are about a link]
  it.each([['link', 'link', true], ['file', 'link', true], ['link', 'file', false], ['link', undefined, true], ['file', undefined, false]])(
    'the path is a %s now, the version is a %s: the words are about the version', async (now, kind, link) => {
      api.rows['']!.push(entry('shortcut', { kind: now }));
      api.history = [version('backup:x', new Date(2026, 11, 28, 17, 2).toISOString(), { kind })];
      api.preview = preview({ changed: 1 });
      await show();
      await openHistory('shortcut');
      expect(/KiB/.test(screen.getByTestId('history-entry').textContent!)).toBe(!link); // the length of a target says nothing
      await click(button('Bring back'));
      if (link) expect(dialog()).toHaveTextContent(/The link leads again to where it led on Monday, December 28, 2026 at 5:02\sPM\./);
      else expect(dialog()).not.toHaveTextContent('The link');
    });
});

describe('the folder that is open, in a past state', () => {
  const past = async (folder = '') => {
    await show();
    if (folder) await click(within(row(folder)).getByTestId('file-name'));
    await click(screen.getByTestId('explorer-older'));
    await click(screen.getByTestId('explorer-older'));
  };
  const actions = () => screen.queryByTestId('folder-actions');
  beforeEach(() => { api.preview = preview({ changed: 1, back: 1, name: 'x' }); });

  it('can be copied and reset, with its size beside; not now, and not for a search', async () => {
    await show();
    expect(actions()).toBeNull();
    cleanup();
    await past('Bills');
    expect(within(actions()!).getAllByRole('button').map((b) => b.textContent!.trim())).toEqual(['Copy next to it', 'Reset folder']);
    expect(actions()).toHaveTextContent('1 file, 0 B');
    await click(button('Copy next to it'));
    expect(api.started).toEqual([{ pool: 'p1', paths: ['Bills'], version: older.id, beside: true }]);
    await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'x' } });
    await later(300);
    expect(actions()).toBeNull();
  });

  it('a reset names the state; once it runs the folder is shown as it is now', async () => {
    await past('Bills');
    await press(button('Reset folder'));
    expect(dialog()).toHaveTextContent('Reset “Bills”?');
    expect(dialog()).toHaveTextContent(/The state of Thursday, December 24, 2026 at 5:20\sPM is used\./);
    await press(screen.getByTestId('confirm-ok'));
    await later(50);
    expect(api.started).toEqual([{ pool: 'p1', paths: ['Bills'], version: older.id, in_place: true }]);
    expect(screen.queryByTestId('explorer-past')).toBeNull();
    expect(api.browsed.at(-1)).toMatchObject({ dir: 'Bills', at: '' });
    expect(document.activeElement).not.toBe(document.body);
  });

  it('is off while the list of a step is loading: the size and the state are those of before', async () => {
    await past('Bills');
    api.hold = 'browse';
    await click(screen.getByTestId('explorer-newer'));
    expect(isOff(button('Reset folder'))).toBe(true);
    expect(screen.getByTestId('folder-size')).toBeEmptyDOMElement();
    api.release();
    await later();
    expect(isOff(button('Reset folder'))).toBe(false);
  });

  it('is off with the reason while the hub cannot be reached', async () => {
    api.list = { ...api.list, reachable: false, problem: 'unreachable' };
    await past();
    for (const b of within(actions()!).getAllByRole('button')) expect(isOff(b)).toBe(true);
    expect(actions()).toHaveTextContent('Not possible right now: the hub cannot be reached.');
  });

  it('the whole pool goes to the Downloads folder, not into the pool', async () => {
    await past();
    expect(within(actions()!).getAllByRole('button').map((b) => b.textContent!.trim())).toEqual(['Save a copy on this device', 'Reset whole pool']);
    await click(button('Save a copy on this device'));
    expect(api.started).toEqual([{ pool: 'p1', paths: [''], version: older.id, to: '/home/u/Downloads/docs_2026-12-24_17-20', new_folder: true }]);
    api.end({ summary: summary({ target: '/home/u/Downloads/docs_2026-12-24_17-20', files: 4 }) });
    await later(1000);
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent('The copy is in the folder “/home/u/Downloads/docs_2026-12-24_17-20”');
  });

  it.each([
    ['there is none', null, '/home/u/docs', false],
    ['it lies in the pool', '/home/u/Downloads', '/home/u/', false],
    ['it is the pool', '/home/u/Downloads', '/home/u/Downloads', false],
    ['the pool is the whole disk', '/home/u/Downloads', '/', false],
    ['its name only begins like that of the pool', '/home/u/Downloads', '/home/u/Down', true],
    ['it lies in another pool', '/home/u/Downloads', '/home/u/docs', false, '/home/u'],
    ['it is another pool', '/home/u/Downloads', '/home/u/docs', false, '/home/u/Downloads/'],
  ])('Downloads: %s', async (_, downloads, poolPath, used, other = '/srv/x') => {
    api.fake.downloads = downloads;
    api.poolPath = poolPath;
    api.otherPools = [other];
    await past();
    await click(button('Save a copy on this device'));
    expect('to' in api.started[0]!).toBe(used); // without it the restore folder is taken
  });

  it('Downloads that the daemon finds inside the pool, through a link: the restore folder', async () => {
    api.previewError = (b) => (b.to ? { kind: 'usage', message: 'inside', code: null } : null);
    await past();
    await click(button('Save a copy on this device'));
    expect(api.started).toEqual([{ pool: 'p1', paths: [''], version: older.id }]);
  });
});

describe('a copy of the whole pool, with no folder outside of all pools', () => {
  it.each(['preview', 'start'])('refused at the %s: says so, and none is made', async (when) => {
    const refused = { kind: 'usage', message: 'raw words', code: 'inside_pool' };
    if (when === 'preview') api.previewError = refused;
    else api.startError = refused;
    api.preview = preview({ back: 1 });
    await show();
    await click(screen.getByTestId('explorer-older'));
    await click(button('Save a copy on this device'));
    expect(screen.getByRole('alert')).toHaveTextContent(/^No copy was made: the folder for it is part of a pool, and what is saved there goes to all its devices\.$/);
    expect(screen.getByTestId('explorer-restore')).not.toHaveTextContent('raw');
    expect(api.started).toHaveLength(when === 'preview' ? 0 : 1);
  });
});

describe('the restore that runs', () => {
  it('is still there after leaving the tab, and so is its result until it is dismissed', async () => {
    api.job = job({ files: 7 });
    const { unmount } = await show();
    expect(place()).toHaveTextContent('Restoring “budget.ods”');
    expect(place()).toHaveTextContent('It goes on when you leave this tab or close the window.');
    unmount();
    await show();
    expect(place()).toHaveTextContent('7 files written so far.');
    cleanup();
    api.end({ summary: summary({ files: 7, skipped: ['a/\u202Eb: a folder with this name exists', 'c: d'], skipped_total: 1002 }) });
    await show();
    const outcome = screen.getByTestId('restore-outcome');
    expect(outcome).toHaveTextContent('7 files came back.');
    expect(outcome).toHaveTextContent('1,002 entries were left out.');
    expect(outcome.querySelector('details')).toHaveTextContent(/a\/<U\+202E>b: a folder with this name exists.*c: d.*and 1,000 more/s);
    await click(screen.getByRole('button', { name: 'Dismiss' }));
    cleanup();
    await show();
    expect(screen.queryByTestId('restore-outcome')).toBeNull();
  });

  it('keeps as much of the page free for the focus as it covers, only while it is there', async () => {
    const height = vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(272);
    const free = () => document.documentElement.style.scrollPaddingBottom;
    api.job = job({ files: 7 });
    api.end({ summary: summary({ files: 7 }) });
    const { unmount } = await show();
    expect(free()).toBe('280px');
    unmount();
    expect(free()).toBe('');
    await show();
    expect(free()).toBe('280px');
    await click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(free()).toBe('');
    height.mockRestore();
  });

  it('can be cancelled, once, and then says what was done', async () => {
    api.job = job({ files: 7 });
    await show();
    const cancel = screen.getByTestId('restore-cancel');
    await press(cancel);
    await click(cancel);
    expect(api.fake.count('POST', '/v1/restore/cancel')).toBe(1);
    expect(isOff(cancel)).toBe(true);
    expect(place()).toHaveTextContent('It is being cancelled…');
    api.end({ state: 'cancelled', summary: summary({ files: 7 }) });
    await later(1000);
    expect(place()).toHaveTextContent('Restoring “budget.ods” was cancelled');
    expect(place()).toHaveTextContent('7 files were restored before that and stay so.');
    expect(place()).toContainElement(document.activeElement as HTMLElement); // the button is gone
  });

  it('that failed says why and what was changed, and another can be started', async () => {
    api.job = job({ state: 'failed', error: 'disk full' });
    await show();
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent(/has failed.*blackup reports: disk full.*No file was changed\./s);
    api.preview = preview({ changed: 1 });
    await openHistory('budget.ods');
    await click(button('Reset'));
    expect(dialog()).not.toBeNull();
    expect(screen.queryByTestId('restore-outcome')).toBeNull(); // the old one says nothing about the new one
  });

  it('that ended says when', async () => {
    api.job = job({ state: 'done', summary: summary({ files: 1 }), finished: at(28, 9, 5) });
    await show();
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent(/“budget\.ods” is back.*Finished on Monday, December 28, 2026 at 9:05\sAM\./);
  });

  it('whose result cannot be read ends in words', async () => {
    api.job = job();
    await show();
    api.fake.fail('GET', '/v1/restore/job', { kind: 'internal', message: 'raw', code: 'answer_too_large' });
    await later(1000);
    expect(place()).toHaveTextContent(/^How the last restore in this pool ended cannot be shown, because the answer of blackup is too large\. Look at the files\. Dismiss$/);
    expect(isOff(button('Dismiss'))).toBe(false);
    await click(button('Dismiss'));
    expect(place()).not.toHaveTextContent('How the last');
  });

  it('that a restart of the daemon ended is not just gone', async () => {
    api.job = job();
    await show();
    api.job = job({ id: '', state: '' });
    await later(1000);
    expect(screen.getByTestId('restore-outcome')).toHaveTextContent('Restoring “budget.ods” was interrupted');
  });

  it('is announced by its title only, not with every file', async () => {
    api.job = job({ files: 7 });
    await show();
    const status = within(place()).getByRole('status');
    expect(status).toHaveTextContent('Restoring “budget.ods”');
    expect(status).not.toHaveTextContent('7 files');
  });
});

it('the focus goes to the open row when the message is dismissed, else to the name of the folder', async () => {
  api.preview = preview({ unchanged: 1 });
  await show();
  await openHistory('budget.ods');
  await click(button('Reset'));
  await press(button('Dismiss'));
  expect(row('budget.ods')).toContainElement(document.activeElement as HTMLElement);
  await click(button('Reset'));
  await click(within(row('budget.ods')).getByTestId('file-history'));
  await press(button('Dismiss'));
  expect(document.activeElement).not.toBe(document.body);
  expect(screen.getByTestId('explorer')).toContainElement(document.activeElement as HTMLElement);
});

it('reads in German without a missing text', async () => {
  setLanguage('de', '');
  api.preview = preview({ changed: 1 });
  await show();
  await openHistory('budget.ods');
  expect(entries()[1]).toHaveTextContent(/Gestern, 17:02.*46 KiB, auf diesem Gerät.*Als Kopie daneben.*Zurücksetzen.*Woanders speichern…/);
  await click(button('Zurücksetzen'));
  expect(dialog()).toHaveTextContent('«budget.ods» zurücksetzen?');
  expect(dialog()).toHaveTextContent('Das gilt danach auf allen Geräten im Pool.');
});
