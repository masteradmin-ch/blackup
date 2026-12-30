// Changes from here how long the hub keeps the backups.
import { cli } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Change how long backups stay', de: 'Ändern, wie lange Backups bleiben' },
  prepare: (w) => {
    cli(w.server, 'backup', 'set', '--quiet', '10m', '--max-interval', '24h', '--shrink-guard', '50', '--keep-within', '2d'); // the ones that a hub begins with
    cli(w.server, 'backup', 'remote-settings', 'allow');
  },
  from: () => '#/backup',
  ready: ({ page }) => page.locator('[data-testid^="hub-backup-"]').first().waitFor(),
  play: async ({ camera, at, page, button, text, world }) => {
    const pool = at(`hub-backup-${world.id('Documents')}`);
    const daily = pool.locator('[id$="keep_daily"]');
    await camera.hold(0.8);
    await camera.click(pool.locator('button[aria-expanded]'));
    await camera.until('the settings', daily);
    await camera.type(daily, '14', { replace: true });
    await camera.click(pool.locator(button('backup.save')));
    await camera.until('it is saved', text('backup.saved'));
    await camera.hold(2.2);
  },
} satisfies Scene;
