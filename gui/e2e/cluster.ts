// Test daemons for the GUI end-to-end tests: own BLACKUP_HOME per node under
// one temp root, loopback only, no discovery/relays (like test/integration).
import { execFileSync, spawn } from 'node:child_process';
import { mkdirSync, mkdtempSync, openSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { basename, dirname, join, resolve } from 'node:path';

export interface E2ENode {
  name: string;
  home: string;
  data: string;
  id: string;
  port: number;
  pid?: number;
}

export const REPO = resolve(import.meta.dirname, '../..');
export const BLACKUP = join(REPO, 'bin/blackup');
export const APP = join(REPO, 'gui/src-tauri/target/debug/blackup-gui');
const RUN_FILE = join(import.meta.dirname, '.run/cluster.json');

/** Programs in place of ssh and borg, which hub.ts writes: A asks B as its hub, and B makes the backups. */
export const sshPath = (n: E2ENode) => join(dirname(n.home), 'ssh');
export const borgPath = (n: E2ENode) => join(dirname(n.home), 'borg');

export function buildConfigs(nodes: E2ENode[]): Record<string, unknown>[] {
  return nodes.map((n, i) => ({
    device_name: `e2e-${n.name}`,
    default_pool_dir: n.data,
    listen_addresses: [`tcp://127.0.0.1:${n.port}`],
    disable_global_discovery: true,
    disable_local_discovery: true,
    disable_relays: true,
    disable_nat: true,
    update_check: false, // tests must not ask GitHub
    peer_addresses: Object.fromEntries(
      nodes.filter((o) => o !== n).map((o) => [o.id, [`tcp://127.0.0.1:${o.port}`]]),
    ),
    restore_dir: join(n.home, 'restore'), // Task 100 restores into it
    reconcile_interval_s: 2,
    join_probe_timeout_s: 20,
    join_ban_s: 5,
    join_reject_after_s: 20,
    fs_watcher_delay_s: 1,
    reconnect_interval_s: 2,
    notify_tick_s: 1,
    ...(i === 0 ? { ssh_path: sshPath(n) } : { borg_path: borgPath(n), backup_tick_s: 1 }),
  }));
}

function freePort(): Promise<number> {
  return new Promise((res, rej) => {
    const s = createServer();
    s.once('error', rej);
    s.listen(0, '127.0.0.1', () => {
      const port = (s.address() as { port: number }).port;
      s.close(() => res(port));
    });
  });
}

export async function createCluster(
  n: number,
  root = mkdtempSync(join(tmpdir(), 'bkgui')),
): Promise<E2ENode[]> {
  const nodes: E2ENode[] = [];
  for (let i = 0; i < n; i++) {
    const name = String.fromCharCode(65 + i);
    const home = join(root, `home-${name}`);
    const data = join(root, `data-${name}`);
    mkdirSync(data, { recursive: true });
    const st = join(home, 'syncthing');
    execFileSync('syncthing', ['generate', `--home=${st}`], { stdio: 'ignore' });
    const id = execFileSync('syncthing', ['device-id', `--home=${st}`]).toString().trim();
    nodes.push({ name, home, data, id, port: await freePort() });
  }
  buildConfigs(nodes).forEach((cfg, i) => {
    writeFileSync(join(nodes[i].home, 'config.json'), JSON.stringify(cfg, null, 2), { mode: 0o600 });
    // GUI settings for this home (Task 87 reads $BLACKUP_HOME/gui/gui.json)
    mkdirSync(join(nodes[i].home, 'gui'), { recursive: true, mode: 0o700 });
    writeFileSync(
      join(nodes[i].home, 'gui/gui.json'),
      JSON.stringify({
        blackup_path: BLACKUP,
        autostart: false,
        notify_alarms: false,
        notify_conflicts: false,
        language: 'en',
      }),
      { mode: 0o600 },
    );
  });
  return nodes;
}

const env = (n: E2ENode) => ({ ...process.env, BLACKUP_HOME: n.home });

export function startDaemon(n: E2ENode): number {
  const log = openSync(join(n.home, 'daemon.log'), 'a');
  const p = spawn(BLACKUP, ['daemon'], { env: env(n), stdio: ['ignore', log, log], detached: true });
  p.unref();
  n.pid = p.pid;
  return p.pid!;
}

export function cli(n: E2ENode, ...args: string[]): string {
  return execFileSync(BLACKUP, args, { env: env(n), timeout: 60_000 }).toString();
}

export async function waitUp(n: E2ENode, ms = 90_000): Promise<void> {
  const end = Date.now() + ms;
  for (;;) {
    try {
      cli(n, 'status');
      return;
    } catch (e) {
      if (Date.now() > end) throw new Error(`daemon ${n.name} not up: ${e}`);
      await new Promise((r) => setTimeout(r, 500));
    }
  }
}

/**
 * Processes whose environment carries BLACKUP_HOME=home: the blackup daemons
 * (also those the GUI started) and, unless daemonsOnly, the Syncthing children
 * they spawned (they inherit the environment). The GUI itself and the driver
 * processes carry the variable too and are never matched.
 */
export function pidsByHome(home: string, daemonsOnly = true): number[] {
  const out: number[] = [];
  for (const d of readdirSync('/proc')) {
    if (!/^\d+$/.test(d)) continue;
    try {
      const envs = readFileSync(`/proc/${d}/environ`).toString().split('\0');
      if (!envs.includes(`BLACKUP_HOME=${home}`)) continue;
      const argv = readFileSync(`/proc/${d}/cmdline`).toString().split('\0');
      const daemon = argv[0] === BLACKUP && argv[1] === 'daemon';
      const syncthing = basename(argv[0]) === 'syncthing';
      if (daemon || (!daemonsOnly && syncthing)) out.push(Number(d));
    } catch {
      // process gone or not ours
    }
  }
  return out;
}

export function killByHome(home: string, signal: NodeJS.Signals = 'SIGTERM'): void {
  // SIGTERM lets the daemon stop its Syncthing itself; a SIGKILL would orphan
  // it, so the hard path hits the Syncthing processes directly as well.
  for (const pid of pidsByHome(home, signal !== 'SIGKILL')) {
    try {
      process.kill(pid, signal);
    } catch {
      // already gone
    }
  }
}

export async function stopDaemon(n: E2ENode, ms = 30_000): Promise<void> {
  killByHome(n.home);
  const end = Date.now() + ms;
  while (pidsByHome(n.home, false).length > 0) {
    if (Date.now() > end) {
      killByHome(n.home, 'SIGKILL');
      return;
    }
    await new Promise((r) => setTimeout(r, 250));
  }
}

export function writeRun(nodes: E2ENode[]): void {
  mkdirSync(join(import.meta.dirname, '.run'), { recursive: true });
  writeFileSync(RUN_FILE, JSON.stringify(nodes));
}

export function readRun(): E2ENode[] {
  return JSON.parse(readFileSync(RUN_FILE, 'utf8'));
}
