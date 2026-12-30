<!-- The question before a reset or a large copy: exactly what will happen. -->
<script lang="ts">
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { t } from '../../../lib/i18n/index.svelte';
  import type { RestoreFlow } from '../../../lib/restoreFlow.svelte';
  import { questionOf, type Sentence } from '../../../lib/restoreText';
  import ConfirmDialog from '../../../lib/ui/ConfirmDialog.svelte';
  import Phrase from '../../../lib/ui/Phrase.svelte';
  import Reasons from './Reasons.svelte';

  let { explorer, flow }: { explorer: Explorer; flow: RestoreFlow } = $props();

  const uid = $props.id();
  const plan = $derived(flow.question);
  const question = $derived(plan && questionOf(plan, explorer.pool));
</script>

{#snippet sentence(s: Sentence)}<p><Phrase text={s} /></p>{/snippet}

{#if plan && question}
  <ConfirmDialog open careful wide title={question.title} confirmLabel={question.confirm} describedby={uid} busy={flow.starting}
                 onconfirm={() => void flow.confirm()} oncancel={() => flow.cancel()}>
    <div id={uid} data-testid="restore-question">
      <div class="what">
        {#each question.lines as s, i (i)}{@render sentence(s)}{/each}
        {#if plan.preview.refused > 0}<p>{t('explorer.restore.refused', { count: plan.preview.refused })}</p>{/if}
      </div>
      <Reasons entries={plan.preview.refused_entries} lines={plan.preview.reasons} more={plan.preview.refused - plan.preview.reasons.length} />
      {#if question.reach}<p class="reach">{question.reach}</p>{/if}
      <div class="notes">{#each question.notes as s, i (i)}{@render sentence(s)}{/each}</div>
    </div>
  </ConfirmDialog>
{/if}

<style>
  p { margin: 0; overflow-wrap: anywhere; }
  .what, .notes { display: flex; flex-direction: column; gap: 4px; }
  .reach { margin-top: 10px; }
  .notes { margin-top: 10px; gap: 6px; color: var(--mut); }
  .notes:empty { display: none; }
</style>
