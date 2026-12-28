import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage, t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests } from '../lib/stores/topics.svelte';
import type { ConflictDiffView, ConflictItem } from '../lib/gen/model';
import ConflictList from './ConflictList.svelte';

const A1 = 'docs/a.sync-conflict-1.txt';
const ITEM: ConflictItem = {
  path: A1, current_path: 'docs/a.txt', origin: 'x', regular: true,
  copy: { exists: true, size: 2048, mtime: '2026-11-01T10:00:00Z' },
  current: { exists: true, size: 10, mtime: '2026-11-01T09:00:00Z' },
};
const DIFF = '/v1/pools/p1/conflicts/diff';
const view = (over: Partial<ConflictDiffView> = {}): ConflictDiffView => ({
  item: ITEM, text: true, identical: false,
  lines: [{ op: '@', text: '@@ -1,2 +1,2 @@' }, { op: ' ', text: 'same' }, { op: '-', text: 'old  line' }, { op: '+', text: '<b>new</b>' }],
  ...over,
});

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 4;
});

const toggle = () => screen.getByTestId(`conflict-diff-toggle-${A1}`);
async function open() {
  const r = render(ConflictList, { props: { ref: 'p1', view: { files: [], items: [ITEM] }, apiLevel: 4, versionsHref: '#' } });
  await fireEvent.click(toggle());
  await settle();
  return r;
}

describe('differences', () => {
  it('loads them once when opened, and closes again', async () => {
    fake.on('GET', DIFF, view());
    await open();
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    expect(screen.getAllByTestId('conflict-diff-line')).toHaveLength(4);
    expect(fake.calls.filter((c) => c.path.startsWith(DIFF))).toHaveLength(1);
    await fireEvent.click(toggle());
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryAllByTestId('conflict-diff-line')).toHaveLength(0);
  });

  it('renders lines as text with their op classes and nothing in between', async () => {
    fake.on('GET', DIFF, view());
    await open();
    const lines = screen.getAllByTestId('conflict-diff-line');
    expect(lines.map((l) => l.classList[0])).toEqual(['line-hunk', 'line-ctx', 'line-del', 'line-add']);
    expect(lines[3]!.querySelector('b')).toBeNull();
    expect(lines[2]!.textContent).toBe('-old  line');
    // a text node between the block spans would show as an extra empty line
    expect(screen.getByTestId('conflict-diff').textContent).toBe(lines.map((l) => l.textContent).join(''));
  });

  it('loads them again when the listed version changed', async () => {
    fake.on('GET', DIFF, view());
    const { rerender } = await open();
    fake.on('GET', DIFF, view({ lines: [{ op: '+', text: 'later' }] }));
    await rerender({ view: { files: [], items: [{ ...ITEM, copy: { ...ITEM.copy, size: 5 } }] } });
    await settle();
    expect(screen.getAllByTestId('conflict-diff-line').map((l) => l.textContent)).toEqual(['+later']);
  });

  it.each([['says so', { text: false, identical: true, lines: [] }], ['is an empty diff (level 3)', { identical: undefined, lines: [] }]])(
    'recommends keeping when the versions are identical: the daemon %s', async (_n, over) => {
      fake.on('GET', DIFF, view(over as Partial<ConflictDiffView>));
      await open();
      expect(screen.getByTestId('conflict-diff-same')).toHaveTextContent('Both versions are identical, keeping the one in use loses nothing.');
    });

  it.each([['conflict-diff-binary', 'conflicts.diff.binary', {}], ['conflict-diff-too-large', 'conflicts.diff.tooLarge', { too_large: true }]] as const)(
    'says why there are none: %s', async (id, key, over) => {
      fake.on('GET', DIFF, view({ text: false, lines: [], ...over }));
      await open();
      expect(screen.getByTestId(id)).toHaveTextContent(t(key));
    });

  it('shows a load error inline', async () => {
    fake.fail('GET', DIFF, { kind: 'not_found', message: 'gone', code: null });
    await open();
    expect(screen.getByRole('alert')).toHaveTextContent('gone');
  });
});
