import { describe, expect, it } from 'vitest';
import { buildConfigs, type E2ENode } from './cluster';

const nodes: E2ENode[] = [
  { name: 'A', home: '/t/a', data: '/t/a-data', id: 'IDA', port: 30001 },
  { name: 'B', home: '/t/b', data: '/t/b-data', id: 'IDB', port: 30002 },
];

describe('buildConfigs', () => {
  it('isolates the nodes and points them directly at each other', () => {
    const [a, b] = buildConfigs(nodes);
    expect(a).toMatchObject({
      device_name: 'e2e-A',
      default_pool_dir: '/t/a-data',
      listen_addresses: ['tcp://127.0.0.1:30001'],
      disable_global_discovery: true,
      disable_local_discovery: true,
      disable_relays: true,
      disable_nat: true,
      peer_addresses: { IDB: ['tcp://127.0.0.1:30002'] },
      restore_dir: '/t/a/restore',
      reconcile_interval_s: 2,
      fs_watcher_delay_s: 1,
      reconnect_interval_s: 2,
      notify_tick_s: 1,
      ssh_path: '/t/ssh',
    });
    expect(b.peer_addresses).toEqual({ IDA: ['tcp://127.0.0.1:30001'] });
    expect(b).toMatchObject({ borg_path: '/t/borg' });
    expect(a).not.toHaveProperty('borg_path');
  });
});
