// Takes the place of the Rust shell (gui/src-tauri): the built window runs in a browser, and what it asks
// goes to a real daemon through its socket. Only what the shell itself answers is made up here, and a
// command that is not known fails the recording, so that nothing is shown that nobody has answered.
import { existsSync, lstatSync, readFileSync, statSync } from 'node:fs';
import { request } from 'node:http';
import { extname, join } from 'node:path';
import type { Page } from 'playwright-core';
import { REPO, type E2ENode } from '../../gui/e2e/cluster.ts';
import type { Look } from './scene.ts';
import { downloads, type World } from './world.ts';

const ORIGIN = 'http://blackup.localhost';
const DIST = join(REPO, 'gui/dist');
const MIME: Record<string, string> = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.woff2': 'font/woff2' };
/** How long the shell waits before it looks for the daemon again (gui/src-tauri/src/watch.rs). */
const AGAIN_MS = [500, 1000, 2000, 4000, 8000, 10_000];

/** What the window has of Tauri. */
function tauri(): void {
  const callbacks = new Map<number, (m: unknown) => void>();
  let last = 0;
  Object.assign(window, {
    __toWindow: (id: number, m: unknown) => callbacks.get(id)?.(m),
    __TAURI_EVENT_PLUGIN_INTERNALS__: { unregisterListener() {} },
    __TAURI_INTERNALS__: {
      transformCallback: (f: (m: unknown) => void) => { callbacks.set(++last, f); return last; },
      unregisterCallback: (id: number) => callbacks.delete(id),
      invoke: async (command: string, args: unknown) => {
        const shell = (window as unknown as { __shell(c: string, a: string): Promise<{ ok?: unknown; failed?: unknown }> }).__shell;
        const answer = await shell(command, JSON.stringify(args ?? {}));
        if (answer.failed) throw answer.failed;
        return answer.ok;
      },
    },
  });
}

interface Api { method: string; path: string; body: unknown }

export interface Shell {
  problems: string[];
  /** What was copied last. */
  clipboard: string;
  /** Of the window, for "Versions". */
  version: string;
  /** The folder that is picked in the next file dialog, as the window shows it. */
  pick: string | null;
  /** What a command does that only some scenes need, by its name. */
  answers: Record<string, (args: any) => unknown>;
  /** The daemon may be away: a scene is about that. */
  mayBreak: boolean;
  /** Sends an event of the shell to the window. */
  emit(event: string, payload: unknown): void;
  close(): void;
}

export async function attachShell(page: Page, world: World, node: E2ENode, look: Look): Promise<Shell> {
  const socketPath = join(node.home, 'blackup.sock');
  let closed = false;
  let stream: ReturnType<typeof request> | undefined;
  // the test data lies in a temporary folder, and the window shows paths
  const swaps = Object.entries(world.shown(node));
  const swap = (s: string, back: boolean) => swaps.reduce((t, [real, shown]) => (back ? t.replaceAll(shown, real) : t.replaceAll(real, shown)), s);

  const toWindow = (callback: number, message: unknown) => {
    if (!closed) void page.evaluate(([id, m]) => (window as unknown as { __toWindow(i: number, m: unknown): void }).__toWindow(id, m), [callback, message] as const).catch(() => {});
  };

  const api = ({ method, path, body }: Api) => new Promise<unknown>((done, fail) => {
    const r = request({ socketPath, method, path: swap(path, true), headers: { host: 'blackup', 'content-type': 'application/json' } }, async (res) => {
      let text = '';
      try {
        for await (const part of res.setEncoding('utf8')) text += part;
      } catch (e) {
        return fail(e);
      }
      const answer = text.trim() ? JSON.parse(swap(text, false)) : null;
      const status = res.statusCode ?? 0;
      if (status >= 300) return done({ failed: { kind: answer.kind, message: answer.error, code: answer.code || null } });
      const notes = [res.headers['blackup-note'] ?? []].flat().map((n) => decodeURIComponent(n.replaceAll('+', ' ')));
      done({ ok: { status, body: answer, notes } });
    });
    r.on('error', (e) => done({ failed: { kind: 'unreachable', message: `blackup daemon is not reachable: ${e.message}`, code: null } }));
    r.end(body === null ? undefined : swap(JSON.stringify(body), true));
  });

  let watching = 0;
  const watch = (channel: number) => {
    const me = ++watching;
    let index = 0;
    let tries = 0;
    let down = false;
    const send = (message: unknown) => toWindow(channel, { index: index++, message });
    const once = () => {
      let over = false;
      const end = (code: string, reason: string) => {
        if (over || closed || me !== watching) return;
        over = true;
        if (!shell.mayBreak) shell.problems.push(`the watch stream broke: ${reason}`);
        if (!down) send({ type: 'down', code, reason });
        down = true;
        setTimeout(once, AGAIN_MS[Math.min(tries++, AGAIN_MS.length - 1)]);
      };
      if (closed || me !== watching) return;
      stream = request({ socketPath, path: '/v1/watch', headers: { host: 'blackup', accept: 'text/event-stream' } }, async (res) => {
        let rest = '';
        try {
          for await (const part of res.setEncoding('utf8')) {
            const events = (rest + part).split('\n\n');
            rest = events.pop()!;
            for (const e of events) {
              if (!e.includes('event: change')) continue;
              down = false;
              tries = 0;
              send({ type: 'event', event: JSON.parse(swap(e.slice(e.indexOf('data: ') + 6), false)) });
            }
          }
          end('closed', 'the daemon closed the watch stream');
        } catch (e) {
          end('broken', String(e));
        }
      });
      stream.on('error', (e) => end('unreachable', e.message));
      stream.end();
    };
    send({ type: 'connecting' });
    once();
  };

  const listeners = new Map<string, number[]>();
  let settings: unknown = { blackup_path: '/home/demo/.local/bin/blackup', autostart: true, notify_alarms: true, notify_conflicts: true, language: look.lang, theme: look.theme, device_icons: world.icons };
  const answers: Shell['answers'] = {
    app_info: () => ({ version: shell.version, hidden: false, system_locale: look.lang }),
    get_settings: () => settings,
    set_settings: (a: { s: unknown }) => { settings = a.s; return null; },
    get_state: () => ({ notified_alarms: [], notified_conflicts: [] }),
    set_state: () => null,
    has_battery: () => node === world.laptop, // it is called a laptop
    set_tray: () => null, // outside of the window
    notify: () => null, // too
    // as in gui/src-tauri/src/platform.rs: the first name that is free, in Downloads or in the folder given
    download_target: (a: { name: string; dir: string | null }) => {
      const dir = a.dir === null ? downloads(node) : swap(a.dir, true);
      if (!existsSync(dir) || !statSync(dir).isDirectory()) return null;
      for (let n = 1; ; n++) {
        const path = join(dir, n === 1 ? a.name : `${a.name}_${n}`);
        if (!lstatSync(path, { throwIfNoEntry: false })) return swap(path, false);
      }
    },
    'plugin:clipboard-manager|write_text': (a: { text: string }) => { shell.clipboard = a.text; return null; },
    'plugin:clipboard-manager|read_text': () => shell.clipboard,
    'plugin:dialog|open': async () => {
      if (shell.pick === null) throw new Error('a file dialog opened, and the scene picks nothing');
      await new Promise((r) => setTimeout(r, 1000)); // nobody picks at once
      return shell.pick;
    },
    'plugin:event|listen': (a: { event: string; handler: number }) => {
      listeners.set(a.event, [...(listeners.get(a.event) ?? []), a.handler]);
      return a.handler;
    },
    'plugin:event|unlisten': (a: { event: string; eventId: number }) => {
      listeners.set(a.event, (listeners.get(a.event) ?? []).filter((h) => h !== a.eventId));
      return null;
    },
    watch_subscribe: (a: { onEvent: string }) => { watch(Number(a.onEvent.split(':')[1])); return null; },
  };
  const shell: Shell = {
    problems: [], clipboard: '', answers, pick: null, mayBreak: false,
    version: (JSON.parse(readFileSync(join(REPO, 'gui/package.json'), 'utf8')) as { version: string }).version,
    emit: (event, payload) => { for (const h of listeners.get(event) ?? []) toWindow(h, { event, id: h, payload }); },
    close: () => { closed = true; stream?.destroy(); },
  };
  await page.exposeFunction('__shell', async (command: string, args: string) => {
    const a = JSON.parse(args);
    try {
      if (command === 'api') return await api(a);
      if (!answers[command]) throw new Error(`the window asked its shell for "${command}", which shell.ts does not know`);
      return { ok: await answers[command](a) };
    } catch (e) {
      if (!closed) shell.problems.push(String(e));
      return { failed: { kind: 'internal', message: String(e), code: null } };
    }
  });
  page.on('pageerror', (e) => shell.problems.push(`the page failed: ${e.message}`));
  await page.addInitScript(tauri);
  await page.route(`${ORIGIN}/**`, (route) => {
    const path = new URL(route.request().url()).pathname;
    const file = path === '/' ? 'index.html' : path.slice(1);
    return route.fulfill({ body: readFileSync(join(DIST, file)), contentType: MIME[extname(file)] ?? 'application/octet-stream' });
  });
  await page.goto(`${ORIGIN}/`);
  return shell;
}
