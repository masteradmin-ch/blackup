import { describe, expect, it } from 'vitest';
import { job, preview, summary } from '../test/explorerApi';
import type { RestoreJob, RestorePreview, RestoreRequest, RestoreSummary } from './gen/model';
import { setLanguage } from './i18n/index.svelte';
import { nothingOf, questionOf, reasonsOf, reportOf, type Choice, type Sentence } from './restoreText';

const plain = (s: Sentence[]) => s.map((f) => f((name) => name));
const file: Choice = { action: 'inPlace', path: 'Bills/budget.ods', name: '', folder: false, link: false, version: 'backup:x', time: '2026-12-20T10:41:00Z', when: 'Sunday' };
const folder: Choice = { ...file, path: 'Bills', folder: true };
const ask = (c: Choice, v: Partial<RestorePreview>, req: Partial<RestoreRequest> = {}) => {
  const q = questionOf({ choice: c, request: { pool: 'p1', paths: [c.path], version: c.version, ...req }, preview: preview(v) }, 'docs');
  return { ...q, title: plain([q.title])[0], lines: plain(q.lines), notes: plain(q.notes) };
};

describe('the question before a reset', () => {
  it('of a file: whose content, on all devices, and where the present one stays', () => {
    const q = ask(file, { changed: 1 });
    expect([q.title, q.confirm]).toEqual(['Reset “Bills/budget.ods”?', 'Reset']);
    expect(q.lines).toEqual(['The file gets its content of Sunday again.']);
    expect(q.reach).toBe('This applies to all devices in the pool.');
    expect(q.notes).toEqual([
      'What is replaced is kept on this device as an earlier version, for up to 7 days, shorter if the file changes often.',
      'You find it in the history of the file.',
    ]);
  });

  it('of a file that is gone: nothing is replaced, so nothing is said to be kept', () => {
    const q = ask(file, { back: 1, dirs: 1 });
    expect([q.title, q.confirm]).toEqual(['Bring back “Bills/budget.ods”?', 'Bring back']);
    expect(q.lines).toEqual(['The file comes back to its old place, with its content of Sunday.', '1 folder comes back.']);
    expect(q.notes).toEqual([]);
  });

  it('where the pool keeps no versions no time is given', () => {
    expect(ask(file, { changed: 1, keep_versions_s: 0 }).notes).toEqual(['What is replaced is kept on this device as an earlier version.', 'You find it in the history of the file.']);
  });

  it('of the other version from a conflict: names it, and the file stays', () => {
    const q = ask({ ...file, name: 'Bills/budget.sync-conflict-1.ods' }, { back: 1 });
    expect(q.title).toBe('Bring back “Bills/budget.sync-conflict-1.ods”?');
    expect(q.lines[0]).toBe('This is another version of “Bills/budget.ods”, from a conflict. “Bills/budget.ods” itself stays as it is.');
  });

  it('of a folder: one sentence for each count above 0', () => {
    const q = ask(folder, { back: 1, changed: 2, dirs: 3, unchanged: 1204, stay: 1, refused: 2, newer_kept: 1 });
    expect(q.title).toBe('Reset “Bills”?');
    expect(q.lines).toEqual([
      'The state of Sunday is used.', '1 file comes back.', '2 files get their old content again.', '3 folders come back.',
      '1,204 files already match and stay untouched.', '1 file did not exist then. It stays and is not deleted.',
    ]);
    expect(q.notes[1]).toBe('You find it in the history of each file.');
    expect(q.notes[2]).toBe('For 1 file there is an earlier version that is newer than this state. It is in the history of that file.');
    expect(ask(folder, { changed: 1 }).lines).toEqual(['The state of Sunday is used.', '1 file gets its old content again.']);
  });

  it('of a folder of which nothing is there any more: "Bring back"', () => {
    expect(ask(folder, { back: 3, dirs: 1 }).confirm).toBe('Bring back');
    expect(ask(folder, { back: 3, stay: 2 }).confirm).toBe('Bring back'); // the result says "is back", too
    for (const v of [{ changed: 1 }, { unchanged: 1 }]) expect(ask(folder, { back: 3, ...v }).confirm).toBe('Reset');
  });

  it('of a link speaks of a link', () => {
    const link = { ...file, link: true };
    expect(ask(link, { changed: 1 }).lines).toEqual(['The link leads again to where it led on Sunday.']);
    expect(ask(link, { changed: 1 }).notes[1]).toBe('You find it in the history of the link.');
    expect(ask(link, { back: 1 }).lines).toEqual(['The link comes back to its old place, as it was on Sunday.']);
  });

  it('nothing to do: what is the same, and what cannot be restored', () => {
    const none = (c: Choice, v: Partial<RestorePreview>) => plain(nothingOf({ choice: c, request: { pool: 'p1', paths: [c.path] }, preview: preview(v) }));
    expect(none(folder, { unchanged: 500, refused: 1 })).toEqual([
      'What can be restored here is already as it was then.', '500 files already match and stay untouched.', '1 entry cannot be restored.',
    ]);
    expect(none(folder, { refused: 1 })).toEqual(['Nothing here can be restored.']);
    expect(none(folder, { unchanged: 5 })).toEqual(['What was there then is still the same. There is nothing to reset.']);
    expect(none({ ...file, link: true }, { unchanged: 1 })).toEqual(['The link already leads where it led then. There is nothing to reset.']);
  });

  it('says it if only folders come back', () => {
    expect(ask(folder, { dirs: 2 }).lines).toEqual(['The state of Sunday is used.', 'No file comes back, only folders.', '2 folders come back.']);
  });

  it('one line each for a pause, open conflicts and a pool that is not in sync', () => {
    expect(ask(file, { changed: 1, paused: true, in_sync: false, conflicts: 2 }).notes.slice(2)).toEqual([
      'Syncing is paused on this device. The other devices get this only when it goes on.', // which is why it is not in sync
      'There are open conflicts in this pool. This does not solve them.',
    ]);
    expect(ask(file, { changed: 1, in_sync: false }).notes[2]).toMatch(/^The pool is not in sync right now\. /);
  });

  it('of the whole pool names the pool', () => {
    expect(ask({ ...folder, path: '' }, { changed: 1 }).title).toBe('Reset the whole pool “docs”?');
    expect(ask({ ...folder, path: '' }, { back: 1 }).title).toBe('Bring back the whole pool “docs”?');
  });

  it('is complete in German', () => {
    setLanguage('de', '');
    const q = ask(folder, { back: 1, changed: 2, stay: 3 });
    expect([q.title, q.confirm]).toEqual(['«Bills» zurücksetzen?', 'Zurücksetzen']);
    expect(q.lines).toEqual(['Es gilt der Stand vom Sunday.', '1 Datei kommt zurück.', '2 Dateien bekommen wieder den alten Inhalt.',
      '3 Dateien gab es damals noch nicht. Sie bleiben und werden nicht gelöscht.']);
    expect(q.reach).toBe('Das gilt danach auf allen Geräten im Pool.');
    expect(q.notes[0]).toBe('Was ersetzt wird, bleibt auf diesem Gerät als frühere Version erhalten, bis zu 7 Tage, kürzer, wenn sich die Datei oft ändert.');
    expect(q.notes[1]).toBe('Du findest es im Verlauf jeder Datei.');
  });
});

describe('the question before a large copy', () => {
  const big = 3 * 1024 ** 3;
  it('says the size, the name, and that every device gets it', () => {
    const q = ask({ ...file, action: 'beside' }, { back: 1, bytes: big, name: 'budget_2026.ods' }, { beside: true });
    expect([q.title, q.confirm]).toEqual(['Copy “Bills/budget.ods” next to it?', 'Copy']);
    expect(q.lines).toEqual(['The copy has 3 GiB and goes to every device in the pool.', 'It gets the name “budget_2026.ods”.']);
    expect([q.reach, q.notes]).toEqual(['', []]);
  });
  it('of the whole pool: where it goes, and that it is not synced', () => {
    const pool: Choice = { ...folder, action: 'pool', path: '' };
    expect(ask(pool, { back: 9, bytes: big }, { to: '/home/u/Downloads/docs_1' }).lines).toEqual(['The copy has 3 GiB. It is not part of the pool and is not synced.', 'It goes to “/home/u/Downloads/docs_1”.']);
    expect(ask(pool, { back: 9, bytes: big }).lines[1]).toBe('It goes to the restore folder of blackup on this device.');
  });
});

describe('what is said of a restore', () => {
  const report = (j: Partial<RestoreJob>, s?: Partial<RestoreSummary>) => {
    const r = reportOf(job({ ...j, ...(s && { summary: summary(s) }) }), 'docs');
    return [plain([r.title])[0], ...plain(r.lines)];
  };
  const beside = { pool: 'p1', paths: ['Bills'], version: 'backup:x', beside: true };
  const to = { pool: 'p1', paths: [''], version: 'backup:x', to: '/home/u/Downloads/docs_1' };

  it('running: what, and how far', () => {
    expect(report({ files: 12 })).toEqual(['Restoring “budget.ods”', '12 files written so far.']);
    expect(report({ request: beside })).toEqual(['Copying “Bills”', '0 files written so far.']);
    expect(report({ request: to })[0]).toBe('Copying “docs”');
    expect(report({ request: { ...to, to: '', in_place: true, paths: ['several files'] } })[0]).toBe('Restoring “several files”');
    expect(report({ request: { ...to, to: '', in_place: true, paths: ['a', 'b'] } })[0]).toBe('Restoring several files'); // from the command line
  });

  it('done in place: the real numbers', () => {
    expect(report({ state: 'done' }, { files: 3, links: 1, replaced: 1, unchanged: 5, dirs: 9 })).toEqual([
      '“budget.ods” is reset', '3 files came back.', '1 file has its old content again. What was in it before is kept on this device as an earlier version.',
      'You find it in the history of the file.', '5 files already matched and were left as they are.',
    ]);
    expect(report({ state: 'done' }, { files: 3, replaced: 2 })[3]).toBe('You find it in the history of each file.');
    expect(report({ state: 'done' }, { files: 1 })).toEqual(['“budget.ods” is back', '1 file came back.']);
    expect(report({ state: 'done' }, { dirs: 2 })).toEqual(['Finished: “budget.ods”', 'No file had to be written.', 'If folders were missing, they are there again.']);
    expect(report({ state: 'done' }, { files: 1, skipped: ['a: x'], skipped_total: 7 }).at(-1)).toBe('7 entries were left out.');
    expect(report({ state: 'done' }, { files: 1, pool_folder_missing: true }).at(-1)).toMatch(/^The folder of this pool was not there, /);
  });

  it('done, but nothing could be written: that is not "finished"', () => {
    const ro = { skipped: ['ro/a: permission denied'] };
    expect(report({ state: 'done' }, ro)).toEqual(['“budget.ods” was not restored', 'No file was changed.', '1 entry was left out.']);
    expect(report({ state: 'done' }, { ...ro, dirs: 3, unchanged: 5 })).toEqual([
      '“budget.ods” was not restored', 'No file was changed.', '5 files already matched and were left as they are.', '1 entry was left out.',
    ]);
    expect(report({ state: 'done' }, { unchanged: 1 })).toEqual(['Finished: “budget.ods”', 'No file had to be written.', '1 file already matched and was left as it is.']);
  });

  it('the version of a conflict copy has the name of that copy', () => {
    const name = 'budget.sync-conflict-1.ods';
    expect(report({ name })[0]).toBe(`Restoring “${name}”`);
    expect(report({ name, state: 'done' }, { files: 1 })[0]).toBe(`“${name}” is back`);
    expect(report({ name, state: 'failed' })[0]).toBe(`Restoring “${name}” has failed`);
  });

  it('a link is called one', () => {
    expect(report({ state: 'done' }, { links: 1 })[1]).toBe('1 link came back.');
    expect(report({ state: 'done' }, { links: 1, replaced: 1 })[1]).toBe('1 link has its old target again. The link from before is kept on this device as an earlier version.');
    expect(report({ state: 'done' }, { links: 1, replaced: 1 })[2]).toBe('You find it in the history of the link.');
    expect(report({ state: 'done', request: beside }, { target: '/p/a_1', links: 1 })[1]).toBe('1 link');
  });

  it('a copy of folders only', () => {
    expect(report({ state: 'done', request: to }, { target: '/x', dirs: 2 })).toEqual(['The copy is in the folder “/x”', 'It has only folders, no file.']);
    expect(report({ state: 'done', request: to }, { target: '/x', skipped: ['a: b'] })).toEqual(['No copy was made of “docs”', '1 entry was left out.']);
    expect(report({ state: 'cancelled', request: to }, { target: '/x', dirs: 2 })[1]).toBe('No file was copied. Empty folders may be left in “/x”. Nothing in the pool has changed.');
  });

  it('done, a copy: its full name or place', () => {
    expect(report({ state: 'done', request: beside }, { target: '/home/u/docs/Bills_2026-12-20_10-41', files: 2, dirs: 1, bytes: 2048 })).toEqual([
      'The copy is next to the original: “Bills_2026-12-20_10-41”', '2 files, 2 KiB', 'It is part of the pool and goes to all devices.',
    ]);
    expect(report({ state: 'done', request: to }, { target: '/home/u/Downloads/docs_1', files: 1, bytes: 1024 })).toEqual([
      'The copy is in the folder “/home/u/Downloads/docs_1”', '1 file, 1 KiB',
    ]);
    const one = (j: Partial<RestoreJob>, s: Partial<RestoreSummary> = {}) => report({ state: 'done', ...j }, { target: '/x/budget_1', files: 1, bytes: 1024, ...s });
    expect(one({ request: { ...to, paths: ['Bills/budget.ods'] } })).toEqual(['The copy is in the folder “/x/budget_1”', '1 file, 1 KiB', 'You find it there as “Bills/budget.ods”.']);
    expect(one({ request: { ...to, paths: ['Bills/budget.ods'] }, name: 'Bills/budget.sync-conflict-1.ods' })[2]).toBe('You find it there as “Bills/budget.sync-conflict-1.ods”.');
    for (const paths of [['a', 'b'], ['.'], ['']]) expect(one({ request: { ...to, paths } })).toHaveLength(2);
    expect(report({ state: 'done', request: beside }, { target: '', skipped: ['Bills: x'] })).toEqual(['No copy was made of “Bills”', '1 entry was left out.']);
  });

  it.each([
    ['hub_unreachable', 'Reason: The hub cannot be reached.'], ['state-gone', 'Reason: This state no longer exists.'],
    ['disk_full', 'Reason: There is not enough free space.'], ['no_permission', 'Reason: blackup is not allowed to write where the copy should go.'], ['pool_folder_missing', 'Reason: The folder of this pool is not there.'],
    ['inside_pool', 'Reason: No copy was made: '], ['target_exists', 'Reason: Something with the name of the copy is there already.'],
    ['', 'blackup reports: raw words'], [undefined, 'blackup reports: raw words'],
  ])('failed with the code %s', (error_code, words) => {
    expect(report({ state: 'failed', error: 'raw words', error_code })[1]).toMatch(new RegExp(`^${words}`));
  });

  it('failed: why, and what was and was not changed', () => {
    const failed = (request: RestoreRequest | undefined, s?: Partial<RestoreSummary>) => report({ state: 'failed', error: 'disk full', ...(request && { request }) }, s);
    expect(failed(undefined)).toEqual(['Restoring “budget.ods” has failed', 'blackup reports: disk full', 'No file was changed.']);
    expect(failed(undefined, { dirs: 1 }).slice(2)).toEqual(['No file was changed.', 'Folders that were missing may be there again.']);
    expect(failed(undefined, { files: 1, links: 1 })[2]).toBe('2 files were restored before that and stay so. The rest is as it was. To finish, start it again: what already matches is not written again.');
    expect(failed(beside, { skipped: ['x: y'] })).toEqual(['Copying “Bills” has failed', 'blackup reports: disk full', 'No copy was made. Nothing in the pool has changed.', '1 entry was left out.']);
    expect(failed(to, { target: '/home/u/Downloads/docs_1', files: 3 })[2]).toBe('The copy is not complete: 3 files are in “/home/u/Downloads/docs_1”. Nothing in the pool has changed.');
    expect(failed(to)[2]).toBe('No copy was made. Nothing in the pool has changed.');
  });

  it('that is over says when, as the last line', () => {
    const finished = new Date(2026, 11, 28, 18, 45).toISOString();
    const when = 'Monday, December 28, 2026 at 6:45 PM.';
    expect(report({ state: 'done', finished }, { files: 1, skipped: ['a: x'] }).at(-1)).toBe(`Finished on ${when}`);
    expect(report({ state: 'done', finished }).at(-1)).toBe(`Finished on ${when}`);
    for (const state of ['failed', 'cancelled']) expect(report({ state, finished }, { files: 1 }).at(-1)).toBe(`Ended on ${when}`);
    expect(report({ finished: '0001-01-01T00:00:00Z', state: 'done' }).at(-1)).not.toMatch(/^Finished on/);
    setLanguage('de', '');
    expect(report({ state: 'done', finished }).at(-1)).toBe('Beendet am Montag, 28. Dezember 2026 um 18:45.');
  });

  it('cancelled: the same, without a reason', () => {
    expect(report({ state: 'cancelled' }, { files: 1 })).toEqual(['Restoring “budget.ods” was cancelled', expect.stringMatching(/^1 file was restored before that and stays so\./)]);
  });

});

describe('why an entry is left out', () => {
  const words = (code: string, text = 'raw words') => plain(reasonsOf([{ path: 'a/b', code, text }], ['a/b: raw words']))[0];
  it.each([
    ['link_outside', /leads out of the pool/], ['folder_there', /A folder/], ['no_folder', /not a folder/], ['below_other', /on the way/],
    ['no_permission', /not allowed/], ['unsupported', /hard link/], ['too_long', /too long/], ['internal', /syncing itself/], ['disk_full', /no space left/],
  ])('%s has words of its own', (code, want) => {
    expect(words(code)).toMatch(want);
    expect(words(code)).toMatch(/^“a\/b”: /);
    expect(words(code)).not.toContain('raw');
    setLanguage('de', '');
    expect(words(code)).not.toMatch(want);
  });
  it('anything else: who says it, and what', () => {
    expect(words('')).toBe('“a/b”: blackup reports: raw words');
    expect(words('of a later version')).toBe('“a/b”: blackup reports: raw words');
    expect(plain(reasonsOf(undefined, ['a/b: raw words']))).toEqual(['blackup reports: a/b: raw words']); // an older daemon
    setLanguage('de', '');
    expect(words('')).toBe('«a/b»: blackup meldet: raw words');
  });
});
