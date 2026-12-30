// Saves a copy of a whole pool as it was on an earlier day.
import { dayKey } from '../../../gui/e2e/papers.ts';
import { explorerOf } from '../steps.ts';
import { daysAgo } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'A copy of the whole pool', de: 'Eine Kopie des ganzen Pools' },
  from: explorerOf,
  ready: async ({ at, page }) => {
    await at('explorer-state').click();
    const day = at(`calendar-day-${dayKey(daysAgo(9, 21))}`);
    await page.waitForTimeout(300);
    if (!(await day.isVisible())) await at('calendar-previous').click();
    await day.click();
    await at('calendar-time').first().click();
    await at('explorer-past').waitFor();
    await at('folder-copy').waitFor();
  },
  play: async ({ camera, at }) => {
    await camera.hold(1.6);
    await camera.click(at('folder-copy'));
    await camera.until('it is saved', at('restore-outcome'));
    await camera.hold(2.4);
  },
} satisfies Scene;
