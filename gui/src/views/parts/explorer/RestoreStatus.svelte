<!-- What becomes of a restore: why none was started, the one that runs, its result. It stays at the lower
     edge of the window, as the list above it may be long. -->
<script lang="ts" module>
  /** Its element, for the description of buttons that are off while one runs. */
  export const STATUS_ID = 'explorer-restore';
</script>

<script lang="ts">
  import type { ApiError } from '../../../lib/api';
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { codeText, skippedMore } from '../../../lib/explorerText';
  import { CodeRestoreRunning, RestoreDone } from '../../../lib/gen/model';
  import { formatBytes, t } from '../../../lib/i18n/index.svelte';
  import type { RestoreFlow } from '../../../lib/restoreFlow.svelte';
  import { lostReport, nothingOf, reportOf } from '../../../lib/restoreText';
  import { canAct } from '../../../lib/stores/connection.svelte';
  import Button from '../../../lib/ui/Button.svelte';
  import Phrase from '../../../lib/ui/Phrase.svelte';
  import ErrorText from '../ErrorText.svelte';
  import Reasons from './Reasons.svelte';

  let { explorer, flow }: { explorer: Explorer; flow: RestoreFlow } = $props();

  const restore = $derived(explorer.restore);
  const message = $derived(flow.message);
  const error = $derived(message?.kind === 'error' ? message.error : restore.error);
  const job = $derived(restore.job);
  const report = $derived(job ? reportOf(job, explorer.pool) : restore.lost ? lostReport(restore.lost, explorer.pool) : null);
  const summary = $derived(restore.running ? undefined : job?.summary);
  const said = $derived(!!message || !!error || !!report || restore.tooLarge);
  const warns = $derived((!!message && message.kind !== 'nothing') || !!error || restore.tooLarge || (!restore.running && !!report && (job?.state !== RestoreDone || !!summary?.skipped.length || !!summary?.pool_folder_missing)));

  function own(e: ApiError): string | null {
    if (e.code === CodeRestoreRunning && !restore.running) return t('explorer.restore.elsewhere');
    return codeText(e) ?? (e.kind === 'not_found' ? t('explorer.restore.versionGone') : null);
  }

  let box: HTMLElement;
  let height = $state(0);
  // What the keyboard goes to must not lie below it, however long the result is.
  $effect(() => {
    if (!said) return;
    const page = document.documentElement.style;
    page.scrollPaddingBottom = `${height + 8}px`;
    return () => (page.scrollPaddingBottom = '');
  });
  /** Whether there is something here to have the focus, after a button in it has gone. */
  export function focus(): boolean {
    if (said) box.focus({ preventScroll: true });
    return said;
  }
</script>

<div class={['place', said && 'banner', warns && 'warning']} id={STATUS_ID} bind:this={box} bind:offsetHeight={height} tabindex="-1" data-testid="explorer-restore">
  <div class="text">
    {#if message || error}
      <div class="part" data-testid="restore-message">
        {#if error}
          {#if own(error)}<p role="alert">{own(error)}</p>{:else}<ErrorText {error} />{/if}
        {:else if message?.kind === 'inside'}
          <p role="alert">{t(message.choice.action === 'elsewhere' ? 'explorer.restore.inside' : 'explorer.error.insidePool')}</p>
        {:else if message?.kind === 'space'}
          <p role="alert">{t('explorer.restore.space', { need: formatBytes(message.plan.preview.bytes), free: formatBytes(message.plan.preview.free_bytes) })}</p>
        {:else if message?.kind === 'nothing'}
          <div role="alert">{#each nothingOf(message.plan) as s, i (i)}<p><Phrase text={s} /></p>{/each}</div>
          <Reasons entries={message.plan.preview.refused_entries} lines={message.plan.preview.reasons} more={message.plan.preview.refused - message.plan.preview.reasons.length} />
        {/if}
      </div>
    {/if}
    <div class="part" data-testid={!report && !restore.tooLarge ? undefined : restore.running ? 'restore-progress' : 'restore-outcome'}>
      <!-- Always there, so that a new title in it is read out; the count below it is not, as it changes every second. -->
      <div role="status">{#if report}<p><strong><Phrase text={report.title} /></strong></p>{:else if restore.tooLarge}<p>{t('explorer.restore.tooLarge')}</p>{/if}</div>
      {#if report}
        {#each report.lines as s, i (i)}<p><Phrase text={s} /></p>{/each}
        {#if restore.running}<p class="muted">{t(restore.cancelling ? 'explorer.restore.run.cancelling' : 'explorer.restore.run.goesOn')}</p>{/if}
        {#if summary}<Reasons entries={summary.skipped_entries} lines={summary.skipped} more={skippedMore(summary)} />{/if}
      {/if}
    </div>
  </div>
  {#if restore.running}
    <Button variant="secondary" keepsFocus busy={restore.cancelling} disabled={!canAct()} onclick={() => void restore.cancel()} testid="restore-cancel">{t('common.cancel')}</Button>
  {:else if said}
    <Button variant="secondary" onclick={() => flow.dismiss()} testid="restore-dismiss">{t('common.dismiss')}</Button>
  {/if}
</div>

<style>
  .banner { position: sticky; z-index: 5; bottom: 0; flex-flow: row wrap; align-items: flex-start; gap: 6px 16px; max-height: 60vh; overflow: auto; box-shadow: 0 12px 32px rgb(0 0 0 / 0.22); }
  .place:focus { outline: none; }
  .text { flex: 1 1 280px; min-width: 0; }
  p { margin: 0; overflow-wrap: anywhere; }
  .muted { color: var(--mut); }
</style>
