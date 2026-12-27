<script lang="ts">
  import { SvelteMap, SvelteSet } from 'svelte/reactivity';
  import * as api from '../lib/api';
  import type { ConflictItem, ResolveItemResult } from '../lib/gen/model';
  import { t, hasKey, formatBytes, formatDate } from '../lib/i18n/index.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import { reloadTopics } from '../lib/stores/topics.svelte';
  import { ambiguousCount, batches, expectOf, groupSizes, RESOLVE_BATCH } from '../lib/conflicts';
  import Button from '../lib/ui/Button.svelte';
  import ConfirmDialog from '../lib/ui/ConfirmDialog.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import ConflictDetail from './ConflictDetail.svelte';

  /** The daemon API level that can resolve conflicts (model.APILevel 3). */
  const RESOLVE_LEVEL = 3;

  type Keep = 'current' | 'copy';

  let { ref, items, apiLevel }: { ref: string; items: ConflictItem[]; apiLevel: number | null } = $props();

  const uid = $props.id();
  let filter = $state('');
  const selected = new SvelteSet<string>();
  // reason per copy path from the last resolve; cleared by the next one
  const reasons = new SvelteMap<string, string>();
  let result = $state<{ resolved: number; skipped: number } | null>(null);
  let error = $state<api.ApiError | null>(null);
  let confirm = $state<Keep | null>(null);
  // the row a single-row action targets; null means the bulk selection
  let single = $state<ConflictItem | null>(null);
  const expanded = new SvelteSet<string>();
  let busy = $state(false);

  const canResolve = $derived(apiLevel !== null && apiLevel >= RESOLVE_LEVEL);
  const groups = $derived(groupSizes(items));
  const shown = $derived(items.filter((i) => i.path.startsWith(filter)));
  // actions act on the selected rows the filter shows, never on hidden ones
  const chosen = $derived(shown.filter((i) => selected.has(i.path)));
  const allShown = $derived(shown.length > 0 && shown.every((i) => selected.has(i.path)));
  const todo = $derived(single ? [single] : chosen);
  const ambiguous = $derived(confirm === 'copy' ? ambiguousCount(todo) : 0);

  function toggle(path: string) {
    if (selected.has(path)) selected.delete(path);
    else selected.add(path);
  }

  function toggleExpanded(path: string) {
    if (expanded.has(path)) expanded.delete(path);
    else expanded.add(path);
  }

  function ask(keep: Keep, row: ConflictItem | null) {
    single = row;
    confirm = keep;
  }

  function cancel() {
    if (busy) return;
    confirm = null;
    single = null;
  }

  function toggleAll() {
    const add = !allShown;
    for (const i of shown) {
      if (add) selected.add(i.path);
      else selected.delete(i.path);
    }
  }

  function reasonText(reason: string): string {
    if (reason.startsWith('error')) return t('conflicts.reason.error', { error: reason.replace(/^error:?\s*/, '') || reason });
    const key = `conflicts.reason.${reason}`;
    return hasKey(key) ? t(key) : reason;
  }

  async function resolve() {
    const keep = confirm;
    if (!keep || busy) return;
    const rows = todo;
    busy = true;
    error = null;
    const done = { resolved: 0, skipped: 0, items: [] as ResolveItemResult[] };
    try {
      for (const batch of batches(rows, RESOLVE_BATCH)) {
        const r = await api.resolveConflicts(ref, { keep, items: batch.map(expectOf) });
        done.resolved += r.resolved;
        done.skipped += r.skipped;
        done.items.push(...r.items);
      }
    } catch (e) {
      error = api.toApiError(e);
    } finally {
      reasons.clear();
      for (const r of done.items) {
        // resolved rows leave the list with the reload; skipped ones stay selected
        if (r.result === 'resolved') selected.delete(r.path);
        else reasons.set(r.path, r.reason ?? '');
      }
      result = done.items.length > 0 ? { resolved: done.resolved, skipped: done.skipped } : null;
      confirm = null;
      single = null;
      busy = false;
      // the watch also sends the conflicts topic; reload now so the list follows right away
      void reloadTopics(['conflicts']);
    }
  }
</script>

<!-- the last resolve's outcome; also shown when it emptied the list -->
{#snippet outcome()}
  {#if result}
    <p class="result" role="status" data-testid="conflicts-result">{t('conflicts.result', result)}</p>
  {/if}
  <ErrorText {error} />
{/snippet}

{#if items.length === 0}
  {@render outcome()}
  <p class="empty" data-testid="conflicts-empty">{t('detail.noConflicts')}</p>
{:else}
  {#if canResolve}
    <div class="controls" data-testid="conflicts-controls">
      <label class="all">
        <input type="checkbox" checked={allShown} disabled={shown.length === 0} onchange={toggleAll} data-testid="conflicts-select-all" />
        {t('conflicts.selectAll')}
      </label>
      <Field id="{uid}-filter" label={t('conflicts.filter')} bind:value={filter} mono testid="conflicts-filter" />
      <div class="actions">
        <Button variant="secondary" disabled={chosen.length === 0 || busy || !canAct()} onclick={() => ask('current', null)}
                testid="conflicts-keep-current">{t('conflicts.keepCurrent')}</Button>
        <Button variant="secondary" disabled={chosen.length === 0 || busy || !canAct()} onclick={() => ask('copy', null)}
                testid="conflicts-take-copies">{t('conflicts.takeCopies')}</Button>
      </div>
    </div>
    {@render outcome()}
  {:else if apiLevel !== null}
    <p class="hint" data-testid="conflicts-old-daemon">{t('conflicts.oldDaemon')}</p>
  {/if}

  {#if shown.length === 0}
    <p class="empty" data-testid="conflicts-no-match">{t('conflicts.noMatch')}</p>
  {:else}
    <ul class="list" data-testid="conflicts">
      {#each shown as c (c.path)}
        {@const reason = reasons.get(c.path)}
        {@const group = groups.get(c.current_path) ?? 0}
        <li class="conflict" class:skipped={reason !== undefined} data-testid="conflict-row-{c.path}">
          <div class="line">
            {#if canResolve}
              <label class="pick">
                <input type="checkbox" checked={selected.has(c.path)} onchange={() => toggle(c.path)} data-testid="conflict-select-{c.path}" />
                <span class="mono">{c.path}</span>
              </label>
              <span class="meta">
                {#if c.origin}<span>{t('conflicts.from', { origin: c.origin })}</span> · {/if}<span>{formatDate(c.copy.mtime)}</span> · <span>{formatBytes(c.copy.size)}</span>
              </span>
              {#if !c.current.exists}<span class="marker">{t('conflicts.currentMissing')}</span>{/if}
              {#if group > 1}<span class="marker" title={c.current_path}>{t('conflicts.group', { count: group })}</span>{/if}
              {#if reason !== undefined}<span class="reason" data-testid="conflict-reason-{c.path}">{reasonText(reason)}</span>{/if}
              <button type="button" class="expander" aria-expanded={expanded.has(c.path)} aria-label={t('conflicts.details', { path: c.path })}
                      data-testid="conflict-expand-{c.path}" onclick={() => toggleExpanded(c.path)}>{expanded.has(c.path) ? '▾' : '▸'}</button>
            {:else}
              <span class="mono">{c.path}</span>
            {/if}
          </div>
          {#if canResolve && expanded.has(c.path)}
            <ConflictDetail {ref} item={c} disabled={busy || !canAct()} onresolve={(keep) => ask(keep, c)} />
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
{/if}

<ConfirmDialog open={confirm !== null} title={t('conflicts.confirmTitle')} confirmLabel={t('conflicts.confirmOk')} {busy}
               onconfirm={resolve} oncancel={cancel}>
  <p>{t('conflicts.confirm', { count: todo.length, action: confirm === 'copy' ? t('conflicts.action.copy') : t('conflicts.action.current') })}</p>
  {#if ambiguous > 0}<p>{t('conflicts.ambiguous', { count: ambiguous })}</p>{/if}
</ConfirmDialog>

<style>
  .controls { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 0.5rem 1rem; margin-bottom: 0.5rem; }
  .controls .actions { display: flex; gap: 0.5rem; }
  .all, .pick { display: inline-flex; align-items: baseline; gap: 0.4rem; }
  .mono { unicode-bidi: isolate; }
  .conflict { padding: 0.3rem 0.4rem; border-bottom: 1px solid var(--line); }
  .conflict.skipped { background: var(--warning-bg); }
  .line { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0.25rem 0.75rem; }
  .meta, .hint { color: var(--muted); }
  .marker { font-size: 0.85rem; border: 1px solid var(--line); border-radius: 0.6rem; padding: 0 0.4rem; }
  .reason { color: var(--problem); }
  .expander { background: none; border: 1px solid var(--line); border-radius: 0.3rem; color: inherit; cursor: pointer; padding: 0 0.4rem; }
</style>
