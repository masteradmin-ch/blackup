import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { tick } from 'svelte';
import { setLanguage } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { dir, entry, ExplorerApi, state } from '../test/explorerApi';
import Versions from './Versions.svelte';

const at = (d: number, h: number, m: number) => new Date(2026, 11, d, h, m).toISOString();
const [newest, older] = [state(at(28, 18, 45)), state(at(24, 17, 20))];
let api: ExplorerApi;
const later = (ms = 0) => vi.advanceTimersByTimeAsync(ms);

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(2026, 11, 29, 14, 10) });
  connection.state = 'up';
  connection.apiLevel = 6;
  api = new ExplorerApi();
  api.states = [newest, older];
  api.rows = {
    '': [
      dir('Bills', 4, { mtime: at(28, 9, 6) }),
      dir('Trip', 3, { mtime: at(19, 20, 15), status: 'deleted', deleted_at: at(28, 18, 20) }),
      entry('budget.ods', { mtime: at(29, 13, 20), size: 48 * 1024 }),
      entry('list.txt', { mtime: at(23, 18, 5), size: 1024, status: 'deleted', deleted_before: at(28, 18, 45) }),
      entry('gone.txt', { status: 'deleted' }),
      entry('new.txt', { status: 'missing' }),
      entry('latest', { kind: 'link', size: 11 }),
    ],
    Bills: [dir('Bills/2026', 1), entry('Bills/overview.ods')],
    'Bills/2026': [entry('Bills/2026/internet.pdf')],
    [`@${older.id}`]: [entry('budget.ods', { mtime: at(20, 10, 41) })],
  };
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
const rows = () => screen.queryAllByTestId('file-row');
const names = () => screen.queryAllByTestId('file-name').map((b) => b.textContent!.trim());
const row = (name: string) => rows().find((r) => within(r).getByTestId('file-name').textContent!.trim() === name)!;
const open = (name: string) => within(row(name)).getByTestId('file-name');
const click = async (el: Element) => {
  await fireEvent.click(el);
  await later();
};
const crumbs = () => screen.getByRole('navigation', { name: 'Folder' });
const type = async (text: string) => {
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: text } });
  await later(300);
};

describe('the daemon', () => {
  it('before API level 6 it is asked nothing, and the tab says that it is too old', async () => {
    connection.apiLevel = 5;
    connection.daemonVersion = '0.7.0';
    await show();
    expect(screen.getByTestId('explorer-old-daemon')).toHaveTextContent('blackup 0.7.0 is too old for this window');
    expect(screen.getByRole('link', { name: 'Go to Updates' })).toHaveAttribute('href', '#/settings');
    expect(api.fake.calls).toEqual([]);
    connection.apiLevel = 6; // updated meanwhile
    await tick();
    await later();
    expect(names()).toContain('budget.ods');
  });

  it('asks nothing more once the tab is left', async () => {
    const { unmount } = await show();
    unmount();
    const n = api.fake.calls.length;
    await later(200_000);
    expect(api.fake.calls).toHaveLength(n);
  });
});

describe('the list', () => {
  it('shows name, time, size or number of files, in the order of the daemon', async () => {
    await show();
    expect(names()).toEqual(['Bills', 'Trip', 'budget.ods', 'list.txt', 'gone.txt', 'new.txt', 'latest']);
    expect(row('Bills')).toHaveTextContent(/Folder.*Bills.*Changed.*Yesterday, 9:06 AM.*Size.*4 files.*History/);
    expect(row('budget.ods')).toHaveTextContent(/File.*budget\.ods.*Changed.*Today, 1:20 PM.*Size.*48 KiB.*History/);
  });

  it('says about each what is known of it, and never by colour alone', async () => {
    await show();
    const status = (name: string) => within(row(name)).queryByTestId('file-status')?.textContent?.trim();
    expect(status('budget.ods')).toBeUndefined();
    expect(status('Trip')).toBe('Deleted yesterday, 6:20 PM');
    expect(status('list.txt')).toBe('Deleted before yesterday, 6:45 PM');
    expect(status('gone.txt')).toBe('Deleted');
    expect(status('new.txt')).toBe('Not on this device yet');
    expect(status('latest')).toBe('Link');
    expect(rows().filter((r) => r.classList.contains('gone')).length).toBe(3); // what is missing is not deleted
    expect(row('latest')).not.toHaveTextContent('11 B'); // the length of its target says nothing
  });

  it('"Show deleted" is on, and hides them', async () => {
    await show();
    const box = screen.getByRole('checkbox', { name: 'Show deleted' });
    expect(box).toBeChecked();
    await click(box);
    expect(names()).toEqual(['Bills', 'budget.ods', 'new.txt', 'latest']);
  });

  it('a folder opens, and the way back is above the list', async () => {
    await show();
    expect(crumbs()).toHaveTextContent('docs');
    await click(open('Bills'));
    expect(names()).toEqual(['2026', 'overview.ods']);
    await click(open('2026'));
    expect(crumbs().textContent!.replace(/\s+/g, '')).toBe('docs/Bills/2026');
    expect(within(crumbs()).getByText('2026').closest('[aria-current]')).toHaveAttribute('aria-current', 'location');
    await click(within(crumbs()).getByRole('button', { name: 'Bills' }));
    expect(names()).toEqual(['2026', 'overview.ods']);
    await click(within(crumbs()).getByRole('button', { name: 'docs' }));
    expect(names()).toContain('budget.ods');
  });

  it('the focus does not get lost on the way: it goes to the folder that is open now', async () => {
    await show();
    open('Bills').focus();
    await click(open('Bills'));
    expect(document.activeElement).toHaveTextContent('Bills');
    expect(crumbs()).toContainElement(document.activeElement as HTMLElement);
    const back = within(crumbs()).getByRole('button', { name: 'docs' });
    back.focus();
    await click(back);
    expect(crumbs()).toContainElement(document.activeElement as HTMLElement);
  });

  it('names are text, each on its own for the direction of writing', async () => {
    api.rows[''] = [entry('<b>x.txt'), dir('a\u202Eb', 1)];
    api.rows['a\u202Eb'] = [entry('a\u202Eb/c')];
    await show();
    expect(names()).toEqual(['<b>x.txt', 'a<U+202E>b']); // it would turn the rest of the name round
    expect(screen.getByRole('button', { name: 'History of a<U+202E>b' })).toBeInTheDocument();
    for (const b of screen.getAllByTestId('file-name')) expect(b.querySelector('bdi')).not.toBeNull();
    await click(open('a<U+202E>b'));
    expect(api.browsed.at(-1)!.dir).toBe('a\u202Eb');
    expect(names()).toEqual(['c']);
    expect(crumbs()).toHaveTextContent('a<U+202E>b');
    expect(crumbs().querySelectorAll('bdi')).toHaveLength(2);
  });

  it('an empty folder says so', async () => {
    api.rows[''] = [];
    await show();
    expect(screen.getByTestId('explorer-empty')).toHaveTextContent('The pool is empty.');
  });

  it('shows 500 rows, then more on demand; the focus goes on with the first new one', async () => {
    api.rows[''] = Array.from({ length: 700 }, (_, i) => entry(`f${String(i).padStart(3, '0')}`));
    await show();
    expect(rows()).toHaveLength(500);
    expect(screen.getByText('500 of 700 shown')).toBeInTheDocument();
    const more = screen.getByRole('button', { name: 'Show more' });
    more.focus();
    await click(more);
    expect(rows()).toHaveLength(700);
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
    expect(open('f500')).toHaveFocus();
  }, 30_000);
});

// a browser takes the focus from a button that is disabled; jsdom does not
describe('a button that waits for an answer', () => {
  const isOff = (b: HTMLElement) => [b.hasAttribute('disabled'), b.getAttribute('aria-disabled')];

  it('"Show more" keeps the focus and takes no second click; then the first new row has it, on every page', async () => {
    api.rows[''] = Array.from({ length: 1700 }, (_, i) => entry(`f${String(i).padStart(4, '0')}`));
    await show();
    for (const first of [500, 999, 1498]) {
      api.hold = 'browse';
      const more = screen.getByRole('button', { name: 'Show more' });
      more.focus();
      await click(more);
      expect(more).toHaveFocus();
      expect(isOff(more)).toEqual([false, 'true']);
      const n = api.browsed.length;
      await click(more);
      expect(api.browsed).toHaveLength(n);
      api.release();
      await later();
      expect(open(`f${String(first).padStart(4, '0')}`)).toHaveFocus();
    }
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
  }, 60_000);

  it('"Show more" does not take the focus back from somebody who has gone on', async () => {
    api.rows[''] = Array.from({ length: 700 }, (_, i) => entry(`f${i}`));
    await show();
    api.hold = 'browse';
    const more = screen.getByRole('button', { name: 'Show more' });
    more.focus();
    await click(more);
    screen.getByRole('searchbox').focus();
    api.release();
    await later();
    expect(screen.getByRole('searchbox')).toHaveFocus();
  }, 30_000);

  it('"Try again" keeps it while it waits and after another failure; after success the folder has it', async () => {
    api.browseError = { kind: 'internal', message: 'disk broken', code: null };
    await show();
    const again = screen.getByRole('button', { name: 'Try again' });
    again.focus();
    api.hold = 'browse';
    await click(again);
    expect(isOff(again)).toEqual([false, 'true']);
    api.release();
    await later();
    expect(again).toBeInTheDocument();
    expect(again).toHaveFocus();
    expect(isOff(again)).toEqual([false, 'false']);
    api.browseError = null;
    await click(again);
    expect(crumbs()).toContainElement(document.activeElement as HTMLElement);
  });

  it('"Try again" in a history gives it to the button of that history', async () => {
    api.historyError = { kind: 'internal', message: 'no history', code: null };
    await show();
    await click(open('budget.ods'));
    const again = screen.getByRole('button', { name: 'Try again' });
    again.focus();
    api.historyError = null;
    await click(again);
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(row('budget.ods')).toContainElement(document.activeElement as HTMLElement);
  });
});

describe('the history', () => {
  const history = () => screen.queryByTestId('history');

  it('opens below the row of a file with a click on it, one at a time', async () => {
    await show();
    expect(open('budget.ods')).toHaveAttribute('aria-expanded', 'false');
    await click(open('budget.ods'));
    expect(row('budget.ods')).toContainElement(history());
    expect(open('budget.ods')).toHaveAttribute('aria-expanded', 'true');
    expect(open('budget.ods')).toHaveAttribute('aria-controls', history()!.id);
    await click(open('list.txt'));
    expect(screen.getAllByTestId('history')).toHaveLength(1);
    expect(row('list.txt')).toContainElement(history());
    await click(open('list.txt'));
    expect(history()).toBeNull();
  });

  it('of a folder opens with its button, which says whose it is', async () => {
    await show();
    expect(open('Bills')).not.toHaveAttribute('aria-expanded');
    await click(screen.getByRole('button', { name: 'History of Bills' }));
    expect(row('Bills')).toContainElement(history());
    const close = screen.getByRole('button', { name: 'Close history of Bills' });
    expect(close).toHaveTextContent('Close');
    expect(close).toHaveAttribute('aria-expanded', 'true');
    await click(close);
    expect(history()).toBeNull();
  });

  it('of the path given at the start is open', async () => {
    await show({ path: 'Bills/overview.ods' });
    expect(crumbs().textContent!.replace(/\s+/g, '')).toBe('docs/Bills');
    expect(row('overview.ods')).toContainElement(history());
    expect(screen.queryByTestId('explorer-path-missing')).toBeNull();
  });

  it('a path that is not there is named', async () => {
    await show({ path: 'Bills/other.ods' });
    expect(screen.getByTestId('explorer-path-missing')).toHaveTextContent('“Bills/other.ods” is not in this list any more, or never was. If it was renamed or moved, search for its new name.');
    await click(within(crumbs()).getByRole('button', { name: 'docs' }));
    expect(screen.queryByTestId('explorer-path-missing')).toBeNull();
  });

  it('without the hub a missing path is only not in the list', async () => {
    api.list = { ...api.list, reachable: false, problem: 'unreachable' };
    await show({ path: 'Bills/other.ods' });
    expect(screen.getByTestId('explorer-path-missing')).toHaveTextContent('“Bills/other.ods” is not in the list that this device has.');
  });
});

describe('a past state', () => {
  it('says that it is only looked at, and leads back', async () => {
    await show();
    expect(screen.queryByTestId('explorer-past')).toBeNull();
    await click(screen.getByTestId('explorer-older'));
    await click(screen.getByTestId('explorer-older'));
    expect(names()).toEqual(['budget.ods']);
    const notice = screen.getByTestId('explorer-past');
    expect(notice).toHaveTextContent('This is how the pool looked on Thursday, December 24, 2026 at 5:20 PM');
    expect(notice).toHaveTextContent('You are only looking. This changes nothing on your devices.');
    const back = within(notice).getByRole('button', { name: 'Back to now' });
    back.focus();
    await click(back);
    expect(screen.queryByTestId('explorer-past')).toBeNull();
    expect(names()).toContain('Bills');
    expect(document.activeElement).not.toBe(document.body);
  });

  it('is searched when a search is made in it', async () => {
    api.hits = [entry('budget.ods')];
    await show();
    await click(screen.getByTestId('explorer-older'));
    await type('budget');
    expect(api.browsed.at(-1)).toMatchObject({ at: newest.id, search: 'budget' });
  });

  it('that is gone is replaced by now, and the tab says so', async () => {
    await show();
    api.states = [older];
    await click(screen.getByTestId('explorer-older'));
    expect(screen.getByTestId('explorer-gone')).toHaveTextContent('This state no longer exists. You see the pool as it is now.');
    expect(screen.getByTestId('explorer-state')).toHaveTextContent('State: now');
  });

  it('reads as the draft in German', async () => {
    setLanguage('de', '');
    await show();
    await click(screen.getByTestId('explorer-older'));
    expect(screen.getByTestId('explorer-past')).toHaveTextContent('So sah der Pool am Montag, 28. Dezember 2026 um 18:45 aus');
    expect(screen.getByTestId('explorer-past')).toHaveTextContent('Du schaust nur. Das verändert nichts auf deinen Geräten.');
    expect(screen.getByRole('button', { name: 'Zurück zu jetzt' })).toBeInTheDocument();
  });
});

describe('a search', () => {
  it('lists the hits with their folder, and a folder among them opens', async () => {
    api.hits = [dir('Bills', 4), entry('Bills/2026/internet.pdf', { status: 'deleted' }), entry('budget.ods')];
    await show();
    await type('b');
    expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent('Hits for “b”');
    expect(screen.queryByRole('navigation', { name: 'Folder' })).toBeNull();
    expect(screen.getByText('3 hits')).toBeInTheDocument();
    expect(within(row('internet.pdf')).getByTestId('file-status')).toHaveTextContent('in Bills / 2026. Deleted');
    expect(within(row('budget.ods')).getByTestId('file-status')).toHaveTextContent('in docs');
    expect(screen.queryByTestId('explorer-more-hits')).toBeNull();
    await click(open('Bills'));
    expect(names()).toEqual(['2026', 'overview.ods']);
    expect(screen.getByRole('searchbox')).toHaveValue('');
  });

  it('says that there are more hits than shown', async () => {
    api.hits = [entry('a'), entry('ab')];
    api.moreHits = true;
    await show();
    await type('a');
    expect(screen.getByTestId('explorer-more-hits')).toHaveTextContent('These are the first 2 hits, but there are more.');
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
  });

  it('without a hit says where it looked', async () => {
    await show();
    await type('nothing');
    expect(screen.getByTestId('explorer-empty')).toHaveTextContent('Nothing found.');
  });
});

describe('while an answer is on its way', () => {
  it('the old rows take no clicks, and are dimmed only after a moment', async () => {
    await show();
    api.hold = 'browse';
    await fireEvent.click(open('Bills'));
    await later(50);
    const list = screen.getByTestId('explorer-list');
    expect(list).toHaveAttribute('aria-busy', 'true');
    expect(list).not.toHaveClass('waiting');
    expect(screen.queryByText('Loading…')).toBeNull();
    const n = api.fake.calls.length;
    await fireEvent.click(open('Trip'));
    await fireEvent.click(screen.getByRole('button', { name: 'History of budget.ods' }));
    await later(400);
    expect(api.fake.calls).toHaveLength(n);
    expect(screen.queryByTestId('history')).toBeNull();
    expect(list).toHaveClass('waiting');
    expect(screen.getByText('Loading…')).toBeInTheDocument();
    api.release();
    await later();
    expect(list).toHaveAttribute('aria-busy', 'false');
    expect(list).not.toHaveClass('waiting');
    expect(names()).toEqual(['2026', 'overview.ods']);
  });

  it('nothing is called empty before it is known: neither the first rows nor, without a list, the hub\'s first answer', async () => {
    api.rows = {};
    api.list = { origin: 'none', reachable: false, incomplete: true };
    api.hold = 'refresh';
    await show();
    await later(400);
    expect(screen.queryByTestId('explorer-empty')).toBeNull();
    expect(screen.getByText('Loading…')).toBeInTheDocument();
    api.release();
    await later();
    expect(screen.getByTestId('explorer-empty')).toBeInTheDocument();
  });

  it('while the daemon is down nothing is loading', async () => {
    connection.state = 'down';
    await show();
    await later(400);
    expect(screen.queryByText('Loading…')).toBeNull();
    expect(screen.getByText('Unknown')).toBeInTheDocument();
  });
});

describe('errors', () => {
  it('are never an empty list, and can be tried again', async () => {
    api.browseError = { kind: 'conflict', message: 'raw', code: 'pool_folder_missing' };
    await show();
    expect(screen.getByRole('alert')).toHaveTextContent('The folder of this pool is not there.');
    expect(screen.getByRole('alert')).not.toHaveTextContent('raw');
    expect(screen.queryByTestId('explorer-empty')).toBeNull();
    api.browseError = null;
    await click(screen.getByRole('button', { name: 'Try again' }));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(names()).toContain('budget.ods');
  });

  it('another one is told as everywhere, and trying again in vain can be repeated', async () => {
    api.browseError = { kind: 'internal', message: 'disk broken', code: null };
    await show();
    expect(screen.getByRole('alert')).toHaveTextContent('disk broken');
    await click(screen.getByRole('button', { name: 'Try again' }));
    expect(screen.getByRole('button', { name: 'Try again' })).toBeEnabled();
  });

  it('the rows known before stay, and it says that they are old', async () => {
    await show();
    api.browseError = { kind: 'internal', message: 'disk broken', code: null };
    await later(61_000);
    expect(names()).toContain('budget.ods');
    expect(screen.getByTestId('explorer-error')).toHaveTextContent('Below is the last list that could be read.');
  });

  it('states that cannot be read are told too, once', async () => {
    api.statesError = { kind: 'internal', message: 'no states', code: null };
    await show();
    expect(screen.getByRole('alert')).toHaveTextContent('no states');
    expect(names()).toContain('budget.ods');
  });
});
