import { beforeEach, describe, expect, it } from 'vitest';
import { FakeIpc } from '../test/fakeIpc';
import { setIpc } from './ipc';
import * as api from './api';
import { clearNotes } from './stores/notes.svelte';

let fake: FakeIpc;
beforeEach(() => {
  fake = new FakeIpc();
  setIpc(fake);
  clearNotes();
});

describe('api', () => {
  it('escapes pool refs in paths', async () => {
    fake.on('GET', '/v1/pools/M%C3%BCller%20%2F%20x', { id: 'abc' });
    await api.showPool('M\u00fcller / x');
    expect(fake.calls[0]?.path).toBe('/v1/pools/M%C3%BCller%20%2F%20x');
  });

  it('sends create and join bodies unchanged', async () => {
    fake.on('POST', '/v1/pools', { pool: { id: 'p1' }, code: 'BLK1-X' });
    fake.on('POST', '/v1/join', { id: 'p2' });
    await api.createPool({ name: 'docs', path: '/d' });
    await api.joinPool({ code: 'BLK1-Y', path: '', name: '' });
    expect(fake.calls.map((c) => c.body)).toEqual([{ name: 'docs', path: '/d' }, { code: 'BLK1-Y', path: '', name: '' }]);
  });

  it('returns the invite code string', async () => {
    fake.on('GET', '/v1/pools/p1/invite', { code: 'BLK1-ABC' });
    expect(await api.invite('p1')).toBe('BLK1-ABC');
  });

  it('returns conflict items, or path-only items from an older daemon', async () => {
    const it1 = {
      path: 'a.sync-conflict-1.txt', current_path: 'a.txt', origin: 'laptop', regular: true,
      copy: { exists: true, size: 1, mtime: '2026-11-01T10:00:00Z' }, current: { exists: true, size: 2, mtime: '2026-11-01T09:00:00Z' },
    };
    fake.on('GET', '/v1/pools/p1/conflicts', { files: ['a.sync-conflict-1.txt'], items: [it1] });
    expect((await api.conflicts('p1')).items).toEqual([it1]);
    fake.on('GET', '/v1/pools/p1/conflicts', { files: ['b.sync-conflict-2.txt'] });
    const old = await api.conflicts('p1');
    expect(old.items.map((i) => i.path)).toEqual(['b.sync-conflict-2.txt']);
    fake.on('GET', '/v1/pools/p1/conflicts', {});
    expect((await api.conflicts('p1')).items).toEqual([]);
  });

  it('asks for one conflict diff with the copy path escaped in the query', async () => {
    fake.on('GET', '/v1/pools/p1/conflicts/diff', { item: {}, text: true, lines: [] });
    await api.conflictDiff('p1', 'Müller/a b&c.sync-conflict-1.txt');
    expect(fake.calls[0]?.path).toBe('/v1/pools/p1/conflicts/diff?path=M%C3%BCller%2Fa+b%26c.sync-conflict-1.txt');
  });

  it('posts the resolve request unchanged', async () => {
    const req = { keep: 'current', items: [{ path: 'a', expect: { copy: { exists: true, size: 1, mtime: 'x' }, current: { exists: false, size: 0, mtime: 'y' } } }] };
    fake.on('POST', '/v1/pools/p1/conflicts/resolve', { items: [], resolved: 1, skipped: 0 });
    expect(await api.resolveConflicts('p1', req)).toEqual({ items: [], resolved: 1, skipped: 0 });
    expect(fake.calls[0]?.body).toEqual(req);
  });

  it('turns rejections into ApiError with kind and code', async () => {
    fake.fail('POST', '/v1/join', { kind: 'usage', message: 'invalid invite code', code: null });
    const err = await api.joinPool({ code: 'x', path: '', name: '' }).catch((e) => e);
    expect(err).toBeInstanceOf(api.ApiError);
    expect(err.kind).toBe('usage');
    expect(err.message).toBe('invalid invite code');
    expect(err.code).toBeUndefined();
    fake.fail('GET', '/v1/backup/hub-settings', { kind: 'usage', message: 'denied', code: 'remote_settings_denied' });
    const e2 = api.toApiError(await fake.api('GET', '/v1/backup/hub-settings').catch((e) => e));
    expect(e2.code).toBe('remote_settings_denied');
  });

  it('maps the starting message to kind "starting"', async () => {
    fake.fail('GET', '/v1/status', { kind: 'internal', message: api.DAEMON_STARTING, code: null });
    const err = await api.status().catch((e) => e);
    expect(err.kind).toBe('starting');
  });

  it('wraps non-ipc errors as internal', () => {
    const e = api.toApiError(new TypeError('boom'));
    expect(e.kind).toBe('internal');
    expect(e.message).toContain('boom');
  });

  it('keeps the notes of the last call that returned any', async () => {
    fake.on('GET', '/v1/pools', []);
    fake.notesFor.set('GET /v1/pools', ['pool x: folder missing']);
    await api.listPools();
    expect(api.notes.list).toEqual(['pool x: folder missing']);
    fake.notesFor.clear();
    await api.listPools();
    expect(api.notes.list).toEqual(['pool x: folder missing']);
  });

  it('the history tells why the hub is missing; other notes go to the bar', async () => {
    clearNotes();
    fake.on('GET', '/v1/notify/history', null);
    expect(await api.notifyHistory()).toEqual({ alarms: [], hubError: '' });
    fake.notesFor.set('GET /v1/notify/history', ['alarms of the hub not listed: ssh: timeout', 'something else']);
    expect(await api.notifyHistory()).toEqual({ alarms: [], hubError: 'ssh: timeout' });
    expect(api.notes.list).toEqual(['something else']);
  });

  it('explorer: paths, bodies, and lists that are never null', async () => {
    fake.on('POST', '/v1/explorer/states', { pool: 'docs', pool_id: 'p1', states: null, list: { origin: 'none', reachable: false, incomplete: false } });
    fake.on('POST', '/v1/explorer/browse', { dir: '', at: '', entries: null, total: 0, more: false, bytes: 0, files: 0 });
    fake.on('POST', '/v1/explorer/history', { path: 'a', kind: 'missing', entries: null, more: false });
    expect((await api.explorerStates({ pool: 'p1', refresh: true })).states).toEqual([]);
    expect((await api.explorerBrowse({ pool: 'p1', dir: '', search: 'x' })).entries).toEqual([]);
    expect((await api.explorerHistory({ pool: 'p1', path: 'a' })).entries).toEqual([]);
    expect(fake.calls.map((c) => c.body)).toEqual([{ pool: 'p1', refresh: true }, { pool: 'p1', dir: '', search: 'x' }, { pool: 'p1', path: 'a' }]);
  });

  it('restore as a job: preview, start, look, cancel', async () => {
    const job = { id: 'j1', pool: 'docs', state: 'done', request: { pool: 'docs', paths: null }, files: 1, summary: { target: '/x', skipped: null } };
    fake.on('POST', '/v1/restore/preview', { back: 1, dirs: 2, fits: false, reasons: null });
    fake.on('POST', '/v1/restore/start', job);
    fake.on('GET', '/v1/restore/job', job);
    fake.on('POST', '/v1/restore/cancel', { ...job, summary: undefined });
    const req = { pool: 'p1', paths: ['a'], version: 'backup:x', in_place: true };
    expect(await api.restorePreview(req)).toEqual({ back: 1, dirs: 2, fits: false, reasons: [] });
    expect((await api.restoreStart(req)).summary!.skipped).toEqual([]);
    expect((await api.restoreJob('M\u00fcller & x')).request.paths).toEqual([]);
    expect((await api.restoreCancel('p1')).summary).toBeUndefined();
    expect(fake.calls.map((c) => c.path)).toEqual(['/v1/restore/preview', '/v1/restore/start', '/v1/restore/job?pool=M%C3%BCller+%26+x', '/v1/restore/cancel']);
    expect(fake.calls.map((c) => c.body)).toEqual([req, req, undefined, { pool: 'p1' }]);
  });
});
