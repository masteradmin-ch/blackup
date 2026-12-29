<!-- Why blackup is not running, and what starts it: for the banner and the overview's status box. -->
<script lang="ts">
  import { onDestroy } from 'svelte';
  import { ipc } from '../../lib/ipc';
  import { changeSettings, onSettingsSaved } from '../../lib/settings';
  import { toApiError, type ApiError } from '../../lib/api';
  import { t, hasKey } from '../../lib/i18n/index.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import Button from '../../lib/ui/Button.svelte';
  import Field from '../../lib/ui/Field.svelte';
  import ErrorText from './ErrorText.svelte';

  let path = $state('');
  let busy = $state(false);
  let started = $state(false);
  let error = $state<ApiError | null>(null);

  let savedPath = '';
  void ipc.getSettings().then((s) => (path = savedPath = s.blackup_path)).catch(() => {});
  // the settings page saves the path too: an untouched field follows
  onDestroy(onSettingsSaved((now) => {
    if (path === savedPath) path = now.blackup_path;
    savedPath = now.blackup_path;
  }));

  // a code this UI does not know (shell from another build) gets the generic text, never a raw key
  const reasonText = $derived.by(() => {
    const key = `banner.down.reason.${connection.reason}`;
    return t(hasKey(key) ? key : 'banner.down.reason.error');
  });

  async function start() {
    busy = true;
    error = null;
    try {
      await ipc.startDaemon();
      started = true;
    } catch (e) {
      error = toApiError(e);
    } finally {
      busy = false;
    }
  }

  async function savePath() {
    error = null;
    try {
      await changeSettings({ blackup_path: path.trim() });
    } catch (e) {
      error = toApiError(e);
    }
  }
</script>

{#if connection.reason}<p>{t('banner.down.reason', { reason: reasonText })}</p>{/if}
<Button onclick={start} {busy} testid="start-daemon">{t('banner.down.start')}</Button>
{#if started}<p role="status">{t('banner.down.started')}</p>{/if}
<ErrorText {error} />
<Field id="daemon-path" label={t('banner.down.path')} bind:value={path} mono>
  <Button variant="secondary" onclick={savePath} testid="save-path">{t('banner.down.savePath')}</Button>
</Field>
