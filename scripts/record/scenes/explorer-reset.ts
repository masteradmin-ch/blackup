// Puts a file back to an earlier version.
import { confirm, explorerOf, openHistory, row } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Reset a file to an earlier version', de: 'Eine Datei zurücksetzen' },
  from: explorerOf,
  ready: async (s) => {
    await row(s, 'budget-2026.ods').getByTestId('file-history').click();
    await s.at('history-entry').nth(2).waitFor();
  },
  play: async (s) => {
    const { camera, at } = s;
    await camera.hold(1);
    await camera.click(at('history-entry').nth(1).getByTestId('history-reset'));
    await camera.until('the question', at('confirm-ok'));
    await camera.hold(1);
    camera.still();
    await confirm(s, 1.2);
    await camera.until('it is reset', at('restore-outcome'));
    await camera.hold(2.2);
  },
} satisfies Scene;
