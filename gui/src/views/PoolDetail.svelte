<!-- Everything about one pool. The parts are tabs, each with its own address. -->
<script lang="ts">
  import { onDestroy, tick, untrack } from 'svelte';
  import * as api from '../lib/api';
  import { groupByFile } from '../lib/conflicts';
  import type { PoolDetail as Detail } from '../lib/gen/model';
  import { t } from '../lib/i18n/index.svelte';
  import { pausePhase } from '../lib/pause';
  import { poolReason, refusedFor } from '../lib/poolReason';
  import { poolState } from '../lib/poolText';
  import { href, type Part, type PoolTab } from '../lib/router.svelte';
  import { canAct, connection, summary } from '../lib/stores/connection.svelte';
  import { findPool, MEMBER_LIST_LEVEL, poolsStore } from '../lib/stores/pools.svelte';
  import { topicStore, type TopicStore } from '../lib/stores/topics.svelte';
  import Tabs from '../lib/ui/Tabs.svelte';
  import ConflictList from './ConflictList.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import MemberList from './parts/MemberList.svelte';
  import PoolActivity from './PoolActivity.svelte';
  import PoolSettings from './PoolSettings.svelte';
  import Versions from './Versions.svelte';

  let { ref, tab = 'devices', part, path }: { ref: string; tab?: PoolTab; part?: Part; /** Of the tab "versions". */ path?: string } = $props();

  const pools = poolsStore();
  // The details take a search for conflicts, and "pools" comes every second while something is transferred.
  // The list says the same live; only an older one, without the devices, does not, nor that a failed search works again.
  const everyChange = () => (connection.apiLevel ?? 0) < MEMBER_LIST_LEVEL || !!detail.value?.conflicts_error;
  const detail: TopicStore<Detail> = topicStore(() => (everyChange() ? ['pools', 'status', 'conflicts'] : ['status', 'conflicts']),
    () => api.showPool(ref), { retry: true, whenVisible: true });
  const conflicts = topicStore('conflicts', () => api.conflicts(ref), { retry: true });
  onDestroy(() => {
    pools.dispose();
    detail.dispose();
    conflicts.dispose();
  });

  // The list is what the sidebar shows, and it is there first: the details take a search for conflicts.
  const listed = $derived(findPool(pools.value ?? [], ref));
  const pool = $derived(listed ?? detail.value);
  // the settings are from the list if that has them; ignores is missing there when it cannot be read right now
  const settings = $derived(detail.value && { ...detail.value, ...(listed?.keep_versions_s !== undefined && { ignores: undefined }), ...listed });
  // joined, left, admitted or here again: asked for again, also after a "not found"
  const standing = $derived(pools.value && (listed ? `${listed.id} ${listed.status}` : ''));
  let stoodAt: string | null = null;
  $effect(() => {
    const news = stoodAt !== null && standing !== null && standing !== stoodAt;
    stoodAt = standing ?? stoodAt;
    if (news) untrack(() => {
      if (connection.state !== 'up') return;
      void conflicts.reload();
      if (!everyChange()) void detail.reload();
    });
  });
  const stale = $derived(connection.state !== 'up' || !!(listed ? pools.error : detail.error));
  const head = $derived(pool && poolState(pool, stale));
  const members = $derived(pool?.member_list ?? detail.value?.member_list);
  // before API level 5 the list has no devices, they are from the details then
  const membersStale = $derived(stale || (!pool?.member_list && !!detail.error));
  // without a connection nothing is loading
  const loading = $derived(connection.state !== 'down');
  // the ID instead of the name only when that cannot be found out
  const title = $derived(pool?.name ?? (detail.error || !loading ? ref : t('common.loading')));
  const reason = $derived(pool && poolReason(pool));
  // The tabs wait for what stands above them: one line or several, and only the pool says that. Once there they stay.
  let headKnown = $state(false);
  $effect.pre(() => {
    if (pool || detail.error || !loading) headKnown = true;
  });
  // whoever is not in the pool cannot take anybody in
  const canInvite = $derived(canAct() && pool?.status === 'member');

  let left = $state.raw<{ name: string; note: string } | null>(null);
  let leftTitle = $state<HTMLElement | null>(null);
  async function showLeft(note: string) {
    left = { name: title, note };
    await tick(); // the button that had the focus is gone
    leftTitle?.focus();
  }

  const uid = $props.id();
  const panel = `${uid}-panel`;
  // the list takes a search; their number is known before it, so that the tabs beside it do not move when it is over
  const counted = $derived(summary.value?.problems.find((p) => p.kind === 'conflict' && p.pool_id === pool?.id)?.files ?? 0);
  const files = $derived(conflicts.value ? groupByFile(conflicts.value.items).length : counted);
  // the conflicts are not asked for again after a change of the settings, so their number of days can be old
  const keptFor = $derived(listed?.keep_versions_s ?? detail.value?.keep_versions_s);
  const conflictsView = $derived(conflicts.value && { ...conflicts.value, ...(keptFor !== undefined && { keep_versions_s: keptFor }) });
  const to = (sub = '') => href(`/pool/${encodeURIComponent(ref)}${sub}`);
  const tabs = $derived([
    { id: 'devices', label: t('pooldetail.devices'), href: to(), testid: 'pool-devices' },
    { id: 'conflicts', label: files > 0 ? t('pooldetail.conflictsCount', { count: files }) : t('pooldetail.conflicts'), href: to('/conflicts'), testid: 'pool-conflicts' },
    { id: 'activity', label: t('pooldetail.activity'), href: to('/activity'), testid: 'pool-activity' },
    { id: 'versions', label: t('pooldetail.versions'), href: to('/versions'), testid: 'pool-versions' },
    { id: 'settings', label: t('pooldetail.settings'), href: to('/settings'), testid: 'pool-settings' },
  ]);
</script>

{#snippet waiting(store: TopicStore<unknown>)}
  {#if store.error}<ErrorText error={store.error} />{:else if !store.value}<p class="muted">{t(loading ? 'common.loading' : 'board.unknown')}</p>{/if}
{/snippet}

{#if left}
  <h1 class="ellipsis" title={left.name} tabindex="-1" bind:this={leftTitle}><bdi>{left.name}</bdi></h1>
  <div role="status">
    <p>{t('poolsettings.left')}</p>
    {#if left.note}<p>{left.note}</p>{/if}
  </div>
{:else if detail.error?.kind === 'not_found'}
  <p>{t('detail.notFound')} <a href={href('/')}>{t('common.back')}</a></p>
{:else}
  <section class="page" data-testid="pool-detail" aria-busy={!headKnown}>
    <header>
      <div class="what">
        <h1 class="ellipsis" title={title}><bdi>{title}</bdi></h1>
        {#if pool && head}
          <p class="muted path"><bdi>{pool.path}</bdi></p>
          <p class="state" data-testid="pool-state"><span class="dot {head.dot}" aria-hidden="true"></span><span>{head.text}{#if pool.status === 'member'}{' '}· {pool.open ? t('pool.open') : t('pool.closed')}{/if}</span></p>
          {#if reason}<p class="problem">{reason}{#if pool.status === 'rejected' && !refusedFor(pool)}{' '}{t('pool.reason.rejectedMore')}{/if}</p>{/if}
        {/if}
      </div>
      <a
        class="btn primary"
        data-testid="invite-link"
        href={canInvite ? href(`/pool/${encodeURIComponent(pool?.id ?? ref)}/invite`) : undefined}
        aria-disabled={!canInvite}
      >{t('detail.invite')}</a>
    </header>

    {#if headKnown}
      <Tabs {tabs} current={tab} label={t('pooldetail.tabs')} {panel} />

      <div id={panel} role="tabpanel" aria-labelledby="{panel}-tab-{tab}">
        {#if tab === 'devices'}
          {#if detail.error || !members}{@render waiting(detail)}{/if}
          {#if pool && members}
            {#if members.length > 0}
              <MemberList {pool} {members} stale={membersStale} paused={pausePhase() === 'paused'} alone={pausePhase() !== ''} />
            {:else}
              <p class="muted">{t('detail.noMembers')}</p>
            {/if}
          {/if}
          {#if pool}<dl><dt>{t('detail.id')}</dt><dd class="mono">{pool.id}</dd></dl>{/if}
        {:else if tab === 'conflicts'}
          {#if detail.value?.conflicts_error}
            <p class="problem">{t('detail.conflictsError', { error: detail.value.conflicts_error })}</p>
          {:else}
            {@render waiting(conflicts)}
          {/if}
          <!-- after a failure the list stays, with what is selected in it, but it cannot say that there is nothing -->
          {#if conflicts.value}
            {@const failed = !!(conflicts.error || detail.value?.conflicts_error)}
            <ConflictList {ref} view={conflictsView} apiLevel={connection.apiLevel} current={connection.state === 'up' && !failed} />
            {#if files === 0 && !failed && connection.state !== 'up'}<p class="muted">{t('board.unknown')}</p>{/if}
          {/if}
        {:else if tab === 'activity'}
          <PoolActivity id={ref} {part} />
        {:else if tab === 'versions'}
          <Versions id={ref} {path} />
        {:else}
          {@render waiting(detail)}
          {#if settings}
            <PoolSettings {ref} pool={settings} current={!stale && !detail.error} onleft={showLeft} />
          {/if}
        {/if}
      </div>
    {/if}
  </section>
{/if}

<style>
  .page { display: flex; flex-direction: column; gap: 24px; }
  header { display: flex; flex-wrap: wrap; align-items: flex-start; gap: 12px 16px; }
  .what { flex: 1 1 320px; min-width: 0; }
  h1, p { margin: 0; }
  .path { margin-top: 4px; overflow-wrap: anywhere; }
  .state { display: flex; align-items: baseline; gap: 8px; margin-top: 4px; }
  .problem { color: var(--warn); overflow-wrap: anywhere; }
  .muted { color: var(--mut); }
  dl { display: flex; flex-wrap: wrap; gap: 0 12px; margin: 14px 0 0; color: var(--mut); font-size: 13px; }
  dd { margin: 0; }
  a[aria-disabled='true'] { opacity: 0.55; pointer-events: none; }
  [role='status'] p { margin-top: 12px; overflow-wrap: anywhere; }
</style>
