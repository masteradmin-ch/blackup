// What does the desktop still lack?
import { pageOf } from '../steps.ts';
import { daysAgo, slowDown, write } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'What is missing on a device?', de: 'Was fehlt auf einem Gerät?' },
  keeps: true,
  prepare: async (w) => {
    // a slow line to the desktop, so that something is on its way for as long as the films need
    await slowDown(w.desktop, 200);
    for (let i = 1; i <= 34; i++) write(w.folder(w.laptop, 'Photos'), { path: `Winter/winter-${String(i).padStart(2, '0')}.jpg`, size: 1_900_000 + i * 31_000, at: daysAgo(1, 15, i) });
    await new Promise((r) => setTimeout(r, 3000));
    await w.synced('Photos', [w.laptop, w.server]);
    await new Promise((r) => setTimeout(r, 2000));
  },
  from: pageOf('Photos'),
  ready: ({ at }) => at('members').waitFor(),
  play: async ({ camera, at, page, world }) => {
    await camera.hold(1);
    await camera.click(at('pool-activity'));
    await camera.until('the activity', at('tab-pending'));
    await camera.hold(0.6);
    await camera.click(at('tab-pending'));
    await camera.until('what is waiting', page.locator('#pdev'));
    await camera.hold(0.6);
    await camera.choose(page.locator('#pdev'), world.desktop.id);
    await camera.until('what the desktop lacks', page.getByText('winter-').first());
    await camera.hold(2.2);
  },
} satisfies Scene;
