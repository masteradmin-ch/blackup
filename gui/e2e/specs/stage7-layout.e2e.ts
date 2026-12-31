// What must stay in its place or on one line, measured in the real web engine.
import { browser, $, expect } from '@wdio/globals';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { cli, readRun } from '../cluster';
import { byId, go, setLook, setSize, shot, shotOfFailure } from '../page';

const [A] = readRun();

/** Whether the answers with the pool, or with its conflicts, are held back, and an error that is written into the pool. */
interface Held { hold: boolean; search: boolean; error: string }
declare global { interface Window { __held?: Held; __places?: string[]; __watching?: boolean } }

/** The calls of the window to its shell go through fetch. */
const holdPools = (): Promise<void> => browser.execute(() => {
  if (window.__held) return;
  const held: Held = (window.__held = { hold: false, search: false, error: '' });
  const ask = window.fetch;
  window.fetch = async (...a: Parameters<typeof fetch>) => {
    const what = String(a[1]?.body ?? '');
    const pools = /"path":"\/v1\/pools(\/[^/"]+)?"/.test(what) && what.includes('"GET"');
    if (/"path":"\/v1\/pools\/[^/"]+\/conflicts"/.test(what)) while (held.search) await new Promise((r) => setTimeout(r, 20));
    if (!pools) return ask(...a);
    while (held.hold) await new Promise((r) => setTimeout(r, 20));
    const answer = await ask(...a);
    if (!held.error || !answer.ok) return answer;
    const all = await answer.json() as { body: object | object[] };
    all.body = Array.isArray(all.body) ? all.body.map((p) => ({ ...p, error: held.error })) : { ...all.body, error: held.error };
    return new Response(JSON.stringify(all), { headers: answer.headers });
  };
});
const setHeld = (to: Partial<Held>): Promise<void> => browser.execute((h) => { Object.assign(window.__held!, h); }, to);

/** Notes in every frame from now on where the tabs of the pool are; each place once. */
const watchTabs = (): Promise<void> => browser.execute(() => {
  const seen: string[] = (window.__places = []);
  window.__watching = true;
  const look = () => {
    if (!window.__watching) return;
    const tabs = [...document.querySelectorAll('[data-testid="pool-detail"] [data-testid^="pool-"][role="tab"]')];
    const at = tabs.map((e) => { const r = e.getBoundingClientRect(); return `${r.left.toFixed(1)},${r.top.toFixed(1)}`; }).join(' ');
    if (at && seen.at(-1) !== at) seen.push(at);
    requestAnimationFrame(look);
  };
  look();
});
const places = (): Promise<string[]> => browser.execute(() => { window.__watching = false; return window.__places!; });

/** The words of a text that are on two lines, though they have room on one. */
const brokenWords = (selector: string): Promise<string[]> => browser.execute((sel) => {
  const box = document.querySelector(sel)!;
  const out: string[] = [];
  const texts = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
  for (let n = texts.nextNode(); n; n = texts.nextNode()) {
    for (const m of n.textContent!.matchAll(/\S+/g)) {
      const r = document.createRange();
      r.setStart(n, m.index);
      r.setEnd(n, m.index + m[0].length);
      if (new Set([...r.getClientRects()].map((x) => Math.round(x.top))).size > 1) out.push(m[0]);
    }
  }
  return out;
}, selector);
const widthOf = (selector: string): Promise<{ has: number; needs: number }> =>
  browser.execute((sel) => { const e = document.querySelector(sel)!; return { has: e.clientWidth, needs: e.scrollWidth }; }, selector);

describe('the layout', () => {
  /** A pool with two conflicts. */
  const POOL = 'e2e7';
  const names = ['Offer for the new bathroom.txt', `${'x'.repeat(196)}.txt`];
  const copyOf = (name: string) => name.replace(/\.txt$/, '.sync-conflict-20261104-120001-ABCDEFG.txt');

  before(() => {
    const dir = join(A.data, POOL);
    mkdirSync(dir, { recursive: true });
    cli(A, 'pool', 'create', POOL, '--path', dir);
    for (const n of names) for (const f of [n, copyOf(n)]) writeFileSync(join(dir, f), f);
  });
  afterEach(async function () {
    await shotOfFailure(this.currentTest);
  });
  after(async () => {
    cli(A, 'resume');
    await setLook('en', 'system');
    await setSize(1040, 760);
    await go('#/');
  });

  describe('the tabs of a pool do not move when it opens', () => {
    let nth = 0;
    before(async () => {
      await setSize(1040, 760);
      await setLook('en', 'light');
    });

    /** A pool that the window has never heard of when it is opened, as with a link; its name. */
    async function openNew(also: () => void = () => {}): Promise<string> {
      const name = `tabs${++nth}`;
      const dir = join(A.data, name);
      mkdirSync(dir, { recursive: true });
      await go('#/');
      await byId('overview').waitForDisplayed();
      await holdPools();
      await setHeld({ hold: true });
      cli(A, 'pool', 'create', name, '--path', dir);
      also();
      await watchTabs();
      await go(`#/pool/${name}`);
      await byId('pool-detail').waitForDisplayed();
      await expect($('[data-testid="pool-detail"] h1')).toHaveText('Loading…');
      await browser.pause(700); // a slow answer
      await setHeld({ hold: false });
      await byId('pool-state').waitForDisplayed();
      return name;
    }
    async function still(): Promise<void> {
      await browser.pause(1500); // the devices and the conflicts come later
      const seen = await places();
      expect(seen[0]!.split(' ')).toHaveLength(5);
      expect(seen).toHaveLength(1);
    }

    afterEach(async () => {
      await setHeld({ hold: false, search: false, error: '' });
      cli(A, 'resume');
    });

    it('a healthy one that loads slowly, and again from the list on the left', async () => {
      const name = await openNew();
      await still();
      await go('#/');
      await byId('overview').waitForDisplayed();
      await watchTabs();
      await $(`//nav//ul//a[contains(., "${name}")]`).click();
      await byId('pool-state').waitForDisplayed();
      await still();
    });

    it('one with conflicts, whose list takes a search', async () => {
      await go(`#/pool/${POOL}`);
      await expect(byId('pool-conflicts')).toHaveText('Conflicts (2)');
      await go('#/');
      // blackup counts them at most once a minute
      await browser.waitUntil(async () => (await byId('problems').isExisting()) && (await byId('problems').getText()).includes(POOL), { timeout: 90_000, timeoutMsg: 'the overview does not know the conflicts' });
      await holdPools();
      await setHeld({ search: true });
      await watchTabs();
      await $(`//nav//ul//a[contains(., "${POOL}")]`).click();
      await byId('pool-state').waitForDisplayed();
      await browser.pause(700);
      await setHeld({ search: false });
      await expect(byId('pool-conflicts')).toHaveText('Conflicts (2)');
      await still();
    });

    it('one with a line about its problem', async () => {
      await holdPools();
      await setHeld({ error: 'folder path missing' });
      await openNew();
      await expect(byId('pool-detail')).toHaveText(expect.stringContaining('folder path missing'));
      await still();
    });

    it('while syncing is paused', async () => {
      await openNew(() => cli(A, 'pause'));
      await browser.waitUntil(async () => (await byId('pool-state').getText()).includes('Paused'), { timeoutMsg: 'the pool is not shown as paused' });
      await still();
    });
  });

  it('the question about a conflict breaks between words, and a very long name still breaks', async () => {
    for (const width of [800, 1280]) {
      await setSize(width, 800);
      for (const language of ['en', 'de'] as const) {
        await setLook(language, 'light');
        await go('#/');
        await byId('overview').waitForDisplayed();
        await go(`#/pool/${POOL}/conflicts`);
        for (const n of names) {
          await byId(`conflict-take-${copyOf(n)}`).waitForDisplayed();
          await byId(`conflict-take-${copyOf(n)}`).click();
          await $('[role="dialog"]').waitForDisplayed();
          await shot(`${width}-${language}-question-${names.indexOf(n)}`);
          const broken = await brokenWords('[role="dialog"] p');
          expect(broken).toEqual(n.includes(' ') ? [] : [n]);
          const { has, needs } = await widthOf('[role="dialog"] p');
          expect(needs).toBeLessThanOrEqual(has);
          await byId('confirm-cancel').click();
          await $('[role="dialog"]').waitForExist({ reverse: true });
        }
      }
    }
  });

  it('the copy button of a new ntfy topic stays on one line', async () => {
    await setSize(800, 560);
    for (const language of ['en', 'de'] as const) {
      await setLook(language, 'light');
      await go('#/notifications/channels');
      await byId('channel-change-ntfy').click();
      await $(`button=${language === 'en' ? 'Generate topic' : 'Topic erzeugen'}`).click();
      await $('.topic code').waitForDisplayed();
      await shot(`800-${language}-topic`);
      expect(await brokenWords('.topic button')).toEqual([]);
      const { has, needs } = await widthOf('.topic');
      expect(needs).toBeLessThanOrEqual(has);
      await byId('channel-change-ntfy').click(); // it is shown only once
    }
  });
});
