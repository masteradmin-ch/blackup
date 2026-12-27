import { beforeEach, describe, expect, it, vi } from 'vitest';
import { settle } from '../../test/fakeIpc';
import { connection } from './connection.svelte';
import { _resetTopicsForTests, reloadTopics, topicStore } from './topics.svelte';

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
