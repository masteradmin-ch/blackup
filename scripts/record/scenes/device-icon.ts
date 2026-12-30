// Gives a device another icon, and the first one again.
import { allFine } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Choose an icon for a device', de: 'Ein Symbol für ein Gerät wählen' },
  keeps: true,
  from: () => '#/',
  ready: (s) => allFine(s, 9),
  play: async ({ camera, at, page, text, world }) => {
    const icon = at(`device-icon-${world.desktop.id}`);
    const pick = async (key: string) => {
      await camera.click(icon);
      await camera.hold(0.5);
      camera.still();
      await camera.click(page.getByRole('menu').locator(text(key)));
    };
    await camera.hold(0.6);
    await pick('board.icon.server');
    await camera.hold(1.1);
    await pick('board.icon.desktop');
    await camera.hold(2);
  },
} satisfies Scene;
