// A pool with a past, for the tests of the explorer: four backups from earlier days, one of now, what
// Syncthing kept on both devices, and something deleted. Every time is made of the days before today
// in the zone of this machine, so nothing depends on where and when the tests run.
import { mkdirSync, readFileSync, rmSync, symlinkSync, utimesSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { cli, type E2ENode } from './cluster';
import { backupNow, HUB, pastBackups, setUpBackup } from './hub';

export function daysAgo(days: number, hour: number, minute = 0): Date {
  const now = new Date();
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() - days, hour, minute);
}

const two = (n: number) => String(n).padStart(2, '0');
/** 2026-12-20, as in the test IDs of the calendar. */
export const dayKey = (d: Date) => `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
/** _2026-12-20_10-41, as in the name of a copy. */
export const stamp = (d: Date) => `_${dayKey(d)}_${two(d.getHours())}-${two(d.getMinutes())}`;

export const OLD = daysAgo(40, 10);
export const MORNING = daysAgo(3, 10);
export const AFTERNOON = daysAgo(3, 15);
export const YESTERDAY = daysAgo(1, 12);

/** When the versions of budget.ods were made, the newest first. */
export const BUDGETS = [{ at: daysAgo(1, 18, 20), text: 'budget, third and longest\n' }, { at: daysAgo(4, 9, 30), text: 'budget, second\n' }, { at: daysAgo(41, 9, 5), text: 'budget 1\n' }] as const;
export const NOTES = [{ at: daysAgo(1, 22, 10), text: 'notes as they are now\n' }, { at: daysAgo(5, 8, 15), text: 'first notes\n' }] as const;
export const LOST = { at: daysAgo(6, 11, 45), text: 'deleted by mistake\n' };
/** More than the 500 that the list shows at first. */
export const MANY = 520;

export function put(dir: string, path: string, text: string, at?: Date): void {
  const file = join(dir, path);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, text);
  if (at) utimesSync(file, at, at);
}

export const read = (path: string): string | null => {
  try {
    return readFileSync(path, 'utf8');
  } catch {
    return null;
  }
};

/** Waits for something outside of the window. */
export async function until(what: string, ok: () => boolean, ms = 120_000): Promise<void> {
  const end = Date.now() + ms;
  while (!ok()) {
    if (Date.now() > end) throw new Error(`timed out: ${what}`);
    await new Promise((r) => setTimeout(r, 200));
  }
}

function letters(dir: string, anna: string, at: Date): void {
  put(dir, 'letters/anna.txt', anna, at);
  put(dir, 'letters/2025/tax.txt', 'tax\n', daysAgo(60, 12));
}
function plans(dir: string): void {
  put(dir, 'plans/garden.txt', 'garden\n', daysAgo(50, 12));
  put(dir, 'plans/house/roof.txt', 'roof\n', daysAgo(45, 12));
}

/** id: how the links of the window name the pool. */
export interface Papers { name: string; id: string; dirA: string; dirB: string }

/** The pool, on A and on B, which is its hub. A does not know the hub yet. */
export async function makePapers(A: E2ENode, B: E2ENode, name: string): Promise<Papers> {
  const [dirA, dirB] = [join(A.data, name), join(B.data, name)];
  put(dirA, 'budget.ods', BUDGETS[0].text, BUDGETS[0].at);
  put(dirA, 'notes.txt', NOTES[1].text, NOTES[1].at);
  put(dirA, 'lost.txt', LOST.text, LOST.at);
  letters(dirA, 'Dear Anna, this is the third letter\n', daysAgo(2, 17));
  put(dirA, 'letters/ben.txt', 'Dear Ben\n', daysAgo(2, 18));
  put(dirA, 'Straßenpläne für Zürich/Übersicht #1 100%.txt', 'map\n', daysAgo(7, 12));
  for (let i = 1; i <= MANY; i++) put(dirA, `many/file-${String(i).padStart(3, '0')}.txt`, `${i}\n`, daysAgo(8, 12));

  cli(A, 'pool', 'create', name, '--path', dirA);
  const code = cli(A, 'pool', 'invite', name).trim().split('\n').pop()!.trim();
  cli(B, 'pool', 'join', code, '--path', dirB);
  const last = `many/file-${MANY}.txt`;
  await until('B has all files', () => read(join(dirB, 'notes.txt')) === NOTES[1].text && read(join(dirB, last)) !== null && inSync(A, name) && inSync(B, name));
  put(dirB, 'notes.txt', NOTES[0].text, NOTES[0].at); // A keeps the first
  await until('A has the new notes', () => read(join(dirA, 'notes.txt')) === NOTES[0].text);

  setUpBackup(B, name);
  pastBackups(B, name, [
    { at: OLD, fill: (d) => {
      put(d, 'budget.ods', BUDGETS[2].text, BUDGETS[2].at);
      letters(d, 'Dear Anna\n', OLD);
      symlinkSync('/etc/hostname', join(d, 'letters/elsewhere')); // may not come back
      plans(d);
    } },
    { at: MORNING, fill: (d) => { put(d, 'budget.ods', BUDGETS[1].text, BUDGETS[1].at); letters(d, 'Dear Anna\n', OLD); plans(d); } },
    { at: AFTERNOON, fill: (d) => { put(d, 'budget.ods', BUDGETS[1].text, BUDGETS[1].at); letters(d, 'Dear Anna, once more\n', daysAgo(3, 14)); plans(d); } },
    { at: YESTERDAY, fill: (d) => { put(d, 'budget.ods', BUDGETS[1].text, BUDGETS[1].at); letters(d, 'Dear Anna, once more\n', daysAgo(3, 14)); } },
  ]);
  backupNow(B, name);
  const second = Math.floor(Date.now() / 1000);
  await until('a later second, in which kept versions are newer than the backup', () => Math.floor(Date.now() / 1000) > second);
  rmSync(join(dirA, 'lost.txt')); // B keeps it
  await until('B has deleted it too', () => read(join(dirB, 'lost.txt')) === null);
  return { name, id: show(A, name).id, dirA, dirB };
}

interface PoolLine { id: string; name: string; state?: string; completion?: number }
const show = (n: E2ENode, name: string) => JSON.parse(cli(n, 'pool', 'show', name, '--json')) as PoolLine;
const inSync = (n: E2ENode, name: string) => {
  const p = show(n, name);
  return p.state === 'idle' && p.completion === 100;
};

export function knowHub(A: E2ENode): void {
  cli(A, 'backup', 'remote', 'set', HUB);
}
export function forgetHub(A: E2ENode): void {
  cli(A, 'backup', 'remote', 'clear');
}
