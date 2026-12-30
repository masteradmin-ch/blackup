// Looks at a pool as it was on an earlier day.
import { dayKey } from '../../../gui/e2e/papers.ts';
import { explorerOf, row } from '../steps.ts';
import { daysAgo } from '../world.ts';
import type { Scene } from '../scene.ts';

const DAY = daysAgo(9, 21);

export default {
  title: { en: 'Look at an earlier day', de: 'Einen früheren Tag ansehen' },
  keeps: true,
  from: explorerOf,
  ready: (s) => row(s, 'Garden house').waitFor(),
  play: async (s) => {
    const { camera, at } = s;
    await camera.hold(0.8);
    await camera.click(at('explorer-state'));
    await camera.hold(0.8);
    const day = at(`calendar-day-${dayKey(DAY)}`);
    if (!(await day.isVisible())) await camera.click(at('calendar-previous'));
    await camera.click(day);
    await camera.until('the times of the day', at('calendar-time').first());
    await camera.hold(0.7);
    camera.still();
    await camera.click(at('calendar-time').first());
    await camera.until('the earlier state', at('explorer-past'));
    await camera.until('its list', row(s, 'Trip to Norway'));
    await camera.hold(1);
    await camera.click(row(s, 'Garden house').locator('bdi').first());
    await camera.until('the folder opens', row(s, 'Planting plan.ods'));
    await camera.hold(1.2);
    await camera.click(at('explorer-back-to-now'));
    await at('explorer-past').waitFor({ state: 'detached' });
    await camera.hold(2);
  },
} satisfies Scene;
