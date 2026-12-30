<script lang="ts">
  import { untrack } from 'svelte';
  import { t, formatDate, formatBytes, type Key } from '../lib/i18n/index.svelte';
  import { ApiError, versions, restore, history } from '../lib/api';
  import { ipc } from '../lib/ipc';
  import { canAct } from '../lib/stores/connection.svelte';
  import type { VersionsView, RestoreSummary, RestoreRequest } from '../lib/gen/model';
  import Button from '../lib/ui/Button.svelte';
  import ConfirmDialog from '../lib/ui/ConfirmDialog.svelte';
  import Banner from '../lib/ui/Banner.svelte';
  import Phrase from '../lib/ui/Phrase.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { id, path = '' }: { id: string; path?: string } = $props();

  type Target = 'default' | 'folder' | 'inPlace';
  /** What a restore is about. Kept with it: the list may show another path by then, and two files in one backup have the same version ID. */
  type Chosen = { path: string; pool: string; dir: boolean; version: string; time: string; copy: string };
  let rel = $state(untrack(() => path));
  let suggestions = $state<string[]>([]);
  let view = $state<VersionsView | null>(null);
  let error = $state<ApiError | null>(null);
  let listing = $state(false);
  let restoring = $state(false);
  let target = $state<Target>('default');
  let folder = $state<string | null>(null);
  let pending = $state.raw<Chosen | null>(null); // waiting for the in-place confirmation
  let last = $state.raw<Chosen | null>(null); // restored last; its outcome follows
  let restoreError = $state<ApiError | null>(null);
  let result = $state<RestoreSummary | null>(null);

  // paths for the datalist: the last 200 history entries, so deleted files can be found too
  $effect(() => {
    const pool = id;
    let stale = false;
    history(pool, { limit: 200 }).then(
      (es) => {
        if (!stale) suggestions = [...new Set(es.map((e) => e.path).filter((p): p is string => !!p))];
      },
      () => {
        // suggestions are optional; listing versions reports real errors
        if (!stale) suggestions = [];
      },
    );
    return () => (stale = true);
  });

  const sourceText = (s: string) => t(`versions.source.${s}` as Key);

  async function show() {
    if (listing || !canAct()) return;
    listing = true;
    if (!restoring) last = null;
    try {
      const v = await versions({ pool: id, path: rel.trim() });
      view = v;
      error = null;
    } catch (e) {
      view = null; // no stale list under an error
      error = e as ApiError;
    } finally {
      listing = false;
    }
  }

  async function chooseFolder() {
    const f = await ipc.pickFolder();
    if (f) folder = f;
  }

  const lastListed = $derived(
    !!last && !!view && view.path === last.path && [...view.files, ...view.points].some((v) => v.id === last?.version),
  );

  /** copy: the name it comes back under if it is another version from a conflict */
  function askRestore(version: string, time: string, copy = '') {
    if (restoring || !view) return;
    const chosen = { path: view.path, pool: view.pool, dir: view.kind === 'dir', version, time, copy };
    if (target === 'inPlace') {
      pending = chosen;
      return;
    }
    void doRestore(chosen);
  }

  function inPlaceWhat(c: Chosen, mark: (name: string) => string): string {
    const [path, date] = [mark(c.path), formatDate(c.time)];
    if (c.copy) return t('versions.inPlaceCopyFrom', { path, date });
    if (!c.dir) return t('versions.inPlaceFile', { path, date });
    return c.path ? t('versions.inPlaceDir', { path, date }) : t('versions.inPlacePool', { pool: mark(c.pool), date });
  }

  async function doRestore(chosen: Chosen) {
    if (restoring) return;
    last = chosen;
    result = null;
    restoreError = null;
    const req: RestoreRequest = { pool: id, paths: [chosen.path], version: chosen.version };
    if (target === 'folder') {
      if (!folder) {
        restoreError = new ApiError('usage', t('versions.noFolder'));
        return;
      }
      req.to = folder;
    }
    if (target === 'inPlace') req.in_place = true;
    restoring = true;
    try {
      result = await restore(req);
    } catch (e) {
      restoreError = e as ApiError;
    } finally {
      restoring = false;
      pending = null;
    }
  }
</script>

{#snippet outcome()}
  {#if restoring}<p class="muted" role="status">{t('versions.restoring')}</p>{/if}
  <ErrorText error={restoreError} />
  {#if result}
    <section role="status">
      <p><strong>{t('versions.done')}</strong> <code class="wrap">{result.target}</code></p>
      <p class="muted">{t('versions.doneCounts', { files: t('versions.files', { count: result.files }), dirs: t('versions.dirs', { count: result.dirs }), bytes: formatBytes(result.bytes) })}</p>
      {#if result.skipped.length > 0}
        <p>{t('versions.skipped')}</p>
        <ul>{#each result.skipped as s (s)}<li class="wrap">{s}</li>{/each}</ul>
        {#if (result.skipped_total ?? 0) > result.skipped.length}
          <p>{t('versions.skippedMore', { count: (result.skipped_total ?? 0) - result.skipped.length })}</p>
        {/if}
      {/if}
    </section>
  {/if}
{/snippet}

<!-- at the button that was pressed: the list may be long -->
{#snippet outcomeOf(version: string)}
  {#if lastListed && version === last?.version}<div class="outcome" data-testid="restore-outcome">{@render outcome()}</div>{/if}
{/snippet}

<div class="versions">
  <p class="muted">{t('versions.intro')}</p>
  <form onsubmit={(e) => { e.preventDefault(); void show(); }}>
    <div class="field">
      <label for="vpath">{t('versions.path')}</label>
      <div class="field-row">
        <input id="vpath" list="vpaths" bind:value={rel} />
        <Button type="submit" busy={listing} disabled={!canAct()}>{t('versions.show')}</Button>
      </div>
      <datalist id="vpaths">
        {#each suggestions as s (s)}<option value={s}></option>{/each}
      </datalist>
    </div>
  </form>
  {#if listing}<p class="muted">{t('versions.loading')}</p>{/if}
  <ErrorText {error} />

  {#if last && !lastListed}
    <div class="outcome" data-testid="restore-outcome">
      <p class="wrap"><strong><Phrase text={(mark) => (last?.path ? mark(last.path) : t('versions.wholePool', { pool: mark(last?.pool ?? '') }))} /></strong> · {formatDate(last.time)}</p>
      {@render outcome()}
    </div>
  {/if}

  {#if view}
    <h2 class="wrap"><Phrase text={(mark) => (view?.path ? t('versions.of', { path: mark(view.path) }) : t('versions.ofPool', { pool: mark(view?.pool ?? '') }))} /></h2>
    {#each view.notes as n (n)}<Banner kind="info"><p class="wrap">{n}</p></Banner>{/each}

    <fieldset>
      <legend>{t('versions.target')}</legend>
      <label><input type="radio" bind:group={target} value="default" /> {t('versions.target.default')}</label>
      <label><input type="radio" bind:group={target} value="folder" /> {t('versions.target.folder')}</label>
      {#if target === 'folder'}
        <div class="folder">
          <Button variant="secondary" onclick={chooseFolder}>{t('versions.chooseFolder')}</Button>
          <span class="wrap">{folder ?? t('versions.noFolder')}</span>
        </div>
      {/if}
      <label><input type="radio" bind:group={target} value="inPlace" /> {t('versions.target.inPlace')}</label>
    </fieldset>
  {/if}

  {#if view?.kind === 'dir'}
    {#if view.points.length === 0}
      <p class="muted">{t('versions.none')}</p>
    {:else}
      <ul class="list" role="list">
        {#each view.points as p (p.id)}
          <li>
            <div class="wrap">
              <strong>{formatDate(p.time)}</strong>
              <span class="muted"><span>{sourceText(p.source)}</span> · <span>{t('versions.files', { count: p.files })}</span> · {formatBytes(p.bytes)}</span>
            </div>
            <Button variant="secondary" onclick={() => askRestore(p.id, p.time)} busy={restoring} disabled={!canAct()}>{t('versions.restore')}</Button>
            {@render outcomeOf(p.id)}
          </li>
        {/each}
      </ul>
    {/if}
  {:else if view}
    {#if view.files.every((f) => f.source === 'current')}<p class="muted">{t('versions.none')}</p>{/if}
    {#if view.files.length > 0}
      <ul class="list" role="list">
        {#each view.files as f (f.id)}
          <li>
            <div class="wrap">
              <strong>{formatDate(f.mtime)}</strong>
              <span class="muted">
                <span>{sourceText(f.source)}</span> · {formatBytes(f.size)}
                {#if f.archives}· <span>{t('versions.archives', { count: f.archives })}</span>{/if}
                {#if f.name}· <span data-testid="version-copy-name">{t('versions.copyName', { name: f.name })}</span>{/if}
              </span>
            </div>
            {#if f.source !== 'current'}
              <Button variant="secondary" onclick={() => askRestore(f.id, f.mtime, f.name)} busy={restoring} disabled={!canAct()}>{t('versions.restore')}</Button>
              {@render outcomeOf(f.id)}
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</div>

<ConfirmDialog
  open={pending !== null}
  title={t('versions.inPlaceTitle')}
  confirmLabel={t('versions.inPlaceConfirm')}
  danger
  busy={restoring}
  onconfirm={() => pending && void doRestore(pending)}
  oncancel={() => { if (!restoring) pending = null; }}
>
  {#if pending}
    <p class="wrap what"><strong><Phrase text={(mark) => (pending ? inPlaceWhat(pending, mark) : '')} /></strong></p>
    <p class="wrap">{#if pending.copy}<Phrase text={(mark) => t('versions.inPlaceCopyText', { name: mark(pending?.copy ?? '') })} />{:else}{t('versions.inPlaceText')}{/if}</p>
  {/if}
</ConfirmDialog>

<style>
  .versions { display: flex; flex-direction: column; gap: 14px; }
  h2, p, .field, .versions :global(.error-text) { margin: 0; }
  .field-row { flex-wrap: wrap; }
  .field-row input { flex: 1 1 260px; }
  fieldset { display: flex; flex-direction: column; margin: 0; padding: 0; border: 0; min-width: 0; }
  legend { padding: 0; font-weight: 600; }
  fieldset label { display: flex; align-items: center; gap: 8px; min-height: 32px; }
  .folder { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; padding: 4px 0 8px 24px; }
  li { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  li > div { flex: 1 1 260px; }
  .outcome { display: flex; flex-direction: column; gap: 4px; }
  li > .outcome { flex-basis: 100%; }
  li .muted { display: block; }
  section ul { margin: 0; padding-left: 20px; }
  section li { display: list-item; }
  .wrap { min-width: 0; overflow-wrap: anywhere; }
  .what { margin-bottom: 8px; }
  .muted { color: var(--mut); }
</style>
