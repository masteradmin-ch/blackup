// How to read the overview, and the way from it to what needs somebody.
import { twoOffers } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Read the overview', de: 'Die Übersicht lesen' },
  keeps: true,
  prepare: twoOffers,
  from: () => '#/',
  ready: async ({ at, page }) => {
    await at('problems').getByRole('link').waitFor();
    await at('device-board').waitFor();
    await page.waitForTimeout(1500);
  },
  play: async ({ camera, at, world }) => {
    await camera.hold(0.6);
    await camera.moveTo(at('problems').locator('strong'));
    await camera.hold(1.2);
    camera.still();
    await camera.moveTo(at('pool-row-Photos').locator('th'));
    await camera.hold(0.9);
    await camera.moveTo(at(`device-icon-${world.server.id}`));
    await camera.hold(0.9);
    await camera.click(at('problems').getByRole('link'));
    await camera.until('the conflicts', at('conflict-file-offer.md'));
    await camera.hold(2);
  },
} satisfies Scene;
