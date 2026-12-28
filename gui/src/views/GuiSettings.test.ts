import { beforeEach, describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import GuiSettings from './GuiSettings.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc } from '../test/fakeIpc';
import { t, currentLanguage, setLanguage } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests } from '../lib/stores/topics.svelte';
import { applySettings, refreshTray } from '../lib/desktop.svelte';

// ES module exports cannot be spied on; replace the desktop glue as a whole
vi.mock('../lib/desktop.svelte', () => ({ refreshTray: vi.fn(), applySettings: vi.fn() }));

beforeEach(() => {
  _resetTopicsForTests();
  setLanguage('en', '');
  vi.mocked(refreshTray).mockResolvedValue(undefined);
});

const defaults = { blackup_path: '/home/u/.local/bin/blackup', autostart: true, notify_alarms: true, notify_conflicts: true, language: 'system' };
const statusView = { version: 'v0.4.0', api_level: 2, device_id: 'SELF', device_name: 'x', syncthing: { running: true, pid: 1, version: 'v2.1.3', restarts: 0 }, pools: [] };

function setup(over: Record<string, (b: unknown) => unknown> = {}) {
  const fake = makeFakeIpc({ 'GET /v1/status': () => statusView, ...over });
  (fake.getSettings as any).mockResolvedValue({ ...defaults });
  setIpc(fake);
  return fake;
}

describe('GuiSettings', () => {
  it('switches the language at once, saves it and refreshes the tray', async () => {
    const fake = setup();
    render(GuiSettings);
    const sel = await screen.findByLabelText(t('guisettings.language'));
    await fireEvent.change(sel, { target: { value: 'de' } });
    await waitFor(() => expect(currentLanguage()).toBe('de'));
    expect(await screen.findByText(t('guisettings.title'))).toBeTruthy(); // now the German text
    expect(fake.setSettings).toHaveBeenCalledWith({ ...defaults, language: 'de' });
    expect(refreshTray).toHaveBeenCalled();
  });

  it('follows the system language with "system"', async () => {
    const fake = setup();
    (fake.appInfo as any).mockResolvedValue({ version: '0.4.0-test', hidden: false, system_locale: 'de-CH' });
    render(GuiSettings);
    const sel = await screen.findByLabelText(t('guisettings.language'));
    await fireEvent.change(sel, { target: { value: 'system' } });
    await waitFor(() => expect(currentLanguage()).toBe('de'));
    expect(fake.setSettings).toHaveBeenCalledWith({ ...defaults, language: 'system' });
  });

  it('saves program path, autostart and notification toggles', async () => {
    const fake = setup();
    render(GuiSettings);
    const path = await screen.findByLabelText(t('guisettings.program'));
    await fireEvent.input(path, { target: { value: '/opt/blackup/blackup' } });
    await fireEvent.click(screen.getByLabelText(t('guisettings.autostart')));
    await fireEvent.click(screen.getByLabelText(t('guisettings.notifyConflicts')));
    await fireEvent.click(screen.getByRole('button', { name: t('guisettings.save') }));
    const want = { ...defaults, blackup_path: '/opt/blackup/blackup', autostart: false, notify_conflicts: false };
    await waitFor(() => expect(fake.setSettings).toHaveBeenLastCalledWith(want));
    expect(applySettings).toHaveBeenLastCalledWith(want);
  });

  it('rejects a relative program path', async () => {
    const fake = setup();
    render(GuiSettings);
    await fireEvent.input(await screen.findByLabelText(t('guisettings.program')), { target: { value: 'blackup' } });
    await fireEvent.click(screen.getByRole('button', { name: t('guisettings.save') }));
    expect(await screen.findByText(t('guisettings.programAbsolute'))).toBeTruthy();
    expect(fake.setSettings).not.toHaveBeenCalled();
  });

  it('shows the versions of GUI and daemon', async () => {
    setup();
    render(GuiSettings);
    expect(await screen.findByText('0.4.0-test')).toBeTruthy();
    expect(await screen.findByText('v0.4.0')).toBeTruthy();
    expect(screen.getByText('2')).toBeTruthy();
  });

  it('shows a dash when the daemon is down', async () => {
    setup({ 'GET /v1/status': () => { throw { kind: 'unreachable', message: 'socket not found' }; } });
    render(GuiSettings);
    expect(await screen.findAllByText('—')).toHaveLength(2);
  });

  it('does not save unsaved path edits when the language changes', async () => {
    const fake = setup();
    render(GuiSettings);
    await fireEvent.input(await screen.findByLabelText(t('guisettings.program')), { target: { value: '/opt/x' } });
    await fireEvent.change(screen.getByLabelText(t('guisettings.language')), { target: { value: 'de' } });
    await waitFor(() => expect(fake.setSettings).toHaveBeenCalledWith({ ...defaults, language: 'de' }));
  });

  it('shows an error when the settings cannot be loaded', async () => {
    const fake = setup();
    (fake.getSettings as any).mockRejectedValue({ kind: 'internal', message: 'gui.json is broken', code: null });
    render(GuiSettings);
    expect(await screen.findByText('gui.json is broken')).toBeTruthy();
  });

  it('shows an error when saving fails', async () => {
    const fake = setup();
    (fake.setSettings as any).mockRejectedValue({ kind: 'internal', message: 'disk full', code: null });
    render(GuiSettings);
    await screen.findByLabelText(t('guisettings.program'));
    await fireEvent.click(screen.getByRole('button', { name: t('guisettings.save') }));
    expect(await screen.findByText('disk full')).toBeTruthy();
  });

  it('shows an API level of 1 for a daemon without api_level', async () => {
    const { api_level, ...old } = statusView;
    setup({ 'GET /v1/status': () => old });
    render(GuiSettings);
    expect(await screen.findByText('v0.4.0')).toBeTruthy();
    expect(screen.getByText('1')).toBeTruthy();
    expect(screen.queryByText('undefined')).toBeNull();
  });

  it('goes back to the saved language when saving the language fails', async () => {
    const fake = setup();
    (fake.setSettings as any).mockRejectedValue({ kind: 'internal', message: 'disk full', code: null });
    render(GuiSettings);
    await fireEvent.change(await screen.findByLabelText(t('guisettings.language')), { target: { value: 'de' } });
    expect(await screen.findByText('disk full')).toBeTruthy();
    expect(currentLanguage()).toBe('en');
    expect((screen.getByLabelText(t('guisettings.language')) as HTMLSelectElement).value).toBe('system');
  });

  it('the daily check shows what the daemon has when a change fails', async () => {
    setIpc(makeFakeIpc({
      'GET /v1/update': () => ({ enabled: true, current: 'v1.0.0', latest: '', available: false }),
      'POST /v1/update/settings': () => { throw { kind: 'internal', message: 'disk full' }; },
    }));
    connection.state = 'up';
    connection.apiLevel = 4;
    render(GuiSettings);
    const daily = (await screen.findByLabelText(t('update.daily'))) as HTMLInputElement;
    await fireEvent.click(daily);
    await screen.findByText('disk full');
    await waitFor(() => expect(daily.checked).toBe(true));
  });

  it('checks for updates and switches the daily check', async () => {
    let view = { enabled: true, current: 'v1.0.0', latest: '', available: false } as Record<string, unknown>;
    connection.state = 'up';
    connection.apiLevel = 4;
    const fake = setup({
      'GET /v1/update': () => view,
      'POST /v1/update/check': () => (view = { ...view, latest: 'v2.0.0', available: true, checked_at: '2026-12-28T10:00:00Z' }),
      'POST /v1/update/settings': (b) => (view = { ...view, enabled: (b as { enabled: boolean }).enabled }),
    });
    render(GuiSettings);
    expect(await screen.findByText(t('update.neverChecked'))).toBeTruthy();
    await fireEvent.click(screen.getByTestId('update-check'));
    expect(await screen.findByTestId('update-available')).toHaveTextContent('Version v2.0.0 is available');
    const daily = screen.getByLabelText(t('update.daily')) as HTMLInputElement;
    expect(daily.checked).toBe(true);
    await fireEvent.click(daily);
    await waitFor(() => expect(view.enabled).toBe(false));
    fake.fail('POST', '/v1/update/check', { kind: 'internal', message: 'offline', code: null });
    await waitFor(() => expect(screen.getByTestId('update-check')).not.toBeDisabled());
    await fireEvent.click(screen.getByTestId('update-check'));
    expect(await screen.findByText(/offline/)).toBeTruthy();
    expect(screen.getByTestId('update-available')).toBeTruthy(); // the last result stays
  });
});
