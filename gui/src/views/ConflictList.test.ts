import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { formatDate, setLanguage } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, topicStore } from '../lib/stores/topics.svelte';
import type { ConflictItem, ResolveRequest, ResolveResult } from '../lib/gen/model';
import type { Conflicts } from '../lib/api';
import ConflictList from './ConflictList.svelte';

const T1 = '2026-11-01T10:00:00.123456789+01:00';
const T2 = '2026-11-01T11:30:00+01:00';
const NONE = { exists: false, size: 0, mtime: '0001-01-01T00:00:00Z' };
const item = (path: string, current: string, over: Partial<ConflictItem> = {}): ConflictItem => ({
  path, current_path: current, origin: 'misleading', regular: true,
  copy: { exists: true, size: 2048, mtime: T1 },
  current: { exists: true, size: 10, mtime: T2 },
  ...over,
});
const A1 = 'docs/a.sync-conflict-1.txt';
const A2 = 'docs/a.sync-conflict-2.txt';
const B1 = 'docs/b.sync-conflict-1.txt';
const C1 = 'src/c.sync-conflict-1.go';
const I1 = 'r/.git/index.sync-conflict-1';
const H1 = 'r/.git/HEAD.sync-conflict-1';
const a1 = item(A1, 'docs/a.txt');
const a2 = item(A2, 'docs/a.txt', { copy: { exists: true, size: 1, mtime: T2 } });
const b1 = item(B1, 'docs/b.txt', { current: NONE });
const c1 = item(C1, 'src/c.go', { in_use_by: 'desktop' });
const i1 = item(I1, 'r/.git/index', { git: 'index' });
const h1 = item(H1, 'r/.git/HEAD', { git: 'internal' });
const LIST = '/v1/pools/p1/conflicts';
const URL = '/v1/pools/p1/conflicts/resolve';
const GIT = '/v1/device/git-settings';

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 4;
  fake.on('GET', GIT, { installed: true, check_stat: 'minimal', trust_ctime: 'false', ok: true });
  fake.on('POST', URL, ok);
});

const ok = (req: ResolveRequest): ResolveResult => ({
  items: req.items.map((i) => ({ path: i.path, current_path: '', result: 'resolved' })), resolved: req.items.length, skipped: 0,
});
const show = (items: ConflictItem[], over: Partial<Conflicts> = {}, apiLevel = 4) => render(ConflictList, {
  props: { ref: 'p1', view: { files: [], items, file_count: items.length, keep_versions_s: 7 * 86400, ...over }, apiLevel },
});
const file = (path: string) => screen.getByTestId(`conflict-file-${path}`);
const click = (id: string) => fireEvent.click(screen.getByTestId(id));
const sent = () => fake.calls.filter((c) => c.path === URL).map((c) => c.body as ResolveRequest);
const accept = async () => { await click('confirm-ok'); await settle(); };

describe('one entry per file', () => {
  it('says what happened and shows both versions with their buttons', () => {
    show([c1]);
    expect(screen.getByTestId('conflicts-intro')).toHaveTextContent(
      '1 file was changed on two devices at the same time. Both versions are still there. Choose which one to use.');
    const f = file('src/c.go');
    expect(f).toHaveTextContent('c.go');
    expect(f).toHaveTextContent('in src');
    expect(within(f).getByTestId('conflict-in-use')).toHaveTextContent('In use now, from desktop');
    expect(within(f).getByTestId(`conflict-other-${C1}`)).toHaveTextContent(`Other version ${formatDate(T1)} · 2 KiB`);
    expect(screen.getByTestId('conflict-keep-src/c.go')).toHaveTextContent('Keep the one in use');
    expect(screen.getByTestId(`conflict-take-${C1}`)).toHaveTextContent(`Use the version of ${formatDate(T1)}`);
    expect(screen.queryByTestId('conflict-git-hint')).toBeNull();
    expect(fake.count('GET', GIT)).toBe(0);
  });

  it('names no device when it is not known, and never the one from the file name', () => {
    show([a1]);
    expect(within(file('docs/a.txt')).getByTestId('conflict-in-use')).toHaveTextContent(/^In use now \D/);
    expect(document.body).not.toHaveTextContent('from');
    expect(document.body).not.toHaveTextContent('misleading');
  });

  it('puts two other versions into one entry, newest first', () => {
    show([a1, a2]);
    expect(screen.getAllByTestId(/^conflict-file-/)).toHaveLength(1);
    expect(screen.getAllByTestId(/^conflict-other-/).map((e) => e.dataset['testid'])).toEqual([`conflict-other-${A2}`, `conflict-other-${A1}`]);
  });

  it('explains a file deleted on one device', async () => {
    show([b1]);
    expect(file('docs/b.txt')).toHaveTextContent('Deleted on one device, changed on another.');
    expect(screen.getByTestId('conflict-keep-docs/b.txt')).toHaveTextContent('Leave it deleted');
    expect(screen.getByTestId(`conflict-take-${B1}`)).toHaveTextContent(`Bring back the version of ${formatDate(T1)}`);
    await click('conflict-keep-docs/b.txt');
    expect(screen.getByRole('dialog')).toHaveTextContent('docs/b.txt stays deleted.');
    await click('confirm-cancel');
    await click(`conflict-take-${B1}`);
    expect(screen.getByRole('dialog')).toHaveTextContent('docs/b.txt comes back with the version of');
    expect(screen.getByRole('dialog')).not.toHaveTextContent('can be restored'); // nothing is put away
  });

  it('recommends keeping .git/index, and nothing for other Git files', () => {
    show([i1, h1]);
    const idx = file('r/.git/index');
    const head = file('r/.git/HEAD');
    expect(idx).toHaveTextContent('Recommended: keep the one in use.');
    expect(within(idx).getAllByRole('button').filter((b) => b.classList.contains('primary')).map((b) => b.dataset['testid'])).toEqual(['conflict-keep-r/.git/index']);
    expect(head).toHaveTextContent('can hide commits, so there is no recommendation');
    expect(head).not.toHaveTextContent('Recommended');
    expect(within(head).getAllByRole('button').some((b) => b.classList.contains('primary'))).toBe(false);
  });

  it.each([[7 * 86400, 'can be restored for 7 days.'], [86400, 'can be restored for 1 day.'], [0, 'is kept in .stversions.']])(
    'tells how long the other version is kept (%s s)', (keep_versions_s, want) => {
      show([a1], { keep_versions_s });
      expect(screen.getByTestId('conflicts-retention')).toHaveTextContent(`The version you do not use ${want}`);
    });

  it('works with a daemon at level 3 without the new facts', async () => {
    connection.apiLevel = 3;
    render(ConflictList, { props: { ref: 'p1', view: { files: [], items: [a1] }, apiLevel: 3 } });
    expect(screen.queryByTestId('conflicts-retention')).toBeNull();
    await click('conflict-keep-docs/a.txt');
    await accept();
    expect(sent()).toHaveLength(1);
    expect(fake.count('GET', GIT)).toBe(0);
  });

  it('lists names only with a daemon that cannot resolve', () => {
    show([C1].map((p) => item(p, '')), {}, 2);
    expect(screen.getByTestId('conflicts-old-daemon')).toHaveTextContent('needs blackup 0.5 or newer');
    expect(screen.getByText(C1)).toBeInTheDocument();
    expect(screen.queryAllByRole('button')).toHaveLength(0);
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  });

  it('shows the empty text without controls when there are no conflicts', () => {
    show([]);
    expect(screen.getByTestId('conflicts-empty')).toHaveTextContent('No conflicts.');
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  });
});

describe('choosing for one file', () => {
  it('keeps the one in use for all its versions', async () => {
    show([a1, a2, c1]);
    await fireEvent.click(screen.getByTestId('conflict-select-src/c.go')); // a selection must not leak in
    await click('conflict-keep-docs/a.txt');
    expect(screen.getByRole('dialog')).toHaveTextContent('The version of docs/a.txt in use now stays. The version you do not use can be restored for 7 days.');
    expect(sent()).toEqual([]);
    await accept();
    expect(sent()).toEqual([{ keep: 'current', items: [
      { path: A2, expect: { copy: a2.copy, current: a2.current } }, { path: A1, expect: { copy: a1.copy, current: a1.current } }] }]);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('Done for 1 file.');
    expect(within(screen.getByTestId('conflicts-result')).getByRole('link', { name: 'Look at the earlier version' })).toHaveAttribute('href', '#/pool/p1/versions?path=docs%2Fa.txt');
  });

  it('nothing was put away: no link', async () => {
    show([b1]);
    await click(`conflict-take-${B1}`);
    await accept();
    expect(within(screen.getByTestId('conflicts-result')).queryByRole('link')).toBeNull();
  });

  it('uses one of several versions and puts the others away', async () => {
    fake.on('GET', LIST, { files: [], items: [{ ...a2, current: a1.copy }] });
    show([a1, a2]);
    await click(`conflict-take-${A1}`);
    expect(screen.getByRole('dialog')).toHaveTextContent(`docs/a.txt gets the version of ${formatDate(T1, true)}. The one in use now is put away. 1 further version is put away too. The version you do not use can be`);
    await accept();
    expect(sent().map((r) => [r.keep, r.items.map((i) => i.path)])).toEqual([['copy', [A1]], ['current', [A2]]]);
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('Done for 1 file.');
  });

  it('keeps the file listed with the reason when the others could not be put away', async () => {
    fake.fail('GET', LIST, { kind: 'internal', message: 'disk full', code: null });
    show([a1, a2]);
    await click(`conflict-take-${A1}`);
    await accept();
    expect(screen.getByTestId('conflict-reason-docs/a.txt')).toHaveTextContent('The version you chose is in use, but other versions are still there. Not done: disk full');
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('1 file is left, the reason is shown there. Look at the earlier version');
  });

  it.each([['changed', 'changed since it was listed'], ['not_found', 'no longer there'], ['error: permission denied', 'permission denied'], ['new_reason', 'new_reason']])(
    'shows the reason %s', async (reason, want) => {
      fake.on('POST', URL, { items: [{ path: C1, current_path: 'src/c.go', result: 'skipped', reason }], resolved: 0, skipped: 1 });
      show([c1]);
      await click('conflict-keep-src/c.go');
      await accept();
      expect(screen.getByTestId('conflict-reason-src/c.go')).toHaveTextContent(want);
      expect(file('src/c.go')).toHaveClass('skipped');
    });

  it('shows the daemon error', async () => {
    fake.fail('POST', URL, { kind: 'usage', message: 'pool is not open', code: null });
    show([c1]);
    await click('conflict-keep-src/c.go');
    await accept();
    expect(screen.getByRole('alert')).toHaveTextContent('pool is not open');
    expect(screen.queryByTestId('conflicts-result')).toBeNull();
  });

  it('reloads the conflicts topic, and keeps the result when the list gets empty', async () => {
    fake.on('GET', LIST, { files: [], items: [] });
    const store = topicStore('conflicts', () => fake.api('GET', LIST));
    await settle();
    const before = fake.count('GET', LIST);
    const { rerender } = show([c1]);
    await click('conflict-keep-src/c.go');
    await accept();
    expect(fake.count('GET', LIST)).toBe(before + 1);
    await rerender({ view: { files: [], items: [] } });
    expect(screen.getByTestId('conflicts-empty')).toBeInTheDocument();
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('Done for 1 file.');
    store.dispose();
  });
});

describe('bulk actions', () => {
  const filter = (value: string) => fireEvent.input(screen.getByTestId('conflicts-filter'), { target: { value } });

  it('keeps the one in use for all shown files, without other Git files', async () => {
    show([a1, a2, b1, c1, i1, h1]);
    await click('conflicts-keep-all');
    const dlg = screen.getByRole('dialog');
    expect(dlg).toHaveTextContent('The version in use now stays for 4 files.');
    expect(dlg).toHaveTextContent('1 of these files is deleted here and stays deleted.');
    expect(dlg).toHaveTextContent('1 internal Git file is left out. Decide it on its own.');
    await accept();
    expect(sent().flatMap((r) => r.items.map((i) => i.path)).sort()).toEqual([A1, A2, B1, C1, I1].sort());
    expect(sent()[0]!.keep).toBe('current');
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('Done for 4 files.');
    expect(within(screen.getByTestId('conflicts-result')).getByRole('link', { name: 'Look at the earlier versions' })).toHaveAttribute('href', '#/pool/p1/versions');
  });

  it('acts on the files the filter shows only', async () => {
    show([a1, b1, c1]);
    await click('conflicts-select-all');
    await filter('docs/');
    expect(screen.queryByTestId('conflict-file-src/c.go')).toBeNull();
    await click('conflicts-keep-all');
    expect(screen.getByRole('dialog')).toHaveTextContent('for 2 files.');
    await click('confirm-cancel');
    await click('conflicts-take-selected');
    expect(screen.getByRole('dialog')).toHaveTextContent('1 of these files is deleted here and comes back.');
    await accept();
    expect(sent().map((r) => [r.keep, r.items.map((i) => i.path)])).toEqual([['copy', [A1, B1]]]);
    await filter('nothing');
    expect(screen.getByTestId('conflicts-no-match')).toBeInTheDocument();
    expect(screen.getByTestId('conflicts-keep-all')).toBeDisabled();
  });

  it('does not use "the other version" where there are several', async () => {
    show([a1, a2, c1]);
    expect(screen.queryByTestId('conflicts-take-selected')).toBeNull();
    await click('conflict-select-docs/a.txt');
    expect(screen.getByTestId('conflicts-take-selected')).toBeDisabled();
    expect(screen.getByTestId('conflicts-keep-selected')).toBeEnabled();
    await click('conflict-select-src/c.go');
    await click('conflicts-take-selected');
    expect(screen.getByRole('dialog')).toHaveTextContent('The other version is used for 1 file.');
    expect(screen.getByRole('dialog')).toHaveTextContent('1 file with several other versions is left out.');
    await accept();
    expect(sent()[0]!.items.map((i) => i.path)).toEqual([C1]);
  });

  it('keeps skipped files selected and counts files, not versions', async () => {
    fake.on('POST', URL, (req: ResolveRequest) => ({
      items: req.items.map((i) => ({ path: i.path, current_path: '', ...(i.path === A1 ? { result: 'skipped', reason: 'changed' } : { result: 'resolved' }) })), resolved: 2, skipped: 1,
    }));
    show([a1, a2, c1]);
    await click('conflicts-select-all');
    await click('conflicts-keep-selected');
    await accept();
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('Done for 1 file.');
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('1 file is left');
    expect(screen.getByTestId('conflict-select-docs/a.txt')).toBeChecked();
    expect(screen.getByTestId('conflict-select-src/c.go')).not.toBeChecked();
  });

  it('sends more than 1000 versions in batches and reports the first ones when a later one fails', async () => {
    const many = Array.from({ length: 1001 }, (_, i) => item(`f${i}.sync-conflict-x.txt`, `f${i}.txt`));
    let n = 0;
    fake.on('POST', URL, (req: ResolveRequest) => {
      if (++n === 2) throw { kind: 'internal', message: 'disk full', code: null };
      return ok(req);
    });
    show(many);
    await click('conflicts-select-all');
    await click('conflicts-keep-all');
    await accept();
    expect(sent().map((r) => r.items.length)).toEqual([1000, 1]);
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('Done for 1,000 files.');
    expect(screen.getByRole('alert')).toHaveTextContent('disk full');
    expect(screen.getByTestId('conflict-select-f1000.txt')).toBeChecked();
    expect(screen.getByTestId('conflict-select-f0.txt')).not.toBeChecked();
  }, 30000);
});

describe('safety', () => {
  it('sends what the dialog was about, also when the list changes meanwhile', async () => {
    const { rerender } = show([c1]);
    await click('conflict-keep-src/c.go');
    await rerender({ view: { files: [], items: [{ ...c1, current: { exists: true, size: 99, mtime: T1 } }] } });
    expect(screen.getByRole('dialog')).toHaveTextContent('src/c.go');
    await accept();
    expect(sent()[0]!.items[0]!.expect.current).toEqual(c1.current);
  });

  it('disables every choice without a connection', () => {
    connection.state = 'down';
    show([c1]);
    for (const id of ['conflict-keep-src/c.go', `conflict-take-${C1}`, 'conflicts-keep-all']) expect(screen.getByTestId(id), id).toBeDisabled();
  });

  it('forgets the selection of a file that left the list', async () => {
    const { rerender } = show([c1, a1]);
    await click('conflict-select-src/c.go');
    await rerender({ view: { files: [], items: [a1] } });
    await rerender({ view: { files: [], items: [c1, a1] } });
    expect(screen.getByTestId('conflict-select-src/c.go')).not.toBeChecked();
  });

  it('leaves internal Git files out with a level 3 daemon too', async () => {
    connection.apiLevel = 3;
    const old = { ...h1 };
    delete old.git;
    show([old, c1], {}, 3);
    await click('conflicts-keep-all');
    expect(screen.getByRole('dialog')).toHaveTextContent('1 internal Git file is left out.');
    await accept();
    expect(sent()[0]!.items.map((i) => i.path)).toEqual([C1]);
  });

  it('tells versions of the same minute apart, and names the file for screen readers', () => {
    show([a1, { ...a2, copy: { ...a2.copy, mtime: T1.replace('10:00:00', '10:00:41') } }]);
    const [x, y] = [A1, A2].map((p) => screen.getByTestId(`conflict-take-${p}`));
    expect(x!.textContent).not.toBe(y!.textContent);
    expect(x!.getAttribute('aria-label')).toBe(`${x!.textContent}: docs/a.txt`);
  });
});

describe('Git settings hint', () => {
  const missing = { installed: true, check_stat: '', trust_ctime: '', ok: false };

  it('sets them once on request and says that every device needs them', async () => {
    fake.on('GET', GIT, missing).on('POST', GIT, { ...missing, ok: true });
    show([i1]);
    await settle();
    expect(screen.getByTestId('conflict-git-hint')).toHaveTextContent('needed on every device');
    expect(fake.count('POST', GIT)).toBe(0);
    await click('conflict-git-apply');
    await settle();
    expect(fake.count('POST', GIT)).toBe(1);
    expect(screen.getByTestId('conflict-git-hint')).toHaveTextContent('Set on this device. This is needed on every device that shares the folder.');
    expect(screen.queryByTestId('conflict-git-apply')).toBeNull();
  });

  it('shows why setting them failed', async () => {
    fake.on('GET', GIT, missing).fail('POST', GIT, { kind: 'internal', message: 'config is locked', code: null });
    show([i1]);
    await settle();
    await click('conflict-git-apply');
    await settle();
    expect(screen.getByTestId('conflict-git-hint')).toHaveTextContent('config is locked');
    expect(screen.getByTestId('conflict-git-apply')).toBeEnabled();
  });

  it.each([['right', { ...missing, ok: true }], ['without git', { ...missing, installed: false }]])('stays away when the settings are %s', async (_n, s) => {
    fake.on('GET', GIT, s);
    show([i1]);
    await settle();
    expect(fake.count('GET', GIT)).toBe(1);
    expect(screen.queryByTestId('conflict-git-hint')).toBeNull();
  });
});
