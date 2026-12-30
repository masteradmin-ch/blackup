<!-- One version of a file, or one state of a folder, with what can be done with it. -->
<script lang="ts">
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { dayTime, farText, longTime, sourceText } from '../../../lib/explorerText';
  import type { PathHistoryEntry } from '../../../lib/gen/model';
  import { formatBytes, t } from '../../../lib/i18n/index.svelte';
  import type { RestoreFlow } from '../../../lib/restoreFlow.svelte';
  import { quoted, type Choice } from '../../../lib/restoreText';
  import Button from '../../../lib/ui/Button.svelte';
  import Phrase from '../../../lib/ui/Phrase.svelte';
  import { STATUS_ID } from './RestoreStatus.svelte';

  let { explorer, flow, version: v, path, folder, link, gone, seconds }: {
    explorer: Explorer;
    flow: RestoreFlow;
    version: PathHistoryEntry;
    path: string;
    folder: boolean;
    /** This version is a link; the path can be a file now. */
    link: boolean;
    /** There is nothing at path now. */
    gone: boolean;
    /** Another entry has the same minute. */
    seconds: boolean;
  } = $props();

  const uid = $props.id();
  const choice = (action: Choice['action']): Choice => ({
    action, path, name: v.name ?? '', folder, link, version: v.id, time: v.time, when: longTime(v.time, seconds),
  });
  const [beside, inPlace, elsewhere] = $derived([choice('beside'), choice('inPlace'), choice('elsewhere')]);

  const title = $derived(v.current ? t('explorer.restore.history.now', { when: dayTime(v.time, { seconds }) }) : dayTime(v.time, { start: true, seconds }));
  const about = $derived(folder
    ? t('explorer.restore.size', { files: t('versions.files', { count: v.files }), size: formatBytes(v.size) })
    // the length of a link's target says nothing to anybody
    : [link ? '' : formatBytes(v.size), v.current ? '' : sourceText(v)].filter(Boolean).join(', '));
  const far = $derived(farText(v.reachable, explorer.asked));
  const off = $derived(flow.off || !!far);
  const describedby = $derived([`${uid}-time`, far && `${uid}-far`, explorer.restore.running && STATUS_ID].filter(Boolean).join(' '));
</script>

<li data-testid="history-entry">
  <div class="what">
    <strong id="{uid}-time">{title}</strong>
    {#if about}<p>{about}</p>{/if}
    {#if v.name}<p data-testid="version-copy-name"><Phrase text={(mark) => t('versions.copyName', { name: quoted(mark, v.name ?? '') })} /></p>{/if}
    {#if far}<p id="{uid}-far" data-testid="history-far">{far}</p>{/if}
  </div>
  {#if !v.current}
    <div class="buttons">
      {#if folder}<Button variant="secondary" {describedby} onclick={() => explorer.goState(v.id, path)} testid="history-look">{t('explorer.restore.button.look')}</Button>{/if}
      <Button variant="secondary" keepsFocus disabled={off} busy={flow.isAsking(beside)} {describedby} onclick={() => void flow.ask(beside)}
              testid="history-copy">{t('explorer.restore.button.beside')}</Button>
      <Button variant="secondary" keepsFocus disabled={off} busy={flow.isAsking(inPlace)} {describedby} onclick={() => void flow.ask(inPlace)}
              testid="history-reset">{t(gone || v.name ? 'explorer.restore.button.back' : 'explorer.restore.button.reset')}</Button>
      <button type="button" class="quiet" aria-disabled={off} aria-busy={flow.isAsking(elsewhere)} aria-describedby={describedby} onclick={() => { if (!off) void flow.ask(elsewhere); }}
              data-testid="history-elsewhere">{t('explorer.restore.button.elsewhere')}</button>
    </div>
  {/if}
</li>

<style>
  li { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; padding: 9px 0; }
  .what { flex: 1 1 200px; min-width: 0; }
  p { margin: 0; color: var(--mut); font-size: 13px; overflow-wrap: anywhere; }
  .buttons { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
  .quiet { min-height: 44px; padding: 0 8px; border: 0; background: none; color: inherit; text-decoration: underline; text-decoration-color: var(--mut); text-underline-offset: 4px; cursor: pointer; }
  .quiet:hover { text-decoration-color: currentColor; }
  .quiet[aria-disabled='true'] { opacity: 0.55; cursor: default; }
  @media (max-width: 960px) { .buttons :global(.btn) { padding: 0 12px; } }
</style>
