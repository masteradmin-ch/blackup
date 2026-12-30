<!-- The open history below its row: the versions of a file, or the states in which a folder changed. -->
<script lang="ts">
  import { tick } from 'svelte';
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { historyKey } from '../../../lib/explorer.svelte';
  import { KindDir, KindLink, StatusDeleted, type BrowseEntry, type PathHistoryEntry } from '../../../lib/gen/model';
  import { t } from '../../../lib/i18n/index.svelte';
  import type { RestoreFlow } from '../../../lib/restoreFlow.svelte';
  import Button from '../../../lib/ui/Button.svelte';
  import ErrorNotice from './ErrorNotice.svelte';
  import HistoryEntry from './HistoryEntry.svelte';

  /** id: that of the element, for aria-controls. */
  let { explorer, flow, entry, id }: { explorer: Explorer; flow: RestoreFlow; entry: BrowseEntry; id: string } = $props();

  const history = $derived(explorer.history);
  const folder = $derived((history?.kind ?? entry.kind) === KindDir);
  // A daemon that does not tell (there): the present version of a file may be on a later page, and in a
  // past state the row of a folder says what was then. The question knows what is there now.
  const gone = $derived(history?.there !== undefined ? !history.there : folder ? explorer.at === '' && entry.status === StatusDeleted : !history?.entries.some((v) => v.current));
  const none = $derived(!!history && history.entries.every((v) => v.current));

  const minute = (v: PathHistoryEntry) => Math.floor(Date.parse(v.time) / 60_000);
  const crowded = $derived.by(() => {
    const seen = new Set<number>();
    const twice = new Set<number>();
    for (const v of history?.entries ?? []) (seen.has(minute(v)) ? twice : seen).add(minute(v));
    return twice;
  });

  let box: HTMLElement;
  // Once its height is known it is moved into sight, but never its row out of it.
  let moved = false;
  $effect(() => {
    if (moved || explorer.historyLoading) return;
    moved = true;
    const row = box.closest('li');
    row?.scrollIntoView({ block: row.getBoundingClientRect().height > innerHeight / 2 ? 'start' : 'nearest' });
  });

  let list = $state<HTMLElement>();
  let adding = $state(false);
  /** The first new entry takes the focus, if the button still has it. */
  async function more(e: MouseEvent) {
    const button = e.currentTarget as HTMLElement;
    adding = true;
    const before = new Set(explorer.history?.entries.map(historyKey));
    await explorer.loadMoreHistory();
    await tick();
    const first = explorer.history?.entries.findIndex((v) => !before.has(historyKey(v))) ?? -1;
    if (first >= 0 && document.activeElement === button) list?.children[first]?.querySelector('button')?.focus();
    adding = false;
  }
</script>

<div class="history" {id} bind:this={box} data-testid="history">
  {#if explorer.historyError}
    <ErrorNotice error={explorer.historyError} onretry={() => explorer.refresh()} />
  {:else if history}
    <ul role="list" bind:this={list}>
      {#each history.entries as v (historyKey(v))}
        <HistoryEntry {explorer} {flow} version={v} path={history.path} {folder} link={(v.kind ?? history.kind) === KindLink} {gone} seconds={crowded.has(minute(v))} />
      {/each}
    </ul>
    {#if none}<p data-testid="history-empty">{t(folder ? 'explorer.restore.history.noneDir' : 'explorer.restore.history.none')}</p>{/if}
    {#if history.more || adding}
      <Button variant="secondary" keepsFocus busy={explorer.loadingMoreHistory} onclick={more} testid="history-more">{t('explorer.more')}</Button>
    {/if}
  {:else}
    <p>{t('common.loading')}</p>
  {/if}
</div>

<style>
  .history { padding: 6px 18px 14px 56px; background: var(--head); color: var(--ink); /* also below the grey row of something deleted */ }
  ul { list-style: none; margin: 0; padding: 0; }
  ul :global(li + li) { border-top: 1px solid var(--line); }
  p { margin: 9px 0; color: var(--mut); }
  @media (max-width: 960px) { .history { padding-left: 18px; } }
</style>
