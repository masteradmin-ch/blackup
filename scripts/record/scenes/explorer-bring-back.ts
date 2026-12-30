// Finds a folder that was deleted, and brings it back.
import { confirm, explorerOf, row } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Find and bring back a deleted folder', de: 'Einen gelöschten Ordner finden und zurückholen' },
  from: explorerOf,
  ready: (s) => row(s, 'Garden house').waitFor(),
  play: async (s) => {
    const { camera, at } = s;
    await camera.hold(0.8);
    await camera.type(at('explorer-search'), 'norway');
    const trip = row(s, 'Trip to Norway');
    await camera.until('it is found', trip);
    await camera.hold(0.8);
    await camera.click(trip.getByTestId('file-history'));
    await camera.until('the history opens', at('history-reset').first());
    await camera.hold(0.8);
    camera.still();
    await camera.click(at('history-reset').first());
    await confirm(s, 1.6);
    await camera.until('it is back', at('restore-outcome'));
    await camera.hold(2.2);
  },
} satisfies Scene;
