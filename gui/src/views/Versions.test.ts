import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import Versions from './Versions.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { expectReadableBanners } from '../test/banner';
import { formatDate, t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';

beforeEach(() => {
  connection.state = 'up';
  connection.apiLevel = 2;
});

const fileView = {
  pool: 'projects', pool_id: 'p1', path: 'notes/plan.md', kind: 'file', points: [], notes: ['hub not reachable: timeout'],
  files: [
    { id: 'current', source: 'current', mtime: '2026-10-10T10:00:00Z', size: 120 },
    { id: 'local:notes/plan~20261009-180000.md', source: 'local', mtime: '2026-10-09T18:00:00Z', size: 100 },
    { id: 'backup:projects-2026-10-08', source: 'backup', mtime: '2026-10-08T12:00:00Z', size: 90, archives: 3 },
  ],
};
const summary = { target: '/home/u/blackup-restore/projects-x', source: 'local', files: 1, dirs: 0, links: 0, replaced: 0, bytes: 100, skipped: [] };

function setup(restoreHandler: (b: unknown) => unknown = () => summary, versionsHandler: (b: unknown) => unknown = () => fileView) {
  const fake = makeFakeIpc({
    'GET /v1/pools/p1/history': () => [{ at: '2026-10-10T10:00:00Z', action: 'deleted', path: 'old/gone.txt' }],
    'POST /v1/versions': versionsHandler,
    'POST /v1/restore': restoreHandler,
  });
  setIpc(fake);
  return fake;
}

async function showVersions(path: string) {
  await fireEvent.input(await screen.findByLabelText(t('versions.path')), { target: { value: path } });
  await fireEvent.click(screen.getByRole('button', { name: t('versions.show') }));
}

describe('Versions', () => {
  // Final review I2 (spec §6)
  it('disables show and restore while the daemon is down or too old', async () => {
    setup();
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await screen.findAllByRole('button', { name: t('versions.restore') });
    const disabled = () => [t('versions.show'), t('versions.restore')]
      .flatMap((n) => screen.getAllByRole('button', { name: n }).map((b) => (b as HTMLButtonElement).disabled));
    expect(disabled()).toEqual([false, false, false]);
    connection.state = 'down';
    await settle();
    expect(disabled()).toEqual([true, true, true]);
    connection.state = 'up';
    connection.apiLevel = 1;
    await settle();
    expect(disabled()).toEqual([true, true, true]);
  });

  // C1: another version kept by a resolve is listed under its current file with its own name
  it('names the other version a kept version comes back as', async () => {
    const copy = 'notes/plan.sync-conflict-20261009-180000-ABCDEFG.md';
    setup(undefined, () => ({ ...fileView, files: [...fileView.files,
      { id: 'local:notes/plan.sync-conflict-20261009-180000-ABCDEFG~20261009-190000.md', source: 'local', mtime: '2026-10-09T18:00:00Z', size: 7, name: copy }] }));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    const names = await screen.findAllByTestId('version-copy-name');
    expect(names).toHaveLength(1);
    expect(names[0]).toHaveTextContent(t('versions.copyName', { name: copy }));
  });

  it('the in-place dialog for a kept other version says the file stays', async () => {
    const copy = 'notes/plan.sync-conflict-20261009-180000-ABCDEFG.md';
    setup(undefined, () => ({ ...fileView, files: [{ id: 'local:k~1', source: 'local', mtime: '2026-10-09T18:00:00Z', size: 7, name: copy }] }));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click(screen.getByLabelText(t('versions.target.inPlace')));
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    expect(await screen.findByRole('dialog')).toHaveTextContent(t('versions.inPlaceCopyText', { name: copy }));
    expect(screen.queryByText(t('versions.inPlaceText'))).toBeNull();
    expect(screen.getByRole('dialog')).toHaveTextContent(t('versions.inPlaceCopyFrom', { path: 'notes/plan.md', date: formatDate('2026-10-09T18:00:00Z') }));
  });

  it('offers paths from the history, including deleted files', async () => {
    setup();
    const { container } = render(Versions, { props: { id: 'p1' } });
    await waitFor(() => expect(container.querySelector('datalist option[value="old/gone.txt"]')).not.toBeNull());
  });

  it('lists versions of a file; the current one cannot be restored; notes are shown', async () => {
    const fake = setup();
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    expect(fake.calls.find((c) => c.path === '/v1/versions')?.body).toEqual({ pool: 'p1', path: 'notes/plan.md' });
    expect(await screen.findAllByRole('button', { name: t('versions.restore') })).toHaveLength(2);
    expect(screen.getByText('hub not reachable: timeout')).toBeTruthy();
    expectReadableBanners();
    expect(screen.getByText(t('versions.source.backup'))).toBeTruthy();
    expect(screen.getByText(t('versions.archives', { count: 3 }))).toBeTruthy();
  });

  it('restores into the restore folder by default', async () => {
    const fake = setup();
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/restore')?.body).toEqual({
      pool: 'p1', paths: ['notes/plan.md'], version: 'local:notes/plan~20261009-180000.md' }));
    expect(await screen.findByText('/home/u/blackup-restore/projects-x')).toBeTruthy();
  });

  it('says how many more were skipped than are named', async () => {
    setup(() => ({ ...summary, skipped: ['a: x', 'b: y'], skipped_total: 1002 }));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    expect(await screen.findByText('b: y')).toBeTruthy();
    expect(screen.getByText(t('versions.skippedMore', { count: 1000 }))).toBeTruthy();
  });

  it('says what came of it in the row of the version, as the list may be long', async () => {
    let fail = true;
    setup(() => { if (fail) throw { kind: 'internal', message: 'disk full' }; return summary; });
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    const backup = (await screen.findByText('backup')).closest('li')!;
    await fireEvent.click(within(backup).getByRole('button', { name: t('versions.restore') }));
    await settle();
    expect(within(backup).getByRole('alert')).toHaveTextContent('disk full');
    fail = false;
    await fireEvent.click(within(backup).getByRole('button', { name: t('versions.restore') }));
    await settle();
    expect(within(backup).getByRole('status')).toHaveTextContent('/home/u/blackup-restore/projects-x');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('restores into a chosen folder', async () => {
    const fake = setup();
    (fake.pickFolder as any).mockResolvedValue('/home/u/elsewhere');
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click(screen.getByLabelText(t('versions.target.folder')));
    await fireEvent.click(screen.getByRole('button', { name: t('versions.chooseFolder') }));
    expect(await screen.findByText('/home/u/elsewhere')).toBeTruthy();
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    await waitFor(() => expect((fake.calls.find((c) => c.path === '/v1/restore')?.body as any).to).toBe('/home/u/elsewhere'));
  });

  it('does not restore to a chosen folder before one is picked', async () => {
    const fake = setup();
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click(screen.getByLabelText(t('versions.target.folder')));
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    expect(fake.calls.some((c) => c.path === '/v1/restore')).toBe(false);
    expect((await screen.findAllByText(t('versions.noFolder'))).length).toBeGreaterThan(0);
  });

  it('cancelling the in-place confirmation sends no restore', async () => {
    const fake = setup();
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click(screen.getByLabelText(t('versions.target.inPlace')));
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    await fireEvent.click(screen.getByTestId('confirm-cancel'));
    await settle();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(fake.calls.some((c) => c.path === '/v1/restore')).toBe(false);
  });

  it('a missing folder clears the result of the previous restore', async () => {
    setup();
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    await screen.findByText(t('versions.done'), { exact: false });
    await fireEvent.click(screen.getByLabelText(t('versions.target.folder')));
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    expect((await screen.findAllByText(t('versions.noFolder'))).length).toBeGreaterThan(0);
    expect(screen.queryByText(t('versions.done'), { exact: false })).toBeNull();
  });

  it('pluralises the restored file and folder counts', async () => {
    setup(() => ({ ...summary, files: 1, dirs: 1, bytes: 0 }));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    expect(await screen.findByText('1 file, 1 folder, 0 B')).toBeTruthy();
  });

  it('asks before restoring in place', async () => {
    const fake = setup();
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click(screen.getByLabelText(t('versions.target.inPlace')));
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    expect(fake.calls.some((c) => c.path === '/v1/restore')).toBe(false);
    await fireEvent.click(screen.getByRole('button', { name: t('versions.inPlaceConfirm') }));
    await waitFor(() => expect((fake.calls.find((c) => c.path === '/v1/restore')?.body as any).in_place).toBe(true));
  });

  it('sends a restore only once on a double click', async () => {
    let resolve!: (v: unknown) => void;
    const fake = setup(() => new Promise((r) => (resolve = r)));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    const btn = (await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!;
    await fireEvent.click(btn);
    await fireEvent.click(btn);
    resolve(summary);
    await waitFor(() => expect(fake.calls.filter((c) => c.path === '/v1/restore')).toHaveLength(1));
  });

  it('disables every restore button while one restore runs', async () => {
    let resolve!: (v: unknown) => void;
    setup(() => new Promise((r) => (resolve = r)));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    const btns = await screen.findAllByRole('button', { name: t('versions.restore') });
    await fireEvent.click(btns[0]!);
    for (const b of btns) expect((b as HTMLButtonElement).disabled).toBe(true);
    resolve(summary);
    await screen.findByText('/home/u/blackup-restore/projects-x');
  });

  it('sends "Show versions" only once on a double click', async () => {
    let resolve!: (v: unknown) => void;
    const fake = setup(undefined, () => new Promise((r) => (resolve = r)));
    render(Versions, { props: { id: 'p1' } });
    await fireEvent.input(await screen.findByLabelText(t('versions.path')), { target: { value: 'a.txt' } });
    const btn = screen.getByRole('button', { name: t('versions.show') });
    await fireEvent.click(btn);
    await fireEvent.click(btn);
    resolve(fileView);
    await settle();
    expect(fake.calls.filter((c) => c.path === '/v1/versions')).toHaveLength(1);
  });

  it('lists points in time for a folder', async () => {
    setIpc(makeFakeIpc({
      'GET /v1/pools/p1/history': () => [],
      'POST /v1/versions': () => ({ pool: 'projects', pool_id: 'p1', path: '', kind: 'dir', files: [], notes: [],
        points: [{ id: 'backup:projects-2026-10-08', source: 'backup', time: '2026-10-08T12:00:00Z', files: 3937, bytes: 1_000_000 }] }),
    }));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('');
    expect(await screen.findByText(t('versions.files', { count: 3937 }))).toBeTruthy();
  });

  it('shows a usage error, e.g. no hub set up', async () => {
    setup(undefined, () => { throw { kind: 'usage', message: 'no hub is set up on this device' }; });
    render(Versions, { props: { id: 'p1' } });
    await showVersions('a.txt');
    expect(await screen.findByText('no hub is set up on this device')).toBeTruthy();
  });

  it('drops the old list and keeps the typed path when a reload fails', async () => {
    let fail = false;
    setup(undefined, () => { if (fail) throw { kind: 'internal', message: 'boom' }; return fileView; });
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await screen.findAllByRole('button', { name: t('versions.restore') });
    fail = true;
    await fireEvent.click(screen.getByRole('button', { name: t('versions.show') }));
    expect(await screen.findByText('boom')).toBeTruthy();
    expect(screen.queryAllByRole('button', { name: t('versions.restore') })).toHaveLength(0);
    expect((screen.getByLabelText(t('versions.path')) as HTMLInputElement).value).toBe('notes/plan.md');
  });

  it('keeps the chosen target when versions are listed again', async () => {
    setup();
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click(screen.getByLabelText(t('versions.target.inPlace')));
    await fireEvent.click(screen.getByRole('button', { name: t('versions.show') }));
    await screen.findAllByRole('button', { name: t('versions.restore') });
    expect((screen.getByLabelText(t('versions.target.inPlace')) as HTMLInputElement).checked).toBe(true);
  });

  it('shows a restore error and lets the user try again', async () => {
    let n = 0;
    const fake = setup(() => { if (n++ === 0) throw { kind: 'internal', message: 'disk full' }; return summary; });
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    expect(await screen.findByText('disk full')).toBeTruthy();
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    await waitFor(() => expect(fake.calls.filter((c) => c.path === '/v1/restore')).toHaveLength(2));
    expect(await screen.findByText('/home/u/blackup-restore/projects-x')).toBeTruthy();
    expect(screen.queryByText('disk full')).toBeNull();
  });
});

describe('Versions: what is restored', () => {
  const BACKUP = 'backup:projects-2026-10-08';
  const other = { ...fileView, notes: [], files: [
    { id: 'current', source: 'current', mtime: '2026-10-10T10:00:00Z', size: 5 },
    { id: BACKUP, source: 'backup', mtime: '2026-10-07T12:00:00Z', size: 5, archives: 1 },
  ] };
  const byPath = (b: unknown) => {
    const { path } = b as { path: string };
    return path === 'notes/plan.md' ? fileView : { ...other, path };
  };
  const restoreButtons = () => screen.findAllByRole('button', { name: t('versions.restore') });
  const outcome = () => screen.getByTestId('restore-outcome');

  // the same archive holds both files, so the version's ID is the same
  async function restoreAThenListB() {
    let end!: { yes: (v: unknown) => void; no: (e: unknown) => void };
    setup(() => new Promise((yes, no) => { end = { yes, no }; }), byPath);
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click((await restoreButtons())[1]!);
    expect(outcome().closest('li')).not.toBeNull();
    await showVersions('b.txt');
    await settle();
    expect(screen.getByRole('heading', { name: 'Versions of b.txt' })).toBeInTheDocument();
    return end;
  }
  function expectAboveTheList() {
    expect(screen.getAllByTestId('restore-outcome')).toHaveLength(1);
    expect(outcome().closest('li')).toBeNull();
    expect(outcome()).toHaveTextContent('notes/plan.md');
    expect(outcome().compareDocumentPosition(screen.getByRole('list')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  }

  it('a restore that fails after another file was listed says so, with its path', async () => {
    const end = await restoreAThenListB();
    expectAboveTheList();
    expect(outcome()).toHaveTextContent(t('versions.restoring'));
    end.no({ kind: 'internal', message: 'disk full' });
    await settle();
    expectAboveTheList();
    expect(outcome()).toHaveTextContent('disk full');
  });

  it('a restore that ends after another file was listed says where the file is', async () => {
    const end = await restoreAThenListB();
    end.yes(summary);
    await settle();
    expectAboveTheList();
    expect(outcome()).toHaveTextContent('/home/u/blackup-restore/projects-x');
  });

  it('the outcome stays also when the other list cannot be had', async () => {
    let fail = false;
    let end!: (e: unknown) => void;
    setup(() => new Promise((_, no) => { end = no; }), (b) => { if (fail) throw { kind: 'internal', message: 'boom' }; return byPath(b); });
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click((await restoreButtons())[0]!);
    fail = true;
    await showVersions('b.txt');
    end({ kind: 'internal', message: 'disk full' });
    await settle();
    expect(screen.getByText('boom')).toBeInTheDocument();
    expect(outcome()).toHaveTextContent('notes/plan.md');
    expect(outcome()).toHaveTextContent('disk full');
  });

  it('a new list takes back the outcome of a restore that has ended', async () => {
    setup(undefined, byPath);
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click((await restoreButtons())[0]!);
    await screen.findByText(summary.target);
    await showVersions('b.txt');
    await settle();
    expect(screen.queryByTestId('restore-outcome')).toBeNull();
  });

  it('the list says whose versions it shows, whatever the field holds now', async () => {
    setup(undefined, byPath);
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await restoreButtons();
    await fireEvent.input(screen.getByLabelText(t('versions.path')), { target: { value: 'b.txt' } });
    expect(screen.getByRole('heading', { name: 'Versions of notes/plan.md' })).toBeInTheDocument();
  });

  it('the in-place dialog names the listed file and the date of the version', async () => {
    const fake = setup(undefined, byPath);
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click(screen.getByLabelText(t('versions.target.inPlace')));
    await fireEvent.input(screen.getByLabelText(t('versions.path')), { target: { value: 'b.txt' } });
    await fireEvent.click((await restoreButtons())[0]!);
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent(`notes/plan.md goes back to the version from ${formatDate('2026-10-09T18:00:00Z')}.`);
    expect(dialog).toHaveTextContent(t('versions.inPlaceText'));
    expect(dialog).not.toHaveTextContent('b.txt');
    // a list that comes in under the dialog changes neither what it says nor what it does
    await fireEvent.click(screen.getByRole('button', { name: t('versions.show') }));
    await settle();
    expect(screen.getByRole('heading', { name: 'Versions of b.txt' })).toBeInTheDocument();
    expect(dialog).toHaveTextContent('notes/plan.md goes back');
    await fireEvent.click(screen.getByTestId('confirm-ok'));
    await settle();
    expect(fake.calls.find((c) => c.path === '/v1/restore')?.body).toMatchObject(
      { paths: ['notes/plan.md'], version: 'local:notes/plan~20261009-180000.md', in_place: true });
  });

  it.each([
    ['', 'Versions of the whole pool projects', 'All files of the pool projects go back'],
    ['notes', 'Versions of notes', 'The files in notes go back'],
  ])('names the folder "%s" or the whole pool', async (path, heading, text) => {
    setup(undefined, () => ({ pool: 'projects', pool_id: 'p1', path, kind: 'dir', files: [], notes: [],
      points: [{ id: BACKUP, source: 'backup', time: '2026-10-08T12:00:00Z', files: 3937, bytes: 1_000_000 }] }));
    render(Versions, { props: { id: 'p1' } });
    await showVersions(path);
    expect(await screen.findByRole('heading', { name: heading })).toBeInTheDocument();
    // a right-to-left name must not reorder the sentence
    expect(screen.getByRole('heading', { name: heading }).querySelector('bdi')).toHaveTextContent(path || 'projects');
    await fireEvent.click(screen.getByLabelText(t('versions.target.inPlace')));
    await fireEvent.click((await restoreButtons())[0]!);
    expect(screen.getByRole('dialog').querySelector('bdi')).toHaveTextContent(path || 'projects');
    expect(screen.getByRole('dialog')).toHaveTextContent(`${text} to their state of ${formatDate('2026-10-08T12:00:00Z')}. Files that did not exist then stay.`);
  });
});
