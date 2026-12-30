// A file has two versions: looks at the differences and takes the other one.
import { confirm, needsYou, pageOf, twoOffers } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Solve a conflict', de: 'Einen Konflikt lösen' },
  prepare: twoOffers,
  from: pageOf('Documents', '/conflicts'),
  ready: async (s) => {
    await needsYou(s);
    await s.at('conflict-file-offer.md').waitFor();
  },
  play: async (s) => {
    const { camera, at } = s;
    const file = at('conflict-file-offer.md');
    await camera.hold(1.2);
    await camera.click(file.locator('[data-testid^="conflict-diff-toggle-"]'));
    await camera.until('the differences', at('conflict-diff'));
    await camera.hold(2);
    camera.still();
    await camera.click(file.locator('[data-testid^="conflict-take-"]'));
    await confirm(s, 1.2);
    await camera.until('it is done', at('conflicts-result-versions'));
    await camera.moveTo(at('conflicts-result-versions'));
    await camera.hold(2);
  },
} satisfies Scene;
