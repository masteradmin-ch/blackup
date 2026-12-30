<!-- The folder or the hits of a search, with what is said instead of rows. -->
<script lang="ts">
  import { tick } from 'svelte';
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { emptyText } from '../../../lib/explorerText';
  import { OriginNone } from '../../../lib/gen/model';
  import { t } from '../../../lib/i18n/index.svelte';
  import { connection } from '../../../lib/stores/connection.svelte';
  import Button from '../../../lib/ui/Button.svelte';
  import type { RestoreFlow } from '../../../lib/restoreFlow.svelte';
  import FileRow from './FileRow.svelte';

  let { explorer, flow }: { explorer: Explorer; flow: RestoreFlow } = $props();

  /** An answer that comes sooner only flickers. */
  const PATIENCE_MS = 300;

  const none = $derived(explorer.rows.length === 0);
  // without any list the hub's first answer may still bring something
  const early = $derived(none && explorer.list?.origin === OriginNone && !explorer.asked);
  const waits = $derived(explorer.loading || early);
  let long = $state(false);
  $effect(() => {
    if (!waits) return;
    const timer = setTimeout(() => (long = true), PATIENCE_MS);
    return () => {
      clearTimeout(timer);
      long = false;
    };
  });

  let list = $state<HTMLElement>();
  const place = $derived(JSON.stringify([explorer.dir, explorer.query, explorer.at]));
  /** Where more was asked for. The button stays until the focus has gone on, also after the last page. */
  let adding = $state('');
  /** The first new row takes the focus, if the button still has it. */
  async function more(e: MouseEvent) {
    const button = e.currentTarget as HTMLElement;
    const here = (adding = place);
    const before = new Set(explorer.rows.map((r) => r.path));
    await explorer.loadMore();
    await tick();
    if (here !== place) {
      if (adding === here) adding = '';
      return;
    }
    const first = explorer.rows.findIndex((r) => !before.has(r.path));
    if (first >= 0 && document.activeElement === button) list?.children[first]?.querySelector('button')?.focus({ preventScroll: true });
    adding = '';
  }
</script>

<div class="panel" class:waiting={long && explorer.loading} aria-busy={waits} data-testid="explorer-list">
  <div class="columns">
    <span class="name" aria-hidden="true">{t('explorer.column.name')}</span>
    <span class="wide" aria-hidden="true">{t('explorer.column.changed')}</span>
    <span class="wide size" aria-hidden="true">{t('explorer.column.size')}</span>
    <span class="busy" role="status">{#if long}{t(connection.state === 'up' ? 'common.loading' : 'board.unknown')}{:else if explorer.query && !explorer.loading}<span class="silent">{t('explorer.hitCount', { count: explorer.rows.length })}</span>{/if}</span>
  </div>
  {#if !none}
    <ul class="list" role="list" bind:this={list}>
      {#each explorer.rows as entry (entry.path)}
        <FileRow {explorer} {flow} {entry} open={explorer.open === entry.path} />
      {/each}
    </ul>
  {:else if !waits}
    <p class="muted" data-testid="explorer-empty">{emptyText(explorer)}</p>
  {/if}
  {#if explorer.more && explorer.query}
    <p class="muted" data-testid="explorer-more-hits">{t('explorer.moreHits', { count: explorer.rows.length })}</p>
  {:else if explorer.more || adding === place}
    <div class="more">
      <Button variant="secondary" keepsFocus onclick={more} busy={explorer.loadingMore} disabled={explorer.loading} testid="explorer-more">{t('explorer.more')}</Button>
      <span class="muted">{t('explorer.shown', { shown: explorer.rows.length, total: explorer.total })}</span>
    </div>
  {/if}
</div>

<style>
  .panel { min-width: 0; }
  .columns { display: grid; grid-template-columns: 24px minmax(0, 1fr) 150px 110px 104px; gap: 4px 14px; padding: 9px 18px; background: var(--head); color: var(--mut); font-size: 13px; }
  .name { grid-column: 2; }
  .size, .busy { text-align: right; }
  .list { border-radius: 0; }
  .waiting .list { opacity: 0.55; }
  .muted { color: var(--mut); }
  .more { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  @media (max-width: 960px) {
    .columns { grid-template-columns: 24px minmax(0, 1fr) auto; }
    .wide { display: none; }
  }
</style>
