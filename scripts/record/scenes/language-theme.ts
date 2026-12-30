// The window turns dark and speaks the other language.
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Change language and theme', de: 'Sprache und Aussehen ändern' },
  keeps: true,
  look: { theme: 'light', lang: 'en' },
  from: () => '#/settings',
  ready: ({ page }) => page.locator('#lang').waitFor(),
  play: async ({ camera, page }) => {
    await camera.hold(0.8);
    await camera.click(page.locator('label').filter({ has: page.locator('input[name=theme][value=dark]') }));
    await camera.hold(1);
    await camera.choose(page.locator('#lang'), 'de');
    await camera.hold(2.2);
  },
} satisfies Scene;
