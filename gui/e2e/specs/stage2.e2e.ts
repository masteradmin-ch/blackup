import { browser, $, expect } from '@wdio/globals';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { cli, readRun } from '../cluster';

const [A, B] = readRun();

async function until(fn: () => boolean, ms: number, msg: string): Promise<void> {
  const end = Date.now() + ms;
  while (!fn()) {
    if (Date.now() > end) throw new Error(msg);
    await new Promise((r) => setTimeout(r, 500));
  }
}

const read = (p: string) => {
  try {
    return readFileSync(p, 'utf8');
  } catch {
    return '';
  }
};

async function go(hash: string): Promise<void> {
  await browser.execute((h) => { location.hash = h; }, hash);
}

describe('stage 2', () => {
  before(() => {
    const dirA = join(A.data, 'e2e2');
    mkdirSync(dirA, { recursive: true });
    cli(A, 'pool', 'create', 'e2e2', '--path', dirA);
    const code = cli(A, 'pool', 'invite', 'e2e2').trim().split('\n').pop()!.trim();
    cli(B, 'pool', 'join', code, '--path', join(B.data, 'e2e2'));
  });

  it('changes the ignore list', async () => {
    await go('#/pool/e2e2/settings');
    const area = $('#ignores');
    await area.waitForDisplayed({ timeout: 30_000 });
    await area.setValue([await area.getValue(), '*.tmp'].filter((l) => l !== '').join('\n'));
    await $('button=Save ignore list').click();
    await $('p=Ignore list saved.').waitForDisplayed({ timeout: 30_000 });
    const out = cli(A, 'pool', 'ignores', 'e2e2');
    expect(out.split('\n').some((l) => l.trim().endsWith('*.tmp'))).toBe(true);
  });

  it('restores an earlier version of a file', async () => {
    const afile = join(A.data, 'e2e2', 'note.txt');
    const bfile = join(B.data, 'e2e2', 'note.txt');
    writeFileSync(afile, 'v1');
    await until(() => read(bfile) === 'v1', 180_000, 'B never got v1');
    writeFileSync(bfile, 'v2');
    await until(() => read(afile) === 'v2', 180_000, 'A never got v2');

    await go('#/pool/e2e2/versions');
    await $('#vpath').setValue('note.txt');
    await $('button=Show versions').click();
    const restore = $('button=Restore');
    await restore.waitForDisplayed({ timeout: 60_000 });
    await restore.click();
    const target = $('section[role=status] code');
    await target.waitForDisplayed({ timeout: 60_000 });
    const dir = await target.getText();
    expect(dir.startsWith(join(A.home, 'restore'))).toBe(true);
    expect(read(join(dir, 'note.txt'))).toBe('v1');
  });

  it('changes when something is reported, and keeps what is typed on another tab', async () => {
    await $('[data-testid="nav-notifications"]').click();
    await $('[data-testid="tab-channels"]').click();
    await $('[data-testid="channel-change-mail"]').click();
    await $('#mail-host').setValue('smtp.example.org');
    await $('#disk_min_free_pct').setValue('7');
    await $('[data-testid="tab-earlier"]').click();
    await $('#mail-host').waitForDisplayed({ reverse: true, timeout: 10_000 });
    await $('[data-testid="tab-channels"]').click();
    await $('#mail-host').waitForDisplayed({ timeout: 10_000 });
    expect(await $('#mail-host').getValue()).toBe('smtp.example.org');
    await $('[data-testid="general-save"]').click();
    await $('p=Saved.').waitForDisplayed({ timeout: 30_000 });
    expect(JSON.parse(cli(A, 'notify', 'status', '--json')).disk_min_free_pct).toBe(7);
  });

  it('sets up access to a hub that cannot be reached, says so, and removes it again', async () => {
    await $('[data-testid="nav-backup"]').click();
    const target = $('#hubtarget');
    await target.waitForDisplayed({ timeout: 30_000 });
    await expect($('h2=Backups of your pools')).not.toBeExisting();
    await target.setValue('hub.invalid'); // a name that never exists, so nobody is asked
    await $('button=Set up').click();
    await $('strong=Asks the hub hub.invalid.').waitForDisplayed({ timeout: 30_000 });
    await $('strong=The hub cannot be reached').waitForDisplayed({ timeout: 90_000 });
    await $('button=Remove hub access').click();
    await $('[data-testid="confirm-ok"]').click();
    await target.waitForDisplayed({ timeout: 30_000 });
    await expect($('h2=Backups of your pools')).not.toBeExisting();
  });

  it('switches the language without reload', async () => {
    await $('[data-testid="nav-settings"]').click();
    await $('#lang').selectByAttribute('value', 'de');
    await expect($('[data-testid="nav-settings"]')).toHaveText('Einstellungen', { wait: 10_000 });
    // a half-written or missing gui.json must make waitUntil retry, not abort
    const guiJson = (): { language?: string } => {
      try {
        return JSON.parse(readFileSync(join(A.home, 'gui', 'gui.json'), 'utf8'));
      } catch {
        return {};
      }
    };
    await browser.waitUntil(() => guiJson().language === 'de', { timeout: 10_000, timeoutMsg: 'language de not persisted' });
    await $('#lang').selectByAttribute('value', 'en');
    await expect($('[data-testid="nav-settings"]')).toHaveText('Settings', { wait: 10_000 });
    await browser.waitUntil(() => guiJson().language === 'en', { timeout: 10_000, timeoutMsg: 'language en not persisted' });
  });

  it('leads /device and /traffic to their section of the settings, and switches the theme at once', async () => {
    for (const [hash, heading] of [['#/traffic', 'Traffic'], ['#/device', 'This device']] as const) {
      await go(hash);
      await browser.waitUntil(async () => (await browser.execute(() => document.activeElement?.textContent)) === heading,
        { timeout: 10_000, timeoutMsg: `${hash}: heading ${heading} has no focus` });
    }
    const theme = async (value: string) => {
      await $(`label:has(input[name="theme"][value="${value}"])`).click();
      await browser.waitUntil(async () => {
        try {
          return JSON.parse(readFileSync(join(A.home, 'gui', 'gui.json'), 'utf8')).theme === value;
        } catch {
          return false;
        }
      }, { timeout: 10_000, timeoutMsg: `theme ${value} not persisted` });
    };
    await theme('dark');
    await expect($('html')).toHaveAttribute('data-theme', 'dark');
    await theme('system');
  });

  afterEach(async function () {
    if (this.currentTest?.state === 'failed') {
      await browser.saveScreenshot(join(import.meta.dirname, `../.run/${this.currentTest.title.replace(/\W+/g, '_')}.png`));
    }
  });
});
