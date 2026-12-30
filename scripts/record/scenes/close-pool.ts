// Closes a pool: its code lets nobody in any more.
import { pageOf } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Close the pool for new devices', de: 'Den Pool für neue Geräte schliessen' },
  from: pageOf('Documents'),
  ready: ({ at }) => at('members').waitFor(),
  play: async ({ camera, at, button }) => {
    await camera.hold(0.8);
    await camera.click(at('pool-settings'));
    await camera.until('the settings', button('poolsettings.close'));
    await camera.hold(0.8);
    await camera.click(button('poolsettings.close'));
    await camera.until('the pool is closed', button('poolsettings.open'));
    await camera.hold(2.2);
  },
} satisfies Scene;
