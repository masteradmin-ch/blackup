// What the tests of the explorer do and see in the window.
import { browser, $, $$ } from '@wdio/globals';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { REPO } from './cluster';

export const byId = (id: string) => $(`[data-testid="${id}"]`);
export const allById = (id: string) => $$(`[data-testid="${id}"]`);

export async function go(hash: string): Promise<void> {
  await browser.execute((h) => { location.hash = h; }, hash);
}

/** Leaves the explorer and opens it again, which asks the daemon anew. */
export async function openExplorer(pool: string): Promise<void> {
  await go('#/');
  await byId('overview').waitForDisplayed();
  await go(`#/pool/${pool}`);
  await byId('pool-state').waitForDisplayed(); // it comes with the pool's data, and moves the tabs down
  await byId('pool-versions').click();
  await loaded();
}

/** The list answers what was asked last. */
export async function loaded(): Promise<void> {
  await $('[data-testid="explorer-list"][aria-busy="false"]').waitForExist().catch(async () => {
    const [busy, text] = await browser.execute(() => [
      document.querySelector('[data-testid="explorer-list"]')?.getAttribute('aria-busy') ?? 'no list', document.querySelector('main')?.innerText ?? '']);
    throw new Error(`the list does not come (busy: ${busy}), the page says: ${text}`);
  });
}

export const names = (): Promise<string[]> =>
  browser.execute(() => [...document.querySelectorAll('[data-testid="file-name"]')].map((e) => e.textContent ?? ''));

export async function waitForNames(want: string[]): Promise<void> {
  let last: string[] = [];
  await browser.waitUntil(async () => (last = await names()).join('|') === want.join('|'), { timeoutMsg: `the list is not ${want.join(', ')}` })
    .catch((e: Error) => { throw new Error(`${e.message}, but ${last.join(', ')}`); });
}

/** What the list has for a time, looked at in every frame: each change, with the status of the row name, or null without that row. */
export const watchRow = (name: string, ms: number): Promise<(string | null)[]> => browser.execute(async (want, time) => {
  const seen: (string | null)[] = [];
  const end = performance.now() + time;
  while (performance.now() < end) {
    const at = [...document.querySelectorAll('[data-testid="file-row"]')].filter((r) => r.querySelector('[data-testid="file-name"]')?.textContent === want);
    const now = at.length === 0 ? null : at.map((r) => r.querySelector('[data-testid="file-status"]')?.textContent?.trim() ?? '').join(' and ');
    if (seen.length === 0 || seen.at(-1) !== now) seen.push(now);
    await new Promise(requestAnimationFrame);
  }
  return seen;
}, name, ms);

const quoted = (s: string) => (s.includes('"') ? `'${s}'` : `"${s}"`);
/** The row of a file or folder, by its whole name. */
export const row = (name: string) => $(`//li[@data-testid="file-row"][.//button[@data-testid="file-name" and .=${quoted(name)}]]`);
export const inRow = (name: string, id: string) => row(name).$(`[data-testid="${id}"]`);

/**
 * Brings something into sight, for a click, once the page has come to rest. A click of wdio on something
 * out of sight first tries a turn of the wheel, and in WebKitGTK the page can then go back to where it was.
 */
export async function inSight(at: ChainablePromiseElement) {
  await at.waitForExist();
  const e = await at.getElement();
  await browser.waitUntil(() => browser.execute(async (el) => {
    const it = el as unknown as HTMLElement;
    it.scrollIntoView({ block: 'center' });
    const top = it.getBoundingClientRect().top;
    for (let i = 0; i < 2; i++) await new Promise(requestAnimationFrame);
    return it.getBoundingClientRect().top === top;
  }, e), { timeoutMsg: 'the page does not come to rest' });
  await e.waitForDisplayed();
  return e;
}
export const reach = (name: string, id: string) => inSight(inRow(name, id));

export async function enter(name: string): Promise<void> {
  await (await reach(name, 'file-name')).click();
  await loaded();
}

/** Opens the history of a row; its entries. */
export async function openHistory(name: string) {
  const button = await reach(name, 'file-history');
  if ((await button.getAttribute('aria-expanded')) !== 'true') await button.click();
  await inRow(name, 'history').$$('strong')[0]!.waitForExist({ timeoutMsg: `the history of ${name} does not open` });
  return allById('history-entry');
}

/** The entry of the open history whose text has this in it, such as a size. */
export const entry = (text: string) => $(`//li[@data-testid="history-entry"][contains(., "${text}")]`);

/** Says yes to the question before a restore. For a moment after it has come up it takes no click, so that a double click is no answer. */
export async function confirm(): Promise<void> {
  const question = byId('restore-question');
  await question.waitForDisplayed();
  await browser.waitUntil(async () => {
    await byId('confirm-ok').click();
    return question.waitForExist({ reverse: true, timeout: 1000 }).catch(() => false);
  }, { timeoutMsg: 'the question stays' });
}

/** What a restore came to, once it is over. */
export async function outcome(): Promise<string> {
  await byId('restore-outcome').waitForDisplayed({ timeoutMsg: 'the restore has no result' });
  return byId('restore-outcome').getText();
}
export async function dismiss(): Promise<void> {
  await byId('restore-dismiss').click();
  await byId('restore-outcome').waitForExist({ reverse: true });
}

/** Has the calendar open, in the month of this day. */
export async function calendarAt(key: string): Promise<void> {
  if (!(await byId('explorer-calendar').isExisting())) await byId('explorer-state').click();
  await byId('explorer-calendar').waitForDisplayed();
  for (let i = 0; !(await byId(`calendar-day-${key}`).isExisting()); i++) {
    if (i > 24) throw new Error(`the calendar has no ${key}`);
    const shown = ((await $('[data-testid^="calendar-day-"]').getAttribute('data-testid')) ?? '').slice('calendar-day-'.length);
    await byId(shown > key ? 'calendar-previous' : 'calendar-next').click();
  }
}

/** Where the focus is: the test ID, or what else says it. */
export const focus = (): Promise<{ id: string; text: string; tag: string }> => browser.execute(() => {
  const e = document.activeElement as HTMLElement | null;
  return { id: e?.dataset['testid'] ?? '', text: e?.textContent?.trim() ?? '', tag: e?.tagName.toLowerCase() ?? '' };
});
export async function waitForFocus(id: string, text?: string): Promise<void> {
  let last = {};
  await browser.waitUntil(async () => {
    const at = await focus();
    last = at;
    return at.id === id && (text === undefined || at.text === text);
  }, { timeout: 10_000 }).catch(() => { throw new Error(`the focus is not on ${id} ${text ?? ''}, but on ${JSON.stringify(last)}`); });
}

/** Presses Tab until the focus is there, as somebody without a mouse has to. */
export async function tabTo(id: string, text?: string, max = 90): Promise<number> {
  const seen: string[] = [];
  for (let i = 1; i <= max; i++) {
    await browser.keys('Tab');
    const at = await focus();
    if (at.id === id && (text === undefined || at.text === text)) return i;
    seen.push(at.id || `${at.tag} ${at.text.slice(0, 20)}`);
  }
  throw new Error(`Tab does not lead to ${id} ${text ?? ''}, only to ${seen.join(', ')}`);
}

/** Draws of a list: from the click on it, and from the daemon's last answer, until it can be seen. */
export interface Drawn { all: number; draw: number; rows: number }

/** What is to be done in the page, by a click on the row's button, until there are so many rows and an open history. */
export function drawn(link: string, rows: number): Promise<Drawn> {
  return browser.execute(async (hash, want) => {
    const ready = () => document.querySelectorAll('[data-testid="file-row"]').length === want && !!document.querySelector('[data-testid="history-entry"]');
    const from = performance.now();
    location.hash = hash;
    const end = from + 20_000;
    await new Promise<void>((done) => {
      const look = () => {
        if (!ready() && performance.now() < end) return;
        o.disconnect();
        done();
      };
      const o = new MutationObserver(look);
      o.observe(document.body, { childList: true, subtree: true });
      look();
    });
    const answered = window.__probe!.answers.at(-1) ?? from;
    // after the frame that has it
    await new Promise<void>((done) => requestAnimationFrame(() => setTimeout(done)));
    const seen = performance.now();
    return { all: seen - from, draw: seen - answered, rows: document.querySelectorAll('[data-testid="file-row"]').length };
  }, link, rows);
}

interface Probe { problems: string[]; pick: string | null; answers: number[] }
declare global { interface Window { __probe?: Probe } }

/**
 * Notes what the console and the content security policy complain about from now on, and answers the
 * dialog for a folder, which belongs to the desktop and not to the page. All other calls go through.
 */
export async function watchPage(): Promise<void> {
  await browser.execute(() => {
    if (window.__probe) return;
    const probe: Probe = (window.__probe = { problems: [], pick: null, answers: [] });
    for (const level of ['error', 'warn'] as const) {
      const say = console[level];
      console[level] = (...a: unknown[]) => { probe.problems.push(`console.${level}: ${a.map(String).join(' ')}`); say(...a); };
    }
    addEventListener('error', (e) => probe.problems.push(`error: ${e.message}`));
    addEventListener('unhandledrejection', (e) => probe.problems.push(`rejection: ${String(e.reason)}`));
    document.addEventListener('securitypolicyviolation', (e) => probe.problems.push(`CSP: ${e.violatedDirective} ${e.blockedURI}`));
    const ask = window.fetch;
    window.fetch = async (...a: Parameters<typeof fetch>) => {
      if (probe.pick !== null && decodeURIComponent(String(a[0])).endsWith('plugin:dialog|open')) {
        const picked = JSON.stringify(probe.pick);
        probe.pick = null;
        return new Response(picked, { headers: { 'Content-Type': 'application/json', 'Tauri-Response': 'ok' } });
      }
      const answer = await ask(...a);
      probe.answers.push(performance.now());
      return answer;
    };
  });
}
export const problems = (): Promise<string[]> => browser.execute(() => window.__probe?.problems ?? ['the page was not watched']);
/** The next dialog for a folder is answered with this one. */
export const pickNext = (folder: string): Promise<void> => browser.execute((f) => { window.__probe!.pick = f; }, folder);

export async function setSize(width: number, height: number): Promise<void> {
  await browser.setWindowSize(width, height);
  await browser.waitUntil(async () => {
    const [w, h] = await browser.execute(() => [innerWidth, innerHeight]);
    return w === width && h === height;
  }, { timeout: 10_000, timeoutMsg: `the window did not become ${width} × ${height}` });
  await painted();
}

/** As a person does it, on the page "Settings". */
export async function setLook(language: 'en' | 'de', theme: 'light' | 'dark' | 'system'): Promise<void> {
  await go('#/settings');
  const select = $('#lang');
  await select.waitForDisplayed();
  await select.selectByAttribute('value', language);
  await $(`html[lang="${language}"]`).waitForExist();
  await $(`label:has(input[name="theme"][value="${theme}"])`).click();
  if (theme !== 'system') await $(`html[data-theme="${theme}"]`).waitForExist();
}

/** What does not fit: wider than the window, or a text cut off in its box. */
export const misfits = (): Promise<string[]> => browser.execute(() => {
  const out: string[] = [];
  const root = document.scrollingElement!;
  if (root.scrollWidth > innerWidth) out.push(`the page is ${root.scrollWidth} wide`);
  for (const e of document.querySelectorAll<HTMLElement>('.explorer *, [role="dialog"], [role="dialog"] *, [role="alertdialog"] *')) {
    const box = e.getBoundingClientRect();
    if (box.width === 0 || e.closest('.silent') || e.closest('svg')) continue;
    const what = `${e.tagName.toLowerCase()} ${e.dataset['testid'] ?? e.className} "${(e.textContent ?? '').trim().slice(0, 40)}"`;
    if (box.right > innerWidth + 1 || box.left < -1) out.push(`${what} reaches from ${Math.round(box.left)} to ${Math.round(box.right)}`);
    if (e.clientWidth > 0 && e.scrollWidth > e.clientWidth + 1) out.push(`${what} needs ${e.scrollWidth} of ${e.clientWidth}`);
    if (e.tagName === 'BUTTON' && e.scrollHeight > e.clientHeight + 1) out.push(`${what} is ${e.scrollHeight} high in ${e.clientHeight}`);
  }
  return out;
});

/** What is shown is up to date: two frames later. */
const painted = (): Promise<void> => browser.execute(async () => {
  for (let i = 0; i < 2; i++) await new Promise(requestAnimationFrame);
});

const SHOTS = join(REPO, 'out/shots-e2e');
export async function shot(name: string): Promise<void> {
  mkdirSync(SHOTS, { recursive: true });
  await painted();
  await browser.saveScreenshot(join(SHOTS, `${name}.png`));
}

/** For afterEach: what the window looked like when a test failed. */
export async function shotOfFailure(test: Mocha.Test | undefined): Promise<void> {
  if (test?.state === 'failed') await shot(`failed-${test.title.replace(/\W+/g, '_')}`);
}
