// Gets an earlier version of a file back, beside the one of now.
import { explorerOf, openHistory, row } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'An older version as a copy', de: 'Eine ältere Version als Kopie' },
  from: explorerOf,
  ready: (s) => row(s, 'Garden house').waitFor(),
  play: async (s) => {
    const { camera, at } = s;
    await camera.hold(0.8);
    await camera.click(row(s, 'Garden house').locator('bdi').first());
    await camera.until('the folder opens', row(s, 'Planting plan.ods'));
    await camera.hold(0.6);
    const versions = await openHistory(s, 'Planting plan.ods');
    await camera.click(versions.nth(1).getByTestId('history-copy'));
    await camera.until('the copy is made', at('restore-outcome'));
    await camera.hold(1.8);
    await camera.click(at('restore-dismiss'));
    const copy = row(s, 'Planting plan_');
    await camera.until('the copy is in the list', copy);
    await camera.moveTo(copy.locator('bdi').first());
    await camera.hold(1.8);
  },
} satisfies Scene;
