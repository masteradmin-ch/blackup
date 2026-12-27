<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import * as api from '../lib/api';
  import { t } from '../lib/i18n/index.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import { copySecret, CLEAR_AFTER_MS } from '../lib/clipboard';
  import Field from '../lib/ui/Field.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { ref }: { ref: string } = $props();

  let pool = $state('');
  const label = $derived(pool || ref);
  let code = $state('');
  let copied = $state(false);
  let error = $state<api.ApiError | null>(null);

  onMount(async () => {
    try {
      const [d, c] = await Promise.all([api.showPool(ref), api.invite(ref)]);
      pool = d.name;
      code = c;
    } catch (e) {
      error = api.toApiError(e);
    }
  });

  let copyError = $state<api.ApiError | null>(null);
  let hintTimer: ReturnType<typeof setTimeout> | null = null;
  onDestroy(() => { if (hintTimer) clearTimeout(hintTimer); });

  async function copy() {
    if (hintTimer) clearTimeout(hintTimer);
    try {
      await copySecret(code);
    } catch (e) {
      copied = false;
      copyError = api.toApiError(e);
      return;
    }
    copyError = null;
    copied = true;
    // the clipboard is cleared by now: the hint would be wrong
    hintTimer = setTimeout(() => { copied = false; }, CLEAR_AFTER_MS);
  }
</script>

<h1 class="ellipsis" title={label}>{t('invite.title', { pool: label })}</h1>
{#if error}
  <ErrorText {error} />
{:else}
  <p>{t('invite.text')}</p>
  <Field id="invite-code" label={t('join.code')} value={code} readonly multiline mono testid="invite-code" />
  <Button onclick={copy} disabled={!code || !canAct()} testid="invite-copy">{t('invite.copy')}</Button>
  <ErrorText error={copyError} />
  {#if copied}<p data-testid="invite-copied">{t('invite.copied')}</p>{/if}
{/if}
