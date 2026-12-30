// The hub found that many files of a pool are gone, and keeps the last backup. Somebody has seen it.
import { rmSync } from 'node:fs';
import { cli, until } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Acknowledge a message', de: 'Eine Meldung als gelesen markieren' },
  prepare: async (w) => {
    cli(w.server, 'backup', 'set', '--shrink-guard', '50');
    rmSync(`${w.folder(w.laptop, 'Photos')}/Lake`, { recursive: true });
    rmSync(`${w.folder(w.laptop, 'Photos')}/Mountains`, { recursive: true });
    await new Promise((r) => setTimeout(r, 4000));
    await w.synced('Photos');
    try {
      cli(w.server, 'backup', 'run', 'Photos');
    } catch { /* it refuses */ }
    await until('the hub warns', () => cli(w.laptop, 'notify', 'status').includes('Photos'));
  },
  from: () => '#/notifications',
  ready: async ({ button, at }) => {
    await button('notify.ack').waitFor();
    await at('nav-notifications-badge').waitFor();
  },
  play: async ({ camera, at, button, text }) => {
    await camera.hold(1.8);
    camera.still();
    await camera.click(button('notify.ack'));
    await camera.until('it is acknowledged', text('notify.acked'));
    await at('nav-notifications-badge').waitFor({ state: 'detached' });
    await camera.hold(2.2);
  },
} satisfies Scene;
