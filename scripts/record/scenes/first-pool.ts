// The first pool: a name, a folder, and the code for the next device.
import { write, daysAgo } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Create the first pool', de: 'Den ersten Pool erstellen' },
  world: 'new',
  prepare: (w) => ['budget-2026.ods', 'offer.md', 'packing-list.txt'].forEach((path, i) => write(w.folder(w.laptop, 'Documents'), { path, size: 4000, at: daysAgo(3 + i, 18) })),
  from: () => '#/',
  ready: ({ at }) => at('overview-create').waitFor(),
  play: async ({ camera, at }) => {
    await camera.hold(1.2);
    await camera.click(at('overview-create'));
    await camera.until('the form', at('create-name'));
    await camera.type(at('create-name'), 'Documents');
    await camera.type(at('create-folder'), '/home/demo/Documents');
    await camera.click(at('create-submit'));
    await camera.until('the pool is made', at('invite-code'));
    await camera.moveTo(at('invite-code'));
    await camera.hold(2);
  },
} satisfies Scene;
