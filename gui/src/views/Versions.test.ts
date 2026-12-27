import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import Versions from './Versions.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { t } from '../lib/i18n/index.svelte';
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

  // C1: a conflict copy kept by a resolve is listed under its current file with its own name
  it('names the conflict copy a kept version comes back as', async () => {
    const copy = 'notes/plan.sync-conflict-20261009-180000-ABCDEFG.md';
    setup(undefined, () => ({ ...fileView, files: [...fileView.files,
      { id: 'local:notes/plan.sync-conflict-20261009-180000-ABCDEFG~20261009-190000.md', source: 'local', mtime: '2026-10-09T18:00:00Z', size: 7, name: copy }] }));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    const names = await screen.findAllByTestId('version-copy-name');
    expect(names).toHaveLength(1);
    expect(names[0]).toHaveTextContent(t('versions.copyName', { name: copy }));
  });

  it('the in-place dialog for a kept conflict copy says the current file stays', async () => {
    const copy = 'notes/plan.sync-conflict-20261009-180000-ABCDEFG.md';
    setup(undefined, () => ({ ...fileView, files: [{ id: 'local:k~1', source: 'local', mtime: '2026-10-09T18:00:00Z', size: 7, name: copy }] }));
    render(Versions, { props: { id: 'p1' } });
    await showVersions('notes/plan.md');
    await fireEvent.click(screen.getByLabelText(t('versions.target.inPlace')));
    await fireEvent.click((await screen.findAllByRole('button', { name: t('versions.restore') }))[0]!);
    expect(await screen.findByText(t('versions.inPlaceCopyText', { name: copy }))).toBeTruthy();
    expect(screen.queryByText(t('versions.inPlaceText'))).toBeNull();
  });

  // G8: the heading names the pool, not its ID
  it('names the pool in the heading', async () => {
    const fake = setup();
    fake.on('GET', '/v1/pools/p1', { id: 'p1', name: 'projects', member_list: [] });
    render(Versions, { props: { id: 'p1' } });
    expect(await screen.findByRole('heading', { level: 1, name: t('versions.title', { pool: 'projects' }) })).toBeTruthy();
  });

  it('shows a plain heading while the name loads, never the ID', async () => {
    const fake = setup();
    let answer!: (v: unknown) => void;
    fake.on('GET', '/v1/pools/p1', () => new Promise((r) => (answer = r)));
    render(Versions, { props: { id: 'p1' } });
    await settle();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(t('pooldetail.versions'));
    answer({ id: 'p1', name: 'projects', member_list: [] });
    await settle();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(t('versions.title', { pool: 'projects' }));
  });

  it('falls back to the pool ID in the heading when the lookup fails', async () => {
    setup(); // no pool route: the lookup fails
    render(Versions, { props: { id: 'p1' } });
    await settle();
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(t('versions.title', { pool: 'p1' }));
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
