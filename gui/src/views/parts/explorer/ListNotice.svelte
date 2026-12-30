<!-- What the list of earlier versions lacks and why, or that it is still being looked for. -->
<script module lang="ts">
  /** Of what is said: the reason why the calendar is off. There is one explorer at a time. */
  export const LIST_NOTICE_ID = 'explorer-list-status';
</script>

<script lang="ts">
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { CodePoolFolderMissing } from '../../../lib/gen/model';
  import { t } from '../../../lib/i18n/index.svelte';
  import { listAwaited, listWords } from '../../../lib/listText';
  import { href } from '../../../lib/router.svelte';
  import { connection } from '../../../lib/stores/connection.svelte';

  let { explorer }: { explorer: Explorer } = $props();

  /** An answer that comes sooner only flickers. */
  const PATIENCE_MS = 300;

  // without the daemon nothing is on its way, and its banner says so
  const waits = $derived(connection.state === 'up' && !explorer.statesError && listAwaited(explorer));
  let long = $state(false);
  $effect(() => {
    if (!waits) return;
    const timer = setTimeout(() => (long = true), PATIENCE_MS);
    return () => {
      clearTimeout(timer);
      long = false;
    };
  });

  /** A list from before is shown at once. If the hub takes longer than this for the first answer, that is said. */
  const LONG_MS = 3000;
  const first = $derived(explorer.refreshing && !explorer.asked);
  let asking = $state(false);
  $effect(() => {
    if (!first) return;
    const timer = setTimeout(() => (asking = true), LONG_MS);
    return () => {
      clearTimeout(timer);
      asking = false;
    };
  });

  /** Only the files of now need the folder, so in a past state it is as it was last known. */
  let folderMissing = $state(false);
  $effect.pre(() => {
    if (explorer.error?.code === CodePoolFolderMissing) folderMissing = true;
    else if (explorer.at === '' && !explorer.loading && !explorer.error) folderMissing = false;
  });

  const words = $derived(listWords(explorer, { folderMissing, asking }));
  const [before = '', after] = $derived(words?.text.split('{hub}') ?? []);
  const shown = $derived(!!words || (waits && long));
</script>

<!-- The region is always there, so that screen readers notice when it gets words. -->
<div class={['notice', { banner: shown }]} data-testid={shown ? 'explorer-list-notice' : undefined}>
  <div class="text" role="status" id={LIST_NOTICE_ID} data-testid="explorer-list-status">
    {#if words}
      {#if words.title}<p><strong>{words.title}</strong></p>{/if}
      {#if words.text}
        <p class="muted">{before}{#if after !== undefined}<a href={href('/backup')} data-testid="explorer-list-hub">{t('nav.backup')}</a>{after}{/if}</p>
      {/if}
      {#each words.gaps as gap (gap)}<p class="muted">{gap}</p>{/each}
    {:else if shown}
      <p class="muted">{t('explorer.list.waiting')}</p>
    {/if}
  </div>
</div>

<style>
  .notice:not(.banner) { position: absolute; } /* empty it takes no room, nor a gap */
  .text { overflow-wrap: anywhere; }
  .muted { color: var(--mut); }
  a { padding: 13px 0; color: var(--ink); white-space: nowrap; } /* 44 px to click on; inline, so that the quotation mark stays with it */
</style>
