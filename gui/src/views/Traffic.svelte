<script lang="ts">
  import { t, formatBytes } from '../lib/i18n/index.svelte';
  import { ApiError, stats } from '../lib/api';
  import type { StatsView, Traffic as T } from '../lib/gen/model';
  import ErrorText from './parts/ErrorText.svelte';

  let view = $state<StatsView | null>(null);
  let error = $state<ApiError | null>(null);
  $effect(() => {
    stats().then(
      (v) => { view = v; error = null; },
      (e) => (error = e as ApiError),
    );
  });
  const io = (x: T) => t('traffic.inOut', { in: formatBytes(x.in), out: formatBytes(x.out) });
</script>

<h1>{t('traffic.title')}</h1>
<ErrorText {error} />
{#if view}
  {#if view.devices.length === 0}
    <p>{t('traffic.empty')}</p>
  {:else}
    <table>
      <thead><tr><th>{t('traffic.device')}</th><th>{t('traffic.today')}</th><th>{t('traffic.week')}</th><th>{t('traffic.total')}</th></tr></thead>
      <tbody>
        {#each view.devices as d (d.device)}
          <tr><td>{d.name || d.device}</td><td>{io(d.today)}</td><td>{io(d.week)}</td><td>{io(d.total)}</td></tr>
        {/each}
      </tbody>
    </table>
  {/if}
  {#if view.note}<p class="note">{view.note}</p>{/if}
{/if}

<style>
  .note { color: var(--muted); }
</style>
