<script lang="ts">
  import { onDestroy } from 'svelte';
  import * as api from '../lib/api';
  import { t } from '../lib/i18n/index.svelte';
  import { connection, summary } from '../lib/stores/connection.svelte';
  import { topicStore } from '../lib/stores/topics.svelte';
  import { overallState, problemText } from '../lib/poolText';
  import StatusDot from '../lib/ui/StatusDot.svelte';
  import PoolList from './parts/PoolList.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import UpdateBanner from './parts/UpdateBanner.svelte';
  import { updateStore } from '../lib/stores/update.svelte';

  const pools = topicStore(['pools', 'status'], api.listPools);
  const updates = updateStore();
  onDestroy(() => { pools.dispose(); updates.dispose(); });

  const state = $derived(overallState());
  // last known pool data is kept, but not shown as current while the daemon is down (G2)
  const stale = $derived(connection.state !== 'up');
</script>

<section data-testid="overview">
  <h1>{t('overview.title')}</h1>
  <UpdateBanner info={updates.value?.enabled ? updates.value : null} />
  <p class="overall" data-testid="overall">
    <StatusDot {state} label={t(`overall.${state}`)} />
    {t(`overall.${state}`)}
    {#if summary.value}<span class="muted">· {t('pools.count', { count: summary.value.pools })}</span>{/if}
  </p>

  {#if stale && pools.value}
    <p class="muted" data-testid="stale">{t('overview.stale')}</p>
  {:else if summary.value && summary.value.problems.length > 0}
    <h2>{t('overview.problems')}</h2>
    <ul data-testid="problems">
      {#each summary.value.problems as p}
        <li>{problemText(p)}</li>
      {/each}
    </ul>
  {/if}

  {#if pools.error}<ErrorText error={pools.error} />{/if}
  {#if pools.value}
    <PoolList pools={pools.value} {stale} />
  {:else if pools.loading}
    <p class="muted">{t('common.loading')}</p>
  {/if}
</section>

<style>
  .muted { color: var(--muted); }
</style>
