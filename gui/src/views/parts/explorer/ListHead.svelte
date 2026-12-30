<!-- Above the list: which folder or search it shows, and what can be done with all of it. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { t } from '../../../lib/i18n/index.svelte';
  import { shownName } from '../../../lib/shownName';
  import Phrase from '../../../lib/ui/Phrase.svelte';

  let { explorer, pool, actions }: { explorer: Explorer; pool: string; actions?: Snippet } = $props();

  let here = $state<HTMLElement>();
  let box: HTMLElement;
  /** On the name of what is shown. */
  export function focus(): void {
    here?.focus({ preventScroll: true });
  }
  export function reveal(): void {
    box.scrollIntoView({ block: 'nearest' });
  }

  const crumbs = $derived.by(() => {
    const parts = explorer.dir === '' ? [] : explorer.dir.split('/');
    return [{ name: pool, path: '' }, ...parts.map((name, i) => ({ name, path: parts.slice(0, i + 1).join('/') }))];
  });
</script>

<div class="head" bind:this={box}>
  {#if explorer.query}
    <h2 tabindex="-1" bind:this={here}><Phrase text={(mark) => t('explorer.hits', { query: mark(shownName(explorer.query)) })} /></h2>
  {:else}
    <nav aria-label={t('explorer.folders')} data-testid="explorer-crumbs">
      {#each crumbs as c, i (c.path)}
        {#if i > 0}<span class="sep" aria-hidden="true">/</span>{/if}
        {#if i < crumbs.length - 1}
          <button type="button" onclick={() => explorer.goDir(c.path)}><bdi>{shownName(c.name)}</bdi></button>
        {:else}
          <strong tabindex="-1" aria-current="location" bind:this={here}><bdi>{shownName(c.name)}</bdi></strong>
        {/if}
      {/each}
    </nav>
  {/if}
  <label><input type="checkbox" bind:checked={explorer.showDeleted} data-testid="explorer-deleted" />{t('explorer.showDeleted')}</label>
  {@render actions?.()}
</div>

<style>
  .head { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  h2, nav { flex: 1 1 200px; min-width: 0; margin: 0; overflow-wrap: anywhere; }
  nav { display: flex; flex-wrap: wrap; align-items: center; gap: 2px 8px; font-size: 18px; }
  nav button, nav strong { min-width: 0; min-height: 44px; padding: 8px 0; font-weight: 700; }
  nav strong { display: flex; align-items: center; }
  nav button { min-width: 44px; border: 0; background: none; color: inherit; text-align: left; overflow-wrap: anywhere; cursor: pointer; }
  .head :global(bdi) { white-space: pre-wrap; }
  nav button:hover { text-decoration: underline; text-underline-offset: 4px; }
  .sep { color: var(--mut); }
  label { display: inline-flex; align-items: center; gap: 8px; min-height: 44px; cursor: pointer; }
  input { width: 18px; height: 18px; margin: 0; }
</style>
