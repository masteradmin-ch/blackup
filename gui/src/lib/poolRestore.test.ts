import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeIpc } from '../test/fakeIpc';
import type { RestoreJob } from './gen/model';
import { setIpc } from './ipc';
import { _resetDismissedForTests, PoolRestore } from './poolRestore.svelte';
import { connection } from './stores/connection.svelte';

const job = (o: Partial<RestoreJob> = {}): RestoreJob => ({ id: 'j1', pool: 'docs', state: 'running', request: { pool: 'docs', paths: ['a'] }, files: 0, ...o });
const none = job({ id: '', state: '' });
const req = { pool: 'p1', paths: ['a'], version: 'backup:x', in_place: true };
const refused = { kind: 'conflict', message: 'a restore of this pool is already running', code: 'restore_running' };

let fake: FakeIpc;
let now: RestoreJob; // what the daemon says
let r: PoolRestore;
let ended: number;
const looks = () => fake.count('GET', '/v1/restore/job?pool=p1');
const later = (ms: number) => vi.advanceTimersByTimeAsync(ms);
const visibility = (value: DocumentVisibilityState) => vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(value);

beforeEach(() => {
  vi.useFakeTimers();
  _resetDismissedForTests();
  connection.state = 'up';
  fake = new FakeIpc();
  setIpc(fake);
  now = none;
  ended = 0;
  fake.on('GET', '/v1/restore/job', () => now);
  fake.on('POST', '/v1/restore/start', () => (now = job()));
  fake.on('POST', '/v1/restore/cancel', () => now);
  r = new PoolRestore('p1', () => ended++);
});
afterEach(() => {
  r.destroy();
  vi.useRealTimers();
});

describe('PoolRestore', () => {
  it('without a job it looks once', async () => {
    await r.look();
    await later(10_000);
    expect(r.job).toBeNull();
    expect(looks()).toBe(1);
  });

  it('a job from elsewhere is followed every second until it ended', async () => {
    now = job({ files: 3 });
    await r.look();
    expect(r.running).toBe(true);
    now = job({ files: 7 });
    await later(1000);
    expect(r.job!.files).toBe(7);
    expect(ended).toBe(0);
    now = job({ state: 'done', files: 9 });
    await later(1000);
    expect([r.running, r.job!.state, ended]).toEqual([false, 'done', 1]);
    await later(10_000);
    expect(looks()).toBe(3);
  });

  it('two quick calls start one', async () => {
    const both = [r.start(req), r.start(req)];
    expect(r.starting).toBe(true);
    expect(await Promise.all(both)).toEqual([true, false]);
    expect(await r.start(req)).toBe(false); // it runs
    expect(r.error!.code).toBe('restore_running');
    expect(fake.count('POST', '/v1/restore/start')).toBe(1);
    expect([r.starting, r.running]).toEqual([false, true]);
  });

  it('refused because one runs already: says so and shows that one', async () => {
    now = job({ id: 'other' });
    fake.fail('POST', '/v1/restore/start', refused);
    expect(await r.start(req)).toBe(false);
    expect(r.error!.kind).toBe('conflict');
    expect(r.job!.id).toBe('other');
    now = job({ id: 'other', state: 'done' });
    await later(1000);
    expect([r.job!.state, r.error]).toEqual(['done', null]); // it is not running any more
    fake.on('POST', '/v1/restore/start', () => (now = job()));
    expect(await r.start(req)).toBe(true);
  });

  it('refused, and no other is seen to run: the error stays', async () => {
    fake.fail('POST', '/v1/restore/start', refused);
    now = job({ id: 'old', state: 'done', request: { ...req }, started: '2026-01-01T00:00:00Z' }); // the same, but long ago
    expect(await r.start(req)).toBe(false);
    await later(60_000);
    expect(r.error!.code).toBe('restore_running');
  });

  describe('a start whose answer came too late', () => {
    const late = { kind: 'timeout', message: 'x', code: null };
    const mine = (o: Partial<RestoreJob> = {}) => job({ request: { ...req }, started: new Date().toISOString(), ...o });

    it.each([['runs', 'running', 0], ['is over', 'done', 1]])('but the job %s: that is no error', async (_, state, ends) => {
      fake.fail('POST', '/v1/restore/start', late);
      now = mine({ state });
      expect(await r.start(req)).toBe(true);
      expect([r.error, r.job!.id, ended]).toEqual([null, 'j1', ends]);
    });

    it('it is found later, when the daemon answers again', async () => {
      fake.fail('POST', '/v1/restore/start', late);
      fake.fail('GET', '/v1/restore/job', late);
      expect(await r.start(req)).toBe(false);
      expect(r.error!.kind).toBe('timeout');
      now = mine();
      fake.on('GET', '/v1/restore/job', () => now);
      await later(10_000);
      expect([r.error, r.running]).toEqual([null, true]);
    });

    it('another job is not it', async () => {
      fake.fail('POST', '/v1/restore/start', late);
      now = mine({ request: { ...req, paths: ['b'] } });
      expect(await r.start(req)).toBe(false);
      expect(r.error!.kind).toBe('timeout');
    });
  });

  it('an answer too large to read ends the questions, and is told', async () => {
    now = job();
    await r.look();
    fake.fail('GET', '/v1/restore/job', { kind: 'internal', message: 'x', code: 'answer_too_large' });
    await later(1000);
    expect([r.running, r.tooLarge, ended]).toEqual([false, true, 1]);
    await later(60_000);
    expect(looks()).toBe(2);
    r.dismiss();
    expect(r.tooLarge).toBe(false);
    await r.start(req);
    expect(r.running).toBe(true);
  });

  it('one that is over at once has ended', async () => {
    fake.on('POST', '/v1/restore/start', () => (now = job({ state: 'done' })));
    expect(await r.start(req)).toBe(true);
    expect(ended).toBe(1);
  });

  it('a look asked before the start does not undo it, nor one during it', async () => {
    let answer!: (j: RestoreJob) => void;
    fake.on('GET', '/v1/restore/job', () => new Promise((res) => (answer = res)));
    const first = r.look();
    const start = r.start(req);
    void r.look();
    await start;
    answer(none);
    await first;
    expect(r.running).toBe(true);
    expect(looks()).toBe(1);
  });

  it('asks nothing while the window is hidden, and at once when it shows', async () => {
    now = job();
    await r.look();
    const seen = visibility('hidden');
    await later(5000);
    expect(looks()).toBe(1);
    now = job({ state: 'done' });
    seen.mockReturnValue('visible');
    document.dispatchEvent(new Event('visibilitychange'));
    await later(0);
    expect([looks(), ended]).toEqual([2, 1]);
  });

  it('goes on after a failed question; without the daemon it waits', async () => {
    now = job();
    await r.look();
    fake.fail('GET', '/v1/restore/job', { kind: 'timeout', message: 'x', code: null });
    await later(1000);
    expect(r.running).toBe(true);
    connection.state = 'down';
    await later(5000);
    expect(looks()).toBe(2);
    fake.on('GET', '/v1/restore/job', () => job({ state: 'failed' }));
    connection.state = 'up';
    await later(1000);
    expect(r.job!.state).toBe('failed');
  });

  it('without a job it tries again only now and then', async () => {
    fake.fail('GET', '/v1/restore/job', { kind: 'timeout', message: 'x', code: null });
    await r.look();
    await later(60_000);
    expect(looks()).toBe(7);
    now = job();
    fake.on('GET', '/v1/restore/job', () => now);
    await later(10_000);
    expect(r.running).toBe(true);
  });

  it.each(['not_found', 'usage'])('a pool that is gone (%s) ends the job', async (kind) => {
    now = job();
    await r.look();
    await r.cancel();
    fake.fail('GET', '/v1/restore/job', { kind, message: 'x', code: null });
    await later(1000);
    expect([r.running, r.job, r.cancelling, ended]).toEqual([false, null, false, 1]);
    await later(60_000);
    expect(looks()).toBe(2);
  });

  it('a job the daemon no longer knows, after a restart, has ended', async () => {
    now = job();
    await r.look();
    now = none;
    await later(1000);
    expect([r.job, ended]).toEqual([null, 1]);
    expect(r.lost!.id).toBe('j1'); // nobody can say any more how it ended
    r.dismiss();
    expect(r.lost).toBeNull();
  });

  it('what is lost is forgotten with the next start; without a job nothing is lost', async () => {
    await r.look();
    expect(r.lost).toBeNull();
    now = job();
    await r.look();
    now = none;
    await later(1000);
    expect(r.lost).not.toBeNull();
    await r.start(req);
    expect(r.lost).toBeNull();
  });

  it('cancel: once, and shown until it ended', async () => {
    now = job();
    await r.look();
    void r.cancel();
    void r.cancel();
    await later(0);
    expect(fake.count('POST', '/v1/restore/cancel')).toBe(1);
    expect(r.cancelling).toBe(true);
    now = job({ state: 'cancelled' });
    await later(1000);
    expect([r.cancelling, r.job!.state]).toEqual([false, 'cancelled']);
  });

  it('cancel that fails says so and can be tried again', async () => {
    now = job();
    await r.look();
    fake.fail('POST', '/v1/restore/cancel', { kind: 'timeout', message: 'x', code: null });
    await r.cancel();
    expect([r.cancelling, r.error!.kind]).toEqual([false, 'timeout']);
    now = job({ state: 'done' });
    await later(1000);
    expect([r.job!.state, r.error]).toEqual(['done', null]); // how it ended says more
  });

  it('a dismissed result stays away, also in the next visit to the tab; a new one shows', async () => {
    now = job({ state: 'done' });
    await r.look();
    r.dismiss();
    expect(r.job).toBeNull();
    r.destroy();
    r = new PoolRestore('p1');
    await r.look();
    expect(r.job).toBeNull();
    now = job({ id: 'j2', state: 'done' });
    await r.look();
    expect(r.job!.id).toBe('j2');
  });

  it('dismiss also puts the error away', async () => {
    fake.fail('POST', '/v1/restore/start', { kind: 'usage', message: 'x', code: null });
    await r.start(req);
    expect(r.error).not.toBeNull();
    r.dismiss();
    expect(r.error).toBeNull();
    now = job({ id: 'other' });
    fake.fail('POST', '/v1/restore/start', refused);
    await r.start(req);
    expect(r.error!.code).toBe('restore_running');
    r.dismiss();
    expect([r.error, r.running]).toEqual([null, true]);
  });

  it('a running one cannot be dismissed', async () => {
    now = job();
    await r.look();
    r.dismiss();
    expect(r.running).toBe(true);
  });

  it('destroyed: no timer, no listener, no late answer', async () => {
    const off = vi.spyOn(document, 'removeEventListener');
    now = job();
    await r.look();
    const late = r.look();
    now = job({ state: 'done' });
    r.destroy();
    await late;
    document.dispatchEvent(new Event('visibilitychange'));
    await later(5000);
    expect(off).toHaveBeenCalledWith('visibilitychange', expect.any(Function));
    expect(vi.getTimerCount()).toBe(0);
    expect([looks(), r.job!.state, ended]).toEqual([2, 'running', 0]);
  });
});
