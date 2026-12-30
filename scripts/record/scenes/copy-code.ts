// Copies the invite code of a pool.
import { pageOf } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Copy the invite code', de: 'Den Einladungscode kopieren' },
  keeps: true,
  from: pageOf('Documents', '/invite'),
  ready: async ({ at, page }) => {
    await at('invite-code').waitFor();
    await page.waitForFunction(() => document.querySelector<HTMLTextAreaElement>('[data-testid="invite-code"]')?.value.startsWith('BLK1-'));
  },
  play: async ({ camera, at }) => {
    await camera.hold(1.7);
    await camera.click(at('invite-copy'));
    await camera.until('it is copied', at('invite-copied'));
    await camera.hold(2.2);
  },
} satisfies Scene;
