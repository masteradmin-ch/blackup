<script lang="ts">
  // "Version X is available" with its button, the progress and the result.
  import { ipc } from '../../lib/ipc';
  import { toApiError, type ApiError } from '../../lib/api';
  import { t, hasKey, type Key } from '../../lib/i18n/index.svelte';
  import { currentResult, runUpdate, update } from '../../lib/stores/update.svelte';
  import type { UpdateView } from '../../lib/gen/model';
  import Banner from '../../lib/ui/Banner.svelte';
  import Button from '../../lib/ui/Button.svelte';
  import ErrorText from './ErrorText.svelte';

  let { info }: { info: UpdateView | null } = $props();
  let error = $state<ApiError | null>(null);
  let restarting = $state(false);

  const result = $derived(currentResult(info));
  const other = $derived(result?.code === 'running');

  const stepText = $derived.by(() => {
    const key = `update.step.${update.step}`;
    return t((hasKey(key) ? key : 'update.step.check') as Key);
  });

  async function restartWindow() {
    restarting = true;
    error = null;
    try {
      await ipc.restartWindow();
    } catch (e) {
      error = toApiError(e);
      restarting = false;
    }
  }
</script>

{#if update.running}
  <Banner kind="info" title={t('update.running')} testid="update-running">
    <p>{stepText}</p>
    <p class="muted">{t('update.runningHint')}</p>
  </Banner>
{:else if result?.step === 'done' && !(info?.available && !result.daemon)}
  <Banner kind="info" title={t('update.done', { version: result.to ?? '' })} testid="update-done">
    {#if result.daemon === 'not_running'}<p>{t('update.doneNotRunning')}</p>{/if}
    {#if result.daemon}
      <p>{t('update.restartHint')}</p>
      <Button onclick={restartWindow} busy={restarting} testid="restart-window">{t('update.restartWindow')}</Button>
    {/if}
    {#if error}<ErrorText {error} />{/if}
  </Banner>
{:else if result?.step === 'done'}
  <!-- the files were replaced earlier, but the daemon was never restarted -->
  <Banner kind="warning" title={t('update.done', { version: result.to ?? '' })} testid="update-old-daemon">
    <p>{t('update.oldDaemon', { version: info?.current ?? '' })}</p>
  </Banner>
{:else}
  {#if result && other}
    <Banner kind="info" title={t('update.other')} testid="update-other">
      <p>{t('update.otherHint')}</p>
    </Banner>
  {:else if result}
    <Banner kind="error" title={t('update.failed')} testid="update-failed">
      {#if result.daemon === 'rolled_back'}<p>{t('update.rolledBack', { version: result.from ?? '' })}</p>{/if}
      <p>{result.text}</p>
    </Banner>
  {/if}
  {#if info?.available}
    <Banner kind="info" title={t('update.available', { version: info.latest })} testid="update-available">
      {#if info.managed}
        <p>{t('update.managed', { how: info.managed })}</p>
      {:else}
        <p>{t('update.explain', { current: info.current })}</p>
        <Button onclick={runUpdate} testid="update-now">{t(result && !other ? 'update.again' : 'update.now')}</Button>
      {/if}
    </Banner>
  {/if}
{/if}

<style>
  .muted { color: var(--muted); }
</style>
