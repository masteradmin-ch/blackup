import { beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeIpc, settle } from './test/fakeIpc';
import { setIpc } from './lib/ipc';
import { t, setLanguage } from './lib/i18n/index.svelte';
import { _resetTopicsForTests } from './lib/stores/topics.svelte';
import { boot } from './boot';

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  fake = new FakeIpc();
  setIpc(fake);
});

describe('boot', () => {
  it('sets the language, mounts and starts the watch', async () => {
    fake.settings.language = 'de';
    const mountApp = vi.fn();
    await boot(mountApp);
    await settle();
    expect(mountApp).toHaveBeenCalledOnce();
    expect(t('tray.quit')).toBe('Beenden');
    expect(fake.watchCb).not.toBeNull();
  });

  it('mounts with defaults when app info or settings cannot be read', async () => {
    setLanguage('de', ''); // a known non-English state: only the fallback can bring English back
    vi.spyOn(console, 'error').mockImplementation(() => {});
    vi.spyOn(fake, 'getSettings').mockRejectedValue({ kind: 'internal', message: 'bad json', code: null });
    const mountApp = vi.fn();
    await boot(mountApp);
    expect(mountApp).toHaveBeenCalledOnce();
    expect(t('tray.quit')).toBe('Quit'); // fallback language is English
    expect(fake.watchCb).not.toBeNull();
  });
});
