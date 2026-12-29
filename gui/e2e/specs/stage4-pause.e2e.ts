import { browser, $, $$, expect } from '@wdio/globals';
import { existsSync, mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { cli, readRun } from '../cluster';

const [A, B] = readRun();
const POOL = 'e2e4';

async function go(hash: string): Promise<void> {
  await browser.execute((h) => { location.hash = h; }, hash);
}

const paused = () => JSON.parse(cli(A, 'status', '--json')) as { paused: boolean; paused_until?: string };
const overall = () => $('[data-testid="overall"]');
const cells = async () => (await $(`[data-testid="pool-row-${POOL}"]`).$$('td').map((c) => c.getText())).join();

async function waitForCells(want: string): Promise<void> {
  await browser.waitUntil(async () => (await cells()) === want, { timeout: 180_000, timeoutMsg: `the board never said "${want}"` });
}

async function pick(choice: string): Promise<void> {
  const button = $('[data-testid="pause"]');
  await button.waitForDisplayed({ timeout: 60_000 });
  await button.click();
  await $(`button=${choice}`).click();
  await $('[data-testid="resume"]').waitForDisplayed({ timeout: 60_000 });
}

describe('pause', () => {
  before(async () => {
    const dir = join(A.data, POOL);
    mkdirSync(dir, { recursive: true });
    cli(A, 'pool', 'create', POOL, '--path', dir);
    const code = cli(A, 'pool', 'invite', POOL).trim().split('\n').pop()!.trim();
    cli(B, 'pool', 'join', code, '--path', join(B.data, POOL));
    await go('#/');
    await waitForCells('Up to date,Up to date');
  });

  // a failed test must not leave the others with a paused device
  after(() => { cli(A, 'resume'); });

  it('pauses for an hour, says so everywhere, and catches up after "Resume"', async () => {
    await $('[data-testid="pause"]').click();
    expect(await $$('[role="menuitem"]').map((e) => e.getText())).toEqual(['For 1 hour', 'Until tomorrow morning', 'Until I resume']);
    await browser.keys('Escape');
    await $('[role="menu"]').waitForExist({ reverse: true, timeout: 10_000 });

    const before = Date.now();
    await pick('For 1 hour');
    await expect(overall()).toHaveText(expect.stringContaining('Paused until '));
    await waitForCells('Paused,Unknown');
    const s = paused();
    expect(s.paused).toBe(true);
    const minutes = (new Date(s.paused_until!).getTime() - before) / 60_000;
    expect(minutes).toBeGreaterThan(59);
    expect(minutes).toBeLessThan(62);

    writeFileSync(join(A.data, POOL, 'during.txt'), 'during the pause');
    await $('[data-testid="resume"]').click();
    await $('[data-testid="pause"]').waitForDisplayed({ timeout: 60_000 });
    await waitForCells('Up to date,Up to date');
    await browser.waitUntil(() => existsSync(join(B.data, POOL, 'during.txt')), { timeout: 120_000, timeoutMsg: 'B never got the file' });
    expect(paused().paused).toBe(false);
  });

  it('says that inviting does not work while paused, and it does after "Resume" beside it', async () => {
    await pick('Until I resume');
    await go('#/');
    await expect(overall()).toHaveText(expect.stringContaining('Paused until you resume'));
    expect(paused().paused_until).toBeUndefined();

    await go(`#/pool/${POOL}/invite`);
    const refused = $('main [role="alert"]');
    await refused.waitForDisplayed({ timeout: 30_000 });
    await expect(refused).toHaveText(expect.stringContaining('Syncing is paused.'));
    await refused.$('button=Resume').click();
    const code = $('[data-testid="invite-code"]');
    await code.waitForDisplayed({ timeout: 120_000 });
    await code.waitUntil(async () => (await code.getValue()).startsWith('BLK1-'), { timeout: 30_000 });
  });

  it('follows a pause from the command line', async () => {
    await go('#/');
    cli(A, 'pause');
    await $('[data-testid="resume"]').waitForDisplayed({ timeout: 60_000 });
    cli(A, 'resume');
    await $('[data-testid="pause"]').waitForDisplayed({ timeout: 60_000 });
    await waitForCells('Up to date,Up to date');
  });

  afterEach(async function () {
    if (this.currentTest?.state === 'failed') {
      await browser.saveScreenshot(join(import.meta.dirname, `../.run/${this.currentTest.title.replace(/\W+/g, '_')}.png`));
    }
  });
});
