<script lang="ts">
  import { untrack } from 'svelte';
  import { t, hasKey, formatDate, formatBytes } from '../lib/i18n/index.svelte';
  import { ApiError, history, pending, poolStats, poolEvents, showPool, type HistoryFilter } from '../lib/api';
  import type { HistoryEntry, PendingView, PoolStatsView, PoolEvent, MemberView } from '../lib/gen/model';
  import { pausePhase } from '../lib/pause';
  import { href, PARTS, type Part } from '../lib/router.svelte';
  import { connection } from '../lib/stores/connection.svelte';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import Panel from '../lib/ui/Panel.svelte';
  import Phrase from '../lib/ui/Phrase.svelte';
  import Tabs from '../lib/ui/Tabs.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { id, part = 'changes' }: { id: string; part?: Part } = $props();

  const LIMIT = 200;
  const uid = $props.id();
  const panel = `${uid}-panel`;
  const tabs = $derived(PARTS.map((p) => ({
    id: p, label: t(`activity.tab.${p}`), href: href(`/pool/${encodeURIComponent(id)}/activity${p === 'changes' ? '' : `/${p}`}`),
  })));
  let error = $state<ApiError | null>(null);
  let loading = $state(true);
  let entries = $state<HistoryEntry[]>([]);
  let pend = $state<PendingView | null>(null);
  let pendDevice = $state('');
  let members = $state<MemberView[]>([]);
  let st = $state<PoolStatsView | null>(null);
  let events = $state<PoolEvent[]>([]);
  // the inputs hold a draft; only "Filter" turns it into the applied filter,
  // so reloads and tab switches never touch what the user typed
  let filterPath = $state('');
  let filterDevice = $state('');
  let applied: HistoryFilter = { limit: LIMIT };
  let seq = 0; // newest request wins

  async function load(which: Part) {
    const mine = ++seq;
    loading = true;
    try {
      if (which === 'changes') {
        const r = await history(id, applied);
        if (mine === seq) entries = r;
      } else if (which === 'pending') {
        const r = await pending(id, pendDevice, LIMIT);
        if (mine === seq) pend = r;
      } else if (which === 'stats') {
        const r = await poolStats(id);
        if (mine === seq) st = r;
      } else {
        const r = await poolEvents(id, LIMIT);
        if (mine === seq) events = r;
      }
      if (mine === seq) error = null;
    } catch (e) {
      if (mine === seq) {
        error = e as ApiError;
        // no stale data under an error: clear what this tab shows
        if (which === 'changes') entries = [];
        else if (which === 'pending') pend = null;
        else if (which === 'stats') st = null;
        else events = [];
      }
    } finally {
      if (mine === seq) loading = false;
    }
  }
  // only the part and the pool trigger a load; the filter/device state is read untracked
  $effect(() => {
    const w = part;
    void id;
    untrack(() => load(w));
  });

  // members for the pending selector, loaded after the load effect
  function loadMembers() {
    if (part !== 'pending') return;
    showPool(id).then(
      (p) => (members = (p.member_list ?? []).filter((m) => !m.self)),
      () => {}, // the selector is optional; the list itself reports errors
    );
  }
  $effect(loadMembers);

  function reload() {
    void load(part);
    loadMembers();
  }
  // nothing here follows the watch, but what is from before the connection was lost is asked for again
  let lost = false;
  $effect(() => {
    if (connection.state !== 'up') lost = true;
    else if (lost) {
      lost = false;
      untrack(reload);
    }
  });

  // What is waiting is not known during a pause, nor until Syncthing is back after it; "nothing" would stay.
  let phase = pausePhase();
  $effect(() => {
    const now = pausePhase();
    if (now === phase) return;
    phase = now;
    if (untrack(() => part) === 'pending') untrack(reload);
  });

  function applyFilter() {
    applied = { limit: LIMIT, path: filterPath.trim() || undefined, device: filterDevice.trim() || undefined };
    load('changes');
  }

  function actionText(a: string): string {
    const key = `history.action.${a}`;
    return hasKey(key) ? t(key) : a;
  }

  /** The device chosen in "Waiting", '' for this one. */
  const waitingFor = $derived(pendDevice && (members.find((m) => m.device === pendDevice)?.name || pend?.device_name || pendDevice));

  const maxDay = $derived(st ? Math.max(1, ...st.days.map((d) => d.local + d.remote)) : 1);
</script>

<!-- that there is nothing is known only while connected -->
{#snippet none(text: string)}<p class="muted">{connection.state === 'up' ? text : t('board.unknown')}</p>{/snippet}

{#snippet who(name: string | undefined)}{#if name}<span class="dev">{name}</span>,{' '}{/if}{/snippet}

<div class="activity">
  <Tabs {tabs} current={part} label={t('pooldetail.activity')} {panel} />

  <div id={panel} role="tabpanel" aria-labelledby="{panel}-tab-{part}">
    {#if part === 'changes'}
      <form onsubmit={(e) => { e.preventDefault(); applyFilter(); }}>
        <Field id="fpath" label={t('history.filterPath')} bind:value={filterPath} />
        <Field id="fdev" label={t('history.filterDevice')} bind:value={filterDevice} />
        <Button variant="secondary" type="submit" disabled={loading}>{t('history.apply')}</Button>
      </form>
    {:else if part === 'pending'}
      <div class="field member">
        <label for="pdev">{t('pending.device')}</label>
        <select id="pdev" bind:value={pendDevice} onchange={() => load('pending')}>
          <option value="">{t('pending.thisDevice')}</option>
          {#each members as m (m.device)}<option value={m.device}>{m.name || m.device}</option>{/each}
        </select>
      </div>
    {/if}

    {#if error}
      <ErrorText {error} />
      <div><Button variant="secondary" onclick={reload} busy={loading}>{t('common.retry')}</Button></div>
    {/if}

    {#if part === 'changes'}
      {#if entries.length > 0}
        <ul class="list" role="list">
          {#each entries as e, i (i)}
            <li>
              <span class="main"><strong class="path">{e.action === 'gap' ? e.note : e.path}</strong> {actionText(e.action)}</span>
              <span class="muted">{@render who(e.origin === 'local' ? t('history.origin.local') : e.device_name || e.device)}{formatDate(e.at)}</span>
            </li>
          {/each}
        </ul>
      {:else if !loading && !error}
        {@render none(t('history.empty'))}
      {/if}
    {:else if part === 'pending'}
      {#if !pend}
        <!-- nothing to list (still loading or the load failed) -->
      {:else if pend.total_items === 0}
        <!-- while it loads this may be the answer for another device or from before the connection was lost -->
        {#if loading}
          <!-- said below -->
        {:else if waitingFor && connection.state === 'up'}
          <p class="muted"><Phrase text={(mark) => t('pending.noneFor', { device: mark(waitingFor) })} /></p>
        {:else}
          {@render none(t('pending.none'))}
        {/if}
      {:else}
        <p>{t('pending.totals', { items: pend.total_items, bytes: formatBytes(pend.total_bytes) })}</p>
        <ul class="list" role="list">
          {#each pend.files as f (f.path)}
            <li><strong class="main path">{f.path}</strong> <span class="muted">{formatBytes(f.size)}{f.group ? ` · ${f.group}` : ''}</span></li>
          {/each}
        </ul>
        {#if pend.truncated}<p class="muted">{t('pending.truncated', { shown: pend.files.length, total: pend.total_items })}</p>{/if}
      {/if}
    {:else if part === 'stats' && st}
      <Panel title={t('stats.days')}>
        <div>
          <div class="days">
            {#each st.days as d (d.day)}
              {@const label = t('stats.dayLabel', { day: d.day, local: d.local, remote: d.remote })}
              <!-- one image per day for assistive technology: the bars alone carry no text (G7) -->
              <div data-testid="day" class="day" role="img" aria-label={label} title={label}>
                <div class="bars">
                  <div class="bar local" style={`height:${(d.local / maxDay) * 100}%`}></div>
                  <div class="bar remote" style={`height:${(d.remote / maxDay) * 100}%`}></div>
                </div>
                <span>{d.day.slice(5)}</span>
              </div>
            {/each}
          </div>
          <p class="legend"><span class="sw local"></span>{t('stats.local')} <span class="sw remote"></span>{t('stats.remote')}</p>
        </div>
      </Panel>
    {:else if part === 'events'}
      {#if events.length > 0}
        <ol class="list">
          {#each events as ev (ev.lamport + ev.device)}
            <li>
              <span class="main path">{ev.text}{#if !ev.applied}{' '}<em>{t('events.notApplied', { reason: ev.reason ?? '' })}</em>{/if}</span>
              <span class="muted">{@render who(ev.device_name || ev.device)}{formatDate(ev.at)}</span>
            </li>
          {/each}
        </ol>
      {:else if !loading && !error}
        {@render none(t('events.empty'))}
      {/if}
    {/if}
    {#if loading && !error}<p class="muted">{t('activity.loading')}</p>{/if}
  </div>
</div>

<style>
  .activity, [role='tabpanel'] { display: flex; flex-direction: column; gap: 14px; }
  p, .activity :global(.field), .activity :global(.error-text) { margin: 0; }
  form { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 14px 16px; }
  form :global(.field) { flex: 1 1 200px; }
  .member { align-self: flex-start; min-width: min(320px, 100%); max-width: 100%; }
  li { display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px 16px; }
  .main { flex: 1 1 260px; min-width: 0; }
  em { color: var(--mut); }
  .days { display: flex; gap: 0.5rem; align-items: flex-end; height: 10rem; }
  .day { display: flex; flex-direction: column; justify-content: flex-end; align-items: center; height: 100%; flex: 1; }
  .bars { display: flex; align-items: flex-end; gap: 2px; flex: 1; width: 100%; justify-content: center; }
  .bar { width: 1rem; min-height: 1px; }
  .bar.local, .sw.local { background: var(--acc); }
  .bar.remote, .sw.remote { background: var(--mut); }
  .sw { display: inline-block; width: 0.7rem; height: 0.7rem; margin-right: 0.25rem; }
  .sw.remote { margin-left: 12px; }
  .legend { margin-top: 0.5rem; }
  .path, .dev { overflow-wrap: anywhere; unicode-bidi: isolate; }
  .muted { color: var(--mut); min-width: 0; }
</style>
