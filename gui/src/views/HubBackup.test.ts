import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { HUB_REFRESH_MS } from '../lib/stores/hub.svelte';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import HubBackup from './HubBackup.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { formatDate, setLanguage, t } from '../lib/i18n/index.svelte';
import { _resetNeedsForTests, knowAlarms, knowHub, needs } from '../lib/needs.svelte';
import { connection, summary } from '../lib/stores/connection.svelte';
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
const remote = { configured: true, target: 'hub.example.org', key_file: '/k', device: 'SELF' };
const localRow = { pool: 'projects', pool_id: 'p1', state: 'idle', enabled: true, archives: 1, last_files: 1, dedup_bytes: 1, on_change: true, partial_sync: false, shrink_hold: false };

function setup(routes: Record<string, (b: unknown) => unknown>) {
  const fake = makeFakeIpc({
    'GET /v1/backup/status': () => [],
    'GET /v1/remote': () => remote,
    'GET /v1/remote/info': () => ({ version: 'v0.7.0', older: false }),
    'GET /v1/notify/status': () => ({ channels: [], alarms: [], stale: [], alarm_after_s: 1, disk_min_free_pct: 1, remind_s: 0 }),
    'GET /v1/pools': () => [{ id: 'p1', name: 'projects', status: 'member' }],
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
  _resetNeedsForTests();
  summary.value = null;
  setLanguage('en', '');
  connection.state = 'up';
  connection.apiLevel = 2;
});

/** The page with the settings of the hub's first pool open. */
async function renderOpen() {
  render(HubBackup);
  await fireEvent.click(await screen.findByRole('button', { name: /^Backup settings of/ }));
}

describe('Hub & backup: settings of the hub\'s backups', () => {
  // Final review I2 (spec §6)
  it('disables saving the hub settings while the daemon is down or too old', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    await renderOpen();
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

  it('shows hub settings read-only with deny', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(false) });
    await renderOpen();
    expect(await screen.findByText(t('backup.onlyOnHub'))).toBeTruthy();
    const daily = screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement;
    expect(daily.value).toBe('14');
    expect(daily.readOnly).toBe(true);
    expect(screen.queryByRole('button', { name: t('backup.save') })).toBeNull();
  });

  it('sends only changed fields with allow', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true), 'POST /v1/backup/hub-settings': () => hubView(true) });
    await renderOpen();
    const daily = await screen.findByLabelText(t('backup.field.keep_daily'));
    await fireEvent.input(daily, { target: { value: '10' } });
    await fireEvent.input(screen.getByLabelText(t('backup.field.quiet_s')), { target: { value: '5m' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    await waitFor(() => expect(fake.calls.find((c) => c.method === 'POST')?.body).toEqual({ pool_id: 'p1', patch: { keep_daily: 10, quiet_s: 300 } }));
  });

  it('shows the limits next to the fields', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    await renderOpen();
    await screen.findByLabelText(t('backup.field.keep_daily'));
    expect(screen.getByText(t('backup.minHint', { min: '7' }))).toBeTruthy();
    expect(screen.getByText(`${t('backup.minHint', { min: '1m' })}, ${t('backup.maxHint', { max: '1h' })}`)).toBeTruthy();
  });

  // Task 103: the hub's fixed floors for members (quiet >= 1m, max interval >= 1h)
  it('refuses a quiet time or max interval below the hub floors before sending', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    await renderOpen();
    await fireEvent.input(await screen.findByLabelText(t('backup.field.quiet_s')), { target: { value: '30s' } });
    await fireEvent.input(screen.getByLabelText(t('backup.field.max_interval_s')), { target: { value: '30m' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.belowMin', { min: '1m' }))).toBeTruthy();
    expect(screen.getByText(t('backup.belowMin', { min: '1h' }))).toBeTruthy();
    expect(fake.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('refuses a value below the limit before sending', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    await renderOpen();
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '3' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.belowMin', { min: '7' }))).toBeTruthy();
    expect(fake.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('refuses a quiet time above the limit before sending', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    await renderOpen();
    await fireEvent.input(await screen.findByLabelText(t('backup.field.quiet_s')), { target: { value: '2h' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.aboveMax', { max: '1h' }))).toBeTruthy();
  });

  it('never turns an empty number into 0', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    await renderOpen();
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
    await renderOpen();
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_weekly')), { target: { value: '6' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    await waitFor(() => expect(fake.calls.find((c) => c.method === 'POST')?.body).toEqual({ pool_id: 'p1', patch: { keep_weekly: 6 } }));
  });

  it('says so when nothing changed and sends nothing', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true) });
    await renderOpen();
    await screen.findByLabelText(t('backup.field.keep_daily'));
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.nothingChanged'))).toBeTruthy();
    expect(fake.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('turns read-only when the hub denies meanwhile', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true),
      'POST /v1/backup/hub-settings': () => { throw { kind: 'usage', message: 'denied', code: 'remote_settings_denied' }; } });
    await renderOpen();
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText(t('backup.onlyOnHub'))).toBeTruthy();
    expect((screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement).readOnly).toBe(true);
  });

  it('shows the daemon message of another usage error above the button', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(true),
      'POST /v1/backup/hub-settings': () => { throw { kind: 'usage', message: 'keep_daily below the hub limit' }; } });
    await renderOpen();
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    expect(await screen.findByText('keep_daily below the hub limit')).toBeTruthy();
  });

  it('saves only once on a double click', async () => {
    let resolve!: (v: unknown) => void;
    const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(true), 'POST /v1/backup/hub-settings': () => new Promise((r) => (resolve = r)) });
    await renderOpen();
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
    await renderOpen();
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
    await renderOpen();
    await fireEvent.input(await screen.findByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
    await fireEvent.click(screen.getByRole('button', { name: t('backup.save') }));
    await screen.findByText(t('backup.onlyOnHub'));
    expect((screen.getByLabelText(t('backup.field.keep_daily')) as HTMLInputElement).value).toBe('14');
  });

  it('keeps the forms and typed input on a failed hub reload, with saving off', async () => {
    let fail = false;
    setup({ 'GET /v1/backup/hub-settings': () => { if (fail) throw { kind: 'internal', message: 'hub not reachable' }; return hubView(true); } });
    await renderOpen();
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
    await renderOpen();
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

const status = hubView(false).pools[0]!.status;
const hubWith = (o: object, allowed = false) => () => ({ ...hubView(allowed), pools: [{ ...hubView(allowed).pools[0]!, status: { ...status, ...o } }] });
const noHub = () => ({ configured: false, key_file: '/k', device: 'SELF' });
const unreachable = () => { throw { kind: 'conflict', message: 'hub not reachable: ssh: connection timed out', code: 'hub_unreachable' }; };
const hubAlarm = (o: object = {}) => ({ id: 'h1', key: 'backup:p1:failing', severity: 'alarm', title: 'Backup of projects is failing', text: 'x', raised: '2026-10-10T08:00:00Z', pool_id: 'p1', on_hub: true, ...o });
const notify = (alarms: object[], hub_error?: string) => () => ({ channels: [], alarms, stale: [], alarm_after_s: 1, disk_min_free_pct: 1, remind_s: 0, hub_error });
const section = (name: string) => screen.findByRole('region', { name });
const row = async () => (await screen.findByTestId('hub-backup-p1'));
const dot = (el: HTMLElement) => el.querySelector('.dot')!.className;

describe('Hub & backup', () => {
  it('has the hub\'s backups, its own ones and the access, in this order', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(false), 'GET /v1/backup/status': () => [localRow] });
    render(HubBackup);
    expect(screen.getByRole('heading', { level: 1, name: 'Hub & backup' })).toBeInTheDocument();
    await row();
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['Backups of your pools', 'This device\'s own backups', 'Access to the hub']);
    expect(screen.queryByText(/back up now|view log/i)).toBeNull();
  });

  it('says per pool the state, the last backup and the sizes, and leads to earlier versions', async () => {
    setup({ 'GET /v1/backup/hub-settings': hubWith({ state: 'OK', dedup_bytes: 1536 }) });
    render(HubBackup);
    const r = await row();
    expect(r).toHaveTextContent('Backed up');
    expect(dot(r)).toContain('ok');
    expect(r).toHaveTextContent(`Last backup: ${formatDate('2026-10-10T09:00:00Z')} 12 archives 3,937 files 1.5 KiB stored`);
    expect(within(r).getByRole('link', { name: 'Earlier versions of projects' })).toHaveAttribute('href', '#/pool/p1/versions');
  });

  it('an alarm about a pool the hub says nothing of is in the language of the window', async () => {
    setup({ 'GET /v1/backup/hub-settings': unreachable, 'GET /v1/notify/status': notify([hubAlarm({ code: 'backup-failing', args: { pool: 'projects' } })]) });
    setLanguage('de', '');
    try {
      render(HubBackup);
      expect(await screen.findByText('Das Backup von projects schlägt fehl')).toBeInTheDocument();
    } finally {
      setLanguage('en', '');
    }
  });

  it('shows errors, doubts and warnings of a backup', async () => {
    setup({ 'GET /v1/backup/hub-settings': hubWith({ state: 'FAILING', last_error: 'borg: connection closed', suspicious: 'far fewer files', last_warning: 'a file changed' }) });
    render(HubBackup);
    const r = await row();
    for (const text of ['Error: borg: connection closed', 'Please check: far fewer files', 'Note: a file changed']) expect(r).toHaveTextContent(text);
  });

  it('with an alarm only error and doubt are coloured, not a harmless note', async () => {
    setup({
      'GET /v1/backup/hub-settings': hubWith({ state: 'FAILING', last_error: 'closed', suspicious: 'fewer files', last_warning: 'a file changed' }),
      'GET /v1/notify/status': notify([hubAlarm()]),
    });
    render(HubBackup);
    const r = await row();
    await waitFor(() => expect(within(r).getByText('Error: closed').closest('p')).toHaveClass('warn'));
    expect(within(r).getByText('Please check: fewer files').closest('p')).toHaveClass('warn');
    expect(within(r).getByText('Note: a file changed').closest('p')).not.toHaveClass('warn');
  });

  describe('the access key folds open only for a hub that refuses this device', () => {
    const withKey = () => ({ configured: true, target: 'hub.example.org', key_file: '/k', public_key: 'ssh-ed25519 AAAA test', device: 'SELF' });
    const open = async (route: () => never) => {
      setup({ 'GET /v1/remote': withKey, 'GET /v1/backup/hub-settings': route, 'GET /v1/notify/status': notify([]) });
      knowHub('hub.example.org');
      knowAlarms({ alarms: [], asked: 'hub.example.org' } as never);
      render(HubBackup);
      await screen.findByRole('button', { name: /the key for the hub/ });
      await settle();
      return screen.getByRole('button', { name: /the key for the hub/ }).getAttribute('aria-expanded');
    };

    it.each([
      ['a refusal', { kind: 'usage', message: 'operation not allowed for this key' }, 'true'],
      ['a key ssh does not take', { kind: 'conflict', message: 'hub not reachable: Permission denied (publickey).', code: 'hub_unreachable' }, 'true'],
      ['an unrelated failed request', { kind: 'internal', message: 'boom' }, 'false'],
      ['a request the daemon could not finish', { kind: 'conflict', message: 'the daemon is busy' }, 'false'],
    ])('%s', async (_, error, expanded) => {
      const got = await open(() => { throw error; });
      expect(got).toBe(expanded);
    });
  });

  describe('a pool the hub does not list', () => {
    const poolList = (...ids: string[]) => ids.map((id) => ({ id, name: `pool ${id}`, status: 'member' }));

    it('is not known there, which is not "not backed up"', async () => {
      setup({
        'GET /v1/backup/hub-settings': () => hubView(false), 'GET /v1/backup/status': () => [{ ...localRow, pool_id: 'p2', state: 'OK' }],
        'GET /v1/pools': () => [...poolList('p1', 'p2'), { id: 'p3', name: 'old', status: 'rejected' }],
      });
      render(HubBackup);
      await row();
      const r = await screen.findByTestId('hub-backup-p2');
      expect(r).toHaveTextContent('The hub does not list this pool for this device, so its backup there is not known.');
      expect(dot(r)).toContain('down');
      expect(screen.getByTestId('own-backup-p2')).toHaveTextContent('Backed up'); // by this device itself
      expect(document.body).not.toHaveTextContent(/not backed up/i);
      expect(screen.queryByTestId('hub-backup-p3')).toBeNull();
    });

    it('is asked for again when this device gets another pool, not with every new list', async () => {
      let mine = poolList('p1');
      let theirs = ['p1'];
      const one = hubWith({ state: 'OK' })();
      const fake = setup({
        'GET /v1/pools': () => mine,
        'GET /v1/backup/hub-settings': () => ({ ...one, pools: theirs.map((id) => ({ ...one.pools[0]!, pool_id: id })) }),
      });
      render(HubBackup);
      await row();
      await settle();
      const asked = () => fake.count('GET', '/v1/backup/hub-settings');
      expect(asked()).toBe(1);
      await reloadTopics(['pools']);
      await settle();
      expect(asked()).toBe(1);
      mine = poolList('p1', 'p2');
      theirs = ['p1', 'p2'];
      await reloadTopics(['pools']);
      await settle();
      expect(asked()).toBe(2);
      expect(screen.getByTestId('hub-backup-p2')).toHaveTextContent('Backed up');
    });
  });

  describe('agrees with overview and sidebar', () => {
    it('orange only where an open alarm counts there too', async () => {
      let alarms: object[] = [];
      setup({ 'GET /v1/backup/hub-settings': hubWith({ state: 'FAILING', failing_since: '2026-10-10T08:00:00Z' }), 'GET /v1/notify/status': () => notify(alarms)() });
      render(HubBackup);
      const r = await row();
      await settle();
      expect(r).toHaveTextContent(`Failing since ${formatDate('2026-10-10T08:00:00Z')}`);
      expect(dot(r)).not.toContain('problem'); // failed for a short time only: no alarm yet, the overview is green
      alarms = [hubAlarm()];
      await reloadTopics(['alarms']);
      await settle();
      expect(needs.items).toHaveLength(1);
      expect(dot(r)).toContain('problem');
      expect(within(r).getByRole('link', { name: 'See the message' })).toHaveAttribute('href', '#/notifications');
      expect(within(r).getByRole('link', { name: 'See the message' })).not.toHaveClass('primary'); // the message leads back here
      // last, so that the other buttons stay where they are in every row
      expect([...r.querySelectorAll('.do > *')].map((e) => e.textContent!.trim())).toEqual(['Earlier versions', 'Backup settings', 'See the message']);
      alarms = [hubAlarm({ acked: '2026-10-10T10:00:00Z' })];
      await reloadTopics(['alarms']);
      await settle();
      expect(needs.items).toEqual([]);
      expect(dot(r)).not.toContain('problem');
    });

    it('an open alarm is shown although the state looks fine', async () => {
      setup({ 'GET /v1/backup/hub-settings': hubWith({ state: 'OK' }), 'GET /v1/notify/status': notify([hubAlarm()]) });
      render(HubBackup);
      const r = await row();
      await waitFor(() => expect(dot(r)).toContain('problem'));
      expect(r).not.toHaveTextContent('Backed up');
    });

    it('asks for the alarms again with every answer of the hub', async () => {
      const fake = setup({ 'GET /v1/backup/hub-settings': () => hubView(false) });
      render(HubBackup);
      await row();
      await settle();
      const before = fake.count('GET', '/v1/notify/status');
      await reloadHub();
      expect(fake.count('GET', '/v1/notify/status')).toBeGreaterThan(before);
    });

    it('a known alarm stays visible when the hub cannot be asked', async () => {
      knowHub('hub.example.org');
      knowAlarms({ alarms: [hubAlarm()], asked: 'hub.example.org' } as never);
      setup({ 'GET /v1/backup/hub-settings': unreachable, 'GET /v1/notify/status': notify([], 'hub not reachable') });
      render(HubBackup);
      const s = await section('Backups of your pools');
      await within(s).findByText('The hub cannot be reached');
      await settle();
      expect(needs.items).toHaveLength(1);
      expect(s).toHaveTextContent('Backup of projects is failing');
      expect(s).toHaveTextContent('Last known, the hub cannot be reached right now.');
    });

    it('while blackup is not running such an alarm is the last known one too', async () => {
      setup({ 'GET /v1/backup/hub-settings': () => ({ ...hubView(false), pools: [] }), 'GET /v1/notify/status': notify([hubAlarm()]) });
      render(HubBackup);
      const s = await section('Backups of your pools');
      await within(s).findByText('Backup of projects is failing');
      expect(s).not.toHaveTextContent('Last known');
      connection.state = 'down';
      await settle();
      expect(s).toHaveTextContent('Last known, the hub cannot be reached right now.');
    });

    it('the same for this device\'s own backups', async () => {
      setup({
        'GET /v1/remote': noHub, 'GET /v1/backup/status': () => [{ ...localRow, state: 'FAILING', last_error: 'disk gone' }],
        'GET /v1/notify/status': notify([hubAlarm({ on_hub: false })]),
      });
      render(HubBackup);
      const r = await screen.findByTestId('own-backup-p1');
      await waitFor(() => expect(dot(r)).toContain('problem'));
      expect(r).toHaveTextContent('disk gone');
    });
  });

  describe('the hub cannot be reached', () => {
    it('is said with the reason, is no failed backup and hides nothing of this device', async () => {
      setup({ 'GET /v1/backup/status': () => [{ ...localRow, state: 'OK' }], 'GET /v1/backup/hub-settings': unreachable, 'GET /v1/remote/info': unreachable });
      connection.apiLevel = 4;
      render(HubBackup);
      const s = await section('Backups of your pools');
      const said = (await within(s).findByText('The hub cannot be reached')).closest('[role=status]');
      expect(said).toHaveTextContent('hub not reachable: ssh: connection timed out');
      expect(s.querySelector('.dot.problem')).toBeNull();
      expect(needs.items).toEqual([]);
      expect(await screen.findByTestId('own-backup-p1')).toHaveTextContent('Backed up');
      expect(screen.getByRole('button', { name: t('device.hubClear') })).toBeEnabled();
    });

    it('what it said last stays, marked as such, and "Try again" asks again', async () => {
      let down = false;
      setup({ 'GET /v1/backup/hub-settings': () => (down ? unreachable() : hubWith({ state: 'OK' })()) });
      render(HubBackup);
      const r = await row();
      expect(dot(r)).toContain('ok');
      down = true;
      await reloadHub();
      expect(r).toHaveTextContent('Last known: Backed up');
      expect(dot(r)).not.toContain('ok');
      down = false;
      await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
      await waitFor(() => expect(dot(r)).toContain('ok'));
      expect(r).not.toHaveTextContent('Last known');
      expect(screen.queryByText('The hub cannot be reached')).toBeNull();
    });
  });

  it('while blackup is not running nothing passes for current, and the hub is asked when it is back', async () => {
    const fake = setup({ 'GET /v1/backup/hub-settings': hubWith({ state: 'OK' }), 'GET /v1/backup/status': () => [{ ...localRow, state: 'OK' }] });
    render(HubBackup);
    const r = await row();
    connection.state = 'down';
    await settle();
    for (const el of [r, screen.getByTestId('own-backup-p1')]) expect(el).toHaveTextContent('Last known: Backed up');
    const before = fake.count('GET', '/v1/backup/hub-settings');
    await reloadHub();
    expect(fake.count('GET', '/v1/backup/hub-settings')).toBe(before);
    connection.state = 'up';
    await settle();
    expect(fake.count('GET', '/v1/backup/hub-settings')).toBe(before + 1);
    expect(r).not.toHaveTextContent('Last known');
  });

  it('opened while blackup is not running it does not wait for an answer', async () => {
    connection.state = 'down';
    setup({});
    render(HubBackup);
    await settle();
    expect(screen.getByText('Not known while blackup is not running.')).toBeInTheDocument();
    expect(screen.queryByText('Loading…')).toBeNull();
  });

  describe('another hub', () => {
    it('nothing of the old one is shown, also not its late answer', async () => {
      let target = 'old';
      const answers: Record<string, (v: unknown) => void> = {};
      setup({
        'GET /v1/remote': () => ({ ...remote, target }),
        'GET /v1/backup/hub-settings': () => new Promise((r) => (answers[target] = r)),
      });
      render(HubBackup);
      await waitFor(() => expect(answers.old).toBeTruthy());
      expect(screen.getByText('Asking the hub…')).toBeInTheDocument();
      target = 'new';
      await reloadTopics(['alarms']);
      await waitFor(() => expect(answers.new).toBeTruthy());
      answers.old!(hubWith({ state: 'OK' })());
      await settle();
      expect(screen.queryByTestId('hub-backup-p1')).toBeNull();
      answers.new!(hubWith({ state: 'RUNNING' })());
      expect(await row()).toHaveTextContent('Backing up now');
    });

    it('a change made elsewhere is noticed with the next answer', async () => {
      let target = 'old';
      setup({
        'GET /v1/remote': () => ({ ...remote, target }),
        'GET /v1/backup/hub-settings': () => hubWith({ state: target === 'old' ? 'OK' : 'RUNNING' }, true)(),
      });
      await renderOpen();
      await fireEvent.input(screen.getByLabelText(t('backup.field.keep_daily')), { target: { value: '10' } });
      target = 'new';
      await reloadHub();
      expect(screen.getByText('Asks the hub new.')).toBeInTheDocument();
      expect(await row()).toHaveTextContent('Backing up now');
      expect(screen.getByLabelText(t('backup.field.keep_daily'))).toHaveValue('14'); // typed for the old one
    });
  });

  describe('this device\'s own backups', () => {
    it('wait while paused, and only if there are any', async () => {
      const sum = (overall: string) => ({ overall, pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] }) as never;
      let rows = [localRow];
      setup({ 'GET /v1/remote': noHub, 'GET /v1/backup/status': () => rows });
      render(HubBackup);
      const s = await section('This device\'s own backups');
      expect(s).not.toHaveTextContent('Backups wait until you resume.');
      rows = [{ ...localRow, state: 'OK' }, { ...localRow, pool_id: 'p2', state: 'RUNNING' }];
      await reloadTopics(['backup']);
      expect(screen.getByTestId('own-backup-p1')).not.toHaveTextContent('Last known');
      summary.value = sum('paused');
      await settle();
      expect(s).toHaveTextContent('Backups wait until you resume.');
      // changes are not seen now, so "Backed up" may no longer be true; a backup under way goes on
      expect(screen.getByTestId('own-backup-p1')).toHaveTextContent('Last known: Backed up');
      expect(screen.getByTestId('own-backup-p2')).toHaveTextContent(/^projects\s*Backing up now/);
      summary.value = { ...sum('syncing') as object, pause_change: 'starting' } as never;
      await settle();
      expect(s).toHaveTextContent('Backups wait until syncing runs again.');
      expect(screen.getByTestId('own-backup-p1')).toHaveTextContent('Last known: Backed up');
      summary.value = sum('paused');
      rows = [{ ...localRow, enabled: false }];
      await reloadTopics(['backup']);
      await settle();
      expect(screen.queryByText('Backups wait until you resume.')).toBeNull();
      rows = [];
      await reloadTopics(['backup']);
      await settle();
      expect(screen.queryByRole('region', { name: 'This device\'s own backups' })).toBeNull();
    });
  });

  it('names and answers are text, never markup', async () => {
    const evil = '<img src=x onerror=alert(1)>';
    const v = hubWith({ state: evil, last_error: evil })();
    setup({ 'GET /v1/backup/hub-settings': () => ({ ...v, pools: [{ ...v.pools[0]!, pool: evil }] }), 'GET /v1/remote': () => ({ ...remote, target: evil }) });
    render(HubBackup);
    const r = await row();
    expect(document.querySelector('img')).toBeNull();
    expect(r.textContent!.split(evil).length).toBeGreaterThanOrEqual(4);
  });

  it('explains without access what a hub is and shows the form', async () => {
    setup({ 'GET /v1/remote': () => ({ configured: false, key_file: '/k', device: 'SELF' }) });
    render(HubBackup);
    expect(await screen.findByText(t('hub.what'))).toBeTruthy();
    expect(screen.getByLabelText(t('device.hubTarget'))).toBeTruthy();
    expect(screen.queryByText(t('backup.hubTitle'))).toBeNull();
  });

  it('shows a failed remote lookup as an error, not as "no hub"', async () => {
    setup({ 'GET /v1/remote': () => { throw { kind: 'internal', message: 'remote.json is broken' }; } });
    render(HubBackup);
    expect(await screen.findByText('remote.json is broken')).toBeTruthy();
    expect(screen.queryByText(t('hub.what'))).toBeNull();
  });

  it('says the hub is too old', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => { throw { kind: 'conflict', message: 'operation "backup-info" is not allowed', code: 'hub_unsupported' }; } });
    render(HubBackup);
    expect(await screen.findByText(t('backup.hubTooOld'))).toBeTruthy();
  });

  it('shows an unreachable hub as an error without breaking the local part', async () => {
    setup({
      'GET /v1/backup/status': () => [localRow],
      'GET /v1/backup/hub-settings': () => { throw { kind: 'internal', message: 'hub not reachable' }; },
    });
    render(HubBackup);
    expect(await screen.findByText('hub not reachable')).toBeTruthy();
    expect(screen.getByText(t('backup.localTitle'))).toBeTruthy();
  });

  it('hides the local part without local backups', async () => {
    setup({ 'GET /v1/backup/hub-settings': () => hubView(false) });
    render(HubBackup);
    await row();
    expect(screen.queryByText(t('backup.localTitle'))).toBeNull();
  });

  it('reloads the local list on the backup topic and shows no stale list under an error', async () => {
    let fail = false;
    setup({
      'GET /v1/backup/status': () => { if (fail) throw { kind: 'internal', message: 'status broke' }; return [localRow]; },
      'GET /v1/backup/hub-settings': () => hubView(false),
    });
    render(HubBackup);
    expect(await screen.findByText('blackup backup set')).toBeTruthy();
    fail = true;
    await reloadTopics(['backup']);
    expect(await screen.findByText('status broke')).toBeTruthy();
    expect(screen.queryByText('blackup backup set')).toBeNull();
  });
});
