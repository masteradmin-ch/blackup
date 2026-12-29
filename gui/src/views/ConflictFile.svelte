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
    <div class="names">
      <strong class="mono">{file.path.slice(cut + 1)}</strong>
      {#if cut > 0}<span class="muted mono">{t('conflicts.inFolder', { folder: file.path.slice(0, cut) })}</span>{/if}
    </div>
  </div>
  {#if file.git}<p data-testid="conflict-git-note">{t(file.git === 'index' ? 'conflicts.git.index' : 'conflicts.git.internal')}</p>{/if}
  {#if !file.current.exists}<p>{t('conflicts.deletedHint')}</p>{/if}

  <div class="version" data-testid="conflict-in-use">
    <div class="which">
      {#if file.current.exists}
        <strong class="mono">{file.inUseBy ? t('conflicts.inUseFrom', { device: file.inUseBy }) : t('conflicts.inUse')}</strong>
        <span class="muted">{formatDate(file.current.mtime)} · {formatBytes(file.current.size)}</span>
      {:else}
        <strong>{t('conflicts.deleted')}</strong>
      {/if}
    </div>
    <span class="action"><Button variant={file.git === 'index' ? 'primary' : 'secondary'} {disabled} onclick={onkeep} label={named(keepText)} testid="conflict-keep-{file.path}">{keepText}</Button></span>
  </div>

  {#each file.others as o (o.path)}
    {@const diffText = t(open.has(o.path) ? 'conflicts.hideDiff' : 'conflicts.showDiff')}
    {@const takeText = t(file.current.exists ? 'conflicts.take' : 'conflicts.bringBack', { when: times.get(o.path) ?? '' })}
    <div class="version" data-testid="conflict-other-{o.path}">
      <div class="which">
        <strong title={o.path}>{t('conflicts.other')}</strong>
        <div class="facts">
          <span class="muted">{times.get(o.path)} · {formatBytes(o.copy.size)}</span>
          <button type="button" class="link" aria-expanded={open.has(o.path)} aria-label={named(diffText)} data-testid="conflict-diff-toggle-{o.path}" onclick={() => toggle(o.path)}>{diffText}</button>
        </div>
      </div>
      <span class="action"><Button variant="secondary" {disabled} onclick={() => ontake(o)} label={named(takeText)} testid="conflict-take-{o.path}">{takeText}</Button></span>
    </div>
    {#if open.has(o.path)}<div class="diff"><ConflictDiff {ref} item={o} /></div>{/if}
  {/each}
  {#if reason !== undefined}<p class="reason" data-testid="conflict-reason-{file.path}">{reason}</p>{/if}
</li>

<style>
  .file { padding: 0; }
  .file.skipped { background: var(--head); }
  /* the text of every row starts where the file name does */
  .head { display: flex; align-items: flex-start; gap: 12px; padding: 14px 18px 10px; }
  .head input { flex: none; width: 16px; height: 16px; margin: 3px 0 0; }
  .names { display: flex; flex-wrap: wrap; gap: 2px 12px; min-width: 0; }
  p { margin: 0; padding: 0 18px 10px 46px; }
  .version { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; padding: 10px 18px 10px 46px; border-top: 1px solid var(--line); }
  .which { flex: 1 1 200px; min-width: 0; }
  .which > .muted { display: block; }
  .facts { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0 16px; }
  .action { margin-left: auto; }
  .diff { padding: 0 18px 14px 46px; }
  .mono { min-width: 0; unicode-bidi: isolate; overflow-wrap: anywhere; word-break: normal; font-family: inherit; }
  .muted { color: var(--mut); }
  .reason { padding-top: 10px; border-top: 1px solid var(--line); color: var(--warn); }
  .link { padding: 0; border: 0; background: none; color: inherit; text-decoration: underline; text-underline-offset: 4px; cursor: pointer; }
</style>
