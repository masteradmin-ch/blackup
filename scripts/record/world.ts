// Invented devices with invented files, but real daemons: a laptop, a desktop and a home server that keeps
// the backups. Everything lies in a folder of its own and listens on 127.0.0.1 only (see gui/e2e/cluster.ts).
import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, openSync, readFileSync, rmSync, utimesSync, writeFileSync } from 'node:fs';
import { request } from 'node:http';
import { dirname, join } from 'node:path';
import { BLACKUP, cli, createCluster, REPO, sshPath, startDaemon, stopDaemon, waitUp, type E2ENode } from '../../gui/e2e/cluster.ts';
import { backupNow, downloads, HUB, pastBackups, setUpBackup, writeDownloads, writePrograms } from '../../gui/e2e/hub.ts';
import { daysAgo } from '../../gui/e2e/papers.ts';

export { cli, daysAgo, downloads, startDaemon, stopDaemon, waitUp };

const DEVICES = ['laptop', 'desktop', 'home-server'];
/** Every way out of this machine ends here, whatever a daemon would like to ask. */
process.env.HTTPS_PROXY = process.env.HTTP_PROXY = 'http://127.0.0.1:9';

/** A file as it was from a day on. */
export interface Edit { path: string; at: Date; size?: number; text?: string }

const GARDEN = 'Garden house/Planting plan.ods';
const BUDGET = 'budget-2026.ods';
export const OFFER = `# Offer: garden house

- 12 m² floor, larch
- Two windows, one door
- Roof with 80 mm insulation

Price: 8400.00
Valid until the end of January.
`;
/** The states of the pool Documents, the oldest first. A file stays until its next edit or until it is gone. */
const PAST: { backup: Date; edits: Edit[]; gone?: string }[] = [
  { backup: daysAgo(23, 21), edits: [
    { path: GARDEN, size: 18_400, at: daysAgo(23, 17, 40) },
    { path: 'Garden house/Key list.txt', size: 410, at: daysAgo(61, 8, 20) },
    { path: 'Garden house/Paint colours.txt', size: 780, at: daysAgo(47, 15, 55) },
    { path: 'Garden house/Seeds.txt', size: 1_240, at: daysAgo(31, 9, 15) },
    { path: 'Garden house/Shed.pdf', size: 482_000, at: daysAgo(52, 14, 5) },
    { path: 'Invoices/2026-10 Electricity.pdf', size: 96_300, at: daysAgo(58, 10, 12) },
    { path: 'Invoices/2026-11 Electricity.pdf', size: 97_100, at: daysAgo(28, 10, 8) },
    { path: 'Trip to Norway/Cabins.ods', size: 15_200, at: daysAgo(38, 21, 5) },
    { path: 'Trip to Norway/Ferry.pdf', size: 233_000, at: daysAgo(35, 18, 30) },
    { path: 'Trip to Norway/Route.txt', size: 1_730, at: daysAgo(40, 12, 10) },
    { path: BUDGET, size: 24_600, at: daysAgo(27, 18, 20) },
    { path: 'packing-list.txt', text: 'Tent\nSleeping bags\nRain jackets\nMap\n', at: daysAgo(36, 20, 45) },
  ] },
  { backup: daysAgo(9, 21), edits: [
    { path: GARDEN, size: 21_900, at: daysAgo(9, 16, 25) },
    { path: BUDGET, size: 25_100, at: daysAgo(12, 8, 50) },
    { path: 'offer.md', text: OFFER, at: daysAgo(10, 11, 35) },
  ] },
  { backup: daysAgo(2, 21), gone: 'Trip to Norway/', edits: [
    { path: GARDEN, size: 9_800, at: daysAgo(2, 19, 5) },
    { path: BUDGET, size: 26_300, at: daysAgo(3, 10, 41) },
  ] },
];
const NOW = PAST.reduce((files, s) => {
  for (const path of [...files.keys()]) if (s.gone && path.startsWith(s.gone)) files.delete(path);
  for (const e of s.edits) files.set(e.path, e);
  return files;
}, new Map<string, Edit>());
const PHOTOS: Edit[] = ['Lake', 'Mountains', 'Birthday'].flatMap((dir, i) =>
  Array.from({ length: 14 }, (_, n) => ({ path: `${dir}/${dir.toLowerCase()}-${String(n + 1).padStart(2, '0')}.jpg`, size: 300_000 + n * 7_001, at: daysAgo(60 - i * 9, 11, n) })));
const PROJECTS: Edit[] = [
  { path: 'website/index.html', size: 5_200, at: daysAgo(6, 14, 2) },
  { path: 'website/style.css', size: 3_100, at: daysAgo(6, 14, 20) },
  { path: 'bird-box/plan.svg', size: 41_000, at: daysAgo(18, 16, 45) },
  { path: 'bird-box/export.tmp', size: 8_800, at: daysAgo(18, 16, 50) },
];

export function write(dir: string, { path, size = 0, text, at }: Edit): void {
  const file = join(dir, path);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, text ?? createHash('shake256', { outputLength: size }).update(`${path} ${size}`).digest()); // the same for the same file
  utimesSync(file, at, at);
}
/** A folder is as old as the newest file in it, and not of the minute in which it was made up. */
function writeAll(dir: string, files: Edit[]): void {
  for (const f of files) write(dir, f);
  for (const f of files.toSorted((a, b) => +a.at - +b.at)) utimesSync(dirname(join(dir, f.path)), f.at, f.at);
}

export const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
export async function until(what: string, ok: () => boolean): Promise<void> {
  const end = Date.now() + 120_000;
  while (!ok()) {
    if (Date.now() > end) throw new Error(`timed out: ${what}`);
    await new Promise((r) => setTimeout(r, 200));
  }
}

export interface World {
  laptop: E2ENode;
  desktop: E2ENode;
  server: E2ENode;
  /** The icons that the user has picked, by device ID. */
  icons: Record<string, string>;
  /** Real folders, addresses, … and what the window of this device shows instead. */
  shown(node: E2ENode): Record<string, string>;
  /** More of them, for a scene. */
  alsoShown: Record<string, string>;
  /** Of a pool: how the links of the window name it. */
  id(pool: string): string;
  /** The folder of a pool. */
  folder(node: E2ENode, pool: string): string;
  /** A pool of the laptop with these files, also on the other devices given. */
  share(pool: string, files: Edit[], others: E2ENode[]): Promise<void>;
  /** All that have the pool have all of it. */
  synced(pool: string, nodes?: E2ENode[]): Promise<void>;
  /** What is done here happens on the devices without the others knowing until it is over. */
  apart(pool: string, conflicts: number, change: () => void): Promise<void>;
  /** Also done when the world ends. */
  atEnd(what: () => void): void;
  end(): Promise<void>;
}

const running = new Set<() => Promise<void>>();
/** Stops all daemons, for the case that the recording itself breaks off. */
export const endAll = () => Promise.all([...running].map((end) => end()));

/** Says that it is the release before, for the film about the update; record.ts builds it from the present code. */
export const BEFORE = { version: 'v0.7.0', path: join(REPO, 'bin/blackup-before') };
export function startBefore(n: E2ENode): void {
  const log = openSync(join(n.home, 'daemon.log'), 'a');
  // under the name of the usual one, by which stopDaemon finds it
  const p = spawn(BEFORE.path, ['daemon'], { argv0: BLACKUP, env: { ...process.env, BLACKUP_HOME: n.home }, stdio: ['ignore', log, log], detached: true });
  p.unref();
}
/** The line to this device is slow, in KiB/s. */
export function slowDown(n: E2ENode, rate: number): Promise<void> {
  const [, key] = /<apikey>([^<]+)</.exec(readFileSync(join(n.home, 'syncthing/config.xml'), 'utf8'))!;
  return new Promise((done, fail) => {
    const r = request({ socketPath: join(n.home, 'syncthing/gui.sock'), method: 'PATCH', path: '/rest/config/options', headers: { host: 'localhost', 'x-api-key': key!, 'content-type': 'application/json' } },
      (res) => { res.resume(); if (res.statusCode === 200) done(); else fail(new Error(`Syncthing answered ${res.statusCode}`)); });
    r.on('error', fail);
    r.end(JSON.stringify({ maxRecvKbps: rate, limitBandwidthInLan: true }));
  });
}
const denies = (w: World) => join(dirname(w.laptop.home), 'hub-denies');
/** The hub does not know the key of the laptop: sshd refuses it until allowOnHub. */
export function denyOnHub(w: World): void {
  writeFileSync(denies(w), '');
}
/** What scripts/hub/allow-restore.sh does. */
export function allowOnHub(w: World): void {
  rmSync(denies(w));
}
export function configure(n: E2ENode, change: Record<string, unknown>): void {
  const file = join(n.home, 'config.json');
  writeFileSync(file, JSON.stringify({ ...JSON.parse(readFileSync(file, 'utf8')), ...change }));
}

interface PoolLine { id: string; state?: string; completion?: number; conflict_files?: number }
const show = (n: E2ENode, pool: string) => JSON.parse(cli(n, 'pool', 'show', pool, '--json')) as PoolLine;

/** kind: see Scene.world. */
export async function makeWorld(kind: 'home' | 'new'): Promise<World> {
  const nodes = await createCluster(DEVICES.length);
  const [laptop, desktop, server] = nodes as [E2ENode, E2ENode, E2ENode];
  const ends: (() => void)[] = [];
  const end = async () => {
    running.delete(end);
    for (const e of ends) e();
    for (const n of nodes) await stopDaemon(n);
    rmSync(dirname(laptop.home), { recursive: true, force: true });
  };
  running.add(end);
  const members = new Map<string, E2ENode[]>();
  const world: World = {
    laptop, desktop, server, end, alsoShown: {},
    icons: { [laptop.id]: 'laptop', [server.id]: 'server' },
    shown: (n) => ({ ...world.alsoShown, [n.home]: '/home/demo/.local/state/blackup', [n.data]: '/home/demo', [downloads(n)]: '/home/demo/Downloads', [HUB]: 'hub.example.org' }),
    atEnd: (what) => ends.push(what),
    id: (pool) => show(laptop, pool).id,
    folder: (n, pool) => join(n.data, pool),
    share: async (pool, files, others) => {
      const dir = join(laptop.data, pool);
      writeAll(dir, files);
      cli(laptop, 'pool', 'create', pool, '--path', dir);
      for (const n of others) {
        const code = cli(laptop, 'pool', 'invite', pool).trim().split('\n').pop()!.trim();
        cli(n, 'pool', 'join', code, '--path', join(n.data, pool));
      }
      members.set(pool, [laptop, ...others]);
      await world.synced(pool);
    },
    synced: (pool, who = members.get(pool)!) =>
      until(`${pool} is everywhere`, () => who.every((n) => { const p = show(n, pool); return p.state === 'idle' && p.completion === 100; })),
    apart: async (pool, conflicts, change) => {
      cli(desktop, 'pause');
      await until('the desktop has stopped syncing', () => {
        const s = JSON.parse(cli(desktop, 'status', '--json')) as { paused: boolean; pause_change?: string };
        return s.paused && !s.pause_change;
      });
      await sleep(2000); // the laptop looks for changes once a second, and has none left from before
      change();
      await sleep(5000); // until the laptop knows its own
      cli(desktop, 'resume');
      await until('the conflicts have come', () => nodes.every((n) => show(n, pool).conflict_files === conflicts)).catch((e) => {
        for (const n of nodes) console.error(n.name, show(n, pool).conflict_files, cli(n, 'pool', 'history', pool).split('\n').slice(0, 5).join('\n'));
        throw e;
      });
      await world.synced(pool);
    },
  };
  try {
    nodes.forEach((n, i) => configure(n, { device_name: DEVICES[i] }));
    writePrograms(laptop, server);
    writeDownloads(laptop);
    const ssh = readFileSync(sshPath(laptop), 'utf8');
    writeFileSync(sshPath(laptop), ssh.replace('\n', `\nif [ -e '${denies(world)}' ]; then echo '${HUB}: Permission denied (publickey).' >&2; exit 255; fi\n`));
    for (const n of nodes) startDaemon(n);
    for (const n of nodes) await waitUp(n);
    if (kind === 'new') return world;

    await world.share('Documents', [...NOW.values()], [desktop, server]);
    await world.share('Photos', PHOTOS, [desktop, server]);
    await world.share('Projects', PROJECTS, [desktop, server]);
    for (const p of ['Documents', 'Photos', 'Projects']) setUpBackup(server, p);
    const then = new Map<string, Edit>();
    pastBackups(server, 'Documents', PAST.map((s) => {
      if (s.gone) for (const path of [...then.keys()]) if (path.startsWith(s.gone)) then.delete(path);
      for (const e of s.edits) then.set(e.path, e);
      const files = [...then.values()];
      return { at: s.backup, fill: (dir) => writeAll(dir, files) };
    }));
    for (const p of ['Documents', 'Photos', 'Projects']) backupNow(server, p);
    cli(laptop, 'backup', 'remote', 'set', HUB);
    return world;
  } catch (e) {
    await end();
    throw e;
  }
}
