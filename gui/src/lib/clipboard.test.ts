import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeIpc } from '../test/fakeIpc';
import { setIpc } from './ipc';
import { CLEAR_AFTER_MS, copySecret } from './clipboard';

let fake: FakeIpc;
beforeEach(() => {
  vi.useFakeTimers();
  fake = new FakeIpc();
  setIpc(fake);
});
afterEach(() => vi.useRealTimers());

describe('copySecret', () => {
  it('clears the clipboard after 60 s if it still holds the code', async () => {
    await copySecret('BLK1-SECRET');
    expect(fake.clipboard).toBe('BLK1-SECRET');
    await vi.advanceTimersByTimeAsync(CLEAR_AFTER_MS - 1);
    expect(fake.clipboard).toBe('BLK1-SECRET');
    await vi.advanceTimersByTimeAsync(1);
    expect(fake.clipboard).toBe('');
  });

  it('leaves the clipboard alone when the user copied something else', async () => {
    await copySecret('BLK1-SECRET');
    fake.clipboard = 'shopping list';
    await vi.advanceTimersByTimeAsync(CLEAR_AFTER_MS);
    expect(fake.clipboard).toBe('shopping list');
  });

  it('a second copy restarts the 60 s', async () => {
    await copySecret('BLK1-A');
    await vi.advanceTimersByTimeAsync(40_000);
    await copySecret('BLK1-A');
    await vi.advanceTimersByTimeAsync(40_000);
    expect(fake.clipboard).toBe('BLK1-A');
    await vi.advanceTimersByTimeAsync(20_000);
    expect(fake.clipboard).toBe('');
  });

  it('an unreadable clipboard is not an error', async () => {
    fake.readClipboard = () => Promise.reject(new Error('no clipboard'));
    await copySecret('BLK1-A');
    await vi.advanceTimersByTimeAsync(CLEAR_AFTER_MS);
    expect(fake.clipboard).toBe('BLK1-A');
  });
});
