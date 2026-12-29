import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { settle } from '../../test/fakeIpc';
import { connection } from './connection.svelte';
import { _resetTopicsForTests, RETRY_MAX_MS, RETRY_MS, reloadTopics, sharedTopicStore, topicStore } from './topics.svelte';

beforeEach(() => {
  _resetTopicsForTests();
  connection.state = 'up';
});

describe('topicStore', () => {
  it('loads at once when connected and reloads on its topic only', async () => {
    const pools = vi.fn().mockResolvedValue(['a']);
    const alarms = vi.fn().mockResolvedValue([]);
    const p = topicStore('pools', pools);
    topicStore(['alarms', 'status'], alarms);
    await settle();
    expect(p.value).toEqual(['a']);
    await reloadTopics(['pools']);
    expect(pools).toHaveBeenCalledTimes(2);
    expect(alarms).toHaveBeenCalledTimes(1);
    await reloadTopics(['status']);
    expect(alarms).toHaveBeenCalledTimes(2);
    await reloadTopics('all');
    expect(pools).toHaveBeenCalledTimes(3);
    expect(alarms).toHaveBeenCalledTimes(3);
  });

  it('does not load while not connected', async () => {
    connection.state = 'down';
    const load = vi.fn().mockResolvedValue(1);
    topicStore('pools', load);
    await settle();
    expect(load).not.toHaveBeenCalled();
  });

  it('keeps the last value and records the error', async () => {
    const load = vi.fn().mockResolvedValueOnce(1).mockRejectedValueOnce({ kind: 'conflict', message: 'busy', code: null });
    const s = topicStore('pools', load);
    await settle();
    await s.reload();
    expect(s.value).toBe(1);
    expect(s.error?.kind).toBe('conflict');
  });

  it('a slow older answer never overwrites a newer one', async () => {
    let release!: (v: string) => void;
    const load = vi.fn()
      .mockImplementationOnce(() => new Promise<string>((r) => { release = r; }))
      .mockResolvedValueOnce('new');
    connection.state = 'down';
    const s = topicStore('pools', load);
    const first = s.reload();
    await s.reload();
    release('old');
    await first;
    expect(s.value).toBe('new');
  });

  it('dispose stops reloads', async () => {
    const load = vi.fn().mockResolvedValue(1);
    const s = topicStore('pools', load);
    await settle();
    s.dispose();
    await reloadTopics('all');
    expect(load).toHaveBeenCalledTimes(1);
  });
});

describe('retry', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());
  const fails = () => vi.fn().mockRejectedValue({ kind: 'internal', message: 'busy', code: null });

  it('a failed load is repeated without an event until it works', async () => {
    const load = fails();
    const s = topicStore('pools', load, { retry: true });
    await vi.advanceTimersByTimeAsync(0);
    expect(s.error?.message).toBe('busy');
    load.mockResolvedValue(['a']);
    await vi.advanceTimersByTimeAsync(RETRY_MS);
    expect(s.value).toEqual(['a']);
    expect(s.error).toBeNull();
    await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS);
    expect(load).toHaveBeenCalledTimes(2);
  });

  it('waits longer each time, up to a limit', async () => {
    const load = fails();
    topicStore('pools', load, { retry: true });
    await vi.advanceTimersByTimeAsync(RETRY_MS);
    expect(load).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(RETRY_MS);
    expect(load).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(RETRY_MS);
    expect(load).toHaveBeenCalledTimes(3);
    await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS);
    const n = load.mock.calls.length;
    await vi.advanceTimersByTimeAsync(RETRY_MAX_MS);
    expect(load).toHaveBeenCalledTimes(n + 1);
  });

  it('starts again with the short pause when something else asked for the reload', async () => {
    const load = fails();
    topicStore('pools', load, { retry: true });
    await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS); // by now it waits for the longest time
    connection.state = 'down';
    await vi.advanceTimersByTimeAsync(RETRY_MAX_MS);
    connection.state = 'up';
    await reloadTopics('all');
    const n = load.mock.calls.length;
    await vi.advanceTimersByTimeAsync(RETRY_MS);
    expect(load).toHaveBeenCalledTimes(n + 1);
  });

  it('does not ask while disconnected, nor after dispose or a success in between', async () => {
    const load = fails();
    const s = topicStore('pools', load, { retry: true });
    await vi.advanceTimersByTimeAsync(0);
    connection.state = 'down';
    await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS);
    expect(load).toHaveBeenCalledTimes(1);
    connection.state = 'up';
    await reloadTopics('all');
    expect(load).toHaveBeenCalledTimes(2);
    load.mockResolvedValue(['a']);
    await reloadTopics('all');
    await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS);
    expect(load).toHaveBeenCalledTimes(3);
    load.mockRejectedValue({ kind: 'internal', message: 'busy', code: null });
    const last = s.reload();
    s.dispose();
    await last;
    await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS);
    expect(load).toHaveBeenCalledTimes(4);
  });

  it('an answer that stays the same is not asked for again, only when something changed', async () => {
    for (const kind of ['not_found', 'usage']) {
      const load = vi.fn().mockRejectedValue({ kind, message: 'no such pool', code: null });
      const s = topicStore('pools', load, { retry: true });
      await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS);
      expect(load, kind).toHaveBeenCalledTimes(1);
      load.mockResolvedValue(['a']);
      await reloadTopics(['pools']);
      expect(s.value, kind).toEqual(['a']);
      s.dispose();
    }
  });

  it('other stores do not repeat', async () => {
    const load = fails();
    topicStore('pools', load);
    await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS);
    expect(load).toHaveBeenCalledTimes(1);
  });
});

it('the topics may depend on what is known by then', async () => {
  let old = false;
  const load = vi.fn().mockResolvedValue(1);
  topicStore(() => (old ? ['pools'] : ['status']), load);
  await settle();
  await reloadTopics(['pools']);
  expect(load).toHaveBeenCalledTimes(1);
  old = true;
  await reloadTopics(['pools']);
  expect(load).toHaveBeenCalledTimes(2);
});

describe('whenVisible', () => {
  const show = (value: DocumentVisibilityState) => {
    Object.defineProperty(document, 'visibilityState', { value, configurable: true });
    document.dispatchEvent(new Event('visibilitychange'));
  };
  afterEach(() => {
    delete (document as unknown as Record<string, unknown>).visibilityState;
    vi.useRealTimers();
  });

  it('news wait while the window is hidden and are loaded once when it shows', async () => {
    const [load, other] = [vi.fn().mockResolvedValue(1), vi.fn().mockResolvedValue(1)];
    const s = topicStore('pools', load, { whenVisible: true });
    topicStore('pools', other);
    await settle();
    show('hidden');
    await reloadTopics(['pools']);
    await reloadTopics('all');
    expect([load.mock.calls.length, other.mock.calls.length]).toEqual([1, 3]);
    show('visible');
    await settle();
    show('hidden');
    show('visible'); // nothing new
    await settle();
    expect(load).toHaveBeenCalledTimes(2);
    show('hidden');
    await s.reload(); // asked for by the user
    expect(load).toHaveBeenCalledTimes(3);
    await reloadTopics(['pools']);
    s.dispose();
    show('visible');
    await settle();
    expect(load).toHaveBeenCalledTimes(3);
  });

  it('a retry waits too', async () => {
    vi.useFakeTimers();
    const load = vi.fn().mockRejectedValue({ kind: 'internal', message: 'busy', code: null });
    topicStore('pools', load, { retry: true, whenVisible: true });
    await vi.advanceTimersByTimeAsync(0);
    show('hidden');
    await vi.advanceTimersByTimeAsync(10 * RETRY_MAX_MS);
    expect(load).toHaveBeenCalledTimes(1);
    show('visible');
    await vi.advanceTimersByTimeAsync(0);
    expect(load).toHaveBeenCalledTimes(2);
  });
});

describe('sharedTopicStore', () => {
  it('stores of the same topic with another key are separate', async () => {
    const [a, b] = [vi.fn().mockResolvedValue('a'), vi.fn().mockResolvedValue('b')];
    const [x, y] = [sharedTopicStore('status', a), sharedTopicStore('status', b, { key: 'other' })];
    await settle();
    expect([x.value, y.value]).toEqual(['a', 'b']);
  });

  it('holders of the same topics share one request, whatever else they hold', async () => {
    const load = vi.fn().mockResolvedValue(['a']);
    const [a, b] = [sharedTopicStore(['pools', 'status'], load), sharedTopicStore(['pools', 'status'], load)];
    const other = sharedTopicStore('status', vi.fn().mockResolvedValue('x'));
    await settle();
    expect(load).toHaveBeenCalledTimes(1);
    expect([a.value, b.value, other.value]).toEqual([['a'], ['a'], 'x']);
    a.dispose();
    await reloadTopics(['status']);
    expect(load).toHaveBeenCalledTimes(2);
    b.dispose();
    await reloadTopics('all');
    expect(load).toHaveBeenCalledTimes(2);
  });
});
