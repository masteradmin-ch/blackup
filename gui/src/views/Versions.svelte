<!-- The tab "Earlier versions": the explorer, for a daemon that knows it. -->
<script lang="ts">
  import { t } from '../lib/i18n/index.svelte';
  import { href, route } from '../lib/router.svelte';
  import { connection } from '../lib/stores/connection.svelte';
  import ExplorerView from './parts/explorer/ExplorerView.svelte';
  import TooOldText from './parts/TooOldText.svelte';

  /** path: a file whose folder is shown first, with its history open. */
  let { id, path = '' }: { id: string; path?: string } = $props();

  const EXPLORER_LEVEL = 6;
</script>

{#if connection.apiLevel === null}
  <p class="muted">{t(connection.state === 'down' ? 'board.unknown' : 'common.loading')}</p>
{:else if connection.apiLevel < EXPLORER_LEVEL}
  <div class="old" data-testid="explorer-old-daemon">
    <TooOldText />
    <p><a href={href('/settings')}>{t('versions.toUpdates')}</a></p>
  </div>
{:else}
  {#key JSON.stringify([id, path, route.visits])}<ExplorerView {id} {path} />{/key}
{/if}

<style>
  .old p { margin: 8px 0 0; }
  .muted { margin: 0; color: var(--mut); }
</style>
