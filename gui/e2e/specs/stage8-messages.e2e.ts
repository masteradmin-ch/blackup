// The message about ignored files that were kept, and what a new pool leaves out, with a real daemon.
import { $, expect } from '@wdio/globals';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { cli, readRun } from '../cluster';
import { byId, go, setLook, shotOfFailure } from '../page';

const [A] = readRun();

function createPool(name: string): void {
  mkdirSync(join(A.data, name), { recursive: true });
  cli(A, 'pool', 'create', name, '--path', join(A.data, name));
}

/** A set as the daemon makes one (internal/aside) when the folder House is deleted on another device; where it is. */
function keep(pool: string): string {
  const stamp = new Date().toISOString().slice(0, 19).replace(/[-:]/g, '').replace('T', '-');
  const set = join(A.data, pool, '.stversions/.blackup-ignored', stamp);
  mkdirSync(join(set, 'House'), { recursive: true });
  writeFileSync(join(set, 'House/plan.tmp'), 'kept');
  return set;
}

const message = (title: string) => $(`//li[.//strong[normalize-space(.)="${title}"]]`);

describe('ignored files that were kept', () => {
  before(() => ['e2e8', 'e2e8b'].forEach(createPool));
  afterEach(async function () {
    await shotOfFailure(this.currentTest);
  });
  after(async () => { await setLook('en', 'system'); });

  it('are a message in the language of the window, which stays acknowledged', async () => {
    const set = keep('e2e8');
    await setLook('de', 'light');
    await go('#/notifications');
    const kept = message('Nicht synchronisierte Dateien von e2e8 wurden aufbewahrt');
    await kept.waitForDisplayed();
    await expect($('h1')).toHaveText('Meldungen');
    await expect(kept).toHaveText(expect.stringMatching(
      /«House» wurde auf einem anderen Gerät gelöscht oder umbenannt\. Darin lagen Dateien, die nicht synchronisiert werden\. Sie bleiben hier bis zum \d+\. \p{L}+( \d{4})?\./u));
    await expect(kept).toHaveText(expect.stringContaining(set));
    // not clicked: it would open the file manager of whoever runs the tests; the desktop suite does
    await expect(kept.$('[data-testid="open-folder"]')).toHaveText('Ordner öffnen');
    await expect(kept.$('[data-testid="open-folder"]')).toBeEnabled();

    await kept.$('button=Quittieren').click();
    await expect(kept).toHaveText(expect.stringContaining('quittiert'));
    await expect(kept.$('button=Quittieren')).not.toBeExisting();

    // the message about another pool shows that the daemon has looked at all sets again
    keep('e2e8b');
    const other = message('Nicht synchronisierte Dateien von e2e8b wurden aufbewahrt');
    await other.waitForDisplayed();
    await expect(other.$('button=Quittieren')).toBeDisplayed();
    await expect(kept).toHaveText(expect.stringContaining('quittiert'));
    await expect(kept.$('button=Quittieren')).not.toBeExisting();
    await expect(kept.$('[data-testid="open-folder"]')).toBeDisplayed(); // still to be had
    // no new one has taken its place
    const all = JSON.parse(cli(A, 'notify', 'history', '--json')) as { args?: Record<string, string> }[];
    expect(all.filter((a) => a.args?.pool === 'e2e8')).toHaveLength(1);
  });
});

describe('a new pool', () => {
  const ignores = (pool: string) => (JSON.parse(cli(A, 'pool', 'ignores', pool, '--json')) as { patterns: string[] }).patterns;

  async function create(name: string, software: boolean): Promise<string[]> {
    const dir = join(A.data, name);
    mkdirSync(dir, { recursive: true });
    await byId('nav-add').click();
    await byId('nav-create').click();
    await byId('create-name').setValue(name);
    await byId('create-folder').setValue(dir);
    const box = byId('create-software');
    await expect(box).not.toBeSelected();
    if (software) await box.click();
    await byId('create-submit').click();
    await byId('invite-code').waitForDisplayed();
    return ignores(name);
  }

  afterEach(async function () {
    await shotOfFailure(this.currentTest);
  });

  it('leaves out the build folders of software projects only if the box is ticked', async () => {
    const plain = await create('e2e8plain', false);
    const software = await create('e2e8software', true);
    expect(plain).toContain('node_modules');
    expect(software.filter((p) => !plain.includes(p)).sort()).toEqual(['build', 'dist', 'target']);
    expect(plain.filter((p) => !software.includes(p))).toEqual([]);
  });
});
