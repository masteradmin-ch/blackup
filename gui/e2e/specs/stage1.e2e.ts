import { browser, $, $$, expect } from '@wdio/globals';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { cli, readRun, stopDaemon } from '../cluster';

const nodes = readRun();
const [A, B] = nodes;

describe('stage 1', () => {
  it('shows the overview of an empty daemon', async () => {
    await expect($('[data-testid="overview"]')).toBeDisplayed();
    await expect($('[data-testid="overall"]')).toHaveText(expect.stringContaining('No pools yet.'));
  });

  it('creates a pool, shows the code, and the list updates by push when B joins', async () => {
    const dirA = join(A.data, 'e2e');
    mkdirSync(dirA, { recursive: true });
    await $('[data-testid="nav-add"]').click();
    await $('[data-testid="nav-create"]').click();
    await $('[data-testid="create-name"]').setValue('e2e');
    // the other way and back: what was typed is still there
    await $('[data-testid="nav-join"]').click();
    await expect($('[data-testid="join-code"]')).toBeDisplayed();
    await expect($('[data-testid="create-name"]')).not.toBeDisplayed();
    await $('[data-testid="nav-create"]').click();
    await expect($('[data-testid="create-name"]')).toHaveValue('e2e');
    await $('[data-testid="create-folder"]').setValue(dirA);
    await $('[data-testid="create-submit"]').click();

    const codeBox = $('[data-testid="invite-code"]');
    await codeBox.waitUntil(async () => (await codeBox.getValue()).startsWith('BLK1-'), { timeout: 30_000 });
    const code = await codeBox.getValue();
    await $('[data-testid="invite-copy"]').click();
    await expect($('[data-testid="invite-copied"]')).toBeDisplayed();

    cli(B, 'pool', 'join', code, '--path', join(B.data, 'e2e'));

    await $('[data-testid="nav-overview"]').click();
    const row = $('[data-testid="pool-row-e2e"]');
    // no reload, no navigation: only the watch push can add B's column and bring both up to date
    await browser.waitUntil(async () => (await row.$$('td').map((c) => c.getText())).join() === 'Up to date,Up to date', {
      timeout: 120_000,
      timeoutMsg: 'the device board did not update after B joined',
    });
    await expect($$('[data-testid="device-board"] thead th')).toBeElementsArrayOfSize(3);
  });

  it('says that blackup is not running when the daemon stops and reconnects after "Start blackup"', async () => {
    await stopDaemon(A);
    await expect($('[data-testid="daemon-down"]')).toHaveText(expect.stringContaining('blackup is not running'), { wait: 20_000 });
    await $('[data-testid="start-daemon"]').click();
    // looked up again each time: the box stays and only changes its test ID
    await browser.waitUntil(async () => !(await $('[data-testid="daemon-down"]').isExisting()), {
      timeout: 120_000,
      timeoutMsg: 'still "not running" after "Start blackup"',
    });
    await expect($('[data-testid="pool-row-e2e"]')).toBeDisplayed({ wait: 30_000 });
  });

  afterEach(async function () {
    if (this.currentTest?.state === 'failed') {
      await browser.saveScreenshot(join(import.meta.dirname, `../.run/${this.currentTest.title.replace(/\W+/g, '_')}.png`));
    }
  });
});
