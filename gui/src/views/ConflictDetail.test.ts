import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage, t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests } from '../lib/stores/topics.svelte';
import type { ConflictDiffView, ConflictItem, ResolveRequest, ResolveResult } from '../lib/gen/model';
import ConflictList from './ConflictList.svelte';
import ConflictDetail from './ConflictDetail.svelte';

const MT = '2026-11-01T10:00:00Z';
const A1 = 'docs/a.sync-conflict-20261101-100000-BBBBBBB.txt';
const A2 = 'docs/a.sync-conflict-20261102-100000-CCCCCCC.txt';
const mk = (path: string, over: Partial<ConflictItem> = {}): ConflictItem => ({
  path, current_path: 'docs/a.txt', origin: 'laptop', regular: true,
  copy: { exists: true, size: 2048, mtime: MT },
  current: { exists: true, size: 10, mtime: '2026-11-01T09:00:00Z' },
  ...over,
});
const ITEMS = [mk(A1), mk(A2)];
const DIFF_URL = '/v1/pools/p1/conflicts/diff';
const RES_URL = '/v1/pools/p1/conflicts/resolve';
const view = (item: ConflictItem, over: Partial<ConflictDiffView> = {}): ConflictDiffView => ({
  item, text: true,
  identical: false, lines: [
    { op: '@', text: '@@ -1,2 +1,2 @@' },
    { op: ' ', text: 'same' },
    { op: '-', text: 'old  line' },
    { op: '+', text: '<b>new</b>' },
  ],
  ...over,
});

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 3;
});

const toggle = (path: string) => screen.getByRole('button', { name: t('conflicts.details', { path }) });

describe('ConflictDetail', () => {
  it('renders diff lines as text with their op classes', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[0]!));
    render(ConflictDetail, { props: { ref: 'p1', item: ITEMS[0]!, disabled: false, onresolve: () => {} } });
    await settle();
    const lines = screen.getAllByTestId('conflict-diff-line');
    expect(lines.map((l) => l.classList[0])).toEqual(['line-hunk', 'line-ctx', 'line-del', 'line-add']);
    expect(lines[3]).toHaveTextContent('<b>new</b>');
    expect(lines[3]!.querySelector('b')).toBeNull();
    expect(lines[2]!.textContent).toBe('-old  line');
  });

  // final review I1: a text node between the block spans renders as an extra empty line
  it('renders the diff without text between the line spans (no double spacing)', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[0]!));
    render(ConflictDetail, { props: { ref: 'p1', item: ITEMS[0]!, disabled: false, onresolve: () => {} } });
    await settle();
    const pre = screen.getByTestId('conflict-diff');
    const text = [...pre.childNodes].filter((n) => n.nodeType === Node.TEXT_NODE && n.textContent !== '');
    expect(text).toEqual([]);
    expect(pre.textContent).toBe(screen.getAllByTestId('conflict-diff-line').map((l) => l.textContent).join(''));
  });

  it('shows both sides with size, mtime and origin', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[0]!));
    render(ConflictDetail, { props: { ref: 'p1', item: mk(A1, { current: { exists: false, size: 0, mtime: '0001-01-01T00:00:00Z' } }), disabled: false, onresolve: () => {} } });
    await settle();
    expect(screen.getByTestId('conflict-side-copy')).toHaveTextContent('laptop');
    expect(screen.getByTestId('conflict-side-copy')).toHaveTextContent('2 KiB');
    expect(screen.getByTestId('conflict-side-current')).toHaveTextContent(t('conflicts.sideMissing'));
  });

  it('says so for binary files', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[0]!, { text: false, lines: [] }));
    render(ConflictDetail, { props: { ref: 'p1', item: ITEMS[0]!, disabled: false, onresolve: () => {} } });
    await settle();
    expect(screen.getByTestId('conflict-diff-binary')).toHaveTextContent('Binary file, no diff.');
    expect(screen.queryAllByTestId('conflict-diff-line')).toHaveLength(0);
  });

  it('says so for files too large to diff', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[0]!, { text: false, too_large: true, lines: [] }));
    render(ConflictDetail, { props: { ref: 'p1', item: ITEMS[0]!, disabled: false, onresolve: () => {} } });
    await settle();
    expect(screen.getByTestId('conflict-diff-too-large')).toHaveTextContent(t('conflicts.diff.tooLarge'));
    expect(screen.queryByTestId('conflict-diff-binary')).toBeNull();
  });

  it('shows a load error inline', async () => {
    fake.fail('GET', DIFF_URL, { kind: 'not_found', message: 'gone', code: null });
    render(ConflictDetail, { props: { ref: 'p1', item: ITEMS[0]!, disabled: false, onresolve: () => {} } });
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('gone');
  });

  it('calls onresolve with the chosen side and disables buttons when disabled', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[0]!));
    const got: string[] = [];
    const { unmount } = render(ConflictDetail, { props: { ref: 'p1', item: ITEMS[0]!, disabled: false, onresolve: (k: string) => got.push(k) } });
    await settle();
    await fireEvent.click(screen.getByTestId('conflict-copy-one'));
    await fireEvent.click(screen.getByTestId('conflict-current-one'));
    expect(got).toEqual(['copy', 'current']);
    unmount();
    render(ConflictDetail, { props: { ref: 'p1', item: ITEMS[0]!, disabled: true, onresolve: () => {} } });
    expect((screen.getByTestId('conflict-copy-one') as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('ConflictList expansion', () => {
  it('expands with aria-expanded, loads the diff once and collapses', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[0]!));
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    const b = toggle(A1);
    expect(b.getAttribute('aria-expanded')).toBe('false');
    await fireEvent.click(b);
    await settle();
    expect(b.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getAllByTestId('conflict-diff-line')).toHaveLength(4);
    expect(fake.calls.filter((c) => c.path.startsWith(DIFF_URL))).toHaveLength(1);
    await fireEvent.click(b);
    expect(screen.queryAllByTestId('conflict-diff-line')).toHaveLength(0);
    expect(b.getAttribute('aria-expanded')).toBe('false');
  });

  it('single take copy goes through the dialog with n = 1 and sends one item', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[1]!));
    fake.on('POST', RES_URL, (req: ResolveRequest): ResolveResult => ({
      items: req.items.map((i) => ({ path: i.path, current_path: '', result: 'resolved' })), resolved: 1, skipped: 0,
    }));
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(screen.getByRole('checkbox', { name: A1 })); // a bulk selection must not leak in
    await fireEvent.click(toggle(A2));
    await settle();
    await fireEvent.click(screen.getByTestId('conflict-copy-one'));
    expect(screen.getByRole('dialog')).toHaveTextContent('Resolve 1 conflict: take copies.');
    expect(screen.getByRole('dialog')).not.toHaveTextContent('will be skipped');
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    const calls = fake.calls.filter((c) => c.path === RES_URL);
    expect(calls).toHaveLength(1);
    expect(calls[0]?.body).toEqual({ keep: 'copy', items: [{ path: A2, expect: { copy: ITEMS[1]!.copy, current: ITEMS[1]!.current } }] });
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('1 resolved, 0 skipped');
  });

  it('a skipped single resolve shows the reason on the row', async () => {
    fake.on('GET', DIFF_URL, view(ITEMS[0]!));
    fake.on('POST', RES_URL, (): ResolveResult => ({
      items: [{ path: A1, current_path: 'docs/a.txt', result: 'skipped', reason: 'changed' }], resolved: 0, skipped: 1,
    }));
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 3 } });
    await fireEvent.click(toggle(A1));
    await settle();
    await fireEvent.click(screen.getByTestId('conflict-current-one'));
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    expect(screen.getByTestId(`conflict-reason-${A1}`)).toHaveTextContent(t('conflicts.reason.changed'));
    expect(screen.getByTestId('conflicts-result')).toHaveTextContent('0 resolved, 1 skipped');
  });

  it('offers no expansion on an old daemon', () => {
    render(ConflictList, { props: { ref: 'p1', items: ITEMS, apiLevel: 2 } });
    expect(screen.queryByRole('button', { name: t('conflicts.details', { path: A1 }) })).toBeNull();
  });
});
