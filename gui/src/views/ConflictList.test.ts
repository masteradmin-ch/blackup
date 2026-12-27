import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage, t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, topicStore } from '../lib/stores/topics.svelte';
import type { ConflictItem, ResolveRequest, ResolveResult } from '../lib/gen/model';
import ConflictList from './ConflictList.svelte';

const MT = '2026-11-01T10:00:00.123456789+01:00';
const item = (path: string, current: string, over: Partial<ConflictItem> = {}): ConflictItem => ({
  path, current_path: current, origin: 'laptop', regular: true,
  copy: { exists: true, size: 2048, mtime: MT },
  current: { exists: true, size: 10, mtime: '2026-11-01T09:00:00Z' },
  ...over,
});

const A1 = 'docs/a.sync-conflict-20261101-100000-BBBBBBB.txt';
const A2 = 'docs/a.sync-conflict-20261102-100000-CCCCCCC.txt';
const B1 = 'docs/b.sync-conflict-20261101-100000-BBBBBBB.txt';
const C1 = 'src/c.sync-conflict-20261101-100000-BBBBBBB.go';
const ITEMS = [
  item(A1, 'docs/a.txt'),
  item(A2, 'docs/a.txt'),
  item(B1, 'docs/b.txt', { current: { exists: false, size: 0, mtime: '0001-01-01T00:00:00Z' } }),
  item(C1, 'src/c.go'),
];
const URL = '/v1/pools/p1/conflicts/resolve';

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 3;
});

const box = (path: string) => screen.getByRole('checkbox', { name: path }) as HTMLInputElement;
const btn = (name: string) => screen.getByRole('button', { name }) as HTMLButtonElement;
const ok = (req: ResolveRequest): ResolveResult => ({
  items: req.items.map((i) => ({ path: i.path, current_path: '', result: 'resolved' })),
  resolved: req.items.length, skipped: 0,
});

describe('ConflictList', () => {
  it('shows each copy with origin, size and a marker for a missing current file and shared currents', () => {
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    const b = screen.getByTestId(`conflict-row-${B1}`);
    expect(b).toHaveTextContent(B1);
    expect(b).toHaveTextContent('laptop');
    expect(b).toHaveTextContent('2 KiB');
    expect(b).toHaveTextContent(t('conflicts.currentMissing'));
    expect(screen.getByTestId(`conflict-row-${C1}`)).not.toHaveTextContent(t('conflicts.currentMissing'));
    expect(screen.getByTestId(`conflict-row-${A1}`)).toHaveTextContent(t('conflicts.group', { count: 2 }));
    expect(screen.getByTestId(`conflict-row-${C1}`)).not.toHaveTextContent(t('conflicts.group', { count: 2 }));
  });

  it('disables both actions while nothing is selected', async () => {
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    expect(btn(t('conflicts.keepCurrent')).disabled).toBe(true);
    expect(btn(t('conflicts.takeCopies')).disabled).toBe(true);
    await fireEvent.click(box(C1));
    expect(btn(t('conflicts.keepCurrent')).disabled).toBe(false);
    expect(btn(t('conflicts.takeCopies')).disabled).toBe(false);
  });

  it('select all acts on the filtered rows only', async () => {
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.input(screen.getByLabelText(t('conflicts.filter')), { target: { value: 'docs/' } });
    expect(screen.queryByTestId(`conflict-row-${C1}`)).toBeNull();
    await fireEvent.click(screen.getByRole('checkbox', { name: t('conflicts.selectAll') }));
    expect([box(A1), box(A2), box(B1)].map((b) => b.checked)).toEqual([true, true, true]);
    await fireEvent.input(screen.getByLabelText(t('conflicts.filter')), { target: { value: '' } });
    expect(box(C1).checked).toBe(false);
    expect((screen.getByRole('checkbox', { name: t('conflicts.selectAll') }) as HTMLInputElement).checked).toBe(false);
  });

  it('take copies with a group shows the ambiguous count in the dialog', async () => {
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(screen.getByRole('checkbox', { name: t('conflicts.selectAll') }));
    await fireEvent.click(btn(t('conflicts.takeCopies')));
    const dlg = screen.getByRole('dialog');
    expect(dlg).toHaveTextContent(
      'Resolve 4 conflicts: take copies. The discarded versions are kept in .stversions for the pool\'s version retention (default 7 days) and can be restored under Versions.');
    expect(dlg).toHaveTextContent('2 will be skipped because several copies of the same file are selected.');
    await fireEvent.click(within(dlg).getByTestId('confirm-cancel'));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    expect(screen.getByRole('dialog')).toHaveTextContent('Resolve 4 conflicts: keep current.');
    expect(screen.getByRole('dialog')).not.toHaveTextContent('will be skipped');
    expect(fake.count('POST', URL)).toBe(0);
  });

  it('confirm sends one resolve request with expectations taken from the listed items', async () => {
    fake.on('POST', URL, ok);
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(box(B1));
    await fireEvent.click(box(C1));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    const calls = fake.calls.filter((c) => c.path === URL);
    expect(calls).toHaveLength(1);
    expect(calls[0]?.body).toEqual({
      keep: 'current',
      items: [
        { path: B1, expect: { copy: ITEMS[2]!.copy, current: ITEMS[2]!.current } },
        { path: C1, expect: { copy: ITEMS[3]!.copy, current: ITEMS[3]!.current } },
      ],
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('sends take copies as keep "copy"', async () => {
    fake.on('POST', URL, ok);
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(box(C1));
    await fireEvent.click(btn(t('conflicts.takeCopies')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    expect((fake.calls.find((c) => c.path === URL)?.body as ResolveRequest).keep).toBe('copy');
  });

  it('shows the result line and keeps skipped rows selected and highlighted with their reason', async () => {
    fake.on('POST', URL, (): ResolveResult => ({
      items: [
        { path: A1, current_path: 'docs/a.txt', result: 'skipped', reason: 'ambiguous' },
        { path: A2, current_path: 'docs/a.txt', result: 'skipped', reason: 'ambiguous' },
        { path: B1, current_path: 'docs/b.txt', result: 'skipped', reason: 'changed' },
        { path: C1, current_path: 'src/c.go', result: 'resolved', origin: 'laptop' },
      ],
      resolved: 1, skipped: 3,
    }));
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(screen.getByRole('checkbox', { name: t('conflicts.selectAll') }));
    await fireEvent.click(btn(t('conflicts.takeCopies')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('1 resolved, 3 skipped');
    const b = screen.getByTestId(`conflict-row-${B1}`);
    expect(b).toHaveClass('skipped');
    expect(b).toHaveTextContent(t('conflicts.reason.changed'));
    expect(screen.getByTestId(`conflict-row-${A1}`)).toHaveTextContent(t('conflicts.reason.ambiguous'));
    expect(box(B1).checked).toBe(true);
    expect(box(A1).checked).toBe(true);
    expect(box(C1).checked).toBe(false);
    expect(screen.getByTestId(`conflict-row-${C1}`)).not.toHaveClass('skipped');
  });

  it('shows an error reason with its message', async () => {
    fake.on('POST', URL, (): ResolveResult => ({
      items: [{ path: C1, current_path: 'src/c.go', result: 'skipped', reason: 'error: permission denied' }],
      resolved: 0, skipped: 1,
    }));
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(box(C1));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    expect(screen.getByTestId(`conflict-row-${C1}`)).toHaveTextContent(t('conflicts.reason.error', { error: 'permission denied' }));
  });

  it('reloads the conflicts topic after resolving', async () => {
    fake.on('POST', URL, ok);
    fake.on('GET', '/v1/pools/p1/conflicts', { files: [], items: [] });
    const store = topicStore('conflicts', () => fake.api('GET', '/v1/pools/p1/conflicts'));
    await settle();
    const before = fake.count('GET', '/v1/pools/p1/conflicts');
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(box(C1));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    expect(fake.count('GET', '/v1/pools/p1/conflicts')).toBe(before + 1);
    store.dispose();
  });

  it('keeps the result line when the reload empties the list', async () => {
    fake.on('POST', URL, ok);
    const { rerender } = render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(screen.getByRole('checkbox', { name: t('conflicts.selectAll') }));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    await rerender({ ref: 'p1', items: [], apiLevel: 3 });
    expect(screen.getByTestId('conflicts-empty')).toBeInTheDocument();
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('4 resolved, 0 skipped');
  });

  it('keeps a later batch error when the reload empties the list', async () => {
    const many = Array.from({ length: 1001 }, (_, i) => item(`f${i}.sync-conflict-x.txt`, `f${i}.txt`));
    let n = 0;
    fake.on('POST', URL, (req: ResolveRequest) => {
      if (++n === 2) throw { kind: 'internal', message: 'disk full', code: null };
      return ok(req);
    });
    const { rerender } = render(ConflictList, { props: { ref: 'p1', items: many, apiLevel: 3 } });
    await fireEvent.click(screen.getByRole('checkbox', { name: t('conflicts.selectAll') }));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    await rerender({ ref: 'p1', items: [], apiLevel: 3 });
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('1,000 resolved, 0 skipped');
    expect(screen.getByRole('alert')).toHaveTextContent('disk full');
  }, 20000);

  it('keeps the partial report when batch 2 fails', async () => {
    const many = Array.from({ length: 1001 }, (_, i) => item(`f${i}.sync-conflict-x.txt`, `f${i}.txt`));
    let n = 0;
    fake.on('POST', URL, (req: ResolveRequest) => {
      if (++n === 2) throw { kind: 'internal', message: 'disk full', code: null };
      return ok(req);
    });
    render(ConflictList, { props: { ref: 'p1', items: many, apiLevel: 3 } });
    await fireEvent.click(screen.getByRole('checkbox', { name: t('conflicts.selectAll') }));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    expect(n).toBe(2);
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('1,000 resolved, 0 skipped');
    expect(screen.getByRole('alert')).toHaveTextContent('disk full');
    // the batch-1 rows left the selection, the failed one stays selected
    expect((screen.getByRole('checkbox', { name: 'f1000.sync-conflict-x.txt' }) as HTMLInputElement).checked).toBe(true);
    expect((screen.getByRole('checkbox', { name: 'f0.sync-conflict-x.txt' }) as HTMLInputElement).checked).toBe(false);
  }, 20000);

  it('counts only the shown copies as ambiguous when a folder filter is active', async () => {
    const more = [...ITEMS, item('src/c2.sync-conflict-20261101-100000-BBBBBBB.go', 'src/c.go')];
    render(ConflictList, { props: { ref: 'p1', items: more, apiLevel: 3 } });
    await fireEvent.input(screen.getByLabelText(t('conflicts.filter')), { target: { value: 'docs/' } });
    await fireEvent.click(screen.getByRole('checkbox', { name: t('conflicts.selectAll') }));
    await fireEvent.click(btn(t('conflicts.takeCopies')));
    const dlg = screen.getByRole('dialog');
    expect(dlg).toHaveTextContent('Resolve 3 conflicts: take copies.');
    expect(dlg).toHaveTextContent('2 will be skipped because several copies of the same file are selected.');
  });

  it('sends more than 1000 copies in batches and adds up the results', async () => {
    const many = Array.from({ length: 1001 }, (_, i) => item(`f${i}.sync-conflict-x.txt`, `f${i}.txt`));
    fake.on('POST', URL, ok);
    render(ConflictList, { props: { ref: 'p1', items: many, apiLevel: 3 } });
    await fireEvent.click(screen.getByRole('checkbox', { name: t('conflicts.selectAll') }));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    const sizes = fake.calls.filter((c) => c.path === URL).map((c) => (c.body as ResolveRequest).items.length);
    expect(sizes).toEqual([1000, 1]);
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('1,001 resolved, 0 skipped');
  }, 20000);

  it('shows the daemon error and keeps the selection', async () => {
    fake.fail('POST', URL, { kind: 'usage', message: 'pool is not open', code: null });
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(box(C1));
    await fireEvent.click(btn(t('conflicts.keepCurrent')));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('pool is not open');
    expect(box(C1).checked).toBe(true);
  });

  it('shows no controls and the old-daemon line for API level 2', () => {
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 2 } });
    expect(screen.getByText('Resolving needs blackup 0.5 or newer on this device.')).toBeInTheDocument();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
    expect(screen.queryByRole('button', { name: t('conflicts.keepCurrent') })).toBeNull();
    expect(screen.getByText(C1)).toBeInTheDocument();
  });

  it('shows the empty text without controls when there are no conflicts', () => {
    render(ConflictList, { props: { ref: 'p1', items: [], apiLevel: 3 } });
    expect(screen.getByTestId('conflicts-empty')).toHaveTextContent(t('detail.noConflicts'));
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  });
});
