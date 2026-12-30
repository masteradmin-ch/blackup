// Gives this device another name.
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Rename a device', de: 'Ein Gerät umbenennen' },
  from: () => '#/settings',
  ready: async ({ page }) => {
    await page.waitForFunction(() => document.querySelector<HTMLInputElement>('#dname')?.value === 'laptop');
  },
  play: async ({ camera, page, button, text }) => {
    await camera.hold(1);
    await camera.type(page.locator('#dname'), 'travel-laptop', { replace: true });
    await camera.click(button('device.saveName'));
    await camera.until('it is renamed', text('device.renamed'));
    await camera.hold(2.2);
  },
} satisfies Scene;
