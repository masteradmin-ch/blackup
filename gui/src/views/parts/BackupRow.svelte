<!-- One pool's backup, on the hub or made by this device: state, last backup, sizes, and what is wrong. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { backupFacts, backupState } from '../../lib/backupText';
  import type { AlarmView, BackupStatusView } from '../../lib/gen/model';
  import { t } from '../../lib/i18n/index.svelte';
  import { href } from '../../lib/router.svelte';

  /** alarm: an open one about this backup. versions: whether the pool is on this device. */
  let { id, name, enabled, status, alarm, stale, versions, testid, action, children }: {
    id: string;
    name: string;
    enabled: boolean;
    status?: BackupStatusView;
    alarm?: AlarmView;
    stale: boolean;
    versions: boolean;
    testid: string;
    action?: Snippet;
    children?: Snippet;
  } = $props();

  const state = $derived(backupState(enabled, status, alarm, stale));
  const notes = $derived([
    { text: status?.last_error, key: 'backup.note.error', bad: true },
    { text: status?.suspicious, key: 'backup.note.suspicious', bad: true },
    { text: status?.last_warning, key: 'backup.note.warning', bad: false },
  ] as const);
</script>

<li data-testid={testid}>
  <div class="row">
    <div class="what">
      <strong><bdi>{name}</bdi></strong>
      <p class="state"><span class="dot {state.dot}" aria-hidden="true"></span><span><bdi>{state.text}</bdi></span></p>
      {#if status}
        <p class="facts">{#each backupFacts(status) as f, i (i)}<span>{f}</span>{' '}{/each}</p>
      {/if}
      {#each notes as n (n.key)}
        {#if n.text}<p class="note" class:warn={n.bad && !!alarm}><bdi>{t(n.key, { text: n.text })}</bdi></p>{/if}
      {/each}
    </div>
    <div class="do">
      {#if versions}
        <a class="btn" href={href(`/pool/${encodeURIComponent(id)}/versions`)} aria-label={t('backup.versionsOf', { pool: name })}>{t('pooldetail.versions')}</a>
      {/if}
      {@render action?.()}
      <!-- last: the other buttons stay where they are in every row -->
      {#if alarm}<a class="btn" href={href('/notifications')}>{t('backup.toMessage')}</a>{/if}
    </div>
  </div>
  {@render children?.()}
</li>

<style>
  /* the buttons always below, so that they are at the same place in every row */
  .row { display: flex; flex-direction: column; gap: 12px; }
  .what { min-width: 0; overflow-wrap: anywhere; }
  .do { display: flex; flex-wrap: wrap; gap: 8px; }
  p { margin: 0; }
  .state { display: flex; align-items: baseline; gap: 8px; }
  .state > :last-child { min-width: 0; }
  .facts { display: flex; flex-wrap: wrap; gap: 0 16px; color: var(--mut); }
  .note { margin-top: 4px; }
  .warn { color: var(--warn); }
</style>
