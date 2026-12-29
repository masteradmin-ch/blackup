<!-- One row per thing that needs the user, with the way to where it is solved. -->
<script lang="ts">
  import { toApiError, type ApiError } from '../../lib/api';
  import { t } from '../../lib/i18n/index.svelte';
  import { needs } from '../../lib/needs.svelte';
  import { pausePhase, requestResume } from '../../lib/pause';
  import { href } from '../../lib/router.svelte';
  import { summary } from '../../lib/stores/connection.svelte';
  import Button from '../../lib/ui/Button.svelte';
  import ErrorText from './ErrorText.svelte';

  const uid = $props.id();

  // syncing did not start again after a pause: blackup keeps trying, a resume makes it try at once
  let trying = $state(false);
  let tried = $state(false);
  let error = $state<ApiError | null>(null);
  const TRIED_MS = 60_000; // as long as the text says it may take
  const news = $derived(`${pausePhase()} ${summary.value?.pause_error ?? ''}`);
  $effect(() => {
    void news;
    tried = false;
  });
  $effect(() => {
    if (!tried) return;
    const timer = setTimeout(() => (tried = false), TRIED_MS);
    return () => clearTimeout(timer);
  });
  async function again() {
    trying = true;
    tried = false;
    error = null;
    try {
      await requestResume();
      tried = true;
    } catch (e) {
      error = toApiError(e);
    } finally {
      trying = false;
    }
  }
</script>

<ul aria-label={t('needs.label')} data-testid="problems">
  {#each needs.items as n, i (n.key)}
    <li>
      <span class="dot problem" aria-hidden="true"></span>
      <div class="what" id="{uid}-{i}">
        <strong><bdi title={n.text}>{n.text}</bdi></strong>
        {#if n.hint}{' '}<p class:whole={n.kind !== 'alarm'}><bdi title={n.hint}>{n.hint}</bdi></p>{/if}
        {#if !n.href}
          {#if tried}{' '}<p role="status">{t('pause.tried')}</p>{/if}
          <ErrorText {error} />
        {/if}
      </div>
      {#if n.href}
        <a class="btn primary" href={href(n.href)} aria-describedby="{uid}-{i}">{n.button}</a>
      {:else}
        <Button onclick={again} busy={trying} describedby="{uid}-{i}">{n.button}</Button>
      {/if}
    </li>
  {/each}
</ul>

<style>
  ul { list-style: none; margin: 0; padding: 0; }
  li { display: flex; align-items: center; gap: 8px 16px; padding: 14px 20px; }
  li + li { border-top: 1px solid var(--line); }
  .what { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  p { margin: 0; color: var(--mut); }
  /* names and the hub's texts can be long; the full text is in the title and behind the button */
  strong, p { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow: hidden; }
  /* why, and what to do */
  .whole { -webkit-line-clamp: 8; line-clamp: 8; }
  li > :global(.btn) { flex: none; }
</style>
