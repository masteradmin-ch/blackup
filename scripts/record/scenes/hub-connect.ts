// Lets this device ask the hub for its backups.
import { allowOnHub, cli, denyOnHub } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Connect a device to the hub', de: 'Ein Gerät mit dem Hub verbinden' },
  prepare: (w) => {
    cli(w.laptop, 'backup', 'remote', 'clear');
    denyOnHub(w);
  },
  from: () => '#/backup',
  ready: ({ page }) => page.locator('#hubtarget').waitFor(),
  play: async ({ camera, page, button, text, world, shell }) => {
    await camera.hold(0.8);
    await camera.type(page.locator('#hubtarget'), 'hub.example.org');
    await camera.click(button('device.hubSet'));
    await camera.until('the key', button('device.copyLine'));
    await camera.hold(0.6);
    await camera.click(button('device.copyLine'));
    await camera.until('it is copied', text('hub.copied'));
    if (!shell.clipboard.includes('remote-serve')) throw new Error('not the line for the hub');
    allowOnHub(world);
    await camera.hold(1);
    await camera.click(button('common.retry'));
    await camera.until('the hub answers', page.locator('[data-testid^="hub-backup-"]').first());
    await camera.hold(2.2);
  },
} satisfies Scene;
