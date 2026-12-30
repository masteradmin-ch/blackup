// Stands in for borg where the window tests run without it: `node borg.mjs <arguments of borg>`.
// It knows only the calls and answers of internal/borg/exec.go, and keeps a plain copy of the files
// for each archive. No encryption, no deduplication, no locks. What borg really does is tested by
// test/integration; with a borg in the PATH the window tests use that one (see hub.ts).
import { execFileSync } from 'node:child_process';
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, readlinkSync, renameSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

const [command, ...rest] = process.argv.slice(2);
/** All options of internal/borg/exec.go and of pastBackups in hub.ts: first those with a value. */
const VALUED = ['--exclude', '--timestamp', '--keep-within', '--keep-daily', '--keep-weekly', '--keep-monthly'];
const ALONE = ['--json', '--json-lines', '--log-json', '--list', '--encryption=repokey-blake2', '--make-parent-dirs', '--paper'];
const options = {};
const words = [];
for (let i = 0; i < rest.length; i++) {
  if (rest[i] === '--') {
    words.push(...rest.slice(i + 1));
    break;
  }
  if (VALUED.includes(rest[i])) options[rest[i]] = rest[++i];
  else if (rest[i].startsWith('-') && rest[i] !== '-' && !ALONE.includes(rest[i])) fail('CommandError', `the stand-in for borg does not know the option ${rest[i]}`);
  else if (!ALONE.includes(rest[i])) words.push(rest[i]);
}
if (command === 'key') words.shift(); // "key export"

/** Ends like borg: the last line of the log names the error. */
function fail(msgid, message) {
  process.stderr.write(`${JSON.stringify({ type: 'log_message', levelname: 'ERROR', name: 'borg.archiver', msgid, message })}\n`);
  process.exit(2);
}

const [repo = '', archive = ''] = (words[0] || process.env.BORG_REPO || '').split('::');
const dirOf = (name) => join(repo, name);
if (command !== 'init' && !existsSync(join(repo, 'config'))) fail('Repository.DoesNotExist', `Repository ${repo} does not exist.`);

const two = (n, width = 2) => String(n).padStart(width, '0');
/** A time as borg writes it: without a zone, and blackup asks for UTC. */
const stamp = (ns) => `${new Date(Number(ns / 1_000_000n)).toISOString().slice(0, 19)}.${two((ns / 1000n) % 1_000_000n, 6)}`;
const archives = () => readdirSync(repo, { withFileTypes: true }).filter((d) => d.isDirectory() && !d.name.startsWith('.'))
  .map((d) => ({ name: d.name, time: readFileSync(join(repo, d.name, 'time'), 'utf8') }))
  .sort((a, b) => (a.time < b.time ? -1 : a.time > b.time ? 1 : 0));
const files = () => {
  if (!existsSync(dirOf(archive))) fail('Archive.DoesNotExist', `Archive ${archive} does not exist`);
  return join(dirOf(archive), 'files');
};

function* items(root, path = '') {
  for (const name of readdirSync(join(root, path)).sort()) {
    const at = path ? `${path}/${name}` : name;
    const s = lstatSync(join(root, at), { bigint: true });
    const type = s.isDirectory() ? 'd' : s.isSymbolicLink() ? 'l' : '-';
    yield { type, path: at, size: type === '-' ? Number(s.size) : 0, mtime: stamp(s.mtimeNs), linktarget: type === 'l' ? readlinkSync(join(root, at)) : '' };
    if (type === 'd') yield* items(root, at);
  }
}

function create() {
  if (existsSync(dirOf(archive))) fail('Archive.AlreadyExists', `Archive ${archive} already exists`);
  const from = resolve(words[1]);
  const work = mkdtempSync(join(repo, '.work-'));
  mkdirSync(join(work, 'files'));
  const top = readdirSync(from).filter((n) => !['.stfolder', '.stversions', '.stignore'].includes(n));
  if (top.length > 0) execFileSync('cp', ['-a', '--', ...top.map((n) => join(from, n)), join(work, 'files')]);
  execFileSync('find', [join(work, 'files'), '(', '-name', '.syncthing.*.tmp', '-o', '-name', '~syncthing~*.tmp', ')', '-delete']);
  const given = options['--timestamp'];
  writeFileSync(join(work, 'time'), given ? `${given.slice(0, 19)}.000000` : stamp(BigInt(Date.now()) * 1_000_000n));
  const size = [...items(join(work, 'files'))].filter((i) => i.type === '-').map((i) => i.size);
  const bytes = size.reduce((a, b) => a + b, 0);
  renameSync(work, dirOf(archive));
  console.log(JSON.stringify({ archive: { name: archive, stats: { nfiles: size.length, original_size: bytes, compressed_size: bytes, deduplicated_size: bytes } } }));
}

switch (command) {
  case 'init':
    if (existsSync(join(repo, 'config'))) fail('Repository.AlreadyExists', `A repository already exists at ${repo}.`);
    mkdirSync(repo, { recursive: true, mode: 0o700 });
    writeFileSync(join(repo, 'config'), '[repository]\n');
    break;
  case 'create':
    create();
    break;
  case 'list':
    if (archive) for (const i of items(files())) console.log(JSON.stringify(i));
    else console.log(JSON.stringify({ archives: archives().map((a) => ({ ...a, archive: a.name, barchive: a.name, start: a.time })) }));
    break;
  case 'export-tar': {
    const root = files();
    const paths = words.slice(2).map((p) => p.replace(/^pp:/, '')).filter((p) => lstatSync(join(root, p), { throwIfNoEntry: false }));
    // GNU's format has whole seconds, the least that blackup has to cope with
    const names = paths.length > 0 ? paths : words.length > 2 ? [] : readdirSync(root);
    execFileSync('tar', ['--format=gnu', '--sort=name', '-C', root, '-cf', '-', '--files-from=/dev/null', '--', ...names], { stdio: ['ignore', 'inherit', 'inherit'] });
    break;
  }
  case 'info':
    console.log(JSON.stringify({ cache: { stats: { unique_csize: 0 } } }));
    break;
  case 'key':
    console.log('stand-in: no key');
    break;
  case 'prune': // the tests keep everything
  case 'compact':
  case 'break-lock':
    break;
  default:
    fail('CommandError', `the stand-in for borg does not know "${command}"`);
}
