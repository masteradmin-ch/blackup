<!-- On every page but the overview, whose status box says the same. -->
<script lang="ts">
  import { t } from '../../lib/i18n/index.svelte';
  import { link } from '../../lib/stores/link.svelte';
  import Banner from '../../lib/ui/Banner.svelte';
  import StartDaemon from './StartDaemon.svelte';
  import TooOldText from './TooOldText.svelte';
</script>

{#if link() === 'connecting'}
  <Banner kind="info" title={t('banner.connecting')} testid="daemon-connecting" />
{:else if link() === 'down'}
  <Banner kind="error" title={t('banner.down.title')} testid="daemon-down"><StartDaemon /></Banner>
{:else if link() === 'tooOld'}
  <Banner kind="warning" title={t('banner.tooOld.title')} testid="daemon-too-old"><TooOldText /></Banner>
{/if}
