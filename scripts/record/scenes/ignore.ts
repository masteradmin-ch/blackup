// Leaves some files out of a pool.
import { pageOf } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Leave files out of a pool', de: 'Dateien vom Pool ausnehmen' },
  from: pageOf('Projects'),
  ready: ({ at }) => at('members').waitFor(),
  play: async ({ camera, at, page, button, text }) => {
    await camera.hold(0.8);
    await camera.click(at('pool-settings'));
    await camera.until('the settings', page.locator('#ignores'));
    await camera.hold(0.4);
    await camera.type(page.locator('#ignores'), '\n*.tmp', { after: true });
    await camera.click(button('ignores.save'));
    await camera.until('it is saved', text('ignores.saved'));
    await camera.hold(2.2);
  },
} satisfies Scene;
