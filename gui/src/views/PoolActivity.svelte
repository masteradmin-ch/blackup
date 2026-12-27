<script lang="ts">
  import { untrack } from 'svelte';
  import { t, hasKey, formatDate, formatBytes, type Key } from '../lib/i18n/index.svelte';
  import { ApiError, history, pending, poolStats, poolEvents, showPool, type HistoryFilter } from '../lib/api';
  import type { HistoryEntry, PendingView, PoolStatsView, PoolEvent, MemberView } from '../lib/gen/model';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  const tabs = ['changes', 'pending', 'stats', 'events'] as const;
  type Tab = (typeof tabs)[number];
  let { id, tab = 'changes' }: { id: string; tab?: Tab } = $props();

  const LIMIT = 200;
  let current = $state<Tab>(untrack(() => tab));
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

  async function load(which: Tab) {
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
  // only the tab and the pool trigger a load; the filter/device state is read untracked
  $effect(() => {
    const w = current;
    void id;
    untrack(() => load(w));
  });

  // members for the pending selector, loaded after the load effect
  $effect(() => {
    const i = id;
    if (current !== 'pending') return;
    showPool(i).then(
      (p) => (members = p.member_list.filter((m) => !m.self)),
      () => {}, // the selector is optional; the list itself reports errors
    );
  });

  function applyFilter() {
    applied = { limit: LIMIT, path: filterPath.trim() || undefined, device: filterDevice.trim() || undefined };
    load('changes');
  }

  function actionText(a: string): string {
    const key = `history.action.${a}`;
    return hasKey(key) ? t(key) : a;
  }

  const maxDay = $derived(st ? Math.max(1, ...st.days.map((d) => d.local + d.remote)) : 1);
</script>

<div role="tablist">
  {#each tabs as k (k)}
    <button role="tab" aria-selected={current === k} onclick={() => (current = k)}>{t(`activity.tab.${k}` as Key)}</button>
  {/each}
</div>

<ErrorText {error} />

{#if current === 'changes'}
  <form onsubmit={(e) => { e.preventDefault(); applyFilter(); }}>
    <Field id="fpath" label={t('history.filterPath')} bind:value={filterPath} />
    <Field id="fdev" label={t('history.filterDevice')} bind:value={filterDevice} />
    <Button type="submit" disabled={loading}>{t('history.apply')}</Button>
  </form>
  {#if !loading && !error && entries.length === 0}
    <p>{t('history.empty')}</p>
  {:else}
    <table>
      <tbody>
        {#each entries as e, i (i)}
          <tr class={e.action}>
            <td>{formatDate(e.at)}</td>
            <td>{actionText(e.action)}</td>
            <td class="path">{e.action === 'gap' ? e.note : e.path}</td>
            <td class="dev">{e.origin === 'local' ? t('history.origin.local') : (e.device_name || e.device || '')}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
{:else if current === 'pending'}
  <label>{t('pending.device')}
    <select bind:value={pendDevice} onchange={() => load('pending')}>
      <option value="">{t('pending.thisDevice')}</option>
      {#each members as m (m.device)}<option value={m.device}>{m.name || m.device}</option>{/each}
    </select>
  </label>
  {#if !pend}
    <!-- nothing to list (still loading or the load failed) -->
  {:else if pend.total_items === 0}
    <p>{t('pending.none')}</p>
  {:else}
    <p>{t('pending.totals', { items: pend.total_items, bytes: formatBytes(pend.total_bytes) })}</p>
    <ul>
      {#each pend.files as f (f.path)}
        <li><span class="path">{f.path}</span> · {formatBytes(f.size)}{f.group ? ` · ${f.group}` : ''}</li>
      {/each}
    </ul>
    {#if pend.truncated}<p>{t('pending.truncated', { shown: pend.files.length, total: pend.total_items })}</p>{/if}
  {/if}
{:else if current === 'stats' && st}
  <h2>{t('stats.days')}</h2>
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
{:else if current === 'events'}
  {#if !loading && !error && events.length === 0}
    <p>{t('events.empty')}</p>
  {:else}
    <ol>
      {#each events as ev (ev.lamport + ev.device)}
        <li class:inactive={!ev.applied}>
          {formatDate(ev.at)} · <span class="dev">{ev.device_name || ev.device}</span> · <span>{ev.text}</span>
          {#if !ev.applied}<em>{t('events.notApplied', { reason: ev.reason ?? '' })}</em>{/if}
        </li>
      {/each}
    </ol>
  {/if}
{/if}
{#if loading && !error}<p class="muted">{t('activity.loading')}</p>{/if}

<style>
  .days { display: flex; gap: 0.5rem; align-items: flex-end; height: 8rem; }
  .day { display: flex; flex-direction: column; justify-content: flex-end; align-items: center; height: 100%; flex: 1; }
  .bars { display: flex; align-items: flex-end; gap: 2px; flex: 1; width: 100%; justify-content: center; }
  .bar { width: 1rem; min-height: 1px; }
  .bar.local, .sw.local { background: var(--accent); }
  .bar.remote, .sw.remote { background: var(--muted); }
  .sw { display: inline-block; width: 0.7rem; height: 0.7rem; margin-right: 0.25rem; }
  .legend { margin-top: 0.5rem; }
  .inactive { opacity: 0.6; }
  .path, .dev { overflow-wrap: anywhere; unicode-bidi: isolate; }
  .muted { color: var(--muted); }
</style>
