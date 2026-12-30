import { spawn, type ChildProcess } from 'node:child_process';
import { rmSync } from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join } from 'node:path';
import { APP, createCluster, readRun, startDaemon, stopDaemon, waitUp, writeRun } from './cluster';
import { writeDownloads, writePrograms, xdgConfig } from './hub';

let driver: ChildProcess | undefined;

export const config: WebdriverIO.Config = {
  runner: 'local',
  specs: ['./specs/**/*.e2e.ts'],
  maxInstances: 1,
  hostname: '127.0.0.1',
  port: 4444,
  capabilities: [{ 'tauri:options': { application: APP } } as WebdriverIO.Capabilities],
  logLevel: 'warn',
  framework: 'mocha',
  reporters: ['spec'],
  mochaOpts: { ui: 'bdd', timeout: 240_000 },
  waitforTimeout: 30_000,

  // Two daemons before the app starts; the GUI talks to node A.
  onPrepare: async () => {
    const nodes = await createCluster(2);
    // Recorded before anything starts, so onComplete cleans up even if this fails.
    writeRun(nodes);
    try {
      writePrograms(nodes[0], nodes[1]);
      writeDownloads(nodes[0]);
      for (const n of nodes) startDaemon(n);
      for (const n of nodes) await waitUp(n);
    } catch (e) {
      try {
        for (const n of nodes) await stopDaemon(n);
        rmSync(dirname(nodes[0].home), { recursive: true, force: true });
      } catch {
        // best effort: the original start error is what matters
      }
      throw e;
    }
  },

  beforeSession: () => {
    const [a] = readRun();
    driver = spawn(join(homedir(), '.cargo/bin/tauri-driver'), [], {
      stdio: [null, process.stdout, process.stderr],
      env: { ...process.env, BLACKUP_HOME: a.home, XDG_CONFIG_HOME: xdgConfig(a) }, // so that Downloads is not that of the person
    });
  },

  afterSession: async () => {
    const d = driver;
    driver = undefined;
    if (!d || d.exitCode !== null || d.signalCode !== null) return;
    const exited = new Promise<void>((res) => d.once('exit', () => res()));
    d.kill();
    let t: NodeJS.Timeout | undefined;
    const timer = new Promise<void>((res) => { t = setTimeout(res, 10_000); });
    await Promise.race([exited, timer]);
    clearTimeout(t);
    if (d.exitCode === null && d.signalCode === null) d.kill('SIGKILL');
  },

  onComplete: async () => {
    const nodes = readRun();
    // stopDaemon also catches daemons the GUI started itself ("Start blackup")
    for (const n of nodes) await stopDaemon(n);
    rmSync(dirname(nodes[0].home), { recursive: true, force: true });
  },
};
