import { describe, expect, it } from 'vitest';
import type { CreatePoolRequest, PoolDetail, WatchEvent, WatchSummary } from './model';

describe('generated model types', () => {
  it('describe the watch event the daemon sends', () => {
    const summary: WatchSummary = { overall: 'ok', pools: 0, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] };
    const ev: WatchEvent = { boot: '0123456789abcdef', rev: 1, topics: ['pools'], summary };
    const req: CreatePoolRequest = { name: 'a', path: '/p' };
    expect(ev.summary.overall).toBe('ok');
    expect(req.path).toBe('/p');
  });

  it('flattens PoolDetail like the daemon JSON', () => {
    const d: Partial<PoolDetail> = { id: 'x', name: 'n', member_list: [] };
    expect(d.name).toBe('n');
  });
});
