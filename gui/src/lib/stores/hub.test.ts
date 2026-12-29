import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { connection } from './connection.svelte';
import { hubStore } from './hub.svelte';

beforeEach(() => {
  vi.useFakeTimers();
  connection.state = 'up';
});
afterEach(() => {
  vi.useRealTimers();
  Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
});

describe('hubStore', () => {
  it('loads at once and every 5 min while visible, not while hidden', async () => {
    const load = vi.fn().mockResolvedValue({ n: 1 });
    const s = hubStore(load);
    await vi.advanceTimersByTimeAsync(0);
    expect(load).toHaveBeenCalledTimes(1);
    expect(s.value).toEqual({ n: 1 });
    await vi.advanceTimersByTimeAsync(300_000);
    expect(load).toHaveBeenCalledTimes(2);
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true });
    await vi.advanceTimersByTimeAsync(300_000);
    expect(load).toHaveBeenCalledTimes(2);
    s.dispose();
  });

  it('does not ask while blackup is not running', async () => {
    const load = vi.fn().mockResolvedValue(1);
    const s = hubStore(load);
    connection.state = 'down';
    await vi.advanceTimersByTimeAsync(300_000);
    expect(load).toHaveBeenCalledTimes(1);
    s.dispose();
  });

  it('keeps the error with its code and stops after dispose', async () => {
    const load = vi.fn().mockRejectedValue({ kind: 'conflict', message: 'hub too old', code: 'hub_unsupported' });
    const s = hubStore(load);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.error?.code).toBe('hub_unsupported');
    s.dispose();
    await vi.advanceTimersByTimeAsync(600_000);
    expect(load).toHaveBeenCalledTimes(1);
  });

  it('autoload false waits for reload()', async () => {
    const load = vi.fn().mockResolvedValue(1);
    const s = hubStore(load, { autoload: false });
    await vi.advanceTimersByTimeAsync(0);
    expect(load).not.toHaveBeenCalled();
    await s.reload();
    expect(s.value).toBe(1);
    s.dispose();
  });
});
