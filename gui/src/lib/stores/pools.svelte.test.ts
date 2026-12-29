import { afterEach, beforeEach, expect, it } from 'vitest';
import { FakeIpc, settle } from '../../test/fakeIpc';
import { setIpc } from '../ipc';
import type { MemberView, PoolSummary } from '../gen/model';
import { connection } from './connection.svelte';
import { poolsStore, withMembers } from './pools.svelte';
import { _resetTopicsForTests, reloadTopics } from './topics.svelte';

const pool = (id: string) => ({ id, name: id }) as PoolSummary;
const me = { device: 'SELF' } as MemberView;

let fake: FakeIpc;
let view: ReturnType<typeof withMembers>;
let stop = () => {};
/** Answers the open request for a pool. */
let answer: Record<string, (list: MemberView[]) => void>;
const lists = () => view.value?.map((p) => p.member_list?.map((m) => m.device).join());
const asked = (id: string) => fake.count('GET', `/v1/pools/${id}`);

beforeEach(async () => {
  _resetTopicsForTests();
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 4;
  answer = {};
  fake.on('GET', '/v1/pools', [pool('p'), pool('q')]);
  for (const id of ['p', 'q']) {
    fake.on('GET', `/v1/pools/${id}`, () => new Promise((ok) => { answer[id] = (member_list) => ok({ id, member_list }); }));
  }
  stop = $effect.root(() => { view = withMembers(poolsStore()); });
  await settle();
});
afterEach(() => stop());

it('shows each answer as it comes', async () => {
  expect(lists()).toEqual([undefined, undefined]);
  answer.q!([me]);
  await settle();
  expect(lists()).toEqual([undefined, 'SELF']);
});

it('starts no second round next to a running one, but one afterwards', async () => {
  await reloadTopics(['pools']);
  await reloadTopics(['pools']);
  await settle();
  expect([asked('p'), asked('q')]).toEqual([1, 1]);
  answer.p!([me]);
  answer.q!([me]);
  await settle();
  expect([asked('p'), asked('q')]).toEqual([2, 2]);
  answer.p!([me]);
  answer.q!([me]);
  await settle();
  expect([asked('p'), asked('q')]).toEqual([2, 2]);
});

it('forgets the members when the connection goes, and asks again only with a new list', async () => {
  answer.p!([me]);
  await settle();
  const late = answer.q!;
  connection.state = 'down';
  await settle();
  expect(lists()).toEqual([undefined, undefined]);
  late([me]); // of the old connection
  connection.state = 'up';
  await settle();
  expect(lists()).toEqual([undefined, undefined]);
  expect([asked('p'), asked('q')]).toEqual([1, 1]);
  await reloadTopics('all');
  await settle();
  expect([asked('p'), asked('q')]).toEqual([2, 2]);
  answer.q!([me]);
  await settle();
  expect(lists()).toEqual([undefined, 'SELF']);
});

it('asks nothing once the page is gone, nor a blackup that sends them itself', async () => {
  await reloadTopics(['pools']);
  stop();
  answer.p!([me]);
  answer.q!([me]);
  await settle();
  expect(asked('p')).toBe(1);
  connection.apiLevel = 5;
  stop = $effect.root(() => { view = withMembers(poolsStore()); });
  await reloadTopics(['pools']);
  await settle();
  expect(asked('p')).toBe(1);
});
