import { beforeEach, describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import GuiSettings from './GuiSettings.svelte';
import { setIpc, type GuiSettings as Saved } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { t, currentLanguage, setLanguage } from '../lib/i18n/index.svelte';
import { applySettings, refreshTray } from '../lib/desktop.svelte';
import { changeSettings, pickIcon } from '../lib/settings';

// ES module exports cannot be spied on; replace the desktop glue as a whole
vi.mock('../lib/desktop.svelte', () => ({ refreshTray: vi.fn(), applySettings: vi.fn() }));

beforeEach(() => {
  setLanguage('en', '');
  vi.mocked(refreshTray).mockResolvedValue(undefined);
  delete document.documentElement.dataset.theme;
});

const defaults: Saved = { blackup_path: '/home/u/.local/bin/blackup', autostart: true, notify_alarms: true, notify_conflicts: true, language: 'system', theme: 'system', device_icons: {} };
const diskFull = { kind: 'internal', message: 'disk full', code: null };

function setup() {
  const fake = makeFakeIpc();
  setIpc(fake);
  return fake;
}
const lang = () => screen.findByLabelText(t('guisettings.language'));
const path = () => screen.findByLabelText(t('guisettings.program'));
const save = () => fireEvent.click(screen.getByRole('button', { name: t('guisettings.save') }));

describe('GuiSettings', () => {
  it('switches the language at once, saves it and refreshes the tray', async () => {
    const fake = setup();
    render(GuiSettings);
    await fireEvent.change(await lang(), { target: { value: 'de' } });
    await waitFor(() => expect(currentLanguage()).toBe('de'));
    expect(await screen.findByText('Darstellung')).toBeTruthy(); // now the German text
    await waitFor(() => expect(fake.setSettings).toHaveBeenCalledWith({ ...defaults, language: 'de' }));
    expect(refreshTray).toHaveBeenCalled();
  });

  it('follows the system language with "system"', async () => {
    const fake = setup();
    (fake.appInfo as any).mockResolvedValue({ version: '0.4.0-test', hidden: false, system_locale: 'de-CH' });
    render(GuiSettings);
    await fireEvent.change(await lang(), { target: { value: 'system' } });
    await waitFor(() => expect(currentLanguage()).toBe('de'));
    await waitFor(() => expect(fake.setSettings).toHaveBeenCalledWith({ ...defaults, language: 'system' }));
  });

  it('switches the theme at once and keeps the icons picked meanwhile', async () => {
    const fake = setup();
    render(GuiSettings);
    const dark = await screen.findByRole('radio', { name: 'Dark' });
    expect(screen.getByRole('radio', { name: 'System' })).toBeChecked();
    await pickIcon('PEER', 'server', ['PEER']);
    await fireEvent.click(dark);
    expect(document.documentElement.dataset.theme).toBe('dark');
    await waitFor(() => expect(fake.settings).toEqual({ ...defaults, theme: 'dark', device_icons: { PEER: 'server' } }));
  });

  it('goes back to the saved theme when saving it fails', async () => {
    const fake = setup();
    (fake.setSettings as any).mockRejectedValue(diskFull);
    render(GuiSettings);
    await fireEvent.click(await screen.findByRole('radio', { name: 'Dark' }));
    expect(await screen.findByText('disk full')).toBeTruthy();
    expect(screen.getByRole('radio', { name: 'System' })).toBeChecked();
    expect(document.documentElement.dataset.theme).toBe('light');
  });

  it('saves autostart and notification switches at once', async () => {
    const fake = setup();
    render(GuiSettings);
    await fireEvent.click(await screen.findByLabelText(t('guisettings.autostart')));
    await fireEvent.click(screen.getByLabelText(t('guisettings.notifyConflicts')));
    const want = { ...defaults, autostart: false, notify_conflicts: false };
    await waitFor(() => expect(fake.settings).toEqual(want));
    await waitFor(() => expect(applySettings).toHaveBeenLastCalledWith(want));
    await fireEvent.click(screen.getByLabelText(t('guisettings.notifyAlarms')));
    await waitFor(() => expect(fake.settings.notify_alarms).toBe(false));
    expect(screen.getByText(t('guisettings.saved'))).toBeTruthy();
  });

  it('a switch that could not be saved goes back', async () => {
    const fake = setup();
    (fake.setSettings as any).mockRejectedValue(diskFull);
    render(GuiSettings);
    const box = await screen.findByLabelText(t('guisettings.autostart'));
    await fireEvent.click(box);
    expect(await screen.findByText('disk full')).toBeTruthy();
    expect(box).toBeChecked();
    expect(screen.queryByText(t('guisettings.saved'))).toBeNull();
  });

  it('two quick clicks that both cannot be saved leave the saved state', async () => {
    const fake = setup();
    (fake.setSettings as any).mockRejectedValue(diskFull);
    render(GuiSettings);
    const box = (await screen.findByLabelText(t('guisettings.autostart'))) as HTMLInputElement;
    box.click();
    box.click();
    await screen.findByText('disk full');
    await settle();
    expect(box.checked).toBe(true);
  });

  it('a path saved elsewhere reaches the untouched field, not a half-typed one', async () => {
    setup();
    render(GuiSettings);
    const field = await path();
    await changeSettings({ blackup_path: '/opt/new' });
    await waitFor(() => expect(field).toHaveValue('/opt/new'));
    await fireEvent.input(field, { target: { value: '/opt/typ' } });
    await changeSettings({ blackup_path: '/opt/other' });
    await settle();
    expect(field).toHaveValue('/opt/typ');
  });

  it('saves the program path', async () => {
    const fake = setup();
    render(GuiSettings);
    await fireEvent.input(await path(), { target: { value: ' /opt/blackup/blackup ' } });
    await save();
    const want = { ...defaults, blackup_path: '/opt/blackup/blackup' };
    await waitFor(() => expect(fake.settings).toEqual(want));
    await waitFor(() => expect(applySettings).toHaveBeenLastCalledWith(want));
    expect(await path()).toHaveValue('/opt/blackup/blackup');
    expect(screen.getByText(t('guisettings.saved'))).toBeTruthy();
    await fireEvent.input(await path(), { target: { value: '/opt/y' } });
    expect(screen.queryByText(t('guisettings.saved'))).toBeNull();
  });

  it('rejects a relative program path at the field', async () => {
    const fake = setup();
    render(GuiSettings);
    await fireEvent.input(await path(), { target: { value: 'blackup' } });
    await save();
    expect(await screen.findByText(t('guisettings.programAbsolute'))).toBeTruthy();
    expect(await path()).toHaveAttribute('aria-invalid', 'true');
    expect(fake.setSettings).not.toHaveBeenCalled();
  });

  it('shows a failed save of the path at the field and keeps the text', async () => {
    const fake = setup();
    (fake.setSettings as any).mockRejectedValue(diskFull);
    render(GuiSettings);
    await fireEvent.input(await path(), { target: { value: '/opt/x' } });
    await save();
    expect(await screen.findByText('disk full')).toBeTruthy();
    expect(await path()).toHaveAccessibleDescription('disk full');
    expect(await path()).toHaveValue('/opt/x');
  });

  it('does not save unsaved path edits when something else changes', async () => {
    const fake = setup();
    render(GuiSettings);
    await fireEvent.input(await path(), { target: { value: '/opt/x' } });
    await fireEvent.click(screen.getByLabelText(t('guisettings.autostart')));
    await fireEvent.change(await lang(), { target: { value: 'de' } });
    await waitFor(() => expect(fake.settings).toEqual({ ...defaults, autostart: false, language: 'de' }));
  });

  it('offers to try again when the settings cannot be loaded', async () => {
    const fake = setup();
    (fake.getSettings as any).mockRejectedValueOnce({ kind: 'internal', message: 'gui.json is broken', code: null });
    render(GuiSettings);
    expect(await screen.findByText('gui.json is broken')).toBeTruthy();
    await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await path()).toHaveValue(defaults.blackup_path);
    expect(screen.queryByText('gui.json is broken')).toBeNull();
  });

  it('goes back to the saved language when saving the language fails', async () => {
    const fake = setup();
    (fake.setSettings as any).mockRejectedValue(diskFull);
    render(GuiSettings);
    await fireEvent.change(await lang(), { target: { value: 'de' } });
    expect(await screen.findByText('disk full')).toBeTruthy();
    await settle();
    expect(currentLanguage()).toBe('en');
    expect((await lang() as HTMLSelectElement).value).toBe('system');
  });
});
