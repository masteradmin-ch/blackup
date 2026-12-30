// Saves an earlier version in a folder outside of the pool. The dialog that picks it belongs to the system.
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { explorerOf, row } from '../steps.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Save an earlier version elsewhere', de: 'Eine frühere Version woanders speichern' },
  prepare: (w) => { mkdirSync(join(w.laptop.data, 'Desktop')); },
  from: explorerOf,
  ready: async (s) => {
    s.shell.pick = '/home/demo/Desktop';
    await row(s, 'budget-2026.ods').getByTestId('file-history').click();
    await s.at('history-entry').nth(2).waitFor();
  },
  play: async (s) => {
    const { camera, at } = s;
    await camera.hold(1.6);
    await camera.click(at('history-entry').nth(1).getByTestId('history-elsewhere'));
    await camera.until('it is saved', at('restore-outcome'));
    await camera.moveTo(row(s, 'Invoices')); // away from the message
    await camera.hold(2);
  },
} satisfies Scene;
