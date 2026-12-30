// The explorer for earlier versions with a hub: A looks and restores, B backs up (see hub.ts and papers.ts).
import { browser, $, expect } from '@wdio/globals';
import { existsSync, mkdirSync, readdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { cli, readRun } from '../cluster';
import { backupNow, downloads, hubSlow } from '../hub';
import {
  allById, byId, calendarAt, confirm, dismiss, enter, entry, go, inRow, inSight, loaded, misfits, names, openExplorer, openHistory, outcome, pickNext, problems, row,
  shotOfFailure, waitForFocus, waitForNames, watchPage, watchRow,
} from '../page';
import { BUDGETS, dayKey, daysAgo, forgetHub, knowHub, LOST, makePapers, MORNING, NOTES, OLD, put, read, stamp, until, type Papers } from '../papers';

const [A, B] = readRun();
const ALL = ['letters', 'many', 'plans', 'Straßenpläne für Zürich', 'budget.ods', 'lost.txt', 'notes.txt'];
const stashed = (dir: string) => (existsSync(join(dir, '.stversions')) ? readdirSync(join(dir, '.stversions')) : []);

describe('the explorer for earlier versions', () => {
  let p: Papers;
  const onA = (path: string) => read(join(p.dirA, path));
  const onB = (path: string) => read(join(p.dirB, path));
  const crumbs = async () => (await byId('explorer-crumbs').getText()).replace(/\s*\/\s*/g, '/').replace(/\s*\n\s*/g, '');
  /**
   * Of something brought back: its row is there all the time, once, and soon without "Deleted". Syncthing looks at
   * changes after 1 s here (cluster.ts), so a gap before it knows the file is short; the Go tests hold it open for certain.
   */
  const isBack = async (name: string) => {
    await loaded();
    const seen = await watchRow(name, 3000);
    expect(seen).not.toContain(null);
    expect(seen.filter((s) => s?.includes(' and '))).toEqual([]); // two rows of one name, see watchRow
    expect(seen.at(-1)).toBe('');
  };
  const crumb = (name: string) => byId('explorer-crumbs').$(`button=${name}`);

  before(async () => {
    p = await makePapers(A, B, 'papers');
    knowHub(A);
    await watchPage();
    await openExplorer(p.id);
  });
  after(async () => {
    hubSlow(A, false);
    cli(A, 'resume');
    forgetHub(A);
    await go('#/');
  });

  it('lists the pool with what was deleted, and leads into folders and back', async () => {
    await waitForNames(ALL);
    await expect(inRow('plans', 'file-status')).toHaveText(expect.stringContaining('Deleted before'));
    await expect(inRow('lost.txt', 'file-status')).toHaveText(expect.stringMatching(/^Deleted (?!before)/));
    await expect(inRow('budget.ods', 'file-status')).not.toBeExisting();
    await expect(byId('explorer-list-notice')).not.toBeExisting(); // nothing to say about the list

    await byId('explorer-deleted').click();
    await waitForNames(ALL.filter((n) => n !== 'plans' && n !== 'lost.txt'));
    await byId('explorer-deleted').click();
    await waitForNames(ALL);

    await enter('letters');
    await waitForNames(['2025', 'anna.txt', 'ben.txt', 'elsewhere']);
    await enter('2025');
    await waitForNames(['tax.txt']);
    expect(await crumbs()).toBe('papers/letters/2025');
    await crumb('letters').click();
    await waitForNames(['2025', 'anna.txt', 'ben.txt', 'elsewhere']);
    await crumb('papers').click();
    await waitForNames(ALL);
  });

  it('shows the pool as it was, by the calendar and step by step', async () => {
    const none = dayKey(daysAgo(2, 12)); // a day without a backup
    await calendarAt(none);
    await expect(byId(`calendar-day-${none}`)).toHaveAttribute('aria-disabled', 'true');
    await calendarAt(dayKey(MORNING));
    await byId(`calendar-day-${dayKey(MORNING)}`).click();
    await expect(allById('calendar-time')).toBeElementsArrayOfSize(2);
    await byId('explorer-past').waitForDisplayed();
    await allById('calendar-time')[1]!.click(); // the newest is the first
    await byId('explorer-calendar').waitForExist({ reverse: true });
    await loaded();
    await waitForNames(['letters', 'plans', 'budget.ods']);
    await enter('letters');
    await expect(row('anna.txt')).toHaveText(expect.stringContaining('10 B'));

    // the folder stays the same from state to state
    await byId('explorer-newer').click();
    await loaded();
    await expect(row('anna.txt')).toHaveText(expect.stringContaining('21 B'));
    await crumb('papers').click();
    await waitForNames(['letters', 'plans', 'budget.ods']);
    await byId('explorer-newer').click(); // YESTERDAY has no plans, but knows that they were there
    await waitForNames(['letters', 'plans', 'budget.ods']);
    await expect(inRow('plans', 'file-status')).toHaveText(expect.stringContaining('Deleted'));
    for (let i = 0; i < 3; i++) await byId('explorer-older').click();
    await loaded();
    await expect(row('budget.ods')).toHaveText(expect.stringContaining('9 B'));
    await expect(byId('explorer-older')).toHaveAttribute('aria-disabled', 'true');

    await byId('explorer-back-to-now').click();
    await waitForNames(ALL);
    await expect(byId('explorer-past')).not.toBeExisting();
    await expect(byId('explorer-newer')).toHaveAttribute('aria-disabled', 'true');
  });

  it('finds files in the whole pool, also deleted ones, in any case and Unicode form', async () => {
    const search = byId('explorer-search');
    await search.setValue('ROOF');
    await waitForNames(['roof.txt']);
    await expect(inRow('roof.txt', 'file-status')).toHaveText(expect.stringContaining('plans / house'));
    await search.setValue('übersicht #1 100%'.normalize('NFD'));
    await waitForNames(['Übersicht #1 100%.txt']);
    await search.setValue('nothing has this name');
    await byId('explorer-empty').waitForDisplayed();
    await search.setValue('file-');
    await byId('explorer-more-hits').waitForDisplayed();
    expect((await names()).length).toBe(200);
    await search.click();
    await browser.keys('Escape');
    await waitForNames(ALL);
  });

  it('has the versions of a file, and copies one next to it', async () => {
    expect(await (await openHistory('budget.ods')).length).toBe(3);
    await expect(entry(`${BUDGETS[1].text.length} B`)).toHaveText(expect.stringContaining('in the backup'));
    await expect(entry(`${BUDGETS[0].text.length} B`).$('[data-testid="history-copy"]')).not.toBeExisting(); // it is there now
    await entry(`${BUDGETS[1].text.length} B`).$('[data-testid="history-copy"]').click();
    const copy = `budget${stamp(BUDGETS[1].at)}.ods`;
    expect(await outcome()).toContain(copy);
    expect(onA(copy)).toBe(BUDGETS[1].text);
    expect(onA('budget.ods')).toBe(BUDGETS[0].text);
    await dismiss();
    await inRow(copy, 'file-name').waitForExist();
    await until('the copy is on B', () => onB(copy) === BUDGETS[1].text);
  });

  it('asks before it resets a file, and does nothing after "Cancel"', async () => {
    await openHistory('budget.ods');
    const reset = entry(`${BUDGETS[2].text.length} B`).$('[data-testid="history-reset"]');
    await reset.click();
    await byId('restore-question').waitForDisplayed();
    await waitForFocus('confirm-cancel');
    await byId('confirm-cancel').click();
    await byId('restore-question').waitForExist({ reverse: true });
    await waitForFocus('history-reset');
    expect(onA('budget.ods')).toBe(BUDGETS[0].text);

    await reset.click();
    await confirm();
    expect(await outcome()).toContain('budget.ods');
    expect(onA('budget.ods')).toBe(BUDGETS[2].text);
    const kept = stashed(p.dirA).filter((f) => /^budget~.*\.ods$/.test(f));
    expect(kept.map((f) => read(join(p.dirA, '.stversions', f)))).toEqual([BUDGETS[0].text]);
    await dismiss();
    await until('B has the old budget', () => onB('budget.ods') === BUDGETS[2].text);
  });

  it('brings back a file and a folder that were deleted', async () => {
    await openHistory('lost.txt');
    await entry(`${LOST.text.length} B`).$('[data-testid="history-reset"]').click();
    await confirm();
    await outcome();
    expect(onA('lost.txt')).toBe(LOST.text);
    await isBack('lost.txt');
    await dismiss();

    await openHistory('plans');
    await allById('history-reset')[0]!.click(); // of the newest state that has it
    await expect(byId('restore-question')).toHaveText(expect.stringContaining('2 files come back.'));
    await confirm();
    await outcome();
    expect([onA('plans/garden.txt'), onA('plans/house/roof.txt')]).toEqual(['garden\n', 'roof\n']);
    await isBack('plans');
    await dismiss();
    await until('B has both again', () => onB('plans/house/roof.txt') === 'roof\n' && onB('lost.txt') === LOST.text);
  });

  it('resets a folder to a state, and says what stays and what it cannot restore', async () => {
    await openHistory('letters');
    const oldest = allById('history-look');
    await oldest[(await oldest.length) - 1]!.click();
    await loaded();
    await waitForNames(['2025', 'anna.txt', 'elsewhere']);
    expect(await crumbs()).toBe('papers/letters');
    await byId('folder-reset').click();
    const question = byId('restore-question');
    await question.waitForDisplayed();
    for (const s of ['1 file gets its old content again.', '1 file already matches', '1 file did not exist then.', '1 entry cannot be restored.']) {
      await expect(question).toHaveText(expect.stringContaining(s));
    }
    await byId('restore-reasons').$('summary').click();
    await expect(question).toHaveText(expect.stringContaining('elsewhere”: The link leads out of the pool'));
    await confirm();
    await outcome();
    expect(onA('letters/anna.txt')).toBe('Dear Anna\n');
    expect(onA('letters/ben.txt')).toBe('Dear Ben\n');
    expect(readdirSync(join(p.dirA, 'letters')).sort()).toEqual(['2025', 'anna.txt', 'ben.txt']);
    await expect(byId('explorer-past')).not.toBeExisting(); // what is shown is the result
    await dismiss();
    await until('B has the old letter', () => onB('letters/anna.txt') === 'Dear Anna\n');
    expect(onB('letters/ben.txt')).toBe('Dear Ben\n');
    expect(readdirSync(join(p.dirB, 'letters')).sort()).toEqual(['2025', 'anna.txt', 'ben.txt']);
  });

  it('copies a past folder next to it, and the whole pool to Downloads', async () => {
    await openExplorer(p.id);
    await byId('explorer-older').click();
    for (;;) {
      await loaded();
      if ((await byId('explorer-older').getAttribute('aria-disabled')) === 'true') break;
      await byId('explorer-older').click();
    }
    await byId('folder-copy').click();
    const name = `papers${stamp(OLD)}`;
    expect(await outcome()).toContain(join(downloads(A), name));
    expect(read(join(downloads(A), name, 'budget.ods'))).toBe(BUDGETS[2].text);
    expect(read(join(downloads(A), name, 'plans/house/roof.txt'))).toBe('roof\n');
    await dismiss();

    await enter('letters');
    await byId('folder-copy').click();
    const copy = `letters${stamp(OLD)}`;
    expect(await outcome()).toContain(copy);
    expect([onA(`${copy}/anna.txt`), onA(`${copy}/2025/tax.txt`)]).toEqual(['Dear Anna\n', 'tax\n']);
    expect(existsSync(join(p.dirA, copy, 'ben.txt'))).toBe(false);
    await dismiss();
    await until('the copy is on B', () => onB(`${copy}/anna.txt`) === 'Dear Anna\n' && onB(`${copy}/2025/tax.txt`) === 'tax\n');
    expect(readdirSync(join(p.dirB, copy)).sort()).toEqual(['2025', 'anna.txt']);
    await byId('explorer-back-to-now').click();
    await loaded();
  });

  it('saves a version in a folder of choice, but not in the pool', async () => {
    const chosen = join(dirname(A.home), 'my choice');
    mkdirSync(chosen, { recursive: true });
    await openExplorer(p.id);
    await openHistory('notes.txt');
    const elsewhere = entry(`${NOTES[1].text.length} B`).$('[data-testid="history-elsewhere"]');
    await pickNext(p.dirA);
    await elsewhere.click();
    await byId('restore-message').waitForDisplayed();
    await expect(byId('restore-message')).toHaveText(expect.stringContaining('This folder is part of a pool. Choose another one'));
    expect(existsSync(join(p.dirA, `notes.txt${stamp(NOTES[1].at)}`))).toBe(false);

    await pickNext(chosen);
    await elsewhere.click();
    expect(await outcome()).toContain(chosen);
    const [made] = readdirSync(chosen);
    expect(read(join(chosen, made!, 'notes.txt'))).toBe(NOTES[1].text);
    expect(onA('notes.txt')).toBe(NOTES[0].text);
    await dismiss();
  });

  it('goes on with a restore when the tab is left, and stops it on "Cancel"', async () => {
    const start = async () => {
      await openHistory('budget.ods');
      hubSlow(A, true);
      await entry(`${BUDGETS[1].text.length} B`).$('[data-testid="history-reset"]').click();
      await confirm();
      await byId('restore-progress').waitForDisplayed();
    };
    try {
      await start();
      await (await inSight(byId('pool-devices'))).click();
      await byId('explorer').waitForExist({ reverse: true });
      await byId('pool-versions').click();
      await byId('restore-progress').waitForDisplayed();
      await byId('restore-cancel').click();
      await outcome();
      expect(onA('budget.ods')).toBe(BUDGETS[2].text);
      hubSlow(A, false);
      await dismiss();

      await start();
      await go('#/settings');
      await byId('explorer').waitForExist({ reverse: true });
    } finally {
      hubSlow(A, false);
    }
    await until('the restore has ended', () => onA('budget.ods') === BUDGETS[1].text);
    await go(`#/pool/${p.id}/versions`);
    expect(await outcome()).toContain('budget.ods');
    await dismiss();
  });

  it('tells what has not arrived yet from what was deleted', async () => {
    await until('B is where A is', () => onB('budget.ods') === BUDGETS[1].text);
    cli(A, 'pause');
    put(p.dirB, 'later.txt', 'written while A was paused\n');
    backupNow(B, p.name);
    forgetHub(A); // so that the hub is asked at once, and not in a minute
    knowHub(A);
    await openExplorer(p.id);
    await inRow('later.txt', 'file-status').waitForExist();
    await expect(inRow('later.txt', 'file-status')).toHaveText('Not on this device yet');
    cli(A, 'resume');
    await until('the file has arrived', () => onA('later.txt') !== null);
    await openExplorer(p.id);
    await inRow('later.txt', 'file-name').waitForExist();
    await expect(inRow('later.txt', 'file-status')).not.toBeExisting();
  });

  it('leads from a solved conflict to the version, as often as the link is followed', async () => {
    const file = 'Straßenpläne für Zürich/Übersicht #1 100%.txt';
    const copy = file.replace('.txt', '.sync-conflict-20261104-120001-ABCDEFG.txt');
    writeFileSync(join(p.dirA, copy), 'the other map\n');
    await go('#/');
    await byId('overview').waitForDisplayed();
    await go(`#/pool/${p.id}/conflicts`);
    await byId(`conflict-keep-${file}`).waitForDisplayed();
    await byId(`conflict-keep-${file}`).click();
    await byId('confirm-ok').click();
    const link = byId('conflicts-result-versions');
    await link.waitForDisplayed();
    const target = (await link.getAttribute('href'))!;
    expect(target).toContain('?path=');

    const steps = await browser.execute(() => history.length);
    const arrived = async () => {
      await inRow('Übersicht #1 100%.txt', 'history').waitForDisplayed();
      await expect(byId('version-copy-name')).toHaveText(expect.stringContaining('sync-conflict-20261104-120001'));
      expect(await crumbs()).toBe('papers/Straßenpläne für Zürich');
      // the address says only the tab, so the same link is a new address the next time
      expect(await browser.execute(() => location.hash)).toBe(`#/pool/${p.id}/versions`);
    };
    await link.click();
    await arrived();
    expect(await browser.execute(() => history.length)).toBe(steps + 1);
    await crumb('papers').click();
    await loaded();
    await expect(byId('history')).not.toBeExisting();
    // The conflicts have forgotten their result by now, so the same address is followed from here. With a
    // real click: "back" of WebKit passes over what a script alone has opened.
    await browser.execute((h) => {
      const a = document.createElement('a');
      a.id = 'same-link';
      a.href = h;
      a.textContent = 'the same link';
      a.style.cssText = 'position: fixed; top: 0; right: 50%; z-index: 99; padding: 16px';
      document.body.append(a);
    }, target);
    await $('#same-link').click();
    await browser.execute(() => document.getElementById('same-link')?.remove());
    await arrived();
    await browser.back();
    await browser.waitUntil(async () => (await browser.execute(() => location.hash)) === `#/pool/${p.id}/versions`, { timeoutMsg: '"back" does not lead to the tab' });
    await byId('history').waitForExist({ reverse: true, timeoutMsg: '"back" leaves the history open' });
  });

  it('fits into the window at the end, and nothing on the way made the page complain', async () => {
    expect(await misfits()).toEqual([]);
    expect(await problems()).toEqual([]);
  });

  afterEach(async function () {
    await shotOfFailure(this.currentTest);
  });
});
