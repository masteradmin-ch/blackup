<!-- The two ways to a first pool. -->
<script lang="ts">
  import { href } from '../../lib/router.svelte';
  import { t } from '../../lib/i18n/index.svelte';
</script>

<div class="links">
  <a class="btn primary" href={href('/create')} data-testid="overview-create">{t('nav.create')}</a>
  <a class="btn" href={href('/join')} data-testid="overview-join">{t('nav.join')}</a>
</div>

<style>
  .links { display: flex; flex-wrap: wrap; justify-content: center; gap: 12px; }
</style>
