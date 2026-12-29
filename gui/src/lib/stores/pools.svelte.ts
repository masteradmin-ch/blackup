import { untrack } from 'svelte';
import * as api from '../api';
import type { MemberView, PoolSummary } from '../gen/model';
import { connection } from './connection.svelte';
import { sharedTopicStore, type TopicStore } from './topics.svelte';

/** This device's pools: one request for sidebar, overview and tray together. */
export const poolsStore = () => sharedTopicStore(['pools', 'status'], api.listPools, { retry: true });

/** A link may name the pool instead of its ID, as in the CLI; the ID counts first. */
export function findPool(pools: PoolSummary[], ref: string): PoolSummary | undefined {
  return pools.find((p) => p.id === ref) ?? pools.find((p) => p.name === ref);
}

/** From this API level on the list of pools has their members. */
export const MEMBER_LIST_LEVEL = 5;

/**
 * The pools with their members. An older daemon tells those only pool by pool, so
 * they are asked for again after each load of the list. member_list stays
 * undefined until then, and if it fails. Only the board needs it: the answer
 * takes a search for conflicts, so one round never runs next to another.
 * Call it while a component is set up.
 */
export function withMembers(pools: TopicStore<PoolSummary[]>): { readonly value: PoolSummary[] | null } {
  const old = $derived(connection.apiLevel !== null && connection.apiLevel < MEMBER_LIST_LEVEL);
  let lists = $state.raw(new Map<string, MemberView[] | undefined>());
  let round: { again: boolean } | null = null; // the running one; its answers count only as long as it is this one

  async function ask(): Promise<void> {
    if (round) {
      round.again = true;
      return;
    }
    const mine: { again: boolean } = { again: true };
    round = mine;
    while (mine.again && round === mine) {
      mine.again = false;
      await Promise.all((pools.value ?? []).map(async (p) => {
        const list = await api.showPool(p.id).then((d) => d.member_list, () => undefined);
        if (round === mine) lists = new Map(lists).set(p.id, list);
      }));
    }
    if (round === mine) round = null;
  }
  function forget(): void {
    round = null;
    lists = new Map();
  }

  // only a new list starts a round: after a reconnect the one from before is still there for a moment
  $effect(() => {
    if (old && pools.value) untrack(() => { if (connection.state === 'up') void ask(); });
  });
  $effect(() => {
    if (connection.state !== 'up') forget();
  });
  $effect(() => forget); // when the page goes
  return {
    get value() {
      const list = pools.value;
      return old && list ? list.map((p) => ({ ...p, member_list: lists.get(p.id) })) : list;
    },
  };
}
