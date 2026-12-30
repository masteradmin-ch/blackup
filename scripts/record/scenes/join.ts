// The second device joins a pool with the code of the first.
import { cli, daysAgo, slowDown } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Join a pool on the second device', de: 'Auf dem zweiten Gerät beitreten' },
  world: 'new',
  window: 'desktop',
  prepare: async (w) => {
    await w.share('Documents', [
      { path: 'budget-2026.ods', size: 26_300, at: daysAgo(3, 10, 41) },
      { path: 'offer.md', size: 900, at: daysAgo(10, 11, 35) },
      { path: 'packing-list.txt', size: 940, at: daysAgo(36, 20, 45) },
      { path: 'Garden house/Shed.pdf', size: 5_200_000, at: daysAgo(52, 14, 5) },
    ], [w.server]);
    await slowDown(w.desktop, 1000); // so that one sees the files come
  },
  from: () => '#/',
  ready: ({ at }) => at('overview-join').waitFor(),
  play: async (s) => {
    const { camera, at, world } = s;
    const code = cli(world.laptop, 'pool', 'invite', 'Documents').trim().split('\n').pop()!.trim();
    await camera.hold(1);
    await camera.click(at('overview-join'));
    await camera.until('the form', at('join-code'));
    await camera.paste(at('join-code'), code);
    await camera.click(at('join-submit'));
    await camera.until('the pool opens', at('pool-state'));
    await camera.hold(0.5);
    await camera.until('the other devices are known', s.page.getByText('laptop'));
    await camera.hold(1);
    await camera.until('everything has come', at('pool-state').filter({ hasText: s.words('board.ok') }));
    await camera.hold(2);
  },
} satisfies Scene;
