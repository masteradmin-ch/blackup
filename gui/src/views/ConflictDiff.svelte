<script lang="ts">
  import * as api from '../lib/api';
  import type { ConflictDiffView, ConflictItem } from '../lib/gen/model';
  import { t } from '../lib/i18n/index.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  // Loaded when mounted (the entry mounts it on demand) and again when the listed versions change.
  let { ref, item }: { ref: string; item: ConflictItem } = $props();

  let diff = $state<ConflictDiffView | null>(null);
  let error = $state<api.ApiError | null>(null);

  $effect(() => {
    let live = true;
    api.conflictDiff(ref, item.path).then(
      (v) => { if (live) { diff = v; error = null; } },
      (e) => { if (live) error = api.toApiError(e); },
    );
    return () => { live = false; };
  });

  // a daemon before API level 4 does not say "identical", but an empty diff of two texts is
  const same = $derived(diff !== null && (diff.identical || (diff.text && diff.lines.length === 0 && diff.item.current?.exists)));

  // op to CSS class; unknown ops render as context
  const CLASS: Record<string, string> = { '@': 'line-hunk', '+': 'line-add', '-': 'line-del' };
</script>

{#if error}
  <ErrorText {error} />
{:else if !diff}
  <p class="muted">{t('common.loading')}</p>
{:else if same}
  <p data-testid="conflict-diff-same">{t('conflicts.identical')}</p>
{:else if !diff.text && diff.too_large}
  <p class="muted" data-testid="conflict-diff-too-large">{t('conflicts.diff.tooLarge')}</p>
{:else if !diff.text}
  <p class="muted" data-testid="conflict-diff-binary">{t('conflicts.diff.binary')}</p>
{:else}
  <p class="muted">{t('conflicts.diff.legend')}</p>
  <!-- file content is untrusted: text interpolation only, never HTML; focusable so the scroll box works by keyboard -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <!-- no whitespace between the block spans: inside <pre> a "\n" text node would become an empty line after each -->
  <pre class="diff" data-testid="conflict-diff" role="region" aria-label={t('conflicts.diff.label')} tabindex="0">{#each diff.lines as l, i (i)}<span class={CLASS[l.op] ?? 'line-ctx'} data-testid="conflict-diff-line">{l.op}{l.text}</span>{/each}</pre>
{/if}

<style>
  p { margin: 0.3rem 0; }
  .muted { color: var(--muted); }
  .diff { margin: 0; max-height: 20rem; overflow: auto; border: 1px solid var(--line); border-radius: 0.4rem; padding: 0.3rem 0; font-family: monospace; font-size: 0.85rem; }
  .diff span { unicode-bidi: isolate; display: block; padding: 0 0.5rem; white-space: pre; width: max-content; min-width: 100%; box-sizing: border-box; }
  .line-add { background: color-mix(in srgb, var(--ok) 20%, transparent); }
  .line-del { background: color-mix(in srgb, var(--problem) 20%, transparent); }
  .line-hunk { color: var(--muted); }
</style>
