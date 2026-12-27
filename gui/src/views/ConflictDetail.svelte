<script lang="ts">
  import * as api from '../lib/api';
  import type { ConflictDiffView, ConflictItem, ConflictSide } from '../lib/gen/model';
  import { t, formatBytes, formatDate } from '../lib/i18n/index.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  type Keep = 'current' | 'copy';

  // The diff is loaded once, when the detail is mounted (the list mounts it on expansion).
  let { ref, item, disabled, onresolve }: {
    ref: string; item: ConflictItem; disabled: boolean; onresolve: (keep: Keep) => void;
  } = $props();

  let diff = $state<ConflictDiffView | null>(null);
  let error = $state<api.ApiError | null>(null);

  $effect(() => {
    let live = true;
    const path = item.path;
    api.conflictDiff(ref, path).then(
      (v) => { if (live) diff = v; },
      (e) => { if (live) error = api.toApiError(e); },
    );
    return () => { live = false; };
  });

  // op to CSS class; unknown ops render as context
  const CLASS: Record<string, string> = { '@': 'line-hunk', '+': 'line-add', '-': 'line-del' };
</script>

{#snippet side(kind: 'current' | 'copy', s: ConflictSide, origin: string)}
  <div class="side" data-testid="conflict-side-{kind}">
    <strong>{t(`conflicts.side.${kind}`)}</strong>
    {#if s.exists}
      {formatBytes(s.size)} · {formatDate(s.mtime)}{#if origin} · {t('conflicts.from', { origin })}{/if}
    {:else}
      <span class="muted">{t('conflicts.sideMissing')}</span>
    {/if}
  </div>
{/snippet}

<div class="detail" data-testid="conflict-detail-{item.path}">
  <div class="sides">
    {@render side('current', item.current, '')}
    {@render side('copy', item.copy, item.origin)}
  </div>
  {#if error}
    <ErrorText {error} />
  {:else if !diff}
    <p class="muted">{t('common.loading')}</p>
  {:else if !diff.text && diff.too_large}
    <p class="muted" data-testid="conflict-diff-too-large">{t('conflicts.diff.tooLarge')}</p>
  {:else if !diff.text}
    <p class="muted" data-testid="conflict-diff-binary">{t('conflicts.diff.binary')}</p>
  {:else if diff.lines.length === 0}
    <p class="muted" data-testid="conflict-diff-same">{t('conflicts.diff.same')}</p>
  {:else}
    <!-- file content is untrusted: text interpolation only, never HTML; focusable so the scroll box works by keyboard -->
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <!-- no whitespace between the block spans: inside <pre> a "\n" text node would become an empty line after each -->
    <pre class="diff" data-testid="conflict-diff" role="region" aria-label={t('conflicts.diff.label')} tabindex="0">{#each diff.lines as l, i (i)}<span class={CLASS[l.op] ?? 'line-ctx'} data-testid="conflict-diff-line">{l.op}{l.text}</span>{/each}</pre>
  {/if}
  <div class="actions">
    <Button variant="secondary" {disabled} onclick={() => onresolve('current')} testid="conflict-current-one">{t('conflicts.keepCurrent')}</Button>
    <Button variant="secondary" {disabled} onclick={() => onresolve('copy')} testid="conflict-copy-one">{t('conflicts.takeCopy')}</Button>
  </div>
</div>

<style>
  .detail { margin-top: 0.4rem; display: flex; flex-direction: column; gap: 0.4rem; }
  .sides { display: flex; flex-wrap: wrap; gap: 0.25rem 1.5rem; }
  .muted { color: var(--muted); margin: 0; }
  .diff { margin: 0; max-height: 20rem; overflow: auto; border: 1px solid var(--line); border-radius: 0.4rem; padding: 0.3rem 0; font-family: monospace; font-size: 0.85rem; }
  .diff span { unicode-bidi: isolate; display: block; padding: 0 0.5rem; white-space: pre; width: max-content; min-width: 100%; box-sizing: border-box; }
  .line-add { background: color-mix(in srgb, var(--ok) 20%, transparent); }
  .line-del { background: color-mix(in srgb, var(--problem) 20%, transparent); }
  .line-hunk { color: var(--muted); }
  .actions { display: flex; gap: 0.5rem; }
</style>
