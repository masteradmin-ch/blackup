// A hub for the window tests: node B backs a pool up, and node A asks it through the real
// `blackup remote-serve`. Only the line between them is a script instead of ssh (as in
// test/integration), and without a borg in the PATH borg.mjs stands in for it.
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { delimiter, dirname, join } from 'node:path';
import { BLACKUP, borgPath, cli, sshPath, type E2ENode } from './cluster';

/** What A calls its hub. No other target can be reached, and the real ssh is never used. */
export const HUB = 'hub.test';

const root = (n: E2ENode) => dirname(n.home);
const downFile = (n: E2ENode) => join(root(n), 'hub-is-down');
const slowFile = (n: E2ENode) => join(root(n), 'hub-is-slow');

const quote = (s: string) => `'${s.replaceAll("'", `'"'"'`)}'`;

function script(path: string, body: string): void {
  writeFileSync(path, `#!/bin/bash\n${body}\n`, { mode: 0o700 });
}

export const realBorg = (): string | undefined =>
  (process.env.PATH ?? '').split(delimiter).map((d) => join(d, 'borg')).find((p) => existsSync(p));

/** The programs that the daemons are configured with; before they start. */
export function writePrograms(a: E2ENode, hub: E2ENode): void {
  const borg = realBorg();
  script(borgPath(hub), borg ? `exec ${quote(borg)} "$@"` : `exec ${quote(process.execPath)} ${quote(join(import.meta.dirname, 'borg.mjs'))} "$@"`);
  // `… -T <target> <command>`: what sshd does with the key of a device on the hub
  script(sshPath(a), `
target="\${@: -2:1}"
if [ "$target" != ${HUB} ]; then echo "ssh: Could not resolve hostname $target: Name or service not known" >&2; exit 255; fi
if [ -e ${quote(downFile(a))} ]; then echo 'ssh: connect to host ${HUB} port 22: Connection refused' >&2; exit 255; fi
request="\${@: -1}"
if [ -e ${quote(slowFile(a))} ] && tr -- -_ +/ <<<"\${request##* }" | base64 -d 2>/dev/null | grep -q '"op":"export"'; then
  while [ -e ${quote(slowFile(a))} ]; do sleep 0.1; done
fi
export BLACKUP_HOME=${quote(hub.home)} SSH_ORIGINAL_COMMAND="\${@: -1}"
exec ${quote(BLACKUP)} remote-serve --device ${quote(a.id)}`);
}

function flag(file: string, on: boolean): void {
  if (on) writeFileSync(file, '');
  else rmSync(file, { force: true });
}
/** The hub cannot be reached. */
export const hubDown = (a: E2ENode, on: boolean) => flag(downFile(a), on);
/** The hub sends no file, so a restore from it goes on until this is over. */
export const hubSlow = (a: E2ENode, on: boolean) => flag(slowFile(a), on);

/** The hub backs pool up when backupNow says so, and never throws anything away. */
export function setUpBackup(hub: E2ENode, pool: string): void {
  const target = join(root(hub), 'backups');
  if (!existsSync(target)) cli(hub, 'backup', 'init', '--target', target);
  cli(hub, 'backup', 'set', '--quiet', '24h', '--max-interval', '48h', '--shrink-guard', '0', '--keep-within', '3650d');
  cli(hub, 'backup', 'enable', pool);
}

export function backupNow(hub: E2ENode, pool: string): void {
  cli(hub, 'backup', 'run', pool);
}

/**
 * A backup from an earlier time, made of the files that fill() writes. Then the hub reads its list of
 * backups again, once for all of them.
 */
export function pastBackups(hub: E2ENode, pool: string, states: { at: Date; fill: (dir: string) => void }[]): void {
  const { lines } = JSON.parse(cli(hub, 'backup', 'env', pool, '--json')) as { lines: string[] };
  for (const { at, fill } of states) {
    const time = at.toISOString().slice(0, 19);
    const dir = mkdtempSync(join(root(hub), 'past-'));
    fill(dir);
    execFileSync('bash', ['-c', `${lines.join('\n')}\nTZ=UTC exec ${quote(borgPath(hub))} create --timestamp ${time} "$BORG_REPO::${pool}-${time}Z" .`],
      { cwd: dir, stdio: ['ignore', 'ignore', 'inherit'] });
    rmSync(dir, { recursive: true, force: true });
  }
  cli(hub, 'backup', 'reindex', pool);
}

/** The Downloads folder of the window. */
export const downloads = (a: E2ENode) => join(root(a), 'Downloads');
export const xdgConfig = (a: E2ENode) => join(root(a), 'xdg-config');
export function writeDownloads(a: E2ENode): void {
  for (const d of [downloads(a), xdgConfig(a)]) mkdirSync(d, { recursive: true });
  writeFileSync(join(xdgConfig(a), 'user-dirs.dirs'), `XDG_DOWNLOAD_DIR="${downloads(a)}"\n`);
}
