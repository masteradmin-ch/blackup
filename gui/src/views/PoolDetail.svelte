<script lang="ts">
  import { onDestroy } from 'svelte';
  import * as api from '../lib/api';
  import { t } from '../lib/i18n/index.svelte';
  import { canAct, connection } from '../lib/stores/connection.svelte';
  import { topicStore } from '../lib/stores/topics.svelte';
  import { href } from '../lib/router.svelte';
  import { poolStateText } from '../lib/poolText';
  import MemberList from './parts/MemberList.svelte';
  import ConflictList from './ConflictList.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { ref }: { ref: string } = $props();

  const detail = topicStore(['pools', 'status', 'conflicts'], () => api.showPool(ref));
  const conflictList = topicStore('conflicts', () => api.conflicts(ref));
  onDestroy(() => {
    detail.dispose();
    conflictList.dispose();
  });
</script>

{#if detail.error?.kind === 'not_found'}
  <p>{t('detail.notFound')} <a href={href('/')}>{t('common.back')}</a></p>
{:else if detail.value}
  {@const d = detail.value}
  <section data-testid="pool-detail">
    <h1 class="ellipsis" title={d.name}>{d.name}</h1>
    <p>{poolStateText(d)} · {d.open ? t('pool.open') : t('pool.closed')}</p>
    {#if d.error}<p class="problem">{t('detail.error', { error: d.error })}</p>{/if}
    <dl>
      <dt>{t('detail.folder')}</dt><dd class="mono">{d.path}</dd>
      <dt>{t('detail.id')}</dt><dd class="mono">{d.id}</dd>
    </dl>
    <a
      class="btn primary"
      data-testid="invite-link"
      href={canAct() ? href(`/pool/${encodeURIComponent(d.id)}/invite`) : undefined}
      aria-disabled={!canAct()}
    >{t('detail.invite')}</a>
    <a href={href(`/pool/${encodeURIComponent(d.id)}/settings`)} data-testid="pool-settings">{t('pooldetail.settings')}</a>
    <a href={href(`/pool/${encodeURIComponent(d.id)}/activity`)} data-testid="pool-activity">{t('pooldetail.activity')}</a>
    <a href={href(`/pool/${encodeURIComponent(d.id)}/versions`)} data-testid="pool-versions">{t('pooldetail.versions')}</a>

    <h2>{t('detail.members')}</h2>
    <MemberList members={d.member_list} />

    <h2>{t('detail.conflicts')}</h2>
    {#if d.conflicts_error}
      <p class="problem">{t('detail.conflictsError', { error: d.conflicts_error })}</p>
    {:else}
      <ConflictList {ref} view={conflictList.value} apiLevel={connection.apiLevel} versionsHref={href(`/pool/${encodeURIComponent(d.id)}/versions`)} />
    {/if}
  </section>
{:else if detail.error}
  <ErrorText error={detail.error} />
{:else}
  <p>{t('common.loading')}</p>
{/if}

<style>
  dl { display: grid; grid-template-columns: max-content 1fr; gap: 0.25rem 1rem; }
  dd { margin: 0; }
  .problem { color: var(--problem); }
  a[aria-disabled='true'] { opacity: 0.5; pointer-events: none; }
</style>
