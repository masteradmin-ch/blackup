import { beforeEach, describe, expect, it } from 'vitest';
import type { AlarmView, NotifyStatusView, PoolSummary, WatchProblem } from './gen/model';
import { setLanguage } from './i18n/index.svelte';
import { _resetNeedsForTests, knowAlarms, knowConflicts, knowHub, knowPools, knowOutdated, needs } from './needs.svelte';
import { summary } from './stores/connection.svelte';

const alarm = (id: string, over: Partial<AlarmView> = {}): AlarmView => ({
  id, key: `k-${id}`, severity: 'alarm', title: 'Backup of docs is failing', text: 'connection closed', raised: '2026-10-10T08:00:00Z', pool_id: 'p1', ...over,
});
const status = (alarms: AlarmView[], over: Partial<NotifyStatusView> = {}) => ({ alarms, ...over }) as NotifyStatusView;
function problems(list: WatchProblem[], unacked = 0) {
  summary.value = { overall: 'problem', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: unacked, problems: list };
}
const conflict = (count: number, files?: number): WatchProblem => ({ kind: 'conflict', pool_id: 'p1', pool: 'docs', count, files });
const texts = () => needs.items.map((n) => n.text);

beforeEach(() => {
  setLanguage('en', '');
  _resetNeedsForTests();
  problems([]);
});

describe('Syncthing does not start after a pause', () => {
  it('says so, why, and what to do, with a button to try again', () => {
    problems([{ kind: 'syncthing' }]);
    summary.value = { ...summary.value!, pause_change: 'failed', pause_error: 'exit status 1' };
    expect(needs.items).toEqual([{
      key: 'syncthing:', kind: 'syncthing', poolId: '', href: '', button: 'Try again',
      text: 'Syncing did not start again after the pause',
      hint: 'blackup keeps trying. If it stays like this, restart the device. Reason: exit status 1',
    }]);
    summary.value = { ...summary.value!, pause_error: undefined };
    expect(needs.items[0]!.hint).toMatch(/restart the device\.$/);
  });
  it('its alarm is not listed beside it, but counts for the badge; the hub\'s own is another matter', () => {
    const stuck = (id: string, over: Partial<AlarmView> = {}) => alarm(id, { key: 'pause:syncthing', pool_id: undefined, title: 'Syncing has not started again', ...over });
    problems([{ kind: 'syncthing' }, { kind: 'alarm', count: 1 }], 2);
    summary.value = { ...summary.value!, pause_change: 'failed' };
    knowAlarms(status([stuck('a1'), alarm('a2', { pool_id: undefined, title: 'Disk almost full' }), stuck('h1', { on_hub: true })]));
    expect(texts()).toEqual(['Syncing did not start again after the pause', 'Disk almost full', 'On the hub: Syncing has not started again']);
    expect(needs.unacked).toBe(3);
    problems([{ kind: 'alarm', count: 2 }], 2); // e.g. paused again: then only the alarm tells of it
    expect(needs.items[0]!.hint).toBe('Syncing has not started again, Disk almost full');
  });
  it('something new from a newer blackup is never a raw word alone', () => {
    problems([{ kind: 'gremlins' }, { kind: 'gremlins', pool_id: 'p1', pool: 'docs' }]);
    expect(texts()).toEqual(['Something needs you', 'docs: gremlins']);
  });
});

describe('alarms', () => {
  it('of this device and of the hub for one pool are two entries', () => {
    problems([{ kind: 'alarm', pool_id: 'p1', pool: 'docs', count: 1 }], 1);
    knowAlarms(status([alarm('a1'), alarm('h1', { on_hub: true })]));
    expect(texts()).toEqual(['Backup of docs is failing', 'On the hub: Backup of docs is failing']);
    expect(needs.items.map((n) => [n.kind, n.poolId, n.button, n.href, n.hint])).toEqual([
      ['alarm', 'p1', 'View', '/notifications', 'connection closed'], ['alarm', 'p1', 'View', '/notifications', 'connection closed'],
    ]);
    expect(new Set(needs.items.map((n) => n.key)).size).toBe(2);
    expect(needs.unacked).toBe(2);
  });

  it('several of one pool are one entry with their number', () => {
    problems([{ kind: 'alarm', pool_id: 'p1', pool: 'docs', count: 2 }, { kind: 'alarm', count: 1 }], 3);
    knowPools([{ id: 'p1', name: 'docs' } as PoolSummary]);
    knowAlarms(status([
      alarm('h1', { on_hub: true }), alarm('h2', { on_hub: true, title: 'Second' }),
      alarm('h3', { on_hub: true, pool_id: undefined, title: 'Disk almost full' }),
    ]));
    // this device's own are counted by the summary before their list is loaded
    expect(texts()).toEqual(['docs: 2 open alarms', 'This device: 1 open alarm', 'docs: 2 open alarms on the hub', 'On the hub: Disk almost full']);
    expect(needs.items[2]!.hint).toBe('Backup of docs is failing, Second');
    expect(needs.unacked).toBe(6);
  });

  it('hints, acknowledged and resolved ones never count', () => {
    knowAlarms(status([{ severity: 'hint' }, { acked: '2026-10-10T09:00:00Z' }, { resolved: '2026-10-10T09:00:00Z' }]
      .map((over, i) => alarm(`h${i}`, { on_hub: true, ...over }))));
    expect(needs.items).toEqual([]);
    expect(needs.unacked).toBe(0);
  });

  it('a hub that cannot be asked is no entry, and its known alarms stay until it answers', () => {
    knowAlarms(status([], { hub_error: 'no route' }));
    expect(needs.items).toEqual([]);
    knowAlarms(status([alarm('h1', { on_hub: true })]));
    knowAlarms(status([], { hub_error: 'no route' }));
    expect(texts()).toEqual(['On the hub: Backup of docs is failing']);
    expect(needs.items[0]!.hint).toBe('Last known, the hub cannot be reached right now. connection closed');
    expect(needs.unacked).toBe(1);
    knowAlarms(status([]));
    expect(needs.items).toEqual([]);
  });

  it('of another hub are forgotten, also when the new one refuses', () => {
    const h1 = { ...status([alarm('h1', { on_hub: true })]), asked: 'one' };
    knowHub('one');
    knowAlarms(h1);
    knowHub('one'); // the same one again
    expect(needs.items).toHaveLength(1);
    knowHub('two');
    expect(needs.items).toEqual([]);
    knowAlarms(h1); // a late or repeated answer of the old one
    knowAlarms({ ...status([], { hub_error: 'refused' }), asked: 'two' });
    expect(needs.items).toEqual([]);
    expect(needs.unacked).toBe(0);
  });

  it('are translated by their code', () => {
    setLanguage('de', '');
    try {
      const args = { pool: 'docs' };
      problems([{ kind: 'alarm', pool_id: 'p1', pool: 'docs', count: 1 }], 1);
      knowAlarms(status([alarm('a1', { code: 'backup-failing', args }), alarm('h1', { on_hub: true, code: 'backup-suspicious', args })]));
      expect(texts()).toEqual(['Das Backup von docs schlägt fehl', 'Auf dem Hub: Beim Backup von docs bitte nachsehen']);
      problems([{ kind: 'alarm', pool_id: 'p1', pool: 'docs', count: 2 }], 2);
      knowAlarms(status([alarm('a1', { code: 'backup-failing', args }), alarm('a2', { title: 'Something new' })]));
      expect(needs.items[0]!.hint).toBe('Das Backup von docs schlägt fehl, Something new');
    } finally {
      setLanguage('en', '');
    }
  });

  it('of this device show their title only while the list is current', () => {
    problems([{ kind: 'alarm', pool_id: 'p1', pool: 'docs', count: 1 }], 1);
    knowAlarms(status([alarm('a1')]));
    knowOutdated(true);
    expect([texts(), needs.items[0]!.hint]).toEqual([['docs: 1 open alarm'], '']);
    knowOutdated(false);
    expect(texts()).toEqual(['Backup of docs is failing']);
  });
});

describe('conflicts', () => {
  const file = (path: string, n = 1) => ({ path, copies: Array.from({ length: n }, (_, i) => `${path}.sync-conflict-${i}`) });
  const loaded = (...files: ReturnType<typeof file>[]) => knowConflicts([{ poolId: 'p1', pool: 'docs', files }]);

  it('one file by its name, several by their number', () => {
    problems([conflict(1, 1)]);
    expect(texts()).toEqual(['1 file in docs has several versions']); // not loaded yet
    loaded(file('customers/offer.md'));
    expect(needs.items[0]).toEqual({
      key: 'conflict:p1', kind: 'conflict', poolId: 'p1', text: 'offer.md has two versions',
      hint: 'Changed on two devices at the same time, in the pool docs.', button: 'Choose', href: '/pool/p1/conflicts',
    });
    problems([conflict(2, 1)]);
    loaded(file('offer.md', 2));
    expect(texts()).toEqual(['offer.md has 3 versions']);
    problems([conflict(3, 2)]);
    expect(texts()).toEqual(['2 files in docs have several versions']);
    problems([conflict(1, 1)]);
    loaded(file('a'), file('b')); // the list is of another moment
    expect(texts()).toEqual(['1 file in docs has several versions']);
  });

  it('older daemons: the number of versions counts, and one without its file has no name', () => {
    problems([conflict(2)]);
    expect(texts()).toEqual(['2 files in docs have several versions']);
    problems([conflict(1)]);
    loaded({ path: 'a.sync-conflict-1', copies: ['a.sync-conflict-1'] });
    expect(texts()).toEqual(['1 file in docs has several versions']);
  });
});

it('folder errors and a refused admission lead to the pool', () => {
  problems([{ kind: 'rejected', pool_id: 'Ä/1' }, { kind: 'folder_error', pool_id: 'p1', pool: 'docs' }, { kind: 'something_new', pool_id: 'p1', pool: 'docs' }]);
  knowPools([{ id: 'p1', name: 'docs', status: 'member', error: 'folder path missing' } as PoolSummary]);
  expect(needs.items.map((n) => [n.text, n.hint, n.button, n.href])).toEqual([
    ['This device was not admitted to Ä/1', 'The invite code may be old, or the pool is closed. Open the pool on another device; blackup keeps trying by itself.', 'View', '/pool/%C3%84%2F1'],
    ['The folder of docs has an error', 'folder path missing', 'View', '/pool/p1'],
    ['docs: something_new', '', 'View', '/pool/p1'],
  ]);
});

it('not admitted: names the reason when it is another one than usual', () => {
  problems([{ kind: 'rejected', pool_id: 'p1', pool: 'docs' }]);
  const hint = (error: string) => {
    knowPools([{ id: 'p1', name: 'docs', status: 'rejected', error } as PoolSummary]);
    return needs.items[0]!.hint;
  };
  expect(hint('join not accepted yet: a member was reachable')).toMatch(/^The invite code may be old/);
  expect(hint('stored invite is unreadable: x; join not accepted yet: a member was reachable')).toMatch(/^Reason: stored invite is unreadable: x\. /);
});

it('calls it a folder error only where this device is in the pool', () => {
  problems([{ kind: 'folder_error', pool_id: 'p1', pool: 'docs' }]);
  const first = (over: Partial<PoolSummary>) => {
    knowPools([{ id: 'p1', name: 'docs', error: 'another member reports …', ...over } as PoolSummary]);
    return [needs.items[0]!.text, needs.items[0]!.hint];
  };
  expect(first({ status: 'member' })).toEqual(['The folder of docs has an error', 'another member reports …']);
  expect(first({ status: 'removed', state: 'removed (provisional)' })).toEqual([
    'This device may have been removed from docs',
    'Another device reports that this device was removed from the pool. As long as that is not certain, nothing is synced here.']);
  expect(first({ status: 'joining' })).toEqual(['Something is wrong with docs', 'Reason: another member reports …']);
});
