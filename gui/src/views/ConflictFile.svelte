<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';
  import type { ConflictItem } from '../lib/gen/model';
  import { versionTimes, type ConflictFileGroup } from '../lib/conflicts';
  import { t, formatBytes, formatDate } from '../lib/i18n/index.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ConflictDiff from './ConflictDiff.svelte';

  // One file with its versions: which one is in use, which others there are, and a button for each.
  let { ref, file, disabled, reason, selected, onselect, onkeep, ontake }: {
    ref: string;
    file: ConflictFileGroup;
    disabled: boolean;
    /** Why the last choice was not carried out. */
    reason?: string;
    selected: boolean;
    onselect: () => void;
    onkeep: () => void;
    ontake: (other: ConflictItem) => void;
  } = $props();

  const open = new SvelteSet<string>();
  const times = $derived(versionTimes(file));
  const keepText = $derived(t(file.current.exists ? 'conflicts.keep' : 'conflicts.leaveDeleted'));
  // screen readers read the buttons without the file above them
  const named = (text: string) => `${text}: ${file.path}`;
  const cut = $derived(file.path.lastIndexOf('/'));

  function toggle(path: string) {
    if (open.has(path)) open.delete(path);
    else open.add(path);
  }
</script>

<li class="file" class:skipped={reason !== undefined} data-testid="conflict-file-{file.path}">
  <div class="head">
    <input type="checkbox" checked={selected} onchange={onselect} aria-label={t('conflicts.select', { path: file.path })} data-testid="conflict-select-{file.path}" />
    <strong class="mono">{file.path.slice(cut + 1)}</strong>
    {#if cut > 0}<span class="muted mono">{t('conflicts.inFolder', { folder: file.path.slice(0, cut) })}</span>{/if}
  </div>
  {#if file.git}<p data-testid="conflict-git-note">{t(file.git === 'index' ? 'conflicts.git.index' : 'conflicts.git.internal')}</p>{/if}
  {#if !file.current.exists}<p>{t('conflicts.deletedHint')}</p>{/if}

  <div class="version" data-testid="conflict-in-use">
    {#if file.current.exists}
      <span class="label mono">{file.inUseBy ? t('conflicts.inUseFrom', { device: file.inUseBy }) : t('conflicts.inUse')}</span>
      <span class="muted">{formatDate(file.current.mtime)} · {formatBytes(file.current.size)}</span>
    {:else}
      <span class="label">{t('conflicts.deleted')}</span>
    {/if}
    <span class="actions">
      <Button variant={file.git === 'index' ? 'primary' : 'secondary'} {disabled} onclick={onkeep} label={named(keepText)} testid="conflict-keep-{file.path}">{keepText}</Button>
    </span>
  </div>

  {#each file.others as o (o.path)}
    {@const diffText = t(open.has(o.path) ? 'conflicts.hideDiff' : 'conflicts.showDiff')}
    {@const takeText = t(file.current.exists ? 'conflicts.take' : 'conflicts.bringBack', { when: times.get(o.path) ?? '' })}
    <div class="version" data-testid="conflict-other-{o.path}">
      <span class="label" title={o.path}>{t('conflicts.other')}</span>
      <span class="muted">{times.get(o.path)} · {formatBytes(o.copy.size)}</span>
      <span class="actions">
        <button type="button" class="link" aria-expanded={open.has(o.path)} aria-label={named(diffText)} data-testid="conflict-diff-toggle-{o.path}" onclick={() => toggle(o.path)}>{diffText}</button>
        <Button variant="secondary" {disabled} onclick={() => ontake(o)} label={named(takeText)} testid="conflict-take-{o.path}">{takeText}</Button>
      </span>
    </div>
    {#if open.has(o.path)}<ConflictDiff {ref} item={o} />{/if}
  {/each}
  {#if reason !== undefined}<p class="reason" data-testid="conflict-reason-{file.path}">{reason}</p>{/if}
</li>

<style>
  .file { padding: 0.5rem 0.4rem; border-bottom: 1px solid var(--line); display: flex; flex-direction: column; gap: 0.3rem; }
  .file.skipped { background: var(--warning-bg); }
  .head, .version { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0.25rem 0.75rem; }
  .version { padding-left: 1.6rem; }
  .label { min-width: 9rem; }
  .actions { display: inline-flex; flex-wrap: wrap; align-items: baseline; gap: 0.5rem; margin-left: auto; }
  .mono { unicode-bidi: isolate; overflow-wrap: anywhere; }
  .muted { color: var(--muted); }
  p { margin: 0 0 0 1.6rem; }
  .reason { color: var(--problem); }
  .link { background: none; border: none; padding: 0; color: inherit; text-decoration: underline; cursor: pointer; font: inherit; }
</style>
