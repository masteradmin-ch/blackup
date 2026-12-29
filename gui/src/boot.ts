import { ipc } from './lib/ipc';
import { setLanguage } from './lib/i18n/index.svelte';
import { startWatch } from './lib/stores/watch.svelte';
import { applyTheme } from './lib/theme.svelte';
import { initDesktop } from './lib/desktop.svelte';

/** Starts the GUI. A failing app info or settings read must not leave a blank window: mount with defaults. */
export async function boot(mountApp: () => void): Promise<void> {
  applyTheme('system'); // until the settings are read, and when they cannot be
  try {
    const [info, settings] = await Promise.all([ipc.appInfo(), ipc.getSettings()]);
    setLanguage(settings.language, info.system_locale);
    applyTheme(settings.theme);
  } catch (e) {
    console.error('blackup: reading app info or settings failed, using defaults', e);
    setLanguage('system', typeof navigator === 'undefined' ? '' : navigator.language);
  }
  mountApp();
  try {
    await initDesktop();
  } catch (e) {
    console.error('blackup: desktop integration failed', e);
  }
  await startWatch();
}
