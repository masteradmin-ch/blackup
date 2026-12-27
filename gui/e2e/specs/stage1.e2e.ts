import { browser, $, expect } from '@wdio/globals';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { cli, readRun, stopDaemon } from '../cluster';

const nodes = readRun();
const [A, B] = nodes;

describe('stage 1', () => {
  it('shows the overview of an empty daemon', async () => {
    await expect($('[data-testid="overview"]')).toBeDisplayed();
    await expect($('[data-testid="overall"]')).toHaveText(expect.stringContaining('Everything in sync'));
  });

  it('creates a pool, shows the code, and the list updates by push when B joins', async () => {
    const dirA = join(A.data, 'e2e');
    mkdirSync(dirA, { recursive: true });
    await $('[data-testid="nav-create"]').click();
    await $('[data-testid="create-name"]').setValue('e2e');
    await $('[data-testid="create-folder"]').setValue(dirA);
    await $('[data-testid="create-submit"]').click();

    const codeBox = $('[data-testid="invite-code"]');
    await codeBox.waitUntil(async () => (await codeBox.getValue()).startsWith('BLK1-'), { timeout: 30_000 });
    const code = await codeBox.getValue();
    await $('[data-testid="invite-copy"]').click();
    await expect($('[data-testid="invite-copied"]')).toBeDisplayed();

    cli(B, 'pool', 'join', code, '--path', join(B.data, 'e2e'));

    await $('[data-testid="nav-overview"]').click();
    const members = $('[data-testid="pool-members-e2e"]');
    // no reload, no navigation: only the watch push can update this
    await members.waitUntil(async () => (await members.getText()).includes('2 members'), {
      timeout: 120_000,
      timeoutMsg: 'pool list did not update after B joined',
    });
  });

  it('shows "daemon down" when the daemon stops and reconnects after "Start daemon"', async () => {
    await stopDaemon(A);
    await expect($('[data-testid="daemon-down"]')).toBeDisplayed({ wait: 20_000 });
    await $('[data-testid="start-daemon"]').click();
    await $('[data-testid="daemon-down"]').waitForDisplayed({ reverse: true, timeout: 120_000 });
    await expect($('[data-testid="pool-row-e2e"]')).toBeDisplayed({ wait: 30_000 });
  });

  afterEach(async function () {
    if (this.currentTest?.state === 'failed') {
      await browser.saveScreenshot(join(import.meta.dirname, `../.run/${this.currentTest.title.replace(/\W+/g, '_')}.png`));
    }
  });
});
