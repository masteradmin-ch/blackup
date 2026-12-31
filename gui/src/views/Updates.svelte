<!-- The section "Updates": new versions of blackup and of this window, and the versions that run now. -->
<script lang="ts">
  import { onDestroy } from 'svelte';
  import { ApiError, toApiError, updateCheck, updateSettings } from '../lib/api';
  import type { UpdateView } from '../lib/gen/model';
  import { formatDate, t } from '../lib/i18n/index.svelte';
  import { ipc } from '../lib/ipc';
  import { canAct, connection } from '../lib/stores/connection.svelte';
  import { link } from '../lib/stores/link.svelte';
  import { statusStore } from '../lib/stores/status.svelte';
  import { UPDATE_API_LEVEL, updateStore } from '../lib/stores/update.svelte';
  import Button from '../lib/ui/Button.svelte';
  import Panel from '../lib/ui/Panel.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import UpdateBanner from './parts/UpdateBanner.svelte';

  const updates = updateStore();
  const daemon = statusStore();
  onDestroy(() => { updates.dispose(); daemon.dispose(); });

  const up = $derived(connection.state === 'up');
  const running = $derived(up && !daemon.error ? daemon.value : null);
  let windowVersion = $state<string | null>(null);
  let windowError = $state.raw<ApiError | null>(null);
  async function loadWindow() {
    windowError = null;
    try {
      windowVersion = (await ipc.appInfo()).version;
    } catch (e) {
      windowError = toApiError(e);
    }
  }
  void loadWindow();

  const versionError = $derived(windowError ?? (up ? daemon.error : null));
  function loadVersions() {
    if (windowError) void loadWindow();
    if (daemon.error && up) void daemon.reload();
  }
  // only now is it sure that there is nothing to show, and not just not yet
  const noUpdates = $derived(link() === 'down' || link() === 'tooOld' || (up && connection.apiLevel !== null && connection.apiLevel < UPDATE_API_LEVEL));

  // below that level there is no update from the window or with "blackup update", only the installation of the guide
  const byHand = $derived(noUpdates && up);
  const INSTALL = 'curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/main/scripts/install.sh\nbash install.sh';
  let copied = $state(false);
  let copyError = $state.raw<ApiError | null>(null);
  async function copy() {
    copied = false;
    copyError = null;
    try {
      await ipc.writeClipboard(INSTALL);
      copied = true;
    } catch (e) {
      copyError = toApiError(e);
    }
  }

  let updateError = $state<ApiError | null>(null);
  let asking = $state(false);

  async function switchDaily(box: HTMLInputElement) {
    await askUpdates(() => updateSettings({ enabled: box.checked }));
    box.checked = updates.value?.enabled ?? box.checked; // also when it did not work
  }

  async function askUpdates(what: () => Promise<UpdateView>) {
    asking = true;
    updateError = null;
    try {
      await what();
    } catch (e) {
      updateError = toApiError(e);
    }
    await updates.reload();
    asking = false;
  }

  function checked(u: UpdateView): string {
    if (!u.checked_at) return t('update.neverChecked');
    if (u.available) return t('update.checkedAt', { when: formatDate(u.checked_at) });
    if (u.latest === u.current) return t('update.upToDate', { when: formatDate(u.checked_at) });
    return t('update.notOlder', { latest: u.latest, current: u.current });
  }
</script>

<Panel title={t('update.title')} hint={t('settings.updatesHint')}>
  <UpdateBanner info={updates.value} />
  {#if updates.error}
    <div class="row">
      <ErrorText error={updates.error} />
      <Button variant="secondary" onclick={() => void updates.reload()} busy={updates.loading} disabled={!up}>{t('common.retry')}</Button>
    </div>
  {/if}
  {#if updates.value}
    {@const u = updates.value}
    <div class="part">
      <div class="row">
        <p class="state" data-testid="update-state">{up && !updates.error ? checked(u) : t('settings.lastKnown', { state: checked(u) })}</p>
        <Button variant="secondary" onclick={() => askUpdates(updateCheck)} busy={asking} disabled={asking || !canAct()} testid="update-check">{t('update.check')}</Button>
      </div>
      <label class="check"><input type="checkbox" checked={u.enabled} disabled={asking || !canAct()}
        onchange={(e) => switchDaily(e.currentTarget)} /> {t('update.daily')}</label>
      <p class="muted">{t('update.privacy')}</p>
      <ErrorText error={updateError} reveal />
    </div>
  {:else if !updates.error && byHand}
    <div class="part" data-testid="update-by-hand">
      <p>{t('update.byHand')}</p>
      <pre class="mono">{INSTALL}</pre>
      <div class="row">
        <Button variant="secondary" onclick={() => void copy()}>{t('notify.copy')}</Button>
        {#if copied}<p role="status">{t('hub.copied')}</p>{/if}
      </div>
      <ErrorText error={copyError} reveal />
    </div>
  {:else if !updates.error && noUpdates}
    <p class="muted">{t('update.unknown')}</p>
  {:else if !updates.error && up}
    <p class="muted" role="status">{t('common.loading')}</p>
  {/if}
  <div class="part" data-testid="versions">
    <h3>{t('guisettings.versions')}</h3>
    {#if versionError}
      <div class="row">
        <ErrorText error={versionError} />
        <Button variant="secondary" onclick={loadVersions} busy={daemon.loading}>{t('common.retry')}</Button>
      </div>
    {/if}
    <dl>
      <dt>{t('guisettings.guiVersion')}</dt><dd>{windowVersion ?? '—'}</dd>
      <dt>{t('guisettings.daemonVersion')}</dt><dd>{running?.version ?? '—'}</dd>
      <dt>{t('guisettings.apiLevel')}</dt><dd>{running ? running.api_level ?? 1 : '—'}</dd>
    </dl>
  </div>
</Panel>

<style>
  .state { flex: 1 1 260px; }
  h3 { margin: 0; font-size: 15px; }
  pre { margin: 0; white-space: pre-wrap; font-size: 13px; }
  dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 2px 20px; margin: 0; }
  dt { color: var(--mut); }
  dd { margin: 0; }
</style>
