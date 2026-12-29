import { browser, $, $$, expect } from '@wdio/globals';
import { existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { cli, readRun } from '../cluster';

const [A] = readRun();
const POOL = 'e2e3';
const DIR = join(A.data, POOL);
// a copy as Syncthing names it: <name>.sync-conflict-<date>-<time>-<short device ID><ext>
const copyOf = (name: string, n: number) => `${name}.sync-conflict-20261104-12000${n}-ABCDEFG.txt`;

async function go(hash: string): Promise<void> {
  await browser.execute((h) => { location.hash = h; }, hash);
}

// The pool page loads the conflict list when it mounts; a detour remounts it.
async function openConflicts(): Promise<void> {
  await go('#/');
  await $('[data-testid="overview"]').waitForDisplayed({ timeout: 30_000 });
  await go(`#/pool/${POOL}`);
  await $('[data-testid="pool-detail"]').waitForDisplayed({ timeout: 30_000 });
  await $('[data-testid="pool-conflicts"]').click();
}

const file = (path: string) => $(`[data-testid="conflict-file-${path}"]`);
const stashed = () => (existsSync(join(DIR, '.stversions')) ? readdirSync(join(DIR, '.stversions')) : []);

describe('conflicts', () => {
  before(() => {
    mkdirSync(DIR, { recursive: true });
    cli(A, 'pool', 'create', POOL, '--path', DIR);
  });

  it('keeps the one in use for three files at once', async () => {
    ['a', 'b', 'c'].forEach((n, i) => {
      writeFileSync(join(DIR, `${n}.txt`), `current ${n}\n`);
      writeFileSync(join(DIR, copyOf(n, i)), `copy ${n}\n`);
    });
    await openConflicts();
    for (const n of ['a', 'b', 'c']) await file(`${n}.txt`).waitForDisplayed({ timeout: 30_000 });
    await expect($$('[data-testid^="conflict-file-"]')).toBeElementsArrayOfSize(3);
    await expect($('[data-testid="pool-conflicts"]')).toHaveText('Conflicts (3)');

    await $('[data-testid="conflicts-keep-all"]').click();
    await $('[data-testid="confirm-ok"]').click();

    await $('[data-testid="conflicts-empty"]').waitForDisplayed({ timeout: 30_000 });
    await expect($('[data-testid="conflicts-result"]')).toHaveText(expect.stringContaining('Done for 3 files.'));
    for (const [i, n] of ['a', 'b', 'c'].entries()) {
      expect(readFileSync(join(DIR, `${n}.txt`), 'utf8')).toBe(`current ${n}\n`);
      expect(existsSync(join(DIR, copyOf(n, i)))).toBe(false);
    }
    // nothing is hard-deleted: each copy went to .stversions under its own name
    for (const [i, n] of ['a', 'b', 'c'].entries()) {
      const stem = copyOf(n, i).replace(/\.txt$/, '');
      expect(stashed().some((f) => f.startsWith(`${stem}~`))).toBe(true);
    }
  });

  it('shows the differences of one file and uses the other version', async () => {
    writeFileSync(join(DIR, 'd.txt'), 'same\nmine\n');
    const copy = copyOf('d', 3);
    writeFileSync(join(DIR, copy), 'same\ntheirs\n');
    await openConflicts();
    await file('d.txt').waitForDisplayed({ timeout: 30_000 });

    await $(`[data-testid="conflict-diff-toggle-${copy}"]`).click();
    const diff = $('[data-testid="conflict-diff"]');
    await diff.waitForDisplayed({ timeout: 30_000 });
    await expect(diff).toHaveText(expect.stringContaining('-mine'));
    await expect(diff).toHaveText(expect.stringContaining('+theirs'));

    await $(`[data-testid="conflict-take-${copy}"]`).click();
    await $('[data-testid="confirm-ok"]').click();

    await $('[data-testid="conflicts-empty"]').waitForDisplayed({ timeout: 30_000 });
    expect(readFileSync(join(DIR, 'd.txt'), 'utf8')).toBe('same\ntheirs\n');
    expect(existsSync(join(DIR, copy))).toBe(false);
    expect(stashed().some((f) => f.startsWith('d~'))).toBe(true);           // the old current, kept
  });

  it('uses one of two other versions and puts the second away too', async () => {
    writeFileSync(join(DIR, 'e.txt'), 'in use\n');
    const [one, two] = [copyOf('e', 4), copyOf('e', 5)];
    writeFileSync(join(DIR, one), 'one\n');
    writeFileSync(join(DIR, two), 'two\n');
    await openConflicts();
    await file('e.txt').waitForDisplayed({ timeout: 30_000 });
    await expect($$('[data-testid^="conflict-file-"]')).toBeElementsArrayOfSize(1);

    await $(`[data-testid="conflict-take-${one}"]`).click();
    await $('[data-testid="confirm-ok"]').click();

    await $('[data-testid="conflicts-empty"]').waitForDisplayed({ timeout: 30_000 });
    expect(readFileSync(join(DIR, 'e.txt'), 'utf8')).toBe('one\n');
    expect([one, two].some((c) => existsSync(join(DIR, c)))).toBe(false);
    expect(stashed().some((f) => f.startsWith(`${two.replace(/\.txt$/, '')}~`))).toBe(true);
    expect(stashed().some((f) => f.startsWith('e~'))).toBe(true);
  });

  afterEach(async function () {
    if (this.currentTest?.state === 'failed') {
      await browser.saveScreenshot(join(import.meta.dirname, `../.run/${this.currentTest.title.replace(/\W+/g, '_')}.png`));
    }
  });
});
