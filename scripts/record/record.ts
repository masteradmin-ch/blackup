// Records the scenes in scenes/ as short films: `make record`, or here `npm run record -- [scene…] [options]`.
// It hands them to a few processes of its own that each set up a world and film in it.
import { execFileSync, spawn } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { parseArgs } from 'node:util';
import { webkit, type Browser } from 'playwright-core';
import { REPO } from '../../gui/e2e/cluster.ts';
import { realBorg } from '../../gui/e2e/hub.ts';
import { Camera, FPS } from './camera.ts';
import type { Lang, Look, Scene, Stage } from './scene.ts';
import { attachShell, type Shell } from './shell.ts';
import { BEFORE, endAll, makeWorld, type World } from './world.ts';

/** As the real window opens (gui/src-tauri/tauri.conf.json). */
const SIZE = { width: 1040, height: 760 };
/** Pixels of the film for one of the page. */
const SCALE = 2;
const AT_ONCE = 3;

const { values: opt, positionals } = parseArgs({
  allowPositionals: true,
  options: {
    lang: { type: 'string', default: 'en,de' },
    theme: { type: 'string', default: 'dark' },
    out: { type: 'string', default: join(REPO, 'out/record') },
    keep: { type: 'boolean', default: false }, // the single pictures too
    worker: { type: 'boolean', default: false }, // films one group, see below
  },
});
const ffmpeg = process.env.FFMPEG ?? 'ffmpeg';
const version = `v${(JSON.parse(readFileSync(join(REPO, 'gui/package.json'), 'utf8')) as { version: string }).version}`;

const texts = async (lang: Lang) => ((await import(join(REPO, `gui/src/lib/i18n/${lang}.ts`))) as Record<Lang, Record<string, string>>)[lang];

interface Film { name: string; lang: Lang; title: string; seconds: number; bytes: number; version: string; cuts: string[] }
const load = async (name: string) => ((await import(`./scenes/${name}.ts`)) as { default: Scene }).default;

/** The colours of the pictures are RGB; players take HD video for BT.709. */
function encode(pictures: string, poster: string, to: string): void {
  const run = (...args: string[]) => execFileSync(ffmpeg, ['-v', 'error', '-y', '-threads', '1', ...args], { stdio: 'inherit' });
  run('-framerate', String(FPS), '-i', join(pictures, '%05d.png'), '-vf', 'scale=out_color_matrix=bt709:out_range=tv',
    '-c:v', 'libx264', '-preset', 'slow', '-crf', '20', '-tune', 'animation', '-threads', '1', '-movflags', '+faststart',
    '-pix_fmt', 'yuv420p', '-colorspace', 'bt709', '-color_primaries', 'bt709', '-color_trc', 'bt709', '-color_range', 'tv', `${to}.mp4`);
  run('-i', poster, '-q:v', '3', `${to}.jpg`);
}

async function film(name: string, scene: Scene, lang: Lang, browser: Browser, world: World): Promise<Film> {
  const look: Look = { theme: opt.theme as Look['theme'], lang, ...scene.look };
  const context = await browser.newContext({ viewport: SIZE, deviceScaleFactor: SCALE, colorScheme: look.theme, locale: look.lang });
  const page = await context.newPage();
  const work = mkdtempSync(join(tmpdir(), 'film-'));
  let shell: Shell | undefined;
  try {
    shell = await attachShell(page, world, world[scene.window ?? 'laptop'], look);
    const camera = new Camera(page, work, { x: SIZE.width * 0.6, y: SIZE.height * 0.93 });
    const dict = await texts(look.lang);
    const words = (key: string, params: Record<string, string | number> = {}) => {
      if (!dict[key]) throw new Error(`the window has no text ${key}`);
      return dict[key].replace(/\{(\w+)\}/g, (_, p: string) => String(params[p]));
    };
    const stage: Stage = {
      page, camera, world, shell, words,
      at: (id) => page.getByTestId(id),
      button: (key) => page.getByRole('button', { name: words(key), exact: true }),
      text: (key, params) => page.getByText(words(key, params), { exact: true }),
    };
    await page.evaluate((h) => { location.hash = h; }, scene.from(world));
    await scene.ready(stage);
    await page.evaluate(() => document.fonts.ready.then(() => {}));
    await camera.start();
    await scene.play(stage);
    if (shell.problems.length > 0) throw new Error(shell.problems.join('\n'));
    mkdirSync(join(opt.out, lang), { recursive: true });
    const to = join(opt.out, lang, name);
    encode(work, camera.file(camera.poster ?? camera.pictures - 1), to);
    return { name, lang, title: scene.title[lang], seconds: Math.round((camera.pictures / FPS) * 10) / 10, bytes: statSync(`${to}.mp4`).size, version, cuts: camera.cuts };
  } catch (e) {
    mkdirSync(join(opt.out, 'failed'), { recursive: true });
    await page.screenshot({ path: join(opt.out, 'failed', `${name}.${lang}.png`) }).catch(() => {});
    throw e;
  } finally {
    shell?.close();
    if (opt.keep) console.error(`pictures: ${work}`);
    else rmSync(work, { recursive: true, force: true });
    await context.close();
  }
}

/** Films the scenes one after the other in one world. Says the films on its output, a line of JSON for each. */
async function worker(names: string[]): Promise<void> {
  const browser = await webkit.launch();
  try {
    const first = await load(names[0]!);
    const world = await makeWorld(first.world ?? 'home');
    try {
      await first.prepare?.(world);
      for (const name of names) {
        const scene = await load(name);
        for (const lang of opt.lang.split(',') as Lang[]) {
          try {
            console.log(JSON.stringify(await film(name, scene, lang, browser, world)));
          } catch (e) {
            console.error(`${name} ${lang}: ${(e as Error).stack ?? e}`);
            process.exitCode = 1;
          }
        }
      }
    } finally {
      await world.end();
    }
  } finally {
    await browser.close();
  }
}

/** Scenes that leave the world as it is share one; each other film gets its own. */
async function groups(names: string[]): Promise<{ names: string[]; lang: string }[]> {
  const shared = new Map<string, string[]>();
  const alone: { names: string[]; lang: string }[] = [];
  for (const name of names) {
    const scene = await load(name);
    if (!scene.keeps) for (const lang of opt.lang.split(',')) alone.push({ names: [name], lang });
    else if (scene.prepare) alone.push({ names: [name], lang: opt.lang });
    else shared.set(scene.world ?? 'home', [...(shared.get(scene.world ?? 'home') ?? []), name]);
  }
  return [...[...shared.values()].map((names) => ({ names, lang: opt.lang })), ...alone];
}

async function main(): Promise<void> {
  const all = readdirSync(join(import.meta.dirname, 'scenes')).map((f) => f.replace('.ts', ''));
  const wanted = positionals.length > 0 ? positionals : all;
  for (const s of wanted) if (!all.includes(s)) throw new Error(`there is no scene ${s}, only ${all.join(', ')}`);
  console.log(`backups by ${realBorg() ?? 'the stand-in gui/e2e/borg.mjs, as there is no borg in the PATH'}`);
  if (wanted.includes('update')) {
    execFileSync('go', ['build', '-ldflags', '-X github.com/masteradmin-ch/blackup/internal/version.Version=' + BEFORE.version, '-o', BEFORE.path, './cmd/blackup'], { cwd: REPO, stdio: 'inherit' });
  }
  const list = join(opt.out, 'films.json');
  const films: Film[] = existsSync(list) ? JSON.parse(readFileSync(list, 'utf8')) : [];
  const todo = await groups(wanted);
  const failed: string[] = [];
  const work = async () => {
    for (let job = todo.shift(); job; job = todo.shift()) {
      const args = ['--import', './register.ts', 'record.ts', '--worker', '--lang', job.lang, '--theme', opt.theme, '--out', opt.out, ...(opt.keep ? ['--keep'] : []), ...job.names];
      const child = spawn(process.execPath, args, { cwd: import.meta.dirname, stdio: ['ignore', 'pipe', 'inherit'] });
      children.add(child);
      for await (const line of createInterface({ input: child.stdout })) {
        const made = JSON.parse(line) as Film;
        films.splice(0, films.length, ...films.filter((f) => f.name !== made.name || f.lang !== made.lang), made);
        films.sort((a, b) => a.name.localeCompare(b.name) || a.lang.localeCompare(b.lang));
        writeFileSync(list, `${JSON.stringify(films, null, 2)}\n`);
        console.log(`${made.lang}/${made.name}: ${made.seconds} s, ${Math.round(made.bytes / 1000)} kB${made.cuts.map((c) => `\n  cut: ${c}`).join('')}`);
      }
      if (child.exitCode === null && child.signalCode === null) await new Promise((r) => child.once('exit', r));
      children.delete(child);
      if (child.exitCode !== 0) failed.push(`${job.names.join(', ')} (${job.lang})`);
    }
  };
  mkdirSync(opt.out, { recursive: true });
  await Promise.all(Array.from({ length: AT_ONCE }, work));
  console.log(`${films.length} films, ${(films.reduce((n, f) => n + f.bytes, 0) / 1e6).toFixed(1)} MB in ${opt.out}`);
  if (failed.length > 0) throw new Error(`not all films were made: ${failed.join('; ')}`);
}

const children = new Set<ReturnType<typeof spawn>>();
for (const s of ['SIGINT', 'SIGTERM', 'uncaughtException', 'unhandledRejection']) {
  process.once(s, (e) => {
    console.error(e);
    for (const c of children) c.kill();
    void endAll().finally(() => process.exit(1));
  });
}
await (opt.worker ? worker(positionals) : main());
