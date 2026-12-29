<script lang="ts">
  import { onDestroy } from 'svelte';
  import * as api from '../lib/api';
  import { t } from '../lib/i18n/index.svelte';
  import { href } from '../lib/router.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import { topicStore } from '../lib/stores/topics.svelte';
  import { copySecret, CLEAR_AFTER_MS } from '../lib/clipboard';
  import Field from '../lib/ui/Field.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { ref }: { ref: string } = $props();

  const pool = topicStore('pools', () => api.showPool(ref), { retry: true });
  // a pool that is opened, here or elsewhere, has a code
  const code = topicStore('pools', () => api.invite(ref), { retry: true });
  const label = $derived(pool.value?.name ?? (pool.error ? ref : ''));
  let copied = $state(false);

  let copyError = $state<api.ApiError | null>(null);
  let hintTimer: ReturnType<typeof setTimeout> | null = null;
  onDestroy(() => {
    if (hintTimer) clearTimeout(hintTimer);
    pool.dispose();
    code.dispose();
  });

  async function copy() {
    if (hintTimer) clearTimeout(hintTimer);
    try {
      await copySecret(code.value ?? '');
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

<h1 class="ellipsis" title={label}>{label ? t('invite.title', { pool: label }) : t('detail.invite')}</h1>
<p class="muted">{t('invite.text')}</p>
{#if code.error}
  <ErrorText error={code.error} />
{:else}
  <div class="panel">
    <div>
      <Field id="invite-code" label={t('join.code')} value={code.value ?? ''} readonly multiline mono testid="invite-code" />
      <div class="row">
        <Button onclick={copy} disabled={!code.value || !canAct()} testid="invite-copy">{t('invite.copy')}</Button>
        {#if copied}<p role="status" data-testid="invite-copied">{t('invite.copied')}</p>{/if}
      </div>
      <ErrorText error={copyError} />
    </div>
  </div>
{/if}
<p><a href={href(`/pool/${encodeURIComponent(ref)}`)}>{t('common.back')}</a></p>

<style>
  .muted { color: var(--mut); }
  .row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  .row p { margin: 0; }
</style>
