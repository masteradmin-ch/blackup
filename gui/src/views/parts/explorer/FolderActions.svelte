<!-- Copy and reset the folder that is open, or the whole pool, as it was in the state shown. -->
<script lang="ts">
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { farText, longStateText } from '../../../lib/explorerText';
  import { formatBytes, t } from '../../../lib/i18n/index.svelte';
  import type { RestoreFlow } from '../../../lib/restoreFlow.svelte';
  import type { Choice } from '../../../lib/restoreText';
  import Button from '../../../lib/ui/Button.svelte';
  import { STATUS_ID } from './RestoreStatus.svelte';

  let { explorer, flow }: { explorer: Explorer; flow: RestoreFlow } = $props();

  const uid = $props.id();
  const now = $derived(explorer.current);
  const choice = $derived((action: Choice['action']): Choice => ({
    action, path: explorer.dir, name: '', folder: true, link: false, version: explorer.at,
    time: now?.time ?? '', when: now ? longStateText(now, explorer.states) : '',
  }));
  const copy = $derived(choice(explorer.dir ? 'beside' : 'pool'));
  const reset = $derived(choice('inPlace'));
  const far = $derived(explorer.list ? farText(explorer.list.reachable, explorer.asked) : '');
  const off = $derived(flow.off || !!far || explorer.loading || !now);
  const describedby = $derived(far ? `${uid}-far` : explorer.restore.running ? STATUS_ID : `${uid}-size`);
</script>

{#if explorer.at !== '' && !explorer.query}
  <div class="actions" data-testid="folder-actions">
    <Button variant="secondary" keepsFocus disabled={off} busy={flow.isAsking(copy)} {describedby} onclick={() => void flow.ask(copy)}
            testid="folder-copy">{t(explorer.dir ? 'explorer.restore.button.beside' : 'explorer.restore.button.copyPool')}</Button>
    <Button variant="secondary" keepsFocus disabled={off} busy={flow.isAsking(reset)} {describedby} onclick={() => void flow.ask(reset)}
            testid="folder-reset">{t(explorer.dir ? 'explorer.restore.button.resetDir' : 'explorer.restore.button.resetPool')}</Button>
    <!-- while loading it is still that of the folder before -->
    <span class="muted" id="{uid}-size" data-testid="folder-size">{#if !explorer.loading && !explorer.error}{t('explorer.restore.size', { files: t('versions.files', { count: explorer.files }), size: formatBytes(explorer.bytes) })}{/if}</span>
    {#if far}<span class="muted" id="{uid}-far" data-testid="folder-far">{far}</span>{/if}
  </div>
{/if}

<style>
  .actions { flex-basis: 100%; display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  .muted { color: var(--mut); font-size: 13px; }
</style>
