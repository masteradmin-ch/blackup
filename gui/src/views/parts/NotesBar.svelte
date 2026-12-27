<script lang="ts">
  import { notes, clearNotes } from '../../lib/stores/notes.svelte';
  import { t } from '../../lib/i18n/index.svelte';
  import Banner from '../../lib/ui/Banner.svelte';
  import Button from '../../lib/ui/Button.svelte';
</script>

{#if notes.list.length > 0}
  <Banner kind="info" title={t('notes.title')} testid="notes-bar">
    <ul>
      {#each notes.list as n}<li>{n}</li>{/each}
    </ul>
    <div><Button variant="secondary" onclick={clearNotes}>{t('common.dismiss')}</Button></div>
  </Banner>
{/if}
