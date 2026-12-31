// The explorer in the real web engine: by keyboard alone, with a long list, without the hub, with an
// older daemon, and in both languages, themes and sizes. The data are those of stage 5, in a pool of its own.
import { browser, $, expect } from '@wdio/globals';
import { renameSync } from 'node:fs';
import { join } from 'node:path';
import { cli, readRun, startDaemon, stopDaemon, waitUp } from '../cluster';
import { hubDown } from '../hub';
import { oldDaemon } from '../old';
import {
  allById, byId, calendarAt, confirm, dismiss, drawn, enter, entry, focus, go, inRow, inSight, loaded, misfits, names, openExplorer, openHistory, outcome, problems, setLook, setSize, shot, type Drawn,
  shotOfFailure, tabTo, waitForFocus, waitForNames, watchPage,
} from '../page';
import { BUDGETS, dayKey, daysAgo, forgetHub, knowHub, makePapers, MANY, MORNING, NOTES, put, read, stamp, YESTERDAY, type Papers } from '../papers';

const [A, B] = readRun();
const PAGE = 500;
/** The design's budget is 200 ms on a usual machine, and 160 to 172 were measured. The limit leaves room for a busy one. */
const DRAW_LIMIT_MS = 500;
/** From the click on, with the questions to the daemon. */
const ALL_LIMIT_MS = 2000;

async function restartA(): Promise<void> {
  await stopDaemon(A);
  startDaemon(A);
  await waitUp(A);
}

describe('the explorer in the window', () => {
  let p: Papers;
  const onA = (path: string) => read(join(p.dirA, path));
  const far = `many/file-480.txt`;
  const to = (path = '') => `#/pool/${p.id}/versions${path && `?path=${encodeURIComponent(path)}`}`;

  before(async () => {
    p = await makePapers(A, B, 'archive');
    knowHub(A);
    await watchPage();
  });
  after(async () => {
    hubDown(A, false);
    forgetHub(A);
    await setLook('en', 'system');
    await setSize(1040, 760);
    await go('#/');
  });

  const waitForPath = (folder: string) => browser.waitUntil(async () => (await byId('explorer-crumbs').getText()).includes(folder), { timeoutMsg: `the folder ${folder} does not open` });
  /** Presses Tab until the focus is on the pool in the line of folders. */
  async function tabToCrumb(): Promise<void> {
    for (let i = 0; !(await browser.execute(() => !!document.activeElement?.matches('[data-testid="explorer-crumbs"] button'))); i++) {
      if (i > 60) throw new Error('Tab does not lead to the folder above');
      await browser.keys('Tab');
    }
  }

  it('leads by keyboard alone through folder, search and copy to a finished reset', async () => {
    await go('#/');
    await byId('overview').waitForDisplayed();
    await browser.waitUntil(async () => (await focus()).tag === 'main', { timeoutMsg: 'the page does not take the focus' });
    // around the end of the page to the list of the pools
    for (let i = 0; !(await browser.execute((name) => !!document.activeElement?.closest('nav') && document.activeElement.textContent?.trim() === name, p.name)); i++) {
      if (i > 60) throw new Error('Tab does not lead to the pool');
      await browser.keys('Tab');
    }
    await browser.keys('Enter');
    await byId('pool-detail').waitForDisplayed();
    await tabTo('pool-devices'); // the tabs are one stop, the arrows go on from there
    for (let i = 0; i < 3; i++) await browser.keys('ArrowRight');
    await waitForFocus('pool-versions');
    await browser.keys('Enter');
    await byId('explorer').waitForExist();
    await loaded();
    await tabTo('explorer-older');

    // into a folder and back
    await tabTo('file-name', 'letters');
    await browser.keys('Enter');
    await waitForNames(['2025', 'anna.txt', 'ben.txt', 'elsewhere']);
    await tabToCrumb();
    await browser.keys('Enter');
    await inRow('notes.txt', 'file-name').waitForExist();
    await loaded();

    // a search, and a copy of what it finds
    await tabTo('explorer-search');
    await browser.keys([...'budget']);
    await waitForNames(['budget.ods']);
    await tabTo('file-name', 'budget.ods');
    await browser.keys('Enter');
    await inRow('budget.ods', 'history').$$('strong')[0]!.waitForExist();
    await tabTo('history-copy');
    await browser.keys('Enter');
    const copy = `budget${stamp(BUDGETS[1].at)}.ods`;
    expect(await outcome()).toContain(copy);
    expect(onA(copy)).toBe(BUDGETS[1].text);
    expect(onA('budget.ods')).toBe(BUDGETS[0].text);
    await tabTo('restore-dismiss');
    await browser.keys('Enter');
    await byId('restore-outcome').waitForExist({ reverse: true });
    await tabTo('explorer-search');
    await browser.keys('Escape');
    await inRow('notes.txt', 'file-name').waitForExist();
    await loaded();

    await tabTo('file-name', 'notes.txt');
    await browser.keys('Enter');
    await inRow('notes.txt', 'history').$$('strong')[0]!.waitForExist();
    await waitForFocus('file-name', 'notes.txt');
    await tabTo('history-copy');
    await tabTo('history-reset');
    await browser.keys('Enter');
    await byId('restore-question').waitForDisplayed();

    await waitForFocus('confirm-cancel'); // the harmless answer
    await browser.keys('Tab');
    await waitForFocus('confirm-ok');
    await browser.keys('Tab'); // the focus stays in the question
    await waitForFocus('confirm-cancel');
    await browser.keys(['Shift', 'Tab']);
    await waitForFocus('confirm-ok');
    await browser.keys('Escape');
    await byId('restore-question').waitForExist({ reverse: true });
    await waitForFocus('history-reset');
    expect(onA('notes.txt')).toBe(NOTES[0].text);

    await browser.keys('Enter');
    await waitForFocus('confirm-cancel');
    await browser.keys('Tab');
    await waitForFocus('confirm-ok');
    await browser.keys('Enter');
    expect(await outcome()).toContain('notes.txt');
    expect(onA('notes.txt')).toBe(NOTES[1].text);
    expect((await focus()).tag).not.toBe('body');
    await tabTo('restore-dismiss');
    await browser.keys('Enter');
    await byId('restore-outcome').waitForExist({ reverse: true });
    await browser.waitUntil(async () => !['body', 'main'].includes((await focus()).tag), { timeoutMsg: 'the focus is lost after "Dismiss"' });
  });

  it('goes through the calendar with the keys', async () => {
    await openExplorer(p.id);
    await (await byId('explorer-state')).click();
    const day = (n: number) => `calendar-day-${dayKey(daysAgo(n, 12))}`;
    await waitForFocus(day(0)); // the newest state
    await browser.keys('ArrowLeft');
    await waitForFocus(day(1));
    await browser.keys('ArrowUp');
    await waitForFocus(day(8));
    await browser.keys('ArrowDown');
    await browser.keys('ArrowRight');
    await waitForFocus(day(0));
    await browser.keys('PageUp');
    await browser.waitUntil(async () => !(await byId(day(0)).isExisting()), { timeoutMsg: 'PageUp does not lead to the month before' });
    expect((await focus()).id).toMatch(/^calendar-day-/);
    await browser.keys('Escape');
    await byId('explorer-calendar').waitForExist({ reverse: true });
    await waitForFocus('explorer-state');

    await browser.keys('Enter');
    await waitForFocus(day(0));
    await browser.keys('ArrowLeft');
    await waitForFocus(day(1));
    await browser.keys('Enter');
    await byId('calendar-times').waitForDisplayed();
    await waitForFocus(day(1));
    await tabTo('calendar-now');
    await tabTo('calendar-time');
    await browser.keys('Enter');
    await byId('explorer-calendar').waitForExist({ reverse: true });
    await waitForFocus('explorer-state');
    await byId('explorer-past').waitForDisplayed();
    await tabTo('explorer-back-to-now');
    await browser.keys('Enter');
    await byId('explorer-past').waitForExist({ reverse: true });
    await browser.waitUntil(async () => (await focus()).text === p.name, { timeoutMsg: 'the focus is not on the folder after "Back to now"' });
  });

  it('shows more of a long folder, and the first new row has the focus', async () => {
    await openExplorer(p.id);
    await enter('many');
    expect((await names()).length).toBe(PAGE);
    await (await inSight(byId('explorer-more'))).click();
    await browser.waitUntil(async () => (await names()).length === MANY, { timeoutMsg: 'no more rows' });
    await waitForFocus('file-name', `file-${PAGE + 1}.txt`);
    await expect(byId('explorer-more')).not.toBeExisting();

    // the same by keyboard
    await openExplorer(p.id);
    await enter('many');
    await browser.execute(() => document.querySelector<HTMLElement>('[data-testid="explorer-more"]')!.focus());
    await browser.keys('Enter');
    await browser.waitUntil(async () => (await names()).length === MANY, { timeoutMsg: 'no more rows by keyboard' });
    await waitForFocus('file-name', `file-${PAGE + 1}.txt`);
    // and it is in sight
    expect(await browser.execute(() => {
      const r = document.activeElement!.getBoundingClientRect();
      return r.top >= 0 && r.bottom <= innerHeight;
    })).toBe(true);
  });

  it('has the rows far down for screen readers, the mouse and Tab', async () => {
    await openExplorer(p.id);
    await enter('many');
    const button = await inRow('file-480.txt', 'file-history').getElement();
    const inWindow = () => browser.execute((e) => (e as unknown as HTMLElement).getBoundingClientRect().top < innerHeight, button);
    expect(await inWindow()).toBe(false); // so that this test shows something
    expect(await button.getComputedRole()).toBe('button');
    expect(await button.getComputedLabel()).toBe('History of file-480.txt');
    await browser.execute(() => document.querySelectorAll<HTMLElement>('[data-testid="file-history"]')[478]!.focus({ preventScroll: true }));
    await browser.keys('Tab');
    await waitForFocus('file-name', 'file-480.txt');
    expect(await inWindow()).toBe(true); // the focus brings it into sight
    await button.click();
    await inRow('file-480.txt', 'history').waitForDisplayed();
    await expect(allById('history-entry')).toBeElementsArrayOfSize(1); // it never changed
  });

  it(`draws ${PAGE} rows with an open history in time`, async () => {
    const times: Drawn[] = [];
    for (let i = 0; i < 7; i++) {
      await go('#/');
      await byId('overview').waitForDisplayed();
      times.push(await drawn(to(far), PAGE));
      await inRow('file-480.txt', 'history').waitForDisplayed(); // it is led to
    }
    const middle = (of: 'all' | 'draw') => times.map((x) => x[of]).sort((a, b) => a - b)[Math.floor(times.length / 2)]!;
    console.log(`TIME BUDGET ${PAGE} rows and a history: drawn in ${middle('draw').toFixed(0)} ms after the last answer, ${middle('all').toFixed(0)} ms after the click; `
      + `each: ${times.map((x) => `${x.draw.toFixed(0)}/${x.all.toFixed(0)}`).join(' ')}`);
    expect(times.map((x) => x.rows)).toEqual(times.map(() => PAGE));
    expect(middle('draw')).toBeLessThan(DRAW_LIMIT_MS);
    expect(middle('all')).toBeLessThan(ALL_LIMIT_MS);
  });

  it('keeps the focus on "Try again" until it helps', async () => {
    await openExplorer(p.id);
    renameSync(p.dirA, `${p.dirA}-away`);
    try {
      await go('#/');
      await byId('overview').waitForDisplayed();
      await go(to());
      await byId('explorer-retry').waitForDisplayed();
      // it is busy until the next answer, which fails too
      await browser.execute(() => {
        const seen: string[] = ((window as unknown as { retried: string[] }).retried = []);
        new MutationObserver(() => {
          const now = document.querySelector('[data-testid="explorer-retry"]')?.getAttribute('aria-busy') ?? 'gone';
          if (seen.at(-1) !== now) seen.push(now);
        }).observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['aria-busy'] });
      });
      await byId('explorer-retry').click();
      await browser.waitUntil(async () => (await browser.execute(() => (window as unknown as { retried: string[] }).retried.join(' '))).endsWith('true false'),
        { timeoutMsg: '"Try again" does not end with a second error' });
      await waitForFocus('explorer-retry');
    } finally {
      renameSync(`${p.dirA}-away`, p.dirA);
    }
    await browser.keys('Enter');
    await byId('explorer-error').waitForExist({ reverse: true });
    await browser.waitUntil(async () => (await focus()).text === p.name, { timeoutMsg: 'the focus is not on the folder after "Try again"' });
    await inRow('budget.ods', 'file-name').waitForExist();
  });

  describe('looks right', () => {
    const LOOKS = [[800, 560], [1280, 800]].flatMap(([width, height]) =>
      (['en', 'de'] as const).flatMap((language) => (['light', 'dark'] as const).map((theme) => ({ width: width!, height: height!, language, theme }))));

    /** Goes through all looks. see() takes a picture and names what does not fit. */
    async function everyLook(visit: (see: (scene: string) => Promise<void>) => Promise<void>): Promise<void> {
      const bad: string[] = [];
      for (const { width, height, language, theme } of LOOKS) {
        await setSize(width, height);
        await setLook(language, theme);
        await openExplorer(p.id);
        await visit(async (scene) => {
          await shot(`${width}-${theme}-${language}-${scene}`);
          bad.push(...(await misfits()).map((m) => `${width} ${language} ${scene}: ${m}`));
        });
      }
      await setLook('en', 'light');
      expect(bad).toEqual([]);
    }

    it('now, in the past, with a history and a question', async () => {
      await everyLook(async (see) => {
        await see('list');
        await byId('explorer-state').click();
        await see('calendar');
        await browser.keys('Escape');
        await openHistory('budget.ods');
        await see('history');
        await calendarAt(dayKey(MORNING));
        await byId(`calendar-day-${dayKey(MORNING)}`).click();
        await loaded();
        await see('calendar-times');
        await browser.keys('Escape');
        await byId('explorer-calendar').waitForExist({ reverse: true });
        await browser.execute(() => scrollTo(0, 0));
        await see('past');
        for (let i = 0; i < 2; i++) await byId('explorer-older').click(); // from the newest state of that day to the oldest
        await loaded();
        await enter('letters');
        await byId('folder-reset').click();
        await byId('restore-question').waitForDisplayed();
        await see('question');
        await byId('confirm-cancel').click();
        await byId('restore-question').waitForExist({ reverse: true });
      });
    });

    it('with a result', async () => {
      await setLook('en', 'light');
      await openExplorer(p.id);
      await byId('explorer-older').click();
      for (let i = 0; i < 4; i++) {
        await loaded();
        await byId('explorer-older').click();
      }
      await loaded();
      await enter('letters');
      await byId('folder-reset').click();
      await confirm();
      await outcome();
      await everyLook(async (see) => {
        await outcome();
        await see('result');
      });
    });

    it('with a long result, which never hides what has the focus', async () => {
      await setSize(800, 560);
      await openExplorer(p.id);
      await outcome();
      await byId('restore-reasons').$('summary').click(); // as long as it gets
      await tabTo('file-name', 'many');
      await browser.keys('Enter');
      await waitForPath('many');
      const hidden: string[] = [];
      let last = '';
      for (let i = 0; i < 80 && last !== 'file-030.txt'; i++) {
        await browser.keys('Tab');
        const at = await browser.execute(async () => {
          for (let f = 0; f < 2; f++) await new Promise(requestAnimationFrame);
          const e = document.activeElement as HTMLElement;
          const name = e.closest('[data-testid="file-row"]')?.querySelector('[data-testid="file-name"]')?.textContent;
          if (!name) return null;
          const r = e.getBoundingClientRect();
          const top = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
          return { name, id: e.dataset['testid'], free: !!top && (e.contains(top) || top.contains(e)), y: Math.round(r.y), by: top?.closest('[data-testid]')?.getAttribute('data-testid') };
        });
        if (!at) continue;
        if (at.id === 'file-history') last = at.name;
        if (!at.free) hidden.push(`${at.id} of ${at.name} at ${at.y} is behind ${at.by}`);
      }
      expect(last).toBe('file-030.txt');
      if (hidden.length > 0) await shot('800-hidden-behind-the-result');
      expect(hidden).toEqual([]);
    });

    it('without the hub, where only what is on this device can be brought back', async () => {
      hubDown(A, true);
      await restartA();
      await setLook('en', 'light');
      await openExplorer(p.id);
      await byId('explorer-list-notice').waitForDisplayed();
      await expect(byId('restore-outcome')).not.toBeExisting(); // the result went with the daemon

      // looking goes on
      await calendarAt(dayKey(YESTERDAY));
      await byId(`calendar-day-${dayKey(YESTERDAY)}`).click();
      await browser.keys('Escape');
      await loaded();
      await expect(byId('folder-far')).toBeDisplayed();
      await expect(byId('folder-reset')).toHaveAttribute('aria-disabled', 'true');
      await byId('explorer-back-to-now').click();
      await loaded();
      await openHistory('budget.ods');
      const only = entry(`${BUDGETS[2].text.length} B`);
      await expect(only.$('[data-testid="history-far"]')).toBeDisplayed();
      await expect(only.$('[data-testid="history-reset"]')).toHaveAttribute('aria-disabled', 'true');

      await everyLook(async (see) => {
        await byId('explorer-list-notice').waitForDisplayed();
        await see('offline');
        await openHistory('budget.ods');
        await see('offline-history');
      });

      // what Syncthing kept on this device
      await setLook('en', 'light');
      put(p.dirB, 'notes.txt', NOTES[0].text, NOTES[0].at);
      await browser.waitUntil(() => onA('notes.txt') === NOTES[0].text, { timeout: 120_000, timeoutMsg: 'A never got the notes' });
      await openExplorer(p.id);
      await openHistory('notes.txt');
      await entry(`${NOTES[1].text.length} B`).$('[data-testid="history-copy"]').click();
      expect(await outcome()).toContain(`notes${stamp(NOTES[1].at)}.txt`);
      expect(onA(`notes${stamp(NOTES[1].at)}.txt`)).toBe(NOTES[1].text);
      await dismiss();
    });

    it('with a hub that was never reached', async () => {
      forgetHub(A);
      knowHub(A);
      await openExplorer(p.id);
      await byId('explorer-list-notice').waitForDisplayed();
      await expect(byId('explorer-state')).toHaveAttribute('aria-disabled', 'true');
      await expect(byId('explorer-list-hub')).toBeDisplayed();
      await inRow('budget.ods', 'file-name').waitForExist();
      await setLook('de', 'light');
      await openExplorer(p.id);
      await setSize(800, 560);
      expect(await misfits()).toEqual([]);
      await shot('800-light-de-never-reached');
      hubDown(A, false);
      await setLook('en', 'light');
    });
  });

  it('has no complaint of the page so far', async () => {
    expect(await problems()).toEqual([]);
  });

  it('says that an older daemon does not know it', async () => {
    await go('#/');
    await stopDaemon(A);
    const end = await oldDaemon(A, B, 5);
    try {
      await $(`[data-testid="pool-row-${p.name}"]`).waitForExist({ timeout: 60_000 });
      await go(`#/pool/${p.id}`);
      await byId('pool-versions').click();
      await byId('explorer-old-daemon').waitForDisplayed();
      await expect(byId('explorer')).not.toBeExisting();
      await expect(byId('explorer-old-daemon')).toHaveText(expect.stringMatching(/\S{3}/));
      await shot('old-daemon');
      await byId('explorer-old-daemon').$('a').click();
      await browser.waitUntil(() => browser.execute(() => document.activeElement?.matches('[data-section="updates"] h2')), { timeoutMsg: 'the link does not lead to the updates' });
      await expect($('[data-section="updates"] h2')).toBeDisplayedInViewport();
      await browser.back();
      await byId('explorer-old-daemon').waitForDisplayed();
    } finally {
      await end();
      startDaemon(A);
      await waitUp(A);
    }
    // the newer one is there: the tab is, too, without a reload
    await byId('explorer').waitForExist({ timeout: 60_000 });
    await loaded();
    await inRow('budget.ods', 'file-name').waitForExist();
  });

  afterEach(async function () {
    await shotOfFailure(this.currentTest);
  });
});
