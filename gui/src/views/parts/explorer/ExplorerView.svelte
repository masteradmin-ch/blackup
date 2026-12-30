<!-- The files of a pool as in a file manager, now or in an earlier state. -->
<script lang="ts">
  import { onDestroy, tick, untrack } from 'svelte';
  import { Explorer } from '../../../lib/explorer.svelte';
  import { t } from '../../../lib/i18n/index.svelte';
  import { RestoreFlow } from '../../../lib/restoreFlow.svelte';
  import ErrorNotice from './ErrorNotice.svelte';
  import FileList from './FileList.svelte';
  import FolderActions from './FolderActions.svelte';
  import ListHead from './ListHead.svelte';
  import ListNotice from './ListNotice.svelte';
  import RestoreDialog from './RestoreDialog.svelte';
  import RestoreStatus from './RestoreStatus.svelte';
  import StateBar from './StateBar.svelte';
  import StateNotice from './StateNotice.svelte';

  /** Both as they are at the start. */
  let { id, path = '' }: { id: string; path?: string } = $props();

  const explorer = untrack(() => new Explorer(id, path));
  const flow = untrack(() => new RestoreFlow(id, explorer));
  onDestroy(() => {
    flow.destroy();
    explorer.destroy();
  });
  const retry = () => explorer.refresh();

  let box: HTMLElement;
  let head: ListHead;
  let status: RestoreStatus;

  // What had the focus may go with a step or a new list: the row clicked, "Back to now". Then the
  // name of the folder takes it, or the button of the history it was in. A row that only moved gets it back.
  let had: HTMLElement | null = null;
  let row: Element | null = null;
  let inStatus = false;
  const watched = () => [explorer.rows, explorer.dir, explorer.query, explorer.at, explorer.error,
    explorer.states, explorer.statesError, explorer.history, explorer.historyError, explorer.job, explorer.restore.error, explorer.restore.lost, flow.message];
  $effect.pre(() => {
    watched();
    const at = document.activeElement;
    had = at instanceof HTMLElement && box?.contains(at) ? at : null;
    row = had?.closest('.entry') ?? null;
    inStatus = !!had?.closest('[data-testid="explorer-restore"]');
  });
  $effect(() => {
    watched();
    if (!had || document.activeElement !== document.body) return;
    if (had.isConnected) had.focus({ preventScroll: true });
    else if (inStatus && status.focus()) return;
    else if (row?.isConnected) row.querySelector<HTMLElement>('button[aria-expanded]')?.focus({ preventScroll: true });
    else if (inStatus) toOpenRow(); // it was dismissed
    else head.focus();
  });
  /** To the button of the open history, else to the name of the folder. */
  function toOpenRow() {
    const open = box.querySelector<HTMLElement>('.entry button[aria-expanded="true"]');
    if (open) open.focus();
    else head.focus();
  }
  // The question gives the focus back to its button. That can be gone too: then the open history has it.
  $effect(() => {
    if (!flow.question) return;
    return () => void tick().then(() => {
      if (document.activeElement === document.body && box?.isConnected) toOpenRow();
    });
  });

  // another place, or another history: what was asked for there is not shown any more
  const asked = $derived(JSON.stringify([explorer.dir, explorer.query, explorer.at, explorer.open]));
  $effect(() => {
    void asked;
    return () => flow.leave();
  });

  // another list begins at its top, even if a row far down led to it
  const place = $derived(JSON.stringify([explorer.dir, explorer.query, explorer.at]));
  let shown = untrack(() => place);
  $effect(() => {
    if (explorer.loading || place === shown) return;
    shown = place;
    head.reveal();
  });
</script>

<div class="explorer" bind:this={box} data-testid="explorer">
  <div class="top">
    <StateBar {explorer} />
    <ListNotice {explorer} />
    <StateNotice {explorer} {path} />
    <!-- mostly both fail for the same reason, and once is enough -->
    {#if explorer.statesError && !explorer.error}<ErrorNotice error={explorer.statesError} onretry={retry} />{/if}
  </div>
  <div class="files">
    <ListHead bind:this={head} {explorer} pool={explorer.pool || (explorer.statesError ? id : '')}>
      {#snippet actions()}<FolderActions {explorer} {flow} />{/snippet}
    </ListHead>
    {#if explorer.error}
      <ErrorNotice error={explorer.error} onretry={retry} note={explorer.rows.length > 0 ? t('explorer.error.lastKnown') : ''} />
    {/if}
    {#if !explorer.error || explorer.rows.length > 0}<FileList {explorer} {flow} />{/if}
  </div>
  <RestoreStatus bind:this={status} {explorer} {flow} />
</div>
<RestoreDialog {explorer} {flow} />

<style>
  .explorer { display: flex; flex-direction: column; gap: 24px; }
  .top, .files { display: flex; flex-direction: column; gap: 12px; min-width: 0; }
</style>
