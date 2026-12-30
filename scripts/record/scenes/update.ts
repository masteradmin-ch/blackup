// Installs a new version from the window. The old daemon is real and so is the new one that takes its
// place; only the download from GitHub is not, whose steps come as `blackup update --json` tells them.
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { allFine } from '../steps.ts';
import { BEFORE, configure, startBefore, startDaemon, stopDaemon, waitUp } from '../world.ts';
import type { Scene } from '../scene.ts';

const OLD = BEFORE.version;

export default {
  title: { en: 'Update blackup', de: 'blackup aktualisieren' },
  prepare: async (w) => {
    await stopDaemon(w.laptop);
    const { version } = JSON.parse(readFileSync(join(import.meta.dirname, '../../../gui/package.json'), 'utf8')) as { version: string };
    // what the daily check has left; the next one is due in a day
    const at = new Date(Date.now() - 2 * 3_600_000).toISOString();
    writeFileSync(join(w.laptop.home, 'update.json'), JSON.stringify({ latest: `v${version}`, checked_at: at, tried_at: at }));
    configure(w.laptop, { update_check: true });
    startBefore(w.laptop);
    await waitUp(w.laptop);
  },
  from: () => '#/',
  ready: async (s) => {
    const { shell, world, page } = s;
    const now = shell.version;
    shell.version = OLD.slice(1);
    shell.mayBreak = true;
    shell.answers.run_update = () => {
      const to = `v${now}`;
      const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
      const say = (step: string, text: string, more = {}) => shell.emit('update-progress', { step, text, ...more });
      void (async () => {
        say('check', 'Looking for the latest version');
        await wait(900);
        say('download', `Downloading ${to}`);
        await wait(1500);
        say('verify', 'Checking the files');
        await wait(900);
        say('install', `Installing ${to}`);
        await wait(700);
        say('restart', 'Restarting the daemon');
        await stopDaemon(world.laptop);
        startDaemon(world.laptop);
        say('wait', `Waiting for ${to} to answer`);
        await waitUp(world.laptop);
        say('done', `Updated blackup ${OLD} to ${to}. The daemon runs the new version.`, { from: OLD, to, daemon: 'restarted' });
      })().catch((e) => shell.problems.push(String(e)));
      return true;
    };
    shell.answers.restart_window = () => {
      shell.version = now; // from when the window is loaded again, in play
      return null;
    };
    await page.reload(); // with the version of before
    await s.at('update-now').waitFor();
    await allFine(s, 9);
  },
  play: async (s) => {
    const { camera, at } = s;
    await camera.hold(1);
    camera.still();
    await camera.click(at('update-now'));
    await camera.until('the update runs', at('update-running'));
    for (const step of ['download', 'verify', 'install', 'restart', 'wait']) {
      await camera.until(step, s.text(`update.step.${step}`).or(at('restart-window')));
      await camera.hold(0.2);
    }
    await camera.until('it is installed', at('restart-window'));
    await camera.hold(0.8);
    await camera.click(at('restart-window'));
    await s.page.reload();
    await camera.reopened(at('device-board'));
    await camera.click(at('nav-settings'));
    await camera.until('the settings', at('versions').locator('dd').nth(2));
    await camera.moveTo(at('versions').locator('dd').nth(1));
    await camera.hold(2);
  },
} satisfies Scene;
