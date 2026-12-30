<!-- An error of the explorer in its own words where it has some, with a way to try again. -->
<script lang="ts">
  import type { ApiError } from '../../../lib/api';
  import { codeText } from '../../../lib/explorerText';
  import { t } from '../../../lib/i18n/index.svelte';
  import { canAct } from '../../../lib/stores/connection.svelte';
  import Button from '../../../lib/ui/Button.svelte';
  import ErrorText from '../ErrorText.svelte';

  let { error, onretry, note = '' }: { error: ApiError; onretry: () => void; note?: string } = $props();

  const own = $derived(codeText(error));
  /** The error that is being tried again: another one, even with the same words, is the answer. */
  let tried = $state.raw<ApiError | null>(null);
  function retry() {
    tried = error;
    onretry();
  }
</script>

<div class="banner warning" data-testid="explorer-error">
  {#if own}<p role="alert">{own}</p>{:else}<ErrorText {error} />{/if}
  {#if note}<p class="note">{note}</p>{/if}
  <Button variant="secondary" onclick={retry} keepsFocus busy={tried === error} disabled={!canAct()} testid="explorer-retry">{t('common.retry')}</Button>
</div>

<style>
  .banner { overflow-wrap: anywhere; }
  .note { color: var(--mut); }
</style>
