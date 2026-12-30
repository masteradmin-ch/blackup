<!-- Which entries a restore leaves out, and why, on demand. -->
<script lang="ts">
  import { t } from '../../../lib/i18n/index.svelte';
  import type { SkippedEntry } from '../../../lib/gen/model';
  import { reasonsOf } from '../../../lib/restoreText';
  import Phrase from '../../../lib/ui/Phrase.svelte';

  /** lines: the same as entries, in the words of the daemon. more: how many are not among them. */
  let { entries, lines, more }: { entries: SkippedEntry[] | undefined; lines: string[]; more: number } = $props();
  const reasons = $derived(reasonsOf(entries, lines));
</script>

{#if reasons.length > 0}
  <details data-testid="restore-reasons">
    <summary>{t('explorer.restore.which')}</summary>
    <ul>
      {#each reasons as r, i (i)}<li><Phrase text={r} /></li>{/each}
      {#if more > 0}<li>{t('explorer.restore.whichMore', { count: more })}</li>{/if}
    </ul>
  </details>
{/if}

<style>
  summary { width: fit-content; min-height: 44px; padding: 10px 0; font-weight: 600; cursor: pointer; }
  ul { margin: 0; padding-left: 20px; }
  li { overflow-wrap: anywhere; }
</style>
