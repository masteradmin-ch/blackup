// blackup does not run on this device: starts it.
import { allFine } from '../steps.ts';
import { startDaemon, stopDaemon, waitUp } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Start blackup again', de: 'blackup wieder starten' },
  prepare: (w) => stopDaemon(w.laptop),
  from: () => '#/',
  ready: async ({ at, shell, world }) => {
    shell.mayBreak = true;
    shell.answers.start_daemon = async () => {
      startDaemon(world.laptop);
      await new Promise((r) => setTimeout(r, 1000)); // so long the shell looks whether it ends again
      return 'spawn';
    };
    await at('start-daemon').waitFor();
  },
  play: async (s) => {
    const { camera, at, world, text } = s;
    await camera.hold(1.6);
    camera.still();
    await camera.click(at('start-daemon').first());
    await camera.until('blackup runs', at('device-board'));
    await waitUp(world.laptop);
    await camera.until('everything is fine', text('status.ok').first());
    await allFine(s, 9);
    await camera.hold(2.2);
  },
} satisfies Scene;
