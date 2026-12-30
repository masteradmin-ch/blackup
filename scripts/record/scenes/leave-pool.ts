// This device leaves a pool. Its folder stays.
import { confirm, pageOf } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Leave a pool', de: 'Einen Pool verlassen' },
  from: pageOf('Photos', '/settings'),
  ready: ({ button }) => button('poolsettings.leave').waitFor(),
  play: async (s) => {
    const { camera, at, button } = s;
    await camera.hold(0.6);
    await camera.click(button('poolsettings.leave'));
    await camera.until('the question', at('confirm-ok'));
    await camera.hold(1);
    camera.still();
    await confirm(s, 0.8);
    await camera.until('it has left', s.text('poolsettings.left'));
    await camera.hold(2.2);
  },
} satisfies Scene;
