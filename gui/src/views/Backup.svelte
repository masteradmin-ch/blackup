<script lang="ts">
  import { untrack } from 'svelte';
  import { t, formatDate } from '../lib/i18n/index.svelte';
  import { backupStatus, remoteShow, hubBackupInfo } from '../lib/api';
  import { hubStore } from '../lib/stores/hub.svelte';
  import { topicStore } from '../lib/stores/topics.svelte';
  import Banner from '../lib/ui/Banner.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import HubSettingsForm from './HubSettingsForm.svelte';

  const local = topicStore('backup', () => backupStatus(''));
  const remote = hubStore(remoteShow);
  // loads only once a hub is configured; then every 5 min while visible
  const hub = hubStore(hubBackupInfo, { autoload: false });
  $effect(() => () => {
    local.dispose();
    remote.dispose();
    hub.dispose();
  });

  const configured = $derived(remote.error ? null : (remote.value?.configured ?? null));
  const target = $derived(remote.value?.target ?? '');
  $effect(() => {
    // a new or changed hub target loads the hub's settings
    if (configured) {
      target;
      untrack(() => void hub.reload());
    }
  });

  let denied = $state(false); // the hub said "deny" to a save
  $effect(() => {
    hub.value; // a successful reload brings the hub's current switch
    untrack(() => (denied = false));
  });

  // the last good data stays (forms keep what was typed), the error is shown above and saving is off
  const view = $derived(hub.value);
  const allowed = $derived(!denied && !!view?.remote_settings.allowed);
  const localRows = $derived(local.error ? [] : (local.value ?? []));
</script>

<h1>{t('backup.title')}</h1>

{#if localRows.length > 0 || local.error}
  <h2>{t('backup.localTitle')}</h2>
  <ErrorText error={local.error} />
  <ul>
    {#each localRows as b (b.pool_id)}
      <li class="wrap">{b.pool} · {b.enabled ? t('backup.enabled') : t('backup.disabled')} ·
        {b.last_success ? t('backup.lastSuccess', { when: formatDate(b.last_success) }) : t('backup.never')}</li>
    {/each}
  </ul>
  {#if !local.error}<p class="hint">{t('backup.localHintBefore')} <code>blackup backup set</code> {t('backup.localHintAfter')}</p>{/if}
{/if}

<h2>{t('backup.hubTitle')}</h2>
<ErrorText error={remote.error} />
{#if configured === false}
  <Banner kind="info">{t('backup.noHub')} <a href="#/device">{t('backup.toDevice')}</a></Banner>
{:else if configured}
  {#if hub.error?.code === 'hub_unsupported'}
    <Banner kind="warning">{t('backup.hubTooOld')}</Banner>
  {:else}
    <ErrorText error={hub.error} />
  {/if}
  {#if view}
    {#each view.pools as p (p.pool_id)}
      <HubSettingsForm pool={p} {allowed} limits={view.remote_settings.limits}
        stale={!!hub.error} onsaved={() => void hub.reload()} ondenied={() => (denied = true)} />
    {/each}
  {/if}
{/if}

<style>
  .wrap { overflow-wrap: anywhere; }
</style>
