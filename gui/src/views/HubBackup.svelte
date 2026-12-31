<!-- Are my files backed up, and how do I get at the hub: its backups, this device's own ones, the access. -->
<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { type ApiError, backupStatus, hubBackupInfo, remoteInfo, remoteShow } from '../lib/api';
  import { alarmTitle } from '../lib/alarmText';
  import type { HubBackupView, HubInfoView, RemoteView } from '../lib/gen/model';
  import { t } from '../lib/i18n/index.svelte';
  import { knowAlarms, needs } from '../lib/needs.svelte';
  import { pausePhase } from '../lib/pause';
  import { href } from '../lib/router.svelte';
  import { alarmsStore } from '../lib/stores/alarms.svelte';
  import { connection, summary } from '../lib/stores/connection.svelte';
  import { hubStore, type HubStore } from '../lib/stores/hub.svelte';
  import { findPool, poolsStore } from '../lib/stores/pools.svelte';
  import { topicStore } from '../lib/stores/topics.svelte';
  import { UPDATE_API_LEVEL } from '../lib/stores/update.svelte';
  import Banner from '../lib/ui/Banner.svelte';
  import Button from '../lib/ui/Button.svelte';
  import HubSettingsForm from './HubSettingsForm.svelte';
  import BackupRow from './parts/BackupRow.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import HubAccess from './parts/HubAccess.svelte';

  const uid = $props.id();
  const pools = poolsStore();
  const local = topicStore('backup', () => backupStatus(''), { retry: true });
  const alarms = alarmsStore();
  const access = topicStore('alarms', remoteShow, { retry: true }); // a local file, so it may be read often
  onDestroy(() => { for (const s of [pools, local, alarms, access]) s.dispose(); });
  $effect.pre(() => { if (alarms.value) knowAlarms(alarms.value); }); // without the desktop glue nobody else passes them on

  const up = $derived(connection.state === 'up');

  // What was just set or removed here counts at once, also if reading it again fails. HubAccess
  // has it read again, so that an older request does not bring the old hub back.
  let remote = $state.raw<RemoteView | null>(null);
  $effect.pre(() => { if (access.value) remote = access.value; });

  /** One hub and its answers. Another hub gets new stores, so a late answer of the old one lands nowhere. */
  interface Hub { target: string; backups: HubStore<HubBackupView>; version: HubStore<HubInfoView | null> }
  let current = $state.raw<Hub | null>(null);
  const target = $derived(remote?.configured ? remote.target ?? '' : null);
  const hub = $derived(current?.target === target ? current : null);
  const asksVersion = $derived((connection.apiLevel ?? 0) >= UPDATE_API_LEVEL);

  /** The hub may have been changed on the command line meanwhile: then the answer is not from the one shown here. */
  async function fromHub<T>(load: () => Promise<T>): Promise<T> {
    try {
      return await load();
    } finally {
      await access.reload();
    }
  }
  $effect(() => {
    const at = target;
    if (at === null) return;
    const made: Hub = untrack(() => ({
      target: at,
      backups: hubStore(() => fromHub(() => {
        void alarms.reload(); // so that both tell of the same moment
        return hubBackupInfo();
      }), { autoload: false }),
      version: hubStore(() => (asksVersion ? fromHub(remoteInfo) : Promise.resolve(null)), { autoload: false }),
    }));
    current = made;
    return () => {
      made.backups.dispose();
      made.version.dispose();
    };
  });
  $effect(() => { if (up && hub) void untrack(hub.backups.reload); });
  $effect(() => { if (up && hub && asksVersion) void untrack(hub.version.reload); });
  // The hub may know this device in a new pool only now. The first list is no news.
  const memberIds = $derived(pools.value?.filter((p) => p.status === 'member').map((p) => p.id).sort().join() ?? null);
  let askedFor: string | null = null;
  $effect(() => {
    const ids = memberIds;
    if (ids === null) return;
    if (askedFor !== null && ids !== askedFor) untrack(() => { if (up) void hub?.backups.reload(); });
    askedFor = ids;
  });
  function again() {
    void hub?.backups.reload();
    if (asksVersion) void hub?.version.reload();
  }

  const view = $derived(hub?.backups.value ?? null);
  const hubError = $derived(hub?.backups.error ?? null);
  const hubStale = $derived(!up || !!hubError);

  /** A refusal comes as a usage error; ssh reports a hub that does not take the key as one it cannot reach. */
  const refuses = (e: ApiError | null) =>
    !!e && (e.kind === 'usage' || (e.code === 'hub_unreachable' && /permission denied/i.test(e.message)));
  /** The hub lets this device in: it answered here, or the question for its alarms, which may be older than this page. */
  const works = $derived.by(() => {
    if (!hub || refuses(hub.backups.error) || refuses(hub.version.error)) return false;
    if (hub.backups.value || hub.version.value || hubError?.code === 'hub_unsupported') return true;
    return alarms.value?.asked === hub.target && !alarms.value.hub_error;
  });

  // the hub said "deny" to a save, until its next answer
  let denied = $state.raw<HubBackupView | null>(null);
  const allowed = $derived(!!view?.remote_settings.allowed && denied !== view);

  // the form stays mounted while closed, with what was typed in it
  let open = $state<Record<string, boolean>>({});

  const hubAlarms = $derived(needs.backupAlarms.filter((a) => a.on_hub));
  const ownAlarms = $derived(needs.backupAlarms.filter((a) => !a.on_hub));
  /** Alarms of pools the hub said nothing about, because it cannot be asked or is too old. */
  const bareAlarms = $derived(hubAlarms.filter((a) => !view?.pools.some((p) => p.pool_id === a.pool_id)));
  /** Not in the hub's answer. It may back them up all the same: it lists only pools in which it knows this device. */
  const missing = $derived(view && !hubStale ? (pools.value ?? []).filter((p) => p.status === 'member' && !view.pools.some((h) => h.pool_id === p.id)) : []);
  const own = $derived(local.error ? [] : (local.value ?? []));
  /** Not the hub's: a pause is always this device's own. */
  const phase = $derived(up ? pausePhase() : '');
  const here = (id: string) => !pools.value || !!findPool(pools.value, id);
</script>

<div class="page">
  <header>
    <h1>{t('nav.backup')}</h1>
    {#if target !== null}<p class="muted">{t('hub.lead')}</p>{/if}
  </header>

  {#if target !== null}
    <section aria-labelledby="{uid}-hub">
      <h2 id="{uid}-hub">{t('backup.hubTitle')}</h2>
      {#if hubError?.code === 'hub_unsupported'}
        <Banner kind="warning">{t('backup.hubTooOld')}</Banner>
      {:else if hubError?.code === 'hub_unreachable'}
        <Banner title={t('hub.unreachable')}>
          <p class="wrap">{t('banner.down.reason', { reason: hubError.message })}</p>
          <p>{t('hub.unreachableText')} {#if view}{t('hub.lastKnown')}{/if}</p>
        </Banner>
      {:else}
        <ErrorText error={hubError} />
      {/if}
      {#if hubError}
        <div><Button variant="secondary" onclick={again} busy={hub?.backups.loading} disabled={!up}>{t('common.retry')}</Button></div>
      {/if}

      {#if !view && !hubError}
        <p class="muted" role="status">{up ? t('status.askingHub') : t('hub.notKnown')}</p>
      {/if}
      {#if bareAlarms.length > 0 || missing.length > 0 || (view && view.pools.length > 0)}
        <ul class="list" role="list">
          {#each bareAlarms as a (a.id)}
            <li class="alarm">
              <div class="wrap">
                <p class="state"><span class="dot problem" aria-hidden="true"></span><strong><bdi>{alarmTitle(a)}</bdi></strong></p>
                {#if !up || needs.hubKept}<p class="muted">{t('needs.hubKept')}</p>{/if}
              </div>
              <a class="btn" href={href('/notifications')}>{t('backup.toMessage')}</a>
            </li>
          {/each}
          {#each view?.pools ?? [] as p (p.pool_id)}
            {@const form = `${uid}-form-${p.pool_id}`}
            <BackupRow id={p.pool_id} name={p.pool} enabled={p.enabled} status={p.status} stale={hubStale}
              alarm={hubAlarms.find((a) => a.pool_id === p.pool_id)} versions={here(p.pool_id)} testid="hub-backup-{p.pool_id}">
              {#snippet action()}
                <button type="button" class="btn" aria-expanded={!!open[p.pool_id]} aria-controls={form}
                  aria-label={t('backup.settingsOf', { pool: p.pool })} onclick={() => (open[p.pool_id] = !open[p.pool_id])}>{t('backup.settings')}</button>
              {/snippet}
              <div id={form} class="form" hidden={!open[p.pool_id]}>
                <HubSettingsForm pool={p} {allowed} limits={view!.remote_settings.limits} stale={hubStale}
                  onsaved={() => void hub?.backups.reload()} ondenied={() => (denied = view)} />
              </div>
            </BackupRow>
          {/each}
          {#each missing as p (p.id)}
            <li data-testid="hub-backup-{p.id}">
              <strong class="wrap"><bdi>{p.name}</bdi></strong>
              <p class="state"><span class="dot down" aria-hidden="true"></span><span>{t('hub.poolMissing')}</span></p>
            </li>
          {/each}
        </ul>
      {:else if view}
        <p class="muted">{t('hub.noPools')}</p>
      {/if}
    </section>
  {/if}

  {#if own.length > 0 || local.error}
    <section aria-labelledby="{uid}-own">
      <h2 id="{uid}-own">{t('backup.localTitle')}</h2>
      {#if phase && own.some((b) => b.enabled)}<p role="status">{t(phase === 'paused' ? 'backup.paused' : 'backup.notSyncing')}</p>{/if}
      <ErrorText error={local.error} />
      {#if own.length > 0}
        <ul class="list" role="list">
          <!-- without Syncthing blackup does not see changes: "Backed up" is only what was true before -->
          {#each own as b (b.pool_id)}
            <BackupRow id={b.pool_id} name={b.pool} enabled={b.enabled} status={b} stale={!up || (!!phase && b.state === 'OK')}
              alarm={ownAlarms.find((a) => a.pool_id === b.pool_id)} versions={here(b.pool_id)} testid="own-backup-{b.pool_id}" />
          {/each}
        </ul>
        <p class="muted">{t('backup.localHintBefore')} <code>blackup backup set</code> {t('backup.localHintAfter')}</p>
      {/if}
    </section>
  {/if}

  <ErrorText error={access.error} />
  {#if remote || access.error}
    <HubAccess {remote} {works} stale={!up} version={hub && asksVersion ? hub.version : null} onchanged={(r) => (remote = r)} />
  {:else}
    <p class="muted">{up ? t('common.loading') : t('hub.notKnown')}</p>
  {/if}
</div>

<style>
  .page { display: flex; flex-direction: column; gap: 28px; }
  section { display: flex; flex-direction: column; gap: 12px; }
  h1, h2, p { margin: 0; }
  header p { margin-top: 4px; }
  .page :global(.error-text) { margin: 0; color: var(--warn); overflow-wrap: anywhere; }
  .muted { color: var(--mut); }
  .wrap { overflow-wrap: anywhere; }
  .alarm { display: flex; flex-direction: column; align-items: flex-start; gap: 12px; }
  .state { display: flex; align-items: baseline; gap: 8px; }
  [aria-expanded='true'] { border-color: var(--ink); box-shadow: inset 0 -3px 0 var(--ink); }
  .form { margin-top: 14px; padding-top: 14px; border-top: 1px solid var(--line); }
</style>
