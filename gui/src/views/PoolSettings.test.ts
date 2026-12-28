import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import PoolSettings from './PoolSettings.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';

const detail = {
  id: 'p1', name: 'projects', path: '/home/u/projects', status: 'member', open: true,
  members: 2, online: 1, state: 'idle', completion: 100, members_synced: 1, other_members: 1,
  member_list: [
    { device: 'SELF-ID', name: 'desktop', self: true, online: true, last_seen: null, completion: null, need_files: 0, need_bytes: 0, addresses: [], last_synced: null },
    { device: 'LAPTOP-ID', name: 'laptop', self: false, online: true, last_seen: null, completion: 100, need_files: 0, need_bytes: 0, addresses: [], last_synced: null },
  ],
  ignores: ['node_modules'], conflicts: 0, conflict_files: 0, keep_versions_s: 604800,
};

function setup(extra: Record<string, (b: unknown, p: string) => unknown> = {}) {
  const fake = makeFakeIpc({
    'GET /v1/pools/p1': () => detail,
    'GET /v1/pools/p1/ignores': () => ({ patterns: ['node_modules', '*.tmp'] }),
    ...extra,
  });
  setIpc(fake);
  return fake;
}

describe('PoolSettings', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    connection.state = 'up';
    connection.apiLevel = 2;
  });

  // Final review I2 (spec §6): visible, but without actions while the daemon is down or too old.
  it('disables every action while the daemon is down or too old', async () => {
    setup();
    render(PoolSettings, { props: { id: 'p1' } });
    await screen.findByLabelText(t('ignores.label'));
    const names = [t('ignores.save'), t('poolsettings.saveKeep'), t('poolsettings.close'), t('poolsettings.removeMember'), t('poolsettings.leave')];
    const disabled = () => names.map((n) => (screen.getByRole('button', { name: n }) as HTMLButtonElement).disabled);
    expect(disabled()).toEqual(names.map(() => false));
    connection.state = 'down';
    await settle();
    expect(disabled()).toEqual(names.map(() => true));
    connection.state = 'up';
    connection.apiLevel = 1;
    await settle();
    expect(disabled()).toEqual(names.map(() => true));
  });

  it('shows the ignore patterns one per line', async () => {
    setup();
    render(PoolSettings, { props: { id: 'p1' } });
    const area = (await screen.findByLabelText(t('ignores.label'))) as HTMLTextAreaElement;
    expect(area.value).toBe('node_modules\n*.tmp');
  });

  it('saves the ignore list trimmed, without empty lines, via PUT', async () => {
    const fake = setup({ 'PUT /v1/pools/p1/ignores': (b) => b });
    render(PoolSettings, { props: { id: 'p1' } });
    const area = await screen.findByLabelText(t('ignores.label'));
    await fireEvent.input(area, { target: { value: ' build \n\n*.log\n' } });
    await fireEvent.click(screen.getByRole('button', { name: t('ignores.save') }));
    await waitFor(() => expect(fake.calls.some((c) => c.method === 'PUT')).toBe(true));
    const put = fake.calls.find((c) => c.method === 'PUT')!;
    expect(put.path).toBe('/v1/pools/p1/ignores');
    expect(put.body).toEqual({ patterns: ['build', '*.log'] });
    expect(await screen.findByText(t('ignores.saved'))).toBeTruthy();
  });

  it('shows a usage error from the daemon at the ignore field', async () => {
    setup({ 'PUT /v1/pools/p1/ignores': () => { throw { kind: 'usage', message: 'invalid pattern "["' }; } });
    render(PoolSettings, { props: { id: 'p1' } });
    await screen.findByLabelText(t('ignores.label'));
    await fireEvent.click(screen.getByRole('button', { name: t('ignores.save') }));
    expect(await screen.findByText('invalid pattern "["')).toBeTruthy();
  });

  it('changes keep-versions in days', async () => {
    const fake = setup({ 'POST /v1/pools/p1/settings': () => ({ keep_versions_s: 1209600 }) });
    render(PoolSettings, { props: { id: 'p1' } });
    const days = (await screen.findByLabelText(t('poolsettings.keepVersionsDays'))) as HTMLInputElement;
    expect(days.value).toBe('7');
    await fireEvent.input(days, { target: { value: '14' } });
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.saveKeep') }));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/pools/p1/settings')?.body).toEqual({ keep_versions_s: 1209600 }));
  });

  it('closes an open pool', async () => {
    const fake = setup({ 'POST /v1/pools/p1/close': () => ({}) });
    render(PoolSettings, { props: { id: 'p1' } });
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.close') }));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/pools/p1/close')).toBe(true));
  });

  it('opens a closed pool', async () => {
    const fake = setup({ 'GET /v1/pools/p1': () => ({ ...detail, open: false }), 'POST /v1/pools/p1/open': () => ({}) });
    render(PoolSettings, { props: { id: 'p1' } });
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.open') }));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/pools/p1/open')).toBe(true));
  });

  it('asks before leaving and shows the note of the result', async () => {
    const fake = setup({ 'POST /v1/pools/p1/leave': () => ({ note: 'left without telling the others' }) });
    render(PoolSettings, { props: { id: 'p1' } });
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.leave') }));
    expect(fake.calls.some((c) => c.path.endsWith('/leave'))).toBe(false); // nothing sent before confirming
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.leaveConfirm') }));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/pools/p1/leave')).toBe(true));
    expect(await screen.findByText('left without telling the others')).toBeTruthy();
  });

  it('lists only other members for removal and asks before removing', async () => {
    const fake = setup({ 'POST /v1/pools/p1/remove': () => ({}) });
    render(PoolSettings, { props: { id: 'p1' } });
    expect(await screen.findByText('laptop')).toBeTruthy();
    expect(screen.queryAllByRole('button', { name: t('poolsettings.removeMember') })).toHaveLength(1);
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.removeMember') }));
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.removeConfirm') }));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/pools/p1/remove')?.body).toEqual({ device: 'LAPTOP-ID' }));
  });

  it('sends leave only once on a double click', async () => {
    let resolve!: (v: unknown) => void;
    const fake = setup({ 'POST /v1/pools/p1/leave': () => new Promise((r) => (resolve = r)) });
    render(PoolSettings, { props: { id: 'p1' } });
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.leave') }));
    const ok = screen.getByRole('button', { name: t('poolsettings.leaveConfirm') });
    await fireEvent.click(ok);
    await fireEvent.click(ok);
    resolve({});
    await waitFor(() => expect(fake.calls.filter((c) => c.path.endsWith('/leave'))).toHaveLength(1));
  });

  it('shows the not_found error when the pool is gone', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/pools/p1': () => { throw { kind: 'not_found', message: 'no pool "p1"' }; } }));
    render(PoolSettings, { props: { id: 'p1' } });
    expect(await screen.findByText('no pool "p1"')).toBeTruthy();
  });

  it('rejects an empty keep-versions field without sending', async () => {
    const fake = setup({ 'POST /v1/pools/p1/settings': () => ({ keep_versions_s: 0 }) });
    render(PoolSettings, { props: { id: 'p1' } });
    const days = await screen.findByLabelText(t('poolsettings.keepVersionsDays'));
    await fireEvent.input(days, { target: { value: '  ' } });
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.saveKeep') }));
    expect(await screen.findByText(t('form.wholeNumber'))).toBeTruthy();
    expect(fake.calls.some((c) => c.path.endsWith('/settings'))).toBe(false);
  });

  it('does not send keep-versions when the field was not edited', async () => {
    const fake = setup({ 'GET /v1/pools/p1': () => ({ ...detail, keep_versions_s: 129600 }) });
    render(PoolSettings, { props: { id: 'p1' } });
    await screen.findByLabelText(t('poolsettings.keepVersionsDays'));
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.saveKeep') }));
    expect(fake.calls.some((c) => c.path.endsWith('/settings'))).toBe(false);
  });

  it('keeps unsaved edits when open/close reloads the pool', async () => {
    setup({ 'POST /v1/pools/p1/close': () => ({}) });
    render(PoolSettings, { props: { id: 'p1' } });
    const area = (await screen.findByLabelText(t('ignores.label'))) as HTMLTextAreaElement;
    const days = screen.getByLabelText(t('poolsettings.keepVersionsDays')) as HTMLInputElement;
    await fireEvent.input(area, { target: { value: 'draft' } });
    await fireEvent.input(days, { target: { value: '3' } });
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.close') }));
    await settle();
    expect(area.value).toBe('draft');
    expect(days.value).toBe('3');
  });
});
