// Puts a folder back to how it was on an earlier day.
import { dayKey } from '../../../gui/e2e/papers.ts';
import { confirm, explorerOf, row } from '../steps.ts';
import { daysAgo } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Reset a folder', de: 'Einen Ordner zurücksetzen' },
  from: explorerOf,
  ready: async (s) => {
    const { at, page } = s;
    await at('explorer-state').click();
    const day = at(`calendar-day-${dayKey(daysAgo(9, 21))}`);
    await page.waitForTimeout(300);
    if (!(await day.isVisible())) await at('calendar-previous').click();
    await day.click();
    await at('calendar-time').first().click();
    await at('explorer-past').waitFor();
    await row(s, 'Garden house').locator('bdi').first().click();
    await row(s, 'Planting plan.ods').waitFor();
  },
  play: async (s) => {
    const { camera, at } = s;
    await camera.hold(1.2);
    await camera.click(at('folder-reset'));
    await camera.until('the question', at('confirm-ok'));
    await camera.hold(1.5);
    camera.still();
    await confirm(s, 1.5);
    await camera.until('it is reset', at('restore-outcome'));
    await camera.hold(2.2);
  },
} satisfies Scene;
