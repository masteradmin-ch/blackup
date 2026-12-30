<!-- Below the toolbar: that this is a past state, or that what was asked for is not there. -->
<script lang="ts">
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { longStateText } from '../../../lib/explorerText';
  import { t } from '../../../lib/i18n/index.svelte';
  import { quoted } from '../../../lib/restoreText';
  import Banner from '../../../lib/ui/Banner.svelte';
  import Button from '../../../lib/ui/Button.svelte';
  import Phrase from '../../../lib/ui/Phrase.svelte';

  /** path: the one given at the start. */
  let { explorer, path }: { explorer: Explorer; path: string } = $props();
</script>

{#if explorer.at !== ''}
  <div class="banner past" data-testid="explorer-past">
    <div class="text" role="status">
      {#if explorer.current}<p><strong>{t('explorer.past.title', { when: longStateText(explorer.current, explorer.states) })}</strong></p>{/if}
      <p class="muted">{t('explorer.past.text')}</p>
    </div>
    <Button variant="secondary" onclick={() => explorer.now()} testid="explorer-back-to-now">{t('explorer.past.back')}</Button>
  </div>
{/if}
{#if explorer.stateGone}
  <Banner testid="explorer-gone"><p>{t('explorer.error.stateGone')} {t('explorer.stateGoneText')}</p></Banner>
{/if}
{#if explorer.pathMissing}
  <Banner testid="explorer-path-missing">
    <p class="path"><Phrase text={(mark) => t(explorer.list?.reachable === false ? 'explorer.pathMissingOffline' : 'explorer.pathMissing', { path: quoted(mark, path) })} /></p>
  </Banner>
{/if}

<style>
  .past { flex-flow: row wrap; align-items: center; gap: 12px 16px; border-top-color: var(--acc); }
  .text { flex: 1 1 300px; min-width: 0; }
  .muted { color: var(--mut); }
  .path { overflow-wrap: anywhere; }
</style>
