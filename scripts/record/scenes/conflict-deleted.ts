// A file was changed on one device and deleted on the other: brings it back.
import { rmSync } from 'node:fs';
import { join } from 'node:path';
import { confirm, needsYou, pageOf } from '../steps.ts';
import { daysAgo, write } from '../world.ts';
import type { Scene } from '../scene.ts';

const LIST = 'packing-list.txt';

export default {
  title: { en: 'Changed here, deleted there', de: 'Hier geändert, dort gelöscht' },
  prepare: async (w) => {
    await w.apart('Documents', 1, () => {
      write(w.folder(w.laptop, 'Documents'), { path: LIST, text: 'Tent\nSleeping bags\nRain jackets\nMap\nCamping stove\nFirst aid kit\n', at: daysAgo(1, 8, 31) });
      write(w.folder(w.desktop, 'Documents'), { path: LIST, text: 'Tent\nMap\n', at: daysAgo(1, 9, 4) });
    });
    rmSync(join(w.folder(w.desktop, 'Documents'), LIST));
    await new Promise((r) => setTimeout(r, 4000));
    await w.synced('Documents');
  },
  from: pageOf('Documents', '/conflicts'),
  ready: async (s) => {
    await needsYou(s);
    await s.at(`conflict-file-${LIST}`).waitFor();
  },
  play: async (s) => {
    const { camera, at } = s;
    await camera.hold(1.6);
    camera.still();
    await camera.click(at(`conflict-file-${LIST}`).locator('[data-testid^="conflict-take-"]'));
    await confirm(s, 1.2);
    await camera.until('it is done', at('conflicts-result'));
    await camera.hold(2.2);
  },
} satisfies Scene;
