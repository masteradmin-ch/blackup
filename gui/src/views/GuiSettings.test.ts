import { beforeEach, describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import GuiSettings from './GuiSettings.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc } from '../test/fakeIpc';
import { t, currentLanguage, setLanguage } from '../lib/i18n/index.svelte';
import { applySettings, refreshTray } from '../lib/desktop.svelte';

// ES module exports cannot be spied on; replace the desktop glue as a whole
vi.mock('../lib/desktop.svelte', () => ({ refreshTray: vi.fn(), applySettings: vi.fn() }));

beforeEach(() => {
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
});
