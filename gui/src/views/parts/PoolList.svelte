<script lang="ts">
  import type { PoolSummary } from '../../lib/gen/model';
  import { t } from '../../lib/i18n/index.svelte';
  import { href } from '../../lib/router.svelte';
  import { isSyncing, poolStateText } from '../../lib/poolText';
  import StatusDot from '../../lib/ui/StatusDot.svelte';
  import List from '../../lib/ui/List.svelte';

  let { pools, stale = false }: { pools: PoolSummary[]; stale?: boolean } = $props();

  function dot(p: PoolSummary) {
    if (stale) return 'down';
    if (p.error || p.status === 'rejected') return 'problem';
    return isSyncing(p) ? 'syncing' : 'ok';
  }
</script>

<List items={pools} empty={t('overview.empty')} testid="pool-list">
  {#snippet row(p: PoolSummary)}
    <div class="pool-row" class:stale data-testid="pool-row-{p.name}">
      <StatusDot state={dot(p)} label={stale ? t('pool.state.unknown') : poolStateText(p)} />
      <a class="ellipsis name" href={href(`/pool/${encodeURIComponent(p.id)}`)} title={p.name}>{p.name}</a>
      <span class="state">{stale ? t('pool.state.unknown') : poolStateText(p)}</span>
      <span class="members" data-testid="pool-members-{p.name}">{t('pool.members', { count: p.members })}</span>
      {#if !stale && p.status === 'member' && p.other_members > 0}
        <span class="online">{t('pool.online', { online: p.online, others: p.other_members })}</span>
      {/if}
    </div>
  {/snippet}
</List>

<style>
  .pool-row { display: grid; grid-template-columns: auto minmax(0, 2fr) 1fr auto auto; gap: 0.75rem; align-items: center; }
  .state, .members, .online { color: var(--muted); white-space: nowrap; }
  .stale { opacity: 0.6; }
</style>
