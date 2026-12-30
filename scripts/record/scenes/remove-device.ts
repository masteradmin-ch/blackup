// A device is lost: takes it out of a pool.
import { confirm, pageOf } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Remove a lost device', de: 'Ein verlorenes Gerät entfernen' },
  from: pageOf('Documents', '/settings'),
  ready: ({ page }) => page.getByRole('button', { name: ': desktop' }).waitFor(),
  play: async (s) => {
    const { camera, page, at } = s;
    const remove = page.getByRole('button', { name: ': desktop' });
    await camera.hold(0.8);
    await camera.click(remove);
    await camera.until('the question', at('confirm-ok'));
    await camera.hold(0.6);
    camera.still();
    await confirm(s, 0.8);
    await camera.until('it is gone', page.locator('section').filter({ hasNot: remove }).filter({ has: page.getByRole('button', { name: ': home-server' }) }).last());
    await camera.hold(2.2);
  },
} satisfies Scene;
