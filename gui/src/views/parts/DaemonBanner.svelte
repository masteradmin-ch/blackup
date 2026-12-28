<script lang="ts">
  import { onMount } from 'svelte';
  import { ipc } from '../../lib/ipc';
  import { toApiError, type ApiError } from '../../lib/api';
  import { t, hasKey, type Key } from '../../lib/i18n/index.svelte';
  import { connection, MIN_API_LEVEL } from '../../lib/stores/connection.svelte';
  import { update } from '../../lib/stores/update.svelte';
  import Banner from '../../lib/ui/Banner.svelte';
  import Button from '../../lib/ui/Button.svelte';
  import Field from '../../lib/ui/Field.svelte';
  import ErrorText from './ErrorText.svelte';

  let path = $state('');
  let busy = $state(false);
  let started = $state('');
  let error = $state<ApiError | null>(null);
  let guiVersion = $state('');

  onMount(() => {
    void ipc.appInfo().then((i) => (guiVersion = i.version)).catch(() => {});
  });

  $effect(() => {
    if (connection.state === 'down' && path === '') {
      void ipc.getSettings().then((s) => (path = s.blackup_path)).catch(() => {});
    }
    if (connection.state === 'up') {
      started = '';
      error = null;
    }
  });

  // a code this UI does not know (shell from another build) gets the generic text, never a raw key
  const reasonText = $derived.by(() => {
    const key = `banner.down.reason.${connection.reason}`;
    return t(hasKey(key) ? key : 'banner.down.reason.error');
  });

  async function start() {
    busy = true;
    error = null;
    try {
      started = await ipc.startDaemon();
    } catch (e) {
      error = toApiError(e);
    } finally {
      busy = false;
    }
  }

  async function savePath() {
    error = null;
    try {
      const s = await ipc.getSettings();
      await ipc.setSettings({ ...s, blackup_path: path.trim() });
    } catch (e) {
      error = toApiError(e);
    }
  }
</script>

{#if (update.running || update.settling) && connection.state !== 'up'}
  <!-- the update restarts the daemon; its own banner tells how it goes -->
{:else if connection.state === 'connecting'}
  <Banner kind="info" title={t('banner.connecting')} testid="daemon-connecting" />
{:else if connection.state === 'down'}
  <Banner kind="error" title={t('banner.down.title')} testid="daemon-down">
    {#if connection.reason}<p>{t('banner.down.reason', { reason: reasonText })}</p>{/if}
    <div class="row">
      <Button onclick={start} {busy} testid="start-daemon">{t('banner.down.start')}</Button>
    </div>
    {#if started}<p>{t('banner.down.started', { method: started })}</p>{/if}
    {#if error}<ErrorText {error} />{/if}
    <Field id="daemon-path" label={t('banner.down.path')} bind:value={path} mono>
      <Button variant="secondary" onclick={savePath} testid="save-path">{t('banner.down.savePath')}</Button>
    </Field>
  </Banner>
{:else if connection.apiLevel !== null && connection.apiLevel < MIN_API_LEVEL}
  <Banner kind="warning" title={t('banner.tooOld.title')} testid="daemon-too-old">
    <p>{t('banner.tooOld.text', { daemon: connection.daemonVersion || '?', have: connection.apiLevel, gui: guiVersion, need: MIN_API_LEVEL })}</p>
  </Banner>
{/if}
