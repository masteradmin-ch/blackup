<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { SvelteMap, SvelteSet } from 'svelte/reactivity';
  import * as api from '../lib/api';
  import type { ConflictItem, ResolveItemResult } from '../lib/gen/model';
  import { focusPage } from '../lib/focus';
  import { t, hasKey, formatDuration } from '../lib/i18n/index.svelte';
  import { href, versionsPath } from '../lib/router.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import { reloadTopics } from '../lib/stores/topics.svelte';
  import {
    batches, bulkPlan, expectOf, groupByFile, RESOLVE_BATCH, takeOneThenKeepRest, versionTimes, type ConflictFileGroup, type Keep,
  } from '../lib/conflicts';
  import Button from '../lib/ui/Button.svelte';
  import ConfirmDialog from '../lib/ui/ConfirmDialog.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import ConflictFile from './ConflictFile.svelte';
  import ConflictGitHint from './ConflictGitHint.svelte';

  /** Daemon API levels: resolving, and Git classes with the Git settings. */
  const RESOLVE_LEVEL = 3;
  const GIT_LEVEL = 4;

  /** What the confirmation is about: one file (with the version to use, if another), or several. */
  type Choice =
    | { file: ConflictFileGroup; other: ConflictItem | null }
    | { keep: Keep; files: ConflictFileGroup[]; git: number; several: number };

  /** current: view is the present state, so an empty one means that there are none. */
  let { ref, view, apiLevel, current = true }: {
    ref: string; view: api.Conflicts | null; apiLevel: number | null; current?: boolean;
  } = $props();

  const uid = $props.id();
  let filter = $state('');
  const selected = new SvelteSet<string>(); // file paths
  const reasons = new SvelteMap<string, string>(); // per file, from the last choice; cleared by the next one
  let result = $state<{ done: number; left: number; putAway: string[] } | null>(null);
  let error = $state<api.ApiError | null>(null);
  let choice = $state.raw<Choice | null>(null);
  let busy = $state(false);

  const items = $derived(view?.items ?? []);
  const canResolve = $derived(apiLevel !== null && apiLevel >= RESOLVE_LEVEL);
  const files = $derived(groupByFile(items));
  const shown = $derived(files.filter((f) => f.path.startsWith(filter)));
  // actions act on the files the filter shows, never on hidden ones
  const chosen = $derived(shown.filter((f) => selected.has(f.path)));
  const allShown = $derived(shown.length > 0 && chosen.length === shown.length);
  const locked = $derived(busy || !canAct());
  const retention = $derived(
    view?.file_count === undefined || view.keep_versions_s === undefined ? '' // before API level 4
      : view.keep_versions_s === 0 ? t('conflicts.retentionForever')
        : t('conflicts.retention', { time: formatDuration(view.keep_versions_s, 'long') }));

  // a file that is gone from the list must not come back selected
  $effect(() => {
    if (!view) return;
    const listed = new Set(files.map((f) => f.path));
    untrack(() => { for (const p of [...selected]) if (!listed.has(p)) selected.delete(p); });
  });

  function toggle(path: string) {
    if (selected.has(path)) selected.delete(path);
    else selected.add(path);
  }

  function toggleAll() {
    const add = !allShown;
    for (const f of shown) {
      if (add) selected.add(f.path);
      else selected.delete(f.path);
    }
  }

  function ask(keep: Keep, list: ConflictFileGroup[]) {
    choice = { keep, ...bulkPlan(list, keep) };
  }

  function cancel() {
    if (!busy) choice = null;
  }

  function question(c: Choice): string {
    if ('files' in c) return t(c.keep === 'copy' ? 'conflicts.confirm.takeBulk' : 'conflicts.confirm.keepBulk', { count: c.files.length });
    const file = c.file.path;
    if (!c.other) return t(c.file.current.exists ? 'conflicts.confirm.keepOne' : 'conflicts.confirm.leaveDeleted', { file });
    const text = t(c.file.current.exists ? 'conflicts.confirm.takeOne' : 'conflicts.confirm.bringBack', { file, when: versionTimes(c.file).get(c.other.path) ?? '' });
    const rest = c.file.others.length - 1;
    return rest > 0 ? `${text} ${t('conflicts.confirm.restAway', { count: rest })}` : text;
  }

  /** Whether the choice puts any version away: bringing back a file's only version does not. */
  function putsAway(c: Choice, file?: ConflictFileGroup): boolean {
    if ('files' in c ? c.keep === 'current' : !c.other) return true;
    const files = file ? [file] : 'files' in c ? c.files : [c.file];
    return files.some((f) => f.current.exists || f.others.length > 1);
  }

  function reasonText(reason: string): string {
    if (reason.startsWith('error')) return t('conflicts.reason.error', { error: reason.replace(/^error:?\s*/, '') || reason });
    const key = `conflicts.reason.${reason}`;
    return hasKey(key) ? t(key) : reason;
  }

  async function carryOut(c: Choice, results: ResolveItemResult[]) {
    if ('file' in c && c.other) {
      results.push(...(await takeOneThenKeepRest(ref, c.file, c.other.path)));
      return;
    }
    const keep = 'files' in c ? c.keep : 'current';
    const others = 'files' in c ? c.files.flatMap((f) => f.others) : c.file.others;
    for (const batch of batches(others, RESOLVE_BATCH)) {
      results.push(...(await api.resolveConflicts(ref, { keep, items: batch.map(expectOf) })).items);
    }
  }

  async function confirm() {
    const c = choice;
    if (!c || busy) return;
    busy = true;
    error = null;
    // the daemon's answer names the versions; the list and the counts are per file
    const fileOf = new Map(('files' in c ? c.files : [c.file]).flatMap((f) => f.others.map((o) => [o.path, f.path] as const)));
    const results: ResolveItemResult[] = [];
    try {
      await carryOut(c, results);
    } catch (e) {
      error = api.toApiError(e);
    } finally {
      reasons.clear();
      const touched = new Set<string>();
      for (const r of results) {
        const file = fileOf.get(r.path) ?? r.path;
        touched.add(file);
        if (r.result !== 'resolved') reasons.set(file, reasonText(r.reason ?? ''));
      }
      // one of several versions is in use now, but the others could not be put away
      if ('file' in c && c.other && results.some((r) => r.path === c.other?.path && r.result === 'resolved')) {
        const reason = reasons.get(c.file.path);
        if (reason !== undefined) reasons.set(c.file.path, `${t('conflicts.partly')} ${reason}`);
      }
      // files that are done leave the selection, the others stay selected
      for (const f of touched) if (!reasons.has(f)) selected.delete(f);
      const resolved = new Set(results.filter((r) => r.result === 'resolved').map((r) => fileOf.get(r.path)));
      const putAway = ('files' in c ? c.files : [c.file]).filter((f) => resolved.has(f.path) && putsAway(c, f)).map((f) => f.path);
      result = touched.size > 0 ? { done: touched.size - reasons.size, left: reasons.size, putAway } : null;
      choice = null;
      busy = false;
      // the watch also sends the conflicts topic; reload now so the list follows right away
      void reloadTopics(['conflicts']).then(tick).then(focusPage); // the button that opened the dialog went with its file
    }
  }
</script>

<!-- the last choice's outcome; also shown when it emptied the list -->
{#snippet outcome()}
  {#if result}
    <p class="result" role="status" data-testid="conflicts-result">
      {#if result.done > 0}{t('conflicts.result', { count: result.done })}{/if}
      {#if result.left > 0}{t('conflicts.resultSkipped', { count: result.left })}{/if}
      {#if result.putAway.length > 0}
        <a href={href(versionsPath(ref, result.putAway.length === 1 ? result.putAway[0] : ''))} data-testid="conflicts-result-versions">{t('conflicts.resultLink', { count: result.putAway.length })}</a>
      {/if}
    </p>
  {/if}
  <ErrorText {error} />
{/snippet}

<div class="conflicts">
  {#if items.length === 0}
    {@render outcome()}
    {#if current}<p class="empty" data-testid="conflicts-empty"><span>{t('detail.noConflicts')}</span> {t('detail.noConflictsHint')}</p>{/if}
  {:else if !canResolve}
    {#if apiLevel !== null}<p class="muted" data-testid="conflicts-old-daemon">{t('conflicts.oldDaemon')}</p>{/if}
    <ul class="list" role="list" data-testid="conflicts">
      {#each items as i (i.path)}<li class="mono">{i.path}</li>{/each}
    </ul>
  {:else}
    <p data-testid="conflicts-intro"><strong>{t('conflicts.intro', { count: files.length })}</strong> {t('conflicts.introHint')}</p>
    {#if apiLevel !== null && apiLevel >= GIT_LEVEL && files.some((f) => f.git)}<ConflictGitHint />{/if}
    <div class="controls" data-testid="conflicts-controls">
      <label class="all">
        <input type="checkbox" checked={allShown} disabled={shown.length === 0} onchange={toggleAll} data-testid="conflicts-select-all" />
        {t('conflicts.selectAll')}
      </label>
      <Field id="{uid}-filter" label={t('conflicts.filter')} bind:value={filter} mono testid="conflicts-filter" />
      <div class="actions">
        <Button variant="secondary" disabled={locked || bulkPlan(shown, 'current').files.length === 0} onclick={() => ask('current', shown)}
                testid="conflicts-keep-all">{t('conflicts.keepAll')}</Button>
        {#if chosen.length > 0}
          <Button variant="secondary" disabled={locked || bulkPlan(chosen, 'current').files.length === 0} onclick={() => ask('current', chosen)}
                  testid="conflicts-keep-selected">{t('conflicts.keepSelected')}</Button>
          <Button variant="secondary" disabled={locked || bulkPlan(chosen, 'copy').files.length === 0} onclick={() => ask('copy', chosen)}
                  testid="conflicts-take-selected">{t('conflicts.takeSelected')}</Button>
        {/if}
      </div>
    </div>
    {@render outcome()}

    {#if shown.length === 0}
      <p class="empty" data-testid="conflicts-no-match">{t('conflicts.noMatch')}</p>
    {:else}
      <ul class="list" role="list" data-testid="conflicts">
        {#each shown as f (f.path)}
          <ConflictFile {ref} file={f} disabled={locked} reason={reasons.get(f.path)} selected={selected.has(f.path)}
                        onselect={() => toggle(f.path)} onkeep={() => { choice = { file: f, other: null }; }}
                        ontake={(other) => { choice = { file: f, other }; }} />
        {/each}
      </ul>
    {/if}
    {#if retention}<p class="muted" data-testid="conflicts-retention">{retention}</p>{/if}
  {/if}
</div>

<ConfirmDialog open={choice !== null} title={t('conflicts.confirmTitle')} confirmLabel={t('conflicts.confirmOk')} {busy}
               onconfirm={confirm} oncancel={cancel}>
  {#if choice}
    <p class="mono">{question(choice)} {putsAway(choice) ? retention : ''}</p>
    {#if 'files' in choice}
      {@const gone = choice.files.filter((f) => !f.current.exists).length}
      {#if gone > 0}<p>{t(choice.keep === 'current' ? 'conflicts.confirm.deleted' : 'conflicts.confirm.comeBack', { count: gone })}</p>{/if}
      {#if choice.git > 0}<p>{t('conflicts.leftOut.git', { count: choice.git })}</p>{/if}
      {#if choice.several > 0}<p>{t('conflicts.leftOut.several', { count: choice.several })}</p>{/if}
    {/if}
  {/if}
</ConfirmDialog>

<style>
  .conflicts { display: flex; flex-direction: column; gap: 14px; }
  .conflicts p, .conflicts :global(.error-text), .conflicts :global(.field) { margin: 0; }
  .controls { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 14px 16px; }
  .controls :global(.field) { flex: 1 1 220px; }
  .actions { display: flex; flex-wrap: wrap; gap: 8px; }
  .all { display: inline-flex; align-items: center; gap: 8px; min-height: 44px; }
  /* it is also the font of a whole sentence: only a name that is too long for a line breaks */
  .mono { unicode-bidi: isolate; overflow-wrap: anywhere; word-break: normal; }
  .muted { color: var(--mut); }
</style>
