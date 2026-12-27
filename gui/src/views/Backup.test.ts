import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { HUB_REFRESH_MS } from '../lib/stores/hub.svelte';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import Backup from './Backup.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from '../lib/stores/topics.svelte';

const limits = { min_keep_within_s: 86400, min_keep_daily: 7, min_keep_weekly: 4, min_keep_monthly: 0,
  min_shrink_guard_pct: 50, max_quiet_s: 3600, max_max_interval_s: 86400 };
const settings = { quiet_s: 60, max_interval_s: 21600, keep_within_s: 172800, keep_daily: 14, keep_weekly: 4, keep_monthly: 12, shrink_guard_pct: 50 };
const hubView = (allowed: boolean, eff = settings) => ({
  remote_settings: { allowed, limits },
  pools: [{ pool_id: 'p1', pool: 'projects', enabled: true,
    status: { pool: 'projects', pool_id: 'p1', state: 'idle', enabled: true, last_success: '2026-10-10T09:00:00Z', on_change: true,
      archives: 12, last_files: 3937, dedup_bytes: 1, partial_sync: false, shrink_hold: false },
    settings: { pool: 'projects', effective: eff, overrides: { keep_daily: 14 } } }],
});
const remote = { configured: true, target: 'docker', key_file: '/k', device: 'SELF' };
const localRow = { pool: 'projects', pool_id: 'p1', state: 'idle', enabled: true, archives: 1, last_files: 1, dedup_bytes: 1, on_change: true, partial_sync: false, shrink_hold: false };

function setup(routes: Record<string, (b: unknown) => unknown>) {
  const fake = makeFakeIpc({
    'GET /v1/backup/status': () => [],
    'GET /v1/remote': () => remote,
    ...routes,
  });
  setIpc(fake);
  return fake;
}

// the hub data refreshes on a timer: tests fake it to trigger a reload
const reloadHub = async () => { vi.advanceTimersByTime(HUB_REFRESH_MS); await settle(); };
afterEach(() => vi.useRealTimers());

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
  _resetTopicsForTests();
  connection.state = 'up';
  connection.apiLevel = 2;
});

describe('Backup view', () => {
  // Final review I2 (spec §6)
  it('disables saving the hub settings while the daemon is down or too old', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    render(Backup);
    const save = (await screen.findByRole('button', { name: t('backup.save') })) as HTMLButtonElement;
    expect(save.disabled).toBe(false);
    connection.state = 'down';
    await settle();
    expect(save.disabled).toBe(true);
    connection.state = 'up';
    connection.apiLevel = 1;
    await settle();
    expect(save.disabled).toBe(true);
  });

  it('says when no hub is set up', async () => {
    setup({ 'GET /v1/remote': () => ({ configured: false, key_file: '/k', device: 'SELF' }) });
    render(Backup);
    expect(await screen.findByText(t('backup.noHub'), { exact: false })).toBeTruthy();
  });

  it('shows a failed remote lookup as an error, not as "no hub"', async () => {
    setup({ 'GET /v1/remote': () => { throw { kind: 'internal', message: 'remote.json is broken' }; } });
    render(Backup);
    expect(await screen.findByText('remote.json is broken')).toBeTruthy();
    expect(screen.queryByText(t('backup.noHub'), { exact: false })).toBeNull();
  });

  it('shows hub settings read-only with deny', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(false) });
    render(Backup);
    expect(await screen.findByText(t('backup.onlyOnHub'))).toBeTruthy();
    const daily = screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement;
    expect(daily.value).toBe('14');
    expect(daily.readOnly).toBe(true);
    expect(screen.queryByRole('button', { name: t('backup.save') })).toBeNull();
  });

  it('says the hub is too old', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => { throw { kind: 'conflict', message: 'operation "backup-info" is not allowed', code: 'hub_unsupported' }; } });
    render(Backup);
    expect(await screen.findByText(t('backup.hubTooOld'))).toBeTruthy();
  });

  it('shows an unreachable hub as an error without breaking the local part', async () => {
    setup({
      'GET /v1/backup/status': () => [localRow],
      'GET /v1/backup/hub-settings': () => { throw { kind: 'internal', message: 'hub not reachable' }; },
    });
    render(Backup);
    expect(await screen.findByText('hub not reachable')).toBeTruthy();
    expect(screen.getByText(t('backup.localTitle'))).toBeTruthy();
  });

  it('hides the local part without local backups', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(false) });
    render(Backup);
    await screen.findByText(t('backup.onlyOnHub'));
    expect(screen.queryByText(t('backup.localTitle'))).toBeNull();
  });

  it('reloads the local list on the backup topic and shows no stale list under an error', async () => {
    let fail = false;
    setup({
      'GET /v1/backup/status': () => { if (fail) throw { kind: 'internal', message: 'status broke' }; return [localRow]; },
      'GET /v1/backup/hub-settings': () => hubView(false),
    });
    render(Backup);
    expect(await screen.findByText('blackup backup set')).toBeTruthy();
    fail = true;
    await reloadTopics(['backup']);
    expect(await screen.findByText('status broke')).toBeTruthy();
    expect(screen.queryByText('blackup backup set')).toBeNull();
  });

  it('sends only changed fields with allow', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true), 'POST /v1/backup/hub-settings': () => hubView(true) });
    render(Backup);
    const daily = await screen.findByLabelText(t('backup.field.keep_daily'));
    await fireEvent.input(daily, { target: { value: '10' } });
    await fireEvent.input(screen.getByLabelText(t('backup.field.quiet_s')), { target: { value: '5m' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    await waitFor(() => expect(fake.calls.find((c) => c.method === 'POST')?.body).toEqual({ pool_id: 'p1', patch: { keep_daily: 10, quiet_s: 300 } }));
  });

  it('shows the limits next to the fields', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    render(Backup);
    await screen.findByLabelText(t('backup.field.keep_daily'));
    expect(screen.getByText(t('backup.minHint', { min: '7' }))).toBeTruthy();
    expect(screen.getByText(`${t('backup.minHint', { min: '1m' })}, ${t('backup.maxHint', { max: '1h' })}`)).toBeTruthy();
  });

  // Task 103: the hub's fixed floors for members (quiet >= 1m, max interval >= 1h)
  it('refuses a quiet time or max interval below the hub floors before sending', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.quiet_s')), { target: { value: '30s' } });
    await fireEvent.input(screen.getByLabelText(t('backup.field.max_interval_s')), { target: { value: '30m' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.belowMin', { min: '1m' }))).toBeTruthy();
    expect(screen.getByText(t('backup.belowMin', { min: '1h' }))).toBeTruthy();
    expect(fake.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('refuses a value below the limit before sending', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '3' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.belowMin', { min: '7' }))).toBeTruthy();
    expect(fake.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('refuses a quiet time above the limit before sending', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.quiet_s')), { target: { value: '2h' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.aboveMax', { max: '1h' }))).toBeTruthy();
  });

  it('never turns an empty number into 0', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_monthly')), { target: { value: '' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('form.wholeNumber'))).toBeTruthy();
    expect(fake.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('does not block a change because an untouched value is outside the limits', async () => {
    const fake = setup({
      'GET /v1/backup/hub-settings': () => hubView(true, { ...settings, keep_daily: 3 }),
      'POST /v1/backup/hub-settings': () => hubView(true),
    });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_weekly')), { target: { value: '6' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    await waitFor(() => expect(fake.calls.find((c) => c.method === 'POST')?.body).toEqual({ pool_id: 'p1', patch: { keep_weekly: 6 } }));
  });

  it('says so when nothing changed and sends nothing', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    render(Backup);
    await screen.findByLabelText(t('backup.field.keep_daily'));
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.nothingChanged'))).toBeTruthy();
    expect(fake.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('turns read-only when the hub denies meanwhile', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true),
      'POST /v1/backup/hub-settings': () => { throw { kind: 'usage', message: 'denied', code: 'remote_settings_denied' }; } });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.onlyOnHub'))).toBeTruthy();
    expect((screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement).readOnly).toBe(true);
  });

  it('shows the daemon message of another usage error above the button', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true),
      'POST /v1/backup/hub-settings': () => { throw { kind: 'usage', message: 'keep_daily below the hub limit' }; } });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText('keep_daily below the hub limit')).toBeTruthy();
  });

  it('saves only once on a double click', async () => {
    let resolve!: (v: unknown) => void;
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true), 'POST /v1/backup/hub-settings': () => new Promise((r) => (resolve = r)) });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    const save = screen.getByRole('button', { name: t('backup.save') });
    await fireEvent.click(save);
    await fireEvent.click(save);
    resolve(hubView(true));
    await waitFor(() => expect(fake.calls.filter((c) => c.method === 'POST')).toHaveLength(1));
    await settle();
  });

  it('keeps a newer hub value and sends only the edited field', async () => {
    let eff = settings;
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true, eff), 'POST /v1/backup/hub-settings': () => hubView(true, eff) });
    render(Backup);
    await screen.findByLabelText(t('backup.field.keep_daily'));
    // the hub value of keep_weekly changes behind our back, then the data reloads
    eff = { ...settings, keep_weekly: 9 };
    await reloadHub();
    await waitFor(() => expect((screen.getByLabelText(t('backup.field.keep_weekly')) as HTMLInputElement).value).toBe('9'));
    await fireEvent.input(screen.getByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    await waitFor(() => expect(fake.calls.find((c) => c.method === 'POST')?.body).toEqual({ pool_id: 'p1', patch: { keep_daily: 10 } }));
  });

  it('shows the hub values, not unsaved input, when read-only after a deny', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true),
      'POST /v1/backup/hub-settings': () => { throw { kind: 'usage', message: 'denied', code: 'remote_settings_denied' }; } });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    await screen.findByText(t('backup.onlyOnHub'));
    expect((screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement).value).toBe('14');
  });

  it('keeps the forms and typed input on a failed hub reload, with saving off', async () => {
    let fail = false;
    setup({ 'GET /v1/backup/hub-settings': () => { if (fail) throw { kind: 'internal', message: 'hub not reachable' }; return hubView(true); } });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    fail = true;
    await reloadHub();
    expect(await screen.findByText('hub not reachable')).toBeTruthy();
    expect((screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement).value).toBe('10');
    expect((screen.getByRole('button', { name: t('backup.save') }) as HTMLButtonElement).disabled).toBe(true);
    fail = false;
    await reloadHub();
    await waitFor(() => expect(screen.queryByText('hub not reachable')).toBeNull());
    expect((screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement).value).toBe('10');
    expect((screen.getByRole('button', { name: t('backup.save') }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('a reload that started before a save and ends after it does not overwrite the saved state', async () => {
    let eff = settings;
    let slow: ((v: unknown) => void) | null = null;
    let gets = 0;
    setup({
      'GET /v1/backup/hub-settings': () => {
        gets++;
        if (gets === 2) return new Promise((r) => (slow = r)); // the reload started before the save
        return hubView(true, eff);
      },
      'POST /v1/backup/hub-settings': () => { eff = { ...settings, keep_daily: 10 }; return hubView(true, eff); },
    });
    render(Backup);
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    void reloadHub(); // GET 2, pending
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    await waitFor(() => expect(gets).toBeGreaterThanOrEqual(3));
    slow!(hubView(true, settings)); // the old answer arrives last
    await new Promise((r) => setTimeout(r, 20));
    expect((screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement).value).toBe('10');
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.nothingChanged'))).toBeTruthy();
  });
});
