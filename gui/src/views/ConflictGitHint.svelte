<script lang="ts">
  import { onMount } from 'svelte';
  import * as api from '../lib/api';
  import { t } from '../lib/i18n/index.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  // Mounted when a conflict is about one of Git's own files (daemon API level 4).
  let missing = $state(false);
  let done = $state(false);
  let busy = $state(false);
  let error = $state<api.ApiError | null>(null);

  onMount(() => {
    // only a hint: if the settings cannot be read, there is none
    api.gitSettings().then((s) => { missing = s.installed && !s.ok; }, () => {});
  });

  async function apply() {
    if (busy) return;
    busy = true;
    error = null;
    try {
      done = (await api.applyGitSettings()).ok;
    } catch (e) {
      error = api.toApiError(e);
    } finally {
      busy = false;
    }
  }
</script>

{#if missing}
  <div class="hint" data-testid="conflict-git-hint">
    <p role="status">{t(done ? 'conflicts.gitHint.done' : 'conflicts.gitHint.text')} {t('conflicts.gitHint.everywhere')}</p>
    {#if !done}<Button variant="secondary" {busy} disabled={!canAct()} onclick={apply} testid="conflict-git-apply">{t('conflicts.gitHint.apply')}</Button>{/if}
    <ErrorText {error} />
  </div>
{/if}

<style>
  .hint { border: 1px solid var(--line); border-radius: var(--r2); background: var(--panel); padding: 14px 18px; }
  .hint p { margin: 0 0 10px; }
</style>
