<script lang="ts">
  import { untrack } from 'svelte';
  import { t, formatDate, formatBytes, type Key } from '../lib/i18n/index.svelte';
  import { ApiError, versions, restore, history, showPool } from '../lib/api';
  import { ipc } from '../lib/ipc';
  import { canAct } from '../lib/stores/connection.svelte';
  import type { VersionsView, RestoreSummary, RestoreRequest } from '../lib/gen/model';
  import Button from '../lib/ui/Button.svelte';
  import ConfirmDialog from '../lib/ui/ConfirmDialog.svelte';
  import Banner from '../lib/ui/Banner.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { id, path = '' }: { id: string; path?: string } = $props();

  type Target = 'default' | 'folder' | 'inPlace';
  let rel = $state(untrack(() => path));
  let suggestions = $state<string[]>([]);
  let view = $state<VersionsView | null>(null);
  let error = $state<ApiError | null>(null);
  let listing = $state(false);
  let restoring = $state(false);
  let target = $state<Target>('default');
  let folder = $state<string | null>(null);
  let pendingVersion = $state<string | null>(null); // waiting for the in-place confirmation
  let result = $state<RestoreSummary | null>(null);

  // the heading names the pool (G8): a plain "Versions" while the name loads,
  // the ID only when the lookup failed
  let poolName = $state<{ state: 'pending' | 'ok' | 'failed'; name: string }>({ state: 'pending', name: '' });
  $effect(() => {
    const pool = id;
    let stale = false;
    showPool(pool).then(
      (p) => {
        if (!stale) poolName = { state: 'ok', name: p.name };
      },
      () => {
        // only the heading uses it; listing versions reports real errors
        if (!stale) poolName = { state: 'failed', name: '' };
      },
    );
    return () => (stale = true);
  });
  const heading = $derived.by(() => {
    if (poolName.state === 'ok') return t('versions.title', { pool: poolName.name });
    if (view) return t('versions.title', { pool: view.pool });
    return poolName.state === 'failed' ? t('versions.title', { pool: id }) : t('pooldetail.versions');
  });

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
    result = null;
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

  // the name it comes back under when the version waiting for confirmation is another version from a conflict
  const pendingCopyName = $derived(view?.files?.find((f) => f.id === pendingVersion)?.name ?? '');

  function askRestore(version: string) {
    if (restoring) return;
    if (target === 'inPlace') {
      pendingVersion = version;
      return;
    }
    void doRestore(version);
  }

  async function doRestore(version: string) {
    if (restoring || !view) return;
    const req: RestoreRequest = { pool: id, paths: [view.path], version };
    if (target === 'folder') {
      if (!folder) {
        result = null;
        error = new ApiError('usage', t('versions.noFolder'));
        return;
      }
      req.to = folder;
    }
    if (target === 'inPlace') req.in_place = true;
    restoring = true;
    result = null;
    try {
      result = await restore(req);
      error = null;
    } catch (e) {
      error = e as ApiError;
    } finally {
      restoring = false;
      pendingVersion = null;
    }
  }
</script>

<h1>{heading}</h1>

<form onsubmit={(e) => { e.preventDefault(); void show(); }}>
  <label for="vpath">{t('versions.path')}</label>
  <input id="vpath" list="vpaths" bind:value={rel} />
  <datalist id="vpaths">
    {#each suggestions as s (s)}<option value={s}></option>{/each}
  </datalist>
  <Button type="submit" busy={listing} disabled={!canAct()}>{t('versions.show')}</Button>
</form>
{#if listing}<p class="muted">{t('versions.loading')}</p>{/if}
{#if restoring}<p class="muted">{t('versions.restoring')}</p>{/if}

<ErrorText {error} />

{#if view}
  {#each view.notes as n (n)}<Banner kind="info">{n}</Banner>{/each}

  <fieldset>
    <legend>{t('versions.target')}</legend>
    <label><input type="radio" bind:group={target} value="default" /> {t('versions.target.default')}</label>
    <label><input type="radio" bind:group={target} value="folder" /> {t('versions.target.folder')}</label>
    {#if target === 'folder'}
      <Button variant="secondary" onclick={chooseFolder}>{t('versions.chooseFolder')}</Button>
      <span class="wrap">{folder ?? t('versions.noFolder')}</span>
    {/if}
    <label><input type="radio" bind:group={target} value="inPlace" /> {t('versions.target.inPlace')}</label>
  </fieldset>

  {#if view.kind === 'dir'}
    {#if view.points.length === 0}<p>{t('versions.none')}</p>{/if}
    <ul>
      {#each view.points as p (p.id)}
        <li class="wrap">
          {formatDate(p.time)} · <span>{sourceText(p.source)}</span> · <span>{t('versions.files', { count: p.files })}</span> · {formatBytes(p.bytes)}
          <Button onclick={() => askRestore(p.id)} busy={restoring} disabled={!canAct()}>{t('versions.restore')}</Button>
        </li>
      {/each}
    </ul>
  {:else}
    {#if view.files.every((f) => f.source === 'current')}<p>{t('versions.none')}</p>{/if}
    <ul>
      {#each view.files as f (f.id)}
        <li class="wrap">
          {formatDate(f.mtime)} · <span>{sourceText(f.source)}</span> · {formatBytes(f.size)}
          {#if f.archives}· <span>{t('versions.archives', { count: f.archives })}</span>{/if}
          {#if f.name}· <span data-testid="version-copy-name">{t('versions.copyName', { name: f.name })}</span>{/if}
          {#if f.source !== 'current'}
            <Button onclick={() => askRestore(f.id)} busy={restoring} disabled={!canAct()}>{t('versions.restore')}</Button>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
{/if}

{#if result}
  <section role="status">
    <p>{t('versions.done')} <code class="wrap">{result.target}</code></p>
    <p>{t('versions.doneCounts', { files: t('versions.files', { count: result.files }), dirs: t('versions.dirs', { count: result.dirs }), bytes: formatBytes(result.bytes) })}</p>
    {#if result.skipped.length > 0}
      <p>{t('versions.skipped')}</p>
      <ul>{#each result.skipped as s (s)}<li class="wrap">{s}</li>{/each}</ul>
    {/if}
  </section>
{/if}

<ConfirmDialog
  open={pendingVersion !== null}
  title={t('versions.inPlaceTitle')}
  confirmLabel={t('versions.inPlaceConfirm')}
  danger
  busy={restoring}
  onconfirm={() => pendingVersion !== null && void doRestore(pendingVersion)}
  oncancel={() => { if (!restoring) pendingVersion = null; }}
>
  <p>{pendingCopyName ? t('versions.inPlaceCopyText', { name: pendingCopyName }) : t('versions.inPlaceText')}</p>
</ConfirmDialog>

<style>
  .wrap { overflow-wrap: anywhere; }
  .muted { color: var(--muted); }
</style>
