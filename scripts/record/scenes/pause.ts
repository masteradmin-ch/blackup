// Pauses syncing for an hour, and goes on before that.
import { allFine } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Pause for an hour and go on', de: 'Eine Stunde pausieren und weitermachen' },
  from: () => '#/',
  ready: (s) => allFine(s, 9),
  play: async ({ camera, page, at }) => {
    await camera.hold(0.8);
    await camera.click(at('pause'));
    await camera.hold(0.4);
    await camera.click(page.getByRole('menuitem').first());
    await camera.until('syncing is paused', at('resume'));
    await camera.hold(2);
    camera.still();
    await camera.click(at('resume'));
    await camera.until('syncing goes on', at('pause'));
    await camera.hold(2);
  },
} satisfies Scene;
