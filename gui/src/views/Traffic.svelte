<!-- The section "Traffic". Asked only while somebody can see it. -->
<script lang="ts">
  import { untrack } from 'svelte';
  import { stats } from '../lib/api';
  import type { StatsView, Traffic as T } from '../lib/gen/model';
  import { formatBytes, t } from '../lib/i18n/index.svelte';
  import { connection } from '../lib/stores/connection.svelte';
  import { link, staleNote } from '../lib/stores/link.svelte';
  import { topicStore, type TopicStore } from '../lib/stores/topics.svelte';
  import Button from '../lib/ui/Button.svelte';
  import Panel from '../lib/ui/Panel.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let box: HTMLElement;
  // the section is in view, and the window is not in the tray or minimised
  let inView = $state(typeof IntersectionObserver === 'undefined');
  let shown = $state(document.visibilityState !== 'hidden');
  const watched = $derived(inView && shown);
  $effect(() => {
    if (typeof IntersectionObserver === 'undefined') return;
    const seen = new IntersectionObserver((entries) => (inView = entries.at(-1)!.isIntersecting));
    seen.observe(box);
    return () => seen.disconnect();
  });

  // Out of sight there is no store: nothing is retried, and no reconnect asks.
  let store = $state.raw<TopicStore<StatsView> | null>(null);
  $effect(() => {
    if (!watched) return;
    // no topic: numbers that only grow need no reload with every change, a new connection reloads all
    const s = untrack(() => topicStore([], stats, { retry: true }));
    store = s;
    return s.dispose;
  });
  /** The last numbers, also while the next ones are on their way. */
  let view = $state.raw<StatsView | null>(null);
  $effect.pre(() => { if (store?.value) view = store.value; });

  const up = $derived(connection.state === 'up');
  const error = $derived(store?.error ?? null);
  const note = $derived(staleNote(!!view, !!error));
</script>

<svelte:document onvisibilitychange={() => (shown = document.visibilityState !== 'hidden')} />

<!-- an arrow never parts from its number -->
{#snippet io(x: T)}
  <td><span>↓ {formatBytes(x.in)}</span> <span>↑ {formatBytes(x.out)}</span></td>
{/snippet}

<div bind:this={box}>
  <Panel title={t('traffic.title')} hint={t('settings.trafficHint')}>
    <div class="part">
      {#if note}<p class="muted">{t(note)}</p>{/if}
      {#if error}
        <div class="row">
          <ErrorText {error} />
          <Button variant="secondary" onclick={() => void store?.reload()} busy={store?.loading} disabled={!up}>{t('common.retry')}</Button>
        </div>
      {/if}
      {#if view}
        {#if view.devices.length === 0}
          <p>{t('traffic.empty')}</p>
        {:else}
          <div class="scroll">
            <table>
              <thead><tr><th>{t('traffic.device')}</th><th>{t('traffic.today')}</th><th>{t('traffic.week')}</th><th>{t('traffic.total')}</th></tr></thead>
              <tbody>
                {#each view.devices as d (d.device)}
                  <tr><th scope="row"><bdi>{d.name || d.device}</bdi></th>{@render io(d.today)}{@render io(d.week)}{@render io(d.total)}</tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
        {#if view.note}<p class="muted">{view.note}</p>{/if}
      {:else if link() === 'down'}
        <p class="muted">{t('settings.unknown')}</p>
      {:else if !error}
        <p class="muted" role="status">{t('common.loading')}</p>
      {/if}
    </div>
  </Panel>
</div>

<style>
  .scroll { align-self: stretch; overflow-x: auto; }
  table { width: 100%; border-collapse: collapse; }
  td span { display: inline-block; margin-right: 8px; white-space: nowrap; }
  th, td { padding: 6px 12px 6px 0; text-align: left; vertical-align: top; }
  thead th { color: var(--mut); font-weight: 600; }
  tbody th { font-weight: 600; min-width: 110px; overflow-wrap: anywhere; }
  tbody tr { border-top: 1px solid var(--line); }
</style>
