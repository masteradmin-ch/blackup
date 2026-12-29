<script lang="ts">
  import { onDestroy } from 'svelte';
  import { t } from '../lib/i18n/index.svelte';
  import { connection } from '../lib/stores/connection.svelte';
  import { link } from '../lib/stores/link.svelte';
  import { poolsStore, withMembers } from '../lib/stores/pools.svelte';
  import { pausePhase } from '../lib/pause';
  import { overallState } from '../lib/poolText';
  import AddLinks from './parts/AddLinks.svelte';
  import StatusBox from './parts/StatusBox.svelte';
  import DeviceBoard from './parts/DeviceBoard.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import UpdateBanner from './parts/UpdateBanner.svelte';
  import { updateStore } from '../lib/stores/update.svelte';

  const pools = poolsStore();
  const members = withMembers(pools);
  // the sidebar holds the store too, so opening this page does not load it by itself
  if (connection.state === 'up' && !pools.loading) void pools.reload();
  const updates = updateStore();
  onDestroy(() => { pools.dispose(); updates.dispose(); });

  // last known pool data is kept, but not shown as current while the daemon is down (G2)
  const stale = $derived(connection.state !== 'up' || !!pools.error);
  const none = $derived(!stale && pools.value?.length === 0);
</script>

<section data-testid="overview">
  <UpdateBanner info={updates.value?.enabled ? updates.value : null} />
  <StatusBox pools={stale ? null : pools.value} />

  {#if pools.error}<ErrorText error={pools.error} />{/if}
  {#if none}
    <!-- the box says it unless it has something more important to say -->
    {#if overallState() !== 'ok'}
      <div class="panel" data-testid="no-pools"><p class="none">{t('overview.none')} {t('overview.noneHint')}</p><AddLinks /></div>
    {/if}
  {:else if pools.value && pools.value.length > 0}
    {#if link() === 'down'}<p class="muted" data-testid="stale">{t('overview.stale')}</p>{/if}
    <DeviceBoard pools={members.value ?? []} {stale} paused={pausePhase() === 'paused'} alone={pausePhase() !== ''} />
  {:else if pools.loading}
    <p class="muted">{t('common.loading')}</p>
  {/if}
</section>

<style>
  section { display: flex; flex-direction: column; gap: 24px; }
  section > :global(p) { margin: 0; }
  .none { text-align: center; }
  .muted { color: var(--mut); }
</style>
